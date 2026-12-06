package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
)

type LoginPageData struct {
	Title                string
	Username             string
	Error                string
	Next                 string
	Registered           bool
	CSRFToken            string
	PasswordResetEnabled bool
	MFARequired          bool
	MFAToken             string
}

type AdminLoginPageData struct {
	Title                string
	Tag                  string
	Username             string
	Error                string
	Next                 string
	SetupRequired        bool
	CSRFToken            string
	PasswordResetEnabled bool
	MFARequired          bool
	MFAToken             string
}

type loginConfig struct {
	title        string
	abuseScope   string
	allowedRoles []string
	tmpl         TemplateRenderer
}

// Login handles customer authentication.
func (s *Service) Login(tmpl TemplateRenderer) http.HandlerFunc {
	cfg := loginConfig{title: "Login", abuseScope: "login:user", allowedRoles: []string{domain.RoleUser}, tmpl: tmpl}
	return func(w http.ResponseWriter, r *http.Request) {
		s.handleLogin(w, r, cfg, func(username string) any {
			return LoginPageData{
				Title:                cfg.title,
				Username:             username,
				CSRFToken:            s.CSRFTokenForSession(r),
				Next:                 safeNextPath(r.FormValue("next")),
				Registered:           r.URL.Query().Get("registered") == "1",
				PasswordResetEnabled: !s.passwordResetDisabled,
			}
		}, func(data any, msg string) any {
			d := data.(LoginPageData)
			d.Error = msg
			return d
		})
	}
}

// AdminLogin handles admin and staff authentication on the admin host. When no
// admin exists yet it redirects to the first-run /setup flow.
func (s *Service) AdminLogin(tmpl TemplateRenderer) http.HandlerFunc {
	return s.workspaceLogin(tmpl, "/setup", "Admin Login", "login:workspace", "admin", []string{domain.RoleAdmin, domain.RoleStaff})
}

// WorkspaceLogin serves the partner host. Before an admin exists it explains
// that setup must be completed on the admin host instead of redirecting into a loop.
func (s *Service) WorkspaceLogin(tmpl TemplateRenderer) http.HandlerFunc {
	return s.workspaceLogin(tmpl, "", "Partner Login", "login:workspace", "partner", []string{domain.RoleAdmin, domain.RoleStaff, domain.RolePartner})
}

// CourierLogin accepts courier accounts only, even when a platform account
// shares the same browser session cookie domain.
func (s *Service) CourierLogin(tmpl TemplateRenderer) http.HandlerFunc {
	return s.workspaceLogin(tmpl, "", "Courier Login", "login:courier", "courier", []string{domain.RoleCourier})
}

