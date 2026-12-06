package auth

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
)

// ErrMFARequired marks a login that passed the password step but still needs a
// second factor. Callers must not treat the login as authenticated.
var ErrMFARequired = errors.New("multi-factor authentication required")

// MFAChallengeError carries the short-lived challenge token returned after a
// correct password when the account has TOTP enabled.
type MFAChallengeError struct {
	Token string
}

func (e *MFAChallengeError) Error() string {
	return ErrMFARequired.Error()
}

func (e *MFAChallengeError) Unwrap() error {
	return ErrMFARequired
}

// LoginAPIError carries the HTTP status and API error contract for a failed
// login that is not an MFA challenge.
type LoginAPIError struct {
	Status  int
	Code    string
	Message string
}

func (e *LoginAPIError) Error() string {
	return e.Message
}

func loginAPIError(status int, code, message string) error {
	return &LoginAPIError{Status: status, Code: code, Message: message}
}

type loginScopeContextKey struct{}

type loginScopeContext struct {
	scope string
	roles []string
}

func withLoginScope(ctx context.Context, scope string, roles []string) context.Context {
	return context.WithValue(ctx, loginScopeContextKey{}, loginScopeContext{scope: scope, roles: roles})
}

func loginScopeForRequest(r *http.Request) (string, []string) {
	if r != nil {
		if scoped, ok := r.Context().Value(loginScopeContextKey{}).(loginScopeContext); ok {
			return scoped.scope, scoped.roles
		}
		return LoginScopeForHost(r.Host)
	}
	return "login:user", []string{domain.RoleUser}
}

// LoginScopeForHost maps an API host to the authentication abuse scope and the
// roles allowed to sign in there.
func LoginScopeForHost(host string) (string, []string) {
	host = strings.ToLower(strings.TrimSpace(host))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	switch {
	case strings.HasPrefix(host, "admin."):
		return "login:workspace", []string{domain.RoleAdmin, domain.RoleStaff}
	case strings.HasPrefix(host, "partner."):
		return "login:workspace", []string{domain.RoleAdmin, domain.RoleStaff, domain.RolePartner}
	case strings.HasPrefix(host, "courier."):
		return "login:courier", []string{domain.RoleCourier}
	default:
		return "login:user", []string{domain.RoleUser}
	}
}

// LoginAPI authenticates credentials for JSON API clients, creates a session,
// sets the session cookie, and returns the user and CSRF token. It never
// bypasses TOTP: accounts with MFA enabled receive an mfa_required error
// instead of a session.
func (s *Service) LoginAPI(ctx context.Context, w http.ResponseWriter, r *http.Request, username, password, abuseScope string, allowedRoles []string) (*db.User, string, int, string, string) {
	scoped := r.WithContext(withLoginScope(ctx, abuseScope, allowedRoles))
	user, csrfToken, err := s.LoginAPIWithMFA(w, scoped, username, password, "", "", "")
	if err != nil {
		var mfaErr *MFAChallengeError
		if errors.As(err, &mfaErr) {
			return nil, "", http.StatusUnauthorized, "mfa_required", "Multi-factor authentication code required"
		}
		var apiErr *LoginAPIError
		if errors.As(err, &apiErr) {
			return nil, "", apiErr.Status, apiErr.Code, apiErr.Message
		}
		slog.ErrorContext(ctx, "api login failed", "error", err)
		return nil, "", http.StatusInternalServerError, "login_failed", "Unable to sign in"
	}
	return user, csrfToken, http.StatusOK, "", ""
}

// LoginAPIWithMFA authenticates a JSON API login, including the optional
// second step for accounts protected by TOTP. A first-step login without
// username/password uses mfaToken as proof that the password step already
// succeeded. No session is created until the second factor is verified.
func (s *Service) LoginAPIWithMFA(w http.ResponseWriter, r *http.Request, username, password, mfaToken, totpCode, recoveryCode string) (*db.User, string, error) {
	abuseScope, allowedRoles := loginScopeForRequest(r)
	return s.loginAPIWithMFA(r.Context(), w, r, username, password, abuseScope, allowedRoles, mfaToken, totpCode, recoveryCode)
}

