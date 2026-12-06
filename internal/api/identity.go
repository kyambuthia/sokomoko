package api

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	accountsvc "github.com/kyambuthia/sokomoko/internal/service/account"
)

const totpIssuer = "Sokomoko"

// passwordAbuseLimiter throttles repeated password re-verification attempts.
// It is optional so existing auth stubs do not need to implement it.
type passwordAbuseLimiter interface {
	CheckPasswordVerificationLock(w http.ResponseWriter, r *http.Request, scope string, userID int) (bool, int64)
	RecordPasswordVerificationFailure(r *http.Request, scope string, userID int, generation int64)
	ClearPasswordVerificationFailures(r *http.Request, scope string, userID int)
}

func (h *Handler) meEmailVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	if h.app.EmailVerificationSender == nil && h.app.Production {
		writeError(w, http.StatusServiceUnavailable, "email_delivery_unavailable", "Email verification delivery is not configured")
		return
	}
	var input struct {
		Email string `json:"email"`
	}
	if hasRequestBody(r) {
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
			return
		}
	}
	email := strings.ToLower(strings.TrimSpace(input.Email))
	if email == "" {
		profile, err := h.app.Account.GetProfile(r.Context(), uid)
		switch {
		case err == nil:
			email = profile.Email
		case errors.Is(err, accountsvc.ErrUserNotFound):
			writeError(w, http.StatusNotFound, "user_not_found", "User not found")
			return
		default:
			writeError(w, http.StatusInternalServerError, "email_verification_failed", "Unable to request email verification")
			return
		}
	}

	rawToken, expiresAt, err := h.app.Account.RequestEmailVerification(r.Context(), uid, email)
	var validation *accountsvc.ValidationError
	switch {
	case err == nil:
	case errors.As(err, &validation):
		writeError(w, http.StatusBadRequest, "invalid_email", validation.Message)
		return
	case errors.Is(err, accountsvc.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "user_not_found", "User not found")
		return
	default:
		writeError(w, http.StatusInternalServerError, "email_verification_failed", "Unable to request email verification")
		return
	}
	if h.app.EmailVerificationSender != nil {
		confirmURL := h.app.PublicBase(r) + "/account/email/confirm?token=" + url.QueryEscape(rawToken)
		if err := h.app.EmailVerificationSender.SendEmailVerification(r.Context(), email, confirmURL); err != nil {
			slog.ErrorContext(r.Context(), "send email verification", "error", err)
			writeError(w, http.StatusBadGateway, "email_delivery_failed", "Unable to send the verification email")
			return
		}
	}
	writeData(w, http.StatusOK, struct {
		PendingEmail string    `json:"pending_email"`
		ExpiresAt    time.Time `json:"expires_at"`
	}{PendingEmail: email, ExpiresAt: expiresAt})
}

func (h *Handler) meEmailConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	var input struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
		return
	}
	token := strings.TrimSpace(input.Token)
	if token == "" {
		writeError(w, http.StatusBadRequest, "invalid_token", "Verification token is required")
		return
	}

	_, email, err := h.app.Account.ConfirmEmailVerificationForUser(r.Context(), uid, token)
	switch {
	case err != nil:
		writeError(w, http.StatusInternalServerError, "email_verification_failed", "Unable to confirm email verification")
		return
	case email == "":
		writeError(w, http.StatusBadRequest, "invalid_token", "The verification token is invalid or expired")
		return
	}
	writeData(w, http.StatusOK, struct {
		VerifiedEmail string `json:"verified_email"`
	}{VerifiedEmail: email})
}

func (h *Handler) meTOTPSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	secret, uri, err := h.app.Account.BeginTOTPSetup(r.Context(), uid, totpIssuer)
	switch {
	case err == nil:
	case errors.Is(err, accountsvc.ErrTOTPAlreadyEnabled):
		writeError(w, http.StatusConflict, "totp_already_enabled", "Two-factor authentication is already enabled. Disable it first to reconfigure.")
		return
	case errors.Is(err, accountsvc.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "user_not_found", "User not found")
		return
	default:
		writeError(w, http.StatusInternalServerError, "totp_setup_failed", "Unable to start TOTP setup")
		return
	}
	writeData(w, http.StatusOK, struct {
		Secret     string `json:"secret"`
		OTPAuthURI string `json:"otpauth_uri"`
	}{Secret: secret, OTPAuthURI: uri})
}