func (s *Service) workspaceLogin(tmpl TemplateRenderer, setupPath, title, abuseScope, tag string, allowedRoles []string) http.HandlerFunc {
	cfg := loginConfig{title: title, abuseScope: abuseScope, allowedRoles: allowedRoles, tmpl: tmpl}
	return func(w http.ResponseWriter, r *http.Request) {
		hasAdmin, err := s.store.HasAdminUser(r.Context())
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if !hasAdmin {
			if setupPath != "" {
				http.Redirect(w, r, setupPath, http.StatusFound)
				return
			}
			renderWithStatus(w, tmpl, http.StatusServiceUnavailable, AdminLoginPageData{
				Title:         cfg.title,
				Tag:           tag,
				SetupRequired: true,
				Error:         "Platform setup is not complete. Create the first admin account on the admin host, then sign in here.",
			})
			return
		}
		s.handleLogin(w, r, cfg, func(username string) any {
			return AdminLoginPageData{Title: cfg.title, Tag: tag, Username: username, CSRFToken: s.CSRFTokenForSession(r), Next: safeNextPath(r.FormValue("next")), PasswordResetEnabled: !s.passwordResetDisabled && cfg.abuseScope != "login:courier"}
		}, func(data any, msg string) any {
			d := data.(AdminLoginPageData)
			d.Error = msg
			return d
		})
	}
}

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request, cfg loginConfig, page func(username string) any, withError func(data any, msg string) any) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		renderWithStatus(w, cfg.tmpl, 0, page(""))
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodGet, http.MethodHead, http.MethodPost)
		return
	}

	mfaToken := strings.TrimSpace(r.FormValue("mfa_token"))
	if mfaToken != "" {
		s.handleMFAChallenge(w, r, cfg, page, withError, mfaToken)
		return
	}

	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	data := page(username)

	if username == "" || password == "" {
		renderWithStatus(w, cfg.tmpl, http.StatusBadRequest, withError(data, "Username and password are required"))
		return
	}
	ipLocked, ipGeneration := s.checkAbuseLockByIP(w, cfg.abuseScope, r)
	if ipLocked {
		renderWithStatus(w, cfg.tmpl, http.StatusTooManyRequests, withError(data, "Too many attempts. Please wait and try again."))
		return
	}
	locked, abuseGeneration := s.checkAbuseLock(w, cfg.abuseScope, username, false, r)
	if locked {
		renderWithStatus(w, cfg.tmpl, http.StatusTooManyRequests, withError(data, "Too many attempts. Please wait and try again."))
		return
	}

	user, err := s.findUserByIdentifier(r.Context(), username)
	if err != nil {
		slog.ErrorContext(r.Context(), "login lookup failed", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if user != nil && !containsRole(cfg.allowedRoles, user.Role) {
		user = nil
	}
	if !checkPassword(user, password) {
		s.markAbuseFailure(cfg.abuseScope, username, false, r, abuseGeneration)
		s.recordAbuseAttemptByIP(cfg.abuseScope, r, ipGeneration)
		renderWithStatus(w, cfg.tmpl, http.StatusUnauthorized, withError(data, "Invalid credentials"))
		return
	}

	s.clearAbuseFailures(cfg.abuseScope, username, false, r)
	if user.Role == domain.RolePartner {
		partnerID, err := s.store.PartnerIDForUser(r.Context(), user.ID)
		if err != nil {
			slog.ErrorContext(r.Context(), "partner lookup failed", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if partnerID == 0 {
			renderWithStatus(w, cfg.tmpl, http.StatusForbidden, withError(data, "This vendor account is suspended. Contact the marketplace team."))
			return
		}
	}
	if user.TOTPEnabledAt.Valid {
		token, err := s.signMFAChallenge(user.ID, cfg.abuseScope)
		if err != nil {
			slog.ErrorContext(r.Context(), "create MFA challenge failed", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		renderWithStatus(w, cfg.tmpl, http.StatusOK, withMFAChallenge(page(user.Username), token))
		return
	}
	if err := s.startSession(w, r, user.ID, user.PasswordHash); err != nil {
		if errors.Is(err, db.ErrUserInactive) || errors.Is(err, db.ErrPasswordChanged) {
			s.clearSessionCookie(w, r)
			renderWithStatus(w, cfg.tmpl, http.StatusUnauthorized, withError(data, "Invalid credentials"))
			return
		}
		slog.ErrorContext(r.Context(), "create session failed", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, safeNextPath(r.FormValue("next")), http.StatusFound)
}

func (s *Service) handleMFAChallenge(w http.ResponseWriter, r *http.Request, cfg loginConfig, page func(username string) any, withError func(data any, msg string) any, mfaToken string) {
	now := time.Now()
	userID, ok := s.verifyMFAChallengeAt(mfaToken, cfg.abuseScope, now)
	if !ok {
		renderWithStatus(w, cfg.tmpl, http.StatusUnauthorized, withError(page(""), "Your sign-in verification expired. Please sign in again."))
		return
	}

	user, err := s.store.GetUserByID(r.Context(), userID)
	if err != nil {
		slog.ErrorContext(r.Context(), "MFA user lookup failed", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	data := page("")
	if user == nil || !containsRole(cfg.allowedRoles, user.Role) || !user.TOTPEnabledAt.Valid {
		renderWithStatus(w, cfg.tmpl, http.StatusUnauthorized, withError(data, "Invalid authentication code"))
		return
	}
	data = page(user.Username)

	totpCode := strings.TrimSpace(r.FormValue("totp_code"))
	recoveryCode := strings.TrimSpace(r.FormValue("recovery_code"))
	if totpCode == "" && recoveryCode == "" {
		renderWithStatus(w, cfg.tmpl, http.StatusBadRequest, withMFAChallenge(withError(data, "Enter a verification code or recovery code"), mfaToken))
		return
	}

	ipLocked, ipGeneration := s.checkAbuseLockByIP(w, cfg.abuseScope, r)
	if ipLocked {
		renderWithStatus(w, cfg.tmpl, http.StatusTooManyRequests, withMFAChallenge(withError(data, "Too many attempts. Please wait and try again."), mfaToken))
		return
	}
	abuseIdentifier := "mfa:" + strconv.Itoa(user.ID)
	locked, abuseGeneration := s.checkAbuseLock(w, cfg.abuseScope, abuseIdentifier, true, r)
	if locked {
		renderWithStatus(w, cfg.tmpl, http.StatusTooManyRequests, withMFAChallenge(withError(data, "Too many attempts. Please wait and try again."), mfaToken))
		return
	}

	valid, err := s.verifySecondFactor(r.Context(), user.ID, totpCode, recoveryCode, now)
	if err != nil {
		slog.ErrorContext(r.Context(), "MFA verification failed", "user_id", user.ID, "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if !valid {
		s.markAbuseFailure(cfg.abuseScope, abuseIdentifier, true, r, abuseGeneration)
		s.recordAbuseAttemptByIP(cfg.abuseScope, r, ipGeneration)
		renderWithStatus(w, cfg.tmpl, http.StatusUnauthorized, withMFAChallenge(withError(data, "Invalid authentication code"), mfaToken))
		return
	}
	s.clearAbuseFailures(cfg.abuseScope, abuseIdentifier, true, r)

	if user.Role == domain.RolePartner {
		partnerID, err := s.store.PartnerIDForUser(r.Context(), user.ID)
		if err != nil {
			slog.ErrorContext(r.Context(), "partner lookup failed", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if partnerID == 0 {
			renderWithStatus(w, cfg.tmpl, http.StatusForbidden, withError(data, "This vendor account is suspended. Contact the marketplace team."))
			return
		}
	}
	if err := s.startSession(w, r, user.ID, user.PasswordHash); err != nil {
		if errors.Is(err, db.ErrUserInactive) || errors.Is(err, db.ErrPasswordChanged) {
			s.clearSessionCookie(w, r)
			renderWithStatus(w, cfg.tmpl, http.StatusUnauthorized, withError(data, "Invalid credentials"))
			return
		}
		slog.ErrorContext(r.Context(), "create session failed", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, safeNextPath(r.FormValue("next")), http.StatusFound)
}

func (s *Service) verifyMFACode(ctx context.Context, userID int, totpCode, recoveryCode string, now time.Time) (bool, error) {
	secret, enabled, lastStep, err := s.store.GetUserTOTP(ctx, userID)
	if err != nil {
		return false, err
	}
	if enabled && totpCode != "" {
		step, matched := VerifyTOTPCode(secret, totpCode, now, lastStep)
		if matched {
			advanced, err := s.store.AdvanceTOTPStep(ctx, userID, step)
			if err != nil {
				return false, err
			}
			if advanced {
				return true, nil
			}
		}
	}

	code := recoveryCode
	if code == "" {
		code = totpCode
	}
	if code == "" {
		return false, nil
	}
	return s.store.ConsumeRecoveryCode(ctx, userID, HashRecoveryCode(code))
}

// verifySecondFactor is kept for callers that predate the exported API login
// MFA support; it shares the same TOTP and recovery-code verification.
func (s *Service) verifySecondFactor(ctx context.Context, userID int, totpCode, recoveryCode string, now time.Time) (bool, error) {
	return s.verifyMFACode(ctx, userID, totpCode, recoveryCode, now)
}

func withMFAChallenge(data any, token string) any {
	switch d := data.(type) {
	case LoginPageData:
		d.MFARequired = true
		d.MFAToken = token
		return d
	case AdminLoginPageData:
		d.MFARequired = true
		d.MFAToken = token
		return d
	default:
		return data
	}
}

// safeNextPath only allows same-site relative paths as post-login redirects,
// which prevents open redirects such as next=//evil.example.
func safeNextPath(raw string) string {
	next := strings.TrimSpace(raw)
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") ||
		strings.ContainsAny(next, "\\\r\n") || len(next) > 512 {
		return "/"
	}
	parsed, err := url.Parse(next)
	if err != nil || parsed.Host != "" || parsed.Scheme != "" {
		return "/"
	}
	return next
}