func (s *Service) loginAPIWithMFA(ctx context.Context, w http.ResponseWriter, r *http.Request, username, password, abuseScope string, allowedRoles []string, mfaToken, totpCode, recoveryCode string) (*db.User, string, error) {
	username = strings.TrimSpace(username)
	mfaToken = strings.TrimSpace(mfaToken)
	totpCode = strings.TrimSpace(totpCode)
	recoveryCode = strings.TrimSpace(recoveryCode)

	if mfaToken != "" && username == "" && password == "" {
		return s.loginAPIMFAChallenge(ctx, w, r, abuseScope, allowedRoles, mfaToken, totpCode, recoveryCode)
	}

	if username == "" || password == "" {
		return nil, "", loginAPIError(http.StatusBadRequest, "invalid_request", "Username and password are required")
	}
	ipLocked, ipGeneration := s.checkAbuseLockByIP(w, abuseScope, r)
	if ipLocked {
		return nil, "", loginAPIError(http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please wait and try again.")
	}
	locked, abuseGeneration := s.checkAbuseLock(w, abuseScope, username, false, r)
	if locked {
		return nil, "", loginAPIError(http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please wait and try again.")
	}

	user, err := s.findUserByIdentifier(ctx, username)
	if err != nil {
		slog.ErrorContext(ctx, "api login lookup failed", "error", err)
		return nil, "", loginAPIError(http.StatusInternalServerError, "login_failed", "Unable to sign in")
	}
	if user != nil && len(allowedRoles) > 0 && !containsRole(allowedRoles, user.Role) {
		user = nil
	}
	if !checkPassword(user, password) {
		s.markAbuseFailure(abuseScope, username, false, r, abuseGeneration)
		s.recordAbuseAttemptByIP(abuseScope, r, ipGeneration)
		return nil, "", loginAPIError(http.StatusUnauthorized, "invalid_credentials", "Invalid credentials")
	}
	s.clearAbuseFailures(abuseScope, username, false, r)

	if user.Role == domain.RolePartner {
		partnerID, err := s.store.PartnerIDForUser(ctx, user.ID)
		if err != nil {
			slog.ErrorContext(ctx, "api partner lookup failed", "error", err)
			return nil, "", loginAPIError(http.StatusInternalServerError, "login_failed", "Unable to sign in")
		}
		if partnerID == 0 {
			return nil, "", loginAPIError(http.StatusForbidden, "account_suspended", "This vendor account is suspended. Contact the marketplace team.")
		}
	}

	if user.TOTPEnabledAt.Valid {
		if totpCode == "" && recoveryCode == "" {
			token, err := s.signMFAChallenge(user.ID, abuseScope)
			if err != nil {
				slog.ErrorContext(ctx, "create api MFA challenge failed", "user_id", user.ID, "error", err)
				return nil, "", loginAPIError(http.StatusInternalServerError, "login_failed", "Unable to sign in")
			}
			return nil, "", &MFAChallengeError{Token: token}
		}
		if err := s.checkAPIMFACode(ctx, w, r, abuseScope, user, totpCode, recoveryCode); err != nil {
			return nil, "", err
		}
	}

	csrfToken, status, errCode, errMsg := s.issueAPISession(ctx, w, r, user, "api sign-in", "login_failed", "Unable to sign in")
	if errCode != "" {
		return nil, "", loginAPIError(status, errCode, errMsg)
	}
	return user, csrfToken, nil
}

func (s *Service) loginAPIMFAChallenge(ctx context.Context, w http.ResponseWriter, r *http.Request, abuseScope string, allowedRoles []string, mfaToken, totpCode, recoveryCode string) (*db.User, string, error) {
	now := time.Now()
	userID, ok := s.verifyMFAChallengeAt(mfaToken, abuseScope, now)
	if !ok {
		return nil, "", loginAPIError(http.StatusUnauthorized, "invalid_mfa_token", "Your sign-in verification expired. Please sign in again.")
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		slog.ErrorContext(ctx, "api MFA user lookup failed", "user_id", userID, "error", err)
		return nil, "", loginAPIError(http.StatusInternalServerError, "login_failed", "Unable to sign in")
	}
	if user == nil || (len(allowedRoles) > 0 && !containsRole(allowedRoles, user.Role)) || !user.TOTPEnabledAt.Valid {
		return nil, "", loginAPIError(http.StatusUnauthorized, "invalid_mfa_code", "Invalid authentication code")
	}
	if user.Role == domain.RolePartner {
		partnerID, err := s.store.PartnerIDForUser(ctx, user.ID)
		if err != nil {
			slog.ErrorContext(ctx, "api partner lookup failed", "error", err)
			return nil, "", loginAPIError(http.StatusInternalServerError, "login_failed", "Unable to sign in")
		}
		if partnerID == 0 {
			return nil, "", loginAPIError(http.StatusForbidden, "account_suspended", "This vendor account is suspended. Contact the marketplace team.")
		}
	}
	if totpCode == "" && recoveryCode == "" {
		return nil, "", &MFAChallengeError{Token: mfaToken}
	}
	if err := s.checkAPIMFACode(ctx, w, r, abuseScope, user, totpCode, recoveryCode); err != nil {
		return nil, "", err
	}

	csrfToken, status, errCode, errMsg := s.issueAPISession(ctx, w, r, user, "api sign-in", "login_failed", "Unable to sign in")
	if errCode != "" {
		return nil, "", loginAPIError(status, errCode, errMsg)
	}
	return user, csrfToken, nil
}

func (s *Service) checkAPIMFACode(ctx context.Context, w http.ResponseWriter, r *http.Request, abuseScope string, user *db.User, totpCode, recoveryCode string) error {
	ipLocked, ipGeneration := s.checkAbuseLockByIP(w, abuseScope, r)
	if ipLocked {
		return loginAPIError(http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please wait and try again.")
	}
	abuseIdentifier := "mfa:" + strconv.Itoa(user.ID)
	locked, abuseGeneration := s.checkAbuseLock(w, abuseScope, abuseIdentifier, true, r)
	if locked {
		return loginAPIError(http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please wait and try again.")
	}

	valid, err := s.verifyMFACode(ctx, user.ID, totpCode, recoveryCode, time.Now())
	if err != nil {
		slog.ErrorContext(ctx, "api MFA verification failed", "user_id", user.ID, "error", err)
		return loginAPIError(http.StatusInternalServerError, "login_failed", "Unable to sign in")
	}
	if !valid {
		s.markAbuseFailure(abuseScope, abuseIdentifier, true, r, abuseGeneration)
		s.recordAbuseAttemptByIP(abuseScope, r, ipGeneration)
		return loginAPIError(http.StatusUnauthorized, "invalid_mfa_code", "Invalid authentication code")
	}
	s.clearAbuseFailures(abuseScope, abuseIdentifier, true, r)
	return nil
}

func (s *Service) issueAPISession(ctx context.Context, w http.ResponseWriter, r *http.Request, user *db.User, reason, errCode, errMsg string) (string, int, string, string) {
	s.revokeRequestSessions(ctx, r, reason+": revoke previous session")
	session, err := s.newSession(user.ID)
	if err != nil {
		return "", http.StatusInternalServerError, errCode, "Unable to create session"
	}
	if err := s.store.CreateSessionForPasswordHash(ctx, session, user.PasswordHash); err != nil {
		if errors.Is(err, db.ErrUserInactive) || errors.Is(err, db.ErrPasswordChanged) {
			s.clearSessionCookie(w, r)
			return "", http.StatusUnauthorized, "invalid_credentials", "Invalid credentials"
		}
		slog.ErrorContext(ctx, reason+" create session failed", "error", err)
		return "", http.StatusInternalServerError, errCode, errMsg
	}
	s.setSessionCookie(w, r, session)
	return session.CSRFToken, 0, "", ""
}

// SignUpAPI registers a new customer account via JSON API, starts a session,
// sets the session cookie, and returns the user and CSRF token.
func (s *Service) SignUpAPI(ctx context.Context, w http.ResponseWriter, r *http.Request, username, email, password string) (*db.User, string, int, string, string) {
	const signupScope = "signup"
	ipLocked, ipGeneration := s.checkAbuseLockByIP(w, signupScope, r)
	if ipLocked {
		return nil, "", http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please wait and try again."
	}
	s.recordAbuseAttemptByIP(signupScope, r, ipGeneration)

	username = strings.TrimSpace(username)
	email = normalizeEmail(email)
	switch {
	case username == "" || email == "" || password == "":
		return nil, "", http.StatusBadRequest, "invalid_request", "Username, email, and password are required"
	case !isValidUsername(username):
		return nil, "", http.StatusBadRequest, "invalid_username", "Username must be 3-32 characters and use letters, numbers, dots, dashes, or underscores"
	case !isValidEmail(email):
		return nil, "", http.StatusBadRequest, "invalid_email", "Enter a valid email address"
	case !isStrongEnoughPassword(password):
		return nil, "", http.StatusBadRequest, "invalid_password", "Password must be 10 to 72 characters"
	}
	if _, err := createUserWithPassword(ctx, s.store, username, email, password, domain.RoleUser); err != nil {
		statusCode, msg := mapAccountCreationError(err, "Unable to create account")
		code := "signup_failed"
		if statusCode == http.StatusConflict {
			code = "account_exists"
		}
		return nil, "", statusCode, code, msg
	}
	user, err := s.findUserByIdentifier(ctx, username)
	if err != nil || user == nil {
		slog.ErrorContext(ctx, "api signup lookup failed", "error", err)
		return nil, "", http.StatusInternalServerError, "signup_failed", "Unable to create session"
	}
	csrfToken, status, errCode, errMsg := s.issueAPISession(ctx, w, r, user, "api signup", "signup_failed", "Unable to create session")
	if errCode != "" {
		return nil, "", status, errCode, errMsg
	}
	return user, csrfToken, http.StatusCreated, "", ""
}

// LogoutAPI revokes the active session and API token, and clears the session
// cookie.
func (s *Service) LogoutAPI(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	s.revokeRequestSessions(ctx, r, "api logout")
	if token := GetAPITokenFromContext(ctx); token != nil {
		if _, err := s.store.RevokeAPIToken(ctx, token.UserID, token.ID); err != nil {
			slog.WarnContext(ctx, "api logout token revoke failed", "user_id", token.UserID, "token_id", token.ID, "error", err)
		}
	}
	s.clearSessionCookie(w, r)
}

// ChangePasswordAPI verifies the current password, updates the hash, rotates
// the session cookie, and returns the new CSRF token.
func (s *Service) ChangePasswordAPI(ctx context.Context, w http.ResponseWriter, r *http.Request, user *db.User, currentPassword, newPassword string) (string, int, string, string) {
	if user == nil {
		return "", http.StatusUnauthorized, "authentication_required", "Authentication is required"
	}
	const scope = "password_change"
	identifier := strconv.Itoa(user.ID)
	locked, abuseGeneration := s.checkAbuseLock(w, scope, identifier, true, r)
	if locked {
		return "", http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please wait and try again."
	}
	switch {
	case currentPassword == "" || newPassword == "":
		return "", http.StatusBadRequest, "invalid_request", "Current password and new password are required"
	case !checkPassword(user, currentPassword):
		s.markAbuseFailure(scope, identifier, true, r, abuseGeneration)
		return "", http.StatusBadRequest, "invalid_password", "Current password is incorrect"
	case !isStrongEnoughPassword(newPassword):
		return "", http.StatusBadRequest, "invalid_password", "Password must be 10 to 72 characters"
	case newPassword == currentPassword:
		return "", http.StatusBadRequest, "invalid_password", "Choose a password you have not been using"
	}
	hash, err := hashPassword(newPassword)
	if err != nil {
		return "", http.StatusInternalServerError, "password_change_failed", "Unable to change password"
	}
	s.revokeRequestSessions(ctx, r, "api sign-in: revoke previous session")
	session, err := s.newSession(user.ID)
	if err != nil {
		return "", http.StatusInternalServerError, "password_change_failed", "Unable to change password"
	}
	if err := s.store.ChangeUserPassword(ctx, user.ID, user.PasswordHash, hash, session); err != nil {
		if errors.Is(err, db.ErrPasswordChanged) {
			return "", http.StatusConflict, "password_changed", "Your password changed in another request. Sign in again to continue."
		}
		slog.ErrorContext(ctx, "api password change failed", "user_id", user.ID, "error", err)
		return "", http.StatusInternalServerError, "password_change_failed", "Unable to change password"
	}
	s.clearAbuseFailures(scope, identifier, true, r)
	s.revokeRequestSessions(ctx, r, "api password change")
	s.setSessionCookie(w, r, session)
	return session.CSRFToken, http.StatusOK, "", ""
}

// CreateAPIToken generates a new smk_ bearer token and persists its hash.
func (s *Service) CreateAPIToken(ctx context.Context, userID int, name, clientType string, expiresAt sql.NullTime) (*db.APIToken, string, error) {
	secretPart, err := generateOpaqueToken(32)
	if err != nil {
		return nil, "", err
	}
	rawToken := "smk_" + secretPart
	prefixLen := 12
	if len(rawToken) < prefixLen {
		prefixLen = len(rawToken)
	}
	tok, err := s.store.CreateAPIToken(ctx, userID, name, rawToken[:prefixLen], rawToken, clientType, expiresAt)
	if err != nil {
		return nil, "", err
	}
	return tok, rawToken, nil
}

// ListAPITokens returns all API tokens owned by userID.
func (s *Service) ListAPITokens(ctx context.Context, userID int) ([]db.APIToken, error) {
	return s.store.ListAPITokensByUser(ctx, userID)
}

// RevokeAPIToken revokes a token owned by userID.
func (s *Service) RevokeAPIToken(ctx context.Context, userID int, tokenID int64) (bool, error) {
	return s.store.RevokeAPIToken(ctx, userID, tokenID)
}