func (h *Handler) meTOTPConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
		return
	}
	code := strings.TrimSpace(input.Code)
	if code == "" {
		writeError(w, http.StatusBadRequest, "invalid_totp_code", "Authentication code is required")
		return
	}

	recoveryCodes, err := h.app.Account.ConfirmTOTPSetup(r.Context(), uid, code)
	switch {
	case err == nil:
	case errors.Is(err, accountsvc.ErrInvalidTOTPCode):
		writeError(w, http.StatusBadRequest, "invalid_totp_code", "Invalid authentication code")
		return
	case errors.Is(err, accountsvc.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "user_not_found", "User not found")
		return
	default:
		writeError(w, http.StatusInternalServerError, "totp_setup_failed", "Unable to confirm TOTP setup")
		return
	}
	if recoveryCodes == nil {
		recoveryCodes = []string{}
	}
	writeData(w, http.StatusOK, struct {
		TOTPEnabled   bool     `json:"totp_enabled"`
		RecoveryCodes []string `json:"recovery_codes"`
	}{TOTPEnabled: true, RecoveryCodes: recoveryCodes})
}

func (h *Handler) meTOTPDisable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	limiter, _ := h.app.Auth.(passwordAbuseLimiter)
	generation := int64(-1)
	if limiter != nil {
		locked, gen := limiter.CheckPasswordVerificationLock(w, r, "mfa:password", uid)
		generation = gen
		if locked {
			writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please wait and try again.")
			return
		}
	}
	var input struct {
		CurrentPassword string `json:"current_password"`
	}
	if hasRequestBody(r) {
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
			return
		}
	}
	if input.CurrentPassword == "" {
		writeError(w, http.StatusBadRequest, "invalid_password", "Current password is required")
		return
	}
	err := h.app.Account.DisableTOTPWithPassword(r.Context(), uid, input.CurrentPassword)
	switch {
	case err == nil:
		if limiter != nil {
			limiter.ClearPasswordVerificationFailures(r, "mfa:password", uid)
		}
	case errors.Is(err, accountsvc.ErrInvalidPassword):
		if limiter != nil {
			limiter.RecordPasswordVerificationFailure(r, "mfa:password", uid, generation)
		}
		writeError(w, http.StatusUnauthorized, "invalid_password", "Current password is incorrect")
		return
	case errors.Is(err, accountsvc.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "user_not_found", "User not found")
		return
	default:
		writeError(w, http.StatusInternalServerError, "totp_disable_failed", "Unable to disable TOTP")
		return
	}
	writeData(w, http.StatusOK, struct {
		TOTPEnabled bool `json:"totp_enabled"`
	}{TOTPEnabled: false})
}

func (h *Handler) meTOTPRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	limiter, _ := h.app.Auth.(passwordAbuseLimiter)
	generation := int64(-1)
	if limiter != nil {
		locked, gen := limiter.CheckPasswordVerificationLock(w, r, "mfa:password", uid)
		generation = gen
		if locked {
			writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please wait and try again.")
			return
		}
	}
	var input struct {
		CurrentPassword string `json:"current_password"`
	}
	if hasRequestBody(r) {
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
			return
		}
	}
	if input.CurrentPassword == "" {
		writeError(w, http.StatusBadRequest, "invalid_password", "Current password is required")
		return
	}
	recoveryCodes, err := h.app.Account.RegenerateRecoveryCodes(r.Context(), uid, input.CurrentPassword)
	switch {
	case err == nil:
		if limiter != nil {
			limiter.ClearPasswordVerificationFailures(r, "mfa:password", uid)
		}
	case errors.Is(err, accountsvc.ErrInvalidPassword):
		if limiter != nil {
			limiter.RecordPasswordVerificationFailure(r, "mfa:password", uid, generation)
		}
		writeError(w, http.StatusUnauthorized, "invalid_password", "Current password is incorrect")
		return
	case errors.Is(err, accountsvc.ErrTOTPNotEnabled):
		writeError(w, http.StatusConflict, "totp_not_enabled", "Two-factor authentication is not enabled")
		return
	case errors.Is(err, accountsvc.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "user_not_found", "User not found")
		return
	default:
		writeError(w, http.StatusInternalServerError, "recovery_codes_failed", "Unable to regenerate recovery codes")
		return
	}
	if recoveryCodes == nil {
		recoveryCodes = []string{}
	}
	writeData(w, http.StatusOK, struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}{RecoveryCodes: recoveryCodes})
}
