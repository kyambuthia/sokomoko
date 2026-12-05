package api

import (
	"errors"
	"net/http"

	"github.com/kyambuthia/sokomoko/internal/auth"
)

func loginScopeForHost(r *http.Request) (string, []string) {
	return auth.LoginScopeForHost(r.Host)
}

func (h *Handler) authLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	var input struct {
		Username     string `json:"username"`
		Password     string `json:"password"`
		MFAToken     string `json:"mfa_token"`
		TOTPCode     string `json:"totp_code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
		return
	}
	user, csrfToken, err := h.app.Auth.LoginAPIWithMFA(w, r, input.Username, input.Password, input.MFAToken, input.TOTPCode, input.RecoveryCode)
	if err != nil {
		var mfaErr *auth.MFAChallengeError
		if errors.As(err, &mfaErr) {
			writeMFARequired(w, mfaErr.Token)
			return
		}
		var apiErr *auth.LoginAPIError
		if errors.As(err, &apiErr) {
			writeError(w, apiErr.Status, apiErr.Code, apiErr.Message)
			return
		}
		writeError(w, http.StatusInternalServerError, "login_failed", "Unable to sign in")
		return
	}
	writeData(w, http.StatusOK, authUserDTO{
		ID: user.ID, Username: user.Username, Email: user.Email, Role: user.Role, CSRFToken: csrfToken,
	})
}

type authUserDTO struct {
	ID        int    `json:"id"`
	Username  string `json:"username"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	CSRFToken string `json:"csrf_token"`
}

func (h *Handler) authSignUp(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	if h.app.DemoMode {
		writeError(w, http.StatusForbidden, "demo_mode", "Sign up is disabled in demo mode")
		return
	}
	var input struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
		return
	}
	user, csrfToken, status, errCode, errMsg := h.app.Auth.SignUpAPI(r.Context(), w, r, input.Username, input.Email, input.Password)
	if errCode != "" {
		writeError(w, status, errCode, errMsg)
		return
	}
	writeData(w, http.StatusCreated, authUserDTO{
		ID: user.ID, Username: user.Username, Email: user.Email, Role: user.Role, CSRFToken: csrfToken,
	})
}

func (h *Handler) authLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	h.app.Auth.LogoutAPI(r.Context(), w, r)
	writeData(w, http.StatusOK, map[string]bool{"logged_out": true})
}

func (h *Handler) mePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		methodNotAllowed(w, http.MethodPatch)
		return
	}
	user := auth.GetUserFromContext(r.Context())
	var input struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
		return
	}
	csrfToken, status, errCode, errMsg := h.app.Auth.ChangePasswordAPI(r.Context(), w, r, user, input.CurrentPassword, input.NewPassword)
	if errCode != "" {
		writeError(w, status, errCode, errMsg)
		return
	}
	writeData(w, http.StatusOK, map[string]string{"status": "changed", "csrf_token": csrfToken})
}
