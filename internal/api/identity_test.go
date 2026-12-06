package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	accountsvc "github.com/kyambuthia/sokomoko/internal/service/account"
)

type identityAccountService struct {
	app.AccountService
	getProfileFn                      func(context.Context, int) (*accountsvc.Profile, error)
	requestEmailVerificationFn        func(context.Context, int, string) (string, time.Time, error)
	confirmEmailVerificationFn        func(context.Context, string) (int, string, error)
	confirmEmailVerificationForUserFn func(context.Context, int, string) (int, string, error)
	beginTOTPSetupFn                  func(context.Context, int, string) (string, string, error)
	confirmTOTPSetupFn                func(context.Context, int, string) ([]string, error)
	disableTOTPFn                     func(context.Context, int) error
	disableTOTPWithPasswordFn         func(context.Context, int, string) error
	regenerateRecoveryCodesFn         func(context.Context, int, string) ([]string, error)
}

func (m *identityAccountService) GetProfile(ctx context.Context, userID int) (*accountsvc.Profile, error) {
	if m.getProfileFn != nil {
		return m.getProfileFn(ctx, userID)
	}
	return nil, nil
}

func (m *identityAccountService) RequestEmailVerification(ctx context.Context, userID int, email string) (string, time.Time, error) {
	if m.requestEmailVerificationFn != nil {
		return m.requestEmailVerificationFn(ctx, userID, email)
	}
	return "", time.Time{}, nil
}

func (m *identityAccountService) ConfirmEmailVerification(ctx context.Context, token string) (int, string, error) {
	if m.confirmEmailVerificationFn != nil {
		return m.confirmEmailVerificationFn(ctx, token)
	}
	return 0, "", nil
}

func (m *identityAccountService) ConfirmEmailVerificationForUser(ctx context.Context, expectedUserID int, token string) (int, string, error) {
	if m.confirmEmailVerificationForUserFn != nil {
		return m.confirmEmailVerificationForUserFn(ctx, expectedUserID, token)
	}
	return 0, "", nil
}

func (m *identityAccountService) BeginTOTPSetup(ctx context.Context, userID int, issuer string) (string, string, error) {
	if m.beginTOTPSetupFn != nil {
		return m.beginTOTPSetupFn(ctx, userID, issuer)
	}
	return "", "", nil
}

func (m *identityAccountService) ConfirmTOTPSetup(ctx context.Context, userID int, code string) ([]string, error) {
	if m.confirmTOTPSetupFn != nil {
		return m.confirmTOTPSetupFn(ctx, userID, code)
	}
	return nil, nil
}

func (m *identityAccountService) DisableTOTP(ctx context.Context, userID int) error {
	if m.disableTOTPFn != nil {
		return m.disableTOTPFn(ctx, userID)
	}
	return nil
}

func (m *identityAccountService) DisableTOTPWithPassword(ctx context.Context, userID int, currentPassword string) error {
	if m.disableTOTPWithPasswordFn != nil {
		return m.disableTOTPWithPasswordFn(ctx, userID, currentPassword)
	}
	return nil
}

func (m *identityAccountService) RegenerateRecoveryCodes(ctx context.Context, userID int, currentPassword string) ([]string, error) {
	if m.regenerateRecoveryCodesFn != nil {
		return m.regenerateRecoveryCodesFn(ctx, userID, currentPassword)
	}
	return nil, nil
}

type identityAuthService struct {
	stubAuthService
}

func (s *identityAuthService) CSRFToken(*http.Request) string {
	return "csrf-identity"
}

type fakeEmailVerificationSender struct {
	sendFn func(context.Context, string, string) error
}

func (s *fakeEmailVerificationSender) SendEmailVerification(ctx context.Context, toEmail, confirmURL string) error {
	if s.sendFn != nil {
		return s.sendFn(ctx, toEmail, confirmURL)
	}
	return nil
}

type identityMuxOption func(*app.Dependencies)

func withEmailVerificationSender(sender app.EmailVerificationSender) identityMuxOption {
	return func(deps *app.Dependencies) {
		deps.EmailVerificationSender = sender
	}
}

func withPublicBaseURL(baseURL string) identityMuxOption {
	return func(deps *app.Dependencies) {
		deps.PublicBaseURL = baseURL
	}
}

func withProduction() identityMuxOption {
	return func(deps *app.Dependencies) {
		deps.Production = true
	}
}

func identityMux(user *auth.User, account app.AccountService, demo bool, opts ...identityMuxOption) *http.ServeMux {
	deps := app.Dependencies{
		Auth:     &identityAuthService{stubAuthService: stubAuthService{user: user}},
		Account:  account,
		DemoMode: demo,
	}
	for _, opt := range opts {
		opt(&deps)
	}
	mux := http.NewServeMux()
	Register(app.New(deps), mux)
	return mux
}

func TestMeReturnsIdentityStatus(t *testing.T) {
	user := &auth.User{ID: 7, Username: "alice", Email: "alice@example.com", Role: domain.RoleUser}
	account := &identityAccountService{
		getProfileFn: func(_ context.Context, userID int) (*accountsvc.Profile, error) {
			if userID != 7 {
				t.Fatalf("GetProfile userID = %d, want 7", userID)
			}
			return &accountsvc.Profile{
				ID:            7,
				Username:      "alice",
				Email:         "alice@example.com",
				Role:          domain.RoleUser,
				EmailVerified: true,
				PendingEmail:  "new@example.com",
				TOTPEnabled:   true,
			}, nil
		},
	}

	rec := httptest.NewRecorder()
	identityMux(user, account, false).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/me", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeEnvelope[struct {
		ID            int    `json:"id"`
		Username      string `json:"username"`
		Email         string `json:"email"`
		Role          string `json:"role"`
		EmailVerified bool   `json:"email_verified"`
		PendingEmail  string `json:"pending_email"`
		TOTPEnabled   bool   `json:"totp_enabled"`
		CSRFToken     string `json:"csrf_token"`
	}](t, rec)
	if data.ID != 7 || data.Username != "alice" || data.Email != "alice@example.com" || data.Role != domain.RoleUser {
		t.Fatalf("unexpected profile: %+v", data)
	}
	if !data.EmailVerified || data.PendingEmail != "new@example.com" || !data.TOTPEnabled {
		t.Fatalf("unexpected identity status: %+v", data)
	}
	if data.CSRFToken != "csrf-identity" {
		t.Fatalf("csrf token = %q, want csrf-identity", data.CSRFToken)
	}

	t.Run("omits an empty pending email", func(t *testing.T) {
		rec := httptest.NewRecorder()
		account := &identityAccountService{
			getProfileFn: func(context.Context, int) (*accountsvc.Profile, error) {
				return &accountsvc.Profile{ID: 7, Username: "alice", Email: "alice@example.com", Role: domain.RoleUser}, nil
			},
		}
		identityMux(user, account, false).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/me", nil))
		if strings.Contains(rec.Body.String(), "pending_email") {
			t.Fatalf("empty pending_email should be omitted: %s", rec.Body.String())
		}
	})

	t.Run("maps lookup failures", func(t *testing.T) {
		account := &identityAccountService{
			getProfileFn: func(context.Context, int) (*accountsvc.Profile, error) {
				return nil, accountsvc.ErrUserNotFound
			},
		}
		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/me", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		if got := decodeErrEnvelope(t, rec).Code; got != "user_not_found" {
			t.Fatalf("error code = %q, want user_not_found", got)
		}
	})
}

func TestEmailVerificationEndpoints(t *testing.T) {
	user := &auth.User{ID: 7, Username: "alice", Email: "alice@example.com", Role: domain.RoleUser}
	expiresAt := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	t.Run("requests verification for the current address when email is omitted", func(t *testing.T) {
		var gotEmail string
		account := &identityAccountService{
			getProfileFn: func(_ context.Context, userID int) (*accountsvc.Profile, error) {
				if userID != 7 {
					t.Fatalf("GetProfile userID = %d, want 7", userID)
				}
				return &accountsvc.Profile{Email: "alice@example.com"}, nil
			},
			requestEmailVerificationFn: func(_ context.Context, userID int, email string) (string, time.Time, error) {
				if userID != 7 {
					t.Fatalf("RequestEmailVerification userID = %d, want 7", userID)
				}
				gotEmail = email
				return "raw-token", expiresAt, nil
			},
		}

		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, apiPrefix+"/me/email/verify", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if gotEmail != "alice@example.com" {
			t.Fatalf("verification email = %q, want alice@example.com", gotEmail)
		}
		data := decodeEnvelope[struct {
			PendingEmail string    `json:"pending_email"`
			ExpiresAt    time.Time `json:"expires_at"`
		}](t, rec)
		if data.PendingEmail != "alice@example.com" || !data.ExpiresAt.Equal(expiresAt) {
			t.Fatalf("unexpected verification response: %+v", data)
		}
	})

	t.Run("normalizes a requested address", func(t *testing.T) {
		var gotEmail string
		account := &identityAccountService{
			getProfileFn: func(context.Context, int) (*accountsvc.Profile, error) {
				t.Fatal("GetProfile should not be called when email is supplied")
				return nil, nil
			},
			requestEmailVerificationFn: func(_ context.Context, _ int, email string) (string, time.Time, error) {
				gotEmail = email
				return "raw-token", expiresAt, nil
			},
		}
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/email/verify", strings.NewReader(`{"email":" New@Example.com "}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if gotEmail != "new@example.com" {
			t.Fatalf("verification email = %q, want new@example.com", gotEmail)
		}
		data := decodeEnvelope[struct {
			PendingEmail string `json:"pending_email"`
		}](t, rec)
		if data.PendingEmail != "new@example.com" {
			t.Fatalf("pending_email = %q, want new@example.com", data.PendingEmail)
		}
	})

	t.Run("maps validation and JSON errors", func(t *testing.T) {
		account := &identityAccountService{
			requestEmailVerificationFn: func(context.Context, int, string) (string, time.Time, error) {
				return "", time.Time{}, &accountsvc.ValidationError{Message: "Enter a valid email address"}
			},
		}
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/email/verify", strings.NewReader(`{"email":"bad"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		if got := decodeErrEnvelope(t, rec).Code; got != "invalid_email" {
			t.Fatalf("error code = %q, want invalid_email", got)
		}

		badRec := httptest.NewRecorder()
		badReq := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/email/verify", strings.NewReader(`{"email":`))
		badReq.Header.Set("Content-Type", "application/json")
		identityMux(user, account, false).ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("invalid JSON status = %d, want 400", badRec.Code)
		}
		if got := decodeErrEnvelope(t, badRec).Code; got != "invalid_json" {
			t.Fatalf("invalid JSON error code = %q, want invalid_json", got)
		}
	})

	t.Run("rejects non-POST", func(t *testing.T) {
		rec := httptest.NewRecorder()
		identityMux(user, &identityAccountService{}, false).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/me/email/verify", nil))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
			t.Fatalf("status=%d allow=%q, want 405 POST", rec.Code, rec.Header().Get("Allow"))
		}
	})

	t.Run("production without a sender returns service unavailable", func(t *testing.T) {
		account := &identityAccountService{
			requestEmailVerificationFn: func(context.Context, int, string) (string, time.Time, error) {
				t.Fatal("RequestEmailVerification should not be called without delivery configured")
				return "", time.Time{}, nil
			},
		}
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/email/verify", strings.NewReader(`{"email":"alice@example.com"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		identityMux(user, account, false, withProduction()).ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503; body=%s", rec.Code, rec.Body.String())
		}
		if got := decodeErrEnvelope(t, rec).Code; got != "email_delivery_unavailable" {
			t.Fatalf("error code = %q, want email_delivery_unavailable", got)
		}
	})
}

func TestEmailVerificationDelivery(t *testing.T) {
	user := &auth.User{ID: 7, Username: "alice", Email: "alice@example.com", Role: domain.RoleUser}
	expiresAt := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rawToken := "raw/token?value"

	t.Run("sends the confirmation link without exposing the token", func(t *testing.T) {
		var gotEmail, gotConfirmURL string
		sender := &fakeEmailVerificationSender{
			sendFn: func(_ context.Context, email, confirmURL string) error {
				gotEmail, gotConfirmURL = email, confirmURL
				return nil
			},
		}
		account := &identityAccountService{
			requestEmailVerificationFn: func(_ context.Context, userID int, email string) (string, time.Time, error) {
				if userID != 7 {
					t.Fatalf("RequestEmailVerification userID = %d, want 7", userID)
				}
				return rawToken, expiresAt, nil
			},
		}
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/email/verify", strings.NewReader(`{"email":"New@Example.com"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		identityMux(user, account, false, withEmailVerificationSender(sender), withPublicBaseURL("https://shop.example.com")).
			ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if gotEmail != "new@example.com" {
			t.Fatalf("verification email = %q, want new@example.com", gotEmail)
		}
		wantURL := "https://shop.example.com/account/email/confirm?token=raw%2Ftoken%3Fvalue"
		if gotConfirmURL != wantURL {
			t.Fatalf("confirmation URL = %q, want %q", gotConfirmURL, wantURL)
		}
		if strings.Contains(rec.Body.String(), rawToken) {
			t.Fatalf("response leaked the raw token: %s", rec.Body.String())
		}
	})

	t.Run("returns a bad gateway when delivery fails", func(t *testing.T) {
		sender := &fakeEmailVerificationSender{
			sendFn: func(context.Context, string, string) error {
				return errors.New("smtp unavailable")
			},
		}
		account := &identityAccountService{
			requestEmailVerificationFn: func(context.Context, int, string) (string, time.Time, error) {
				return rawToken, expiresAt, nil
			},
		}
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/email/verify", strings.NewReader(`{"email":"alice@example.com"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		identityMux(user, account, false, withEmailVerificationSender(sender), withPublicBaseURL("https://shop.example.com")).
			ServeHTTP(rec, req)

		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
		}
		if got := decodeErrEnvelope(t, rec).Code; got != "email_delivery_failed" {
			t.Fatalf("error code = %q, want email_delivery_failed", got)
		}
		if strings.Contains(rec.Body.String(), rawToken) {
			t.Fatalf("response leaked the raw token: %s", rec.Body.String())
		}
	})
}

func TestEmailConfirmationEndpoint(t *testing.T) {
	user := &auth.User{ID: 7, Username: "alice", Email: "alice@example.com", Role: domain.RoleUser}

	t.Run("confirms a token owned by the signed-in user", func(t *testing.T) {
		var gotUserID int
		var gotToken string
		account := &identityAccountService{
			confirmEmailVerificationForUserFn: func(_ context.Context, userID int, token string) (int, string, error) {
				gotUserID, gotToken = userID, token
				return 7, "verified@example.com", nil
			},
		}
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/email/confirm", strings.NewReader(`{"token":" raw-token "}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if gotUserID != 7 || gotToken != "raw-token" {
			t.Fatalf("ConfirmEmailVerificationForUser args = (%d, %q), want (7, raw-token)", gotUserID, gotToken)
		}
		data := decodeEnvelope[struct {
			VerifiedEmail string `json:"verified_email"`
		}](t, rec)
		if data.VerifiedEmail != "verified@example.com" {
			t.Fatalf("verified_email = %q, want verified@example.com", data.VerifiedEmail)
		}
	})

	for _, tc := range []struct {
		name       string
		body       string
		userID     int
		email      string
		err        error
		want       int
		code       string
		expectCall bool
	}{
		{name: "unknown or expired token", body: `{"token":"bad"}`, want: http.StatusBadRequest, code: "invalid_token", expectCall: true},
		{name: "missing token", body: `{"token":""}`, want: http.StatusBadRequest, code: "invalid_token"},
		{name: "another user's token", body: `{"token":"other-users-token"}`, want: http.StatusBadRequest, code: "invalid_token", expectCall: true},
		{name: "store error", body: `{"token":"boom"}`, err: errors.New("db down"), want: http.StatusInternalServerError, code: "email_verification_failed", expectCall: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotUserID int
			account := &identityAccountService{
				confirmEmailVerificationForUserFn: func(_ context.Context, userID int, _ string) (int, string, error) {
					gotUserID = userID
					return tc.userID, tc.email, tc.err
				},
			}
			req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/email/confirm", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			identityMux(user, account, false).ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.want, rec.Body.String())
			}
			if got := decodeErrEnvelope(t, rec).Code; got != tc.code {
				t.Fatalf("error code = %q, want %q", got, tc.code)
			}
			if tc.expectCall && gotUserID != 7 {
				t.Fatalf("ConfirmEmailVerificationForUser userID = %d, want 7", gotUserID)
			}
		})
	}

	t.Run("requires JSON content type", func(t *testing.T) {
		account := &identityAccountService{
			confirmEmailVerificationForUserFn: func(context.Context, int, string) (int, string, error) {
				t.Fatal("service should not be called for a non-JSON request")
				return 0, "", nil
			},
		}
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/email/confirm", strings.NewReader(`{"token":"raw"}`))
		req.Header.Set("Content-Type", "text/plain")
		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("status = %d, want 415", rec.Code)
		}
	})
}

func TestTOTPEndpoints(t *testing.T) {
	user := &auth.User{ID: 7, Username: "alice", Email: "alice@example.com", Role: domain.RoleUser}

	t.Run("starts setup with the Sokomoko issuer", func(t *testing.T) {
		var gotUserID int
		var gotIssuer string
		account := &identityAccountService{
			beginTOTPSetupFn: func(_ context.Context, userID int, issuer string) (string, string, error) {
				gotUserID, gotIssuer = userID, issuer
				return "SECRET", "otpauth://totp/Sokomoko:alice?secret=SECRET", nil
			},
		}
		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/setup", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if gotUserID != 7 || gotIssuer != "Sokomoko" {
			t.Fatalf("BeginTOTPSetup args = (%d, %q), want (7, Sokomoko)", gotUserID, gotIssuer)
		}
		data := decodeEnvelope[struct {
			Secret     string `json:"secret"`
			OTPAuthURI string `json:"otpauth_uri"`
		}](t, rec)
		if data.Secret != "SECRET" || !strings.Contains(data.OTPAuthURI, "otpauth://totp/") {
			t.Fatalf("unexpected setup response: %+v", data)
		}
	})

	t.Run("rejects setup for an already enabled account", func(t *testing.T) {
		account := &identityAccountService{
			beginTOTPSetupFn: func(context.Context, int, string) (string, string, error) {
				return "", "", accountsvc.ErrTOTPAlreadyEnabled
			},
		}
		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/setup", nil))
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409; body=%s", rec.Code, rec.Body.String())
		}
		if got := decodeErrEnvelope(t, rec).Code; got != "totp_already_enabled" {
			t.Fatalf("error code = %q, want totp_already_enabled", got)
		}
	})

	t.Run("confirms setup and returns recovery codes once", func(t *testing.T) {
		var gotCode string
		account := &identityAccountService{
			confirmTOTPSetupFn: func(_ context.Context, userID int, code string) ([]string, error) {
				if userID != 7 {
					t.Fatalf("ConfirmTOTPSetup userID = %d, want 7", userID)
				}
				gotCode = code
				return []string{"AAAA-BBBB", "CCCC-DDDD"}, nil
			},
		}
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/confirm", strings.NewReader(`{"code":" 123456 "}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if gotCode != "123456" {
			t.Fatalf("code = %q, want 123456", gotCode)
		}
		data := decodeEnvelope[struct {
			TOTPEnabled   bool     `json:"totp_enabled"`
			RecoveryCodes []string `json:"recovery_codes"`
		}](t, rec)
		if !data.TOTPEnabled || len(data.RecoveryCodes) != 2 || data.RecoveryCodes[0] != "AAAA-BBBB" {
			t.Fatalf("unexpected confirm response: %+v", data)
		}
	})

	t.Run("rejects an invalid code", func(t *testing.T) {
		account := &identityAccountService{
			confirmTOTPSetupFn: func(context.Context, int, string) ([]string, error) {
				return nil, accountsvc.ErrInvalidTOTPCode
			},
		}
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/confirm", strings.NewReader(`{"code":"000000"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		if got := decodeErrEnvelope(t, rec).Code; got != "invalid_totp_code" {
			t.Fatalf("error code = %q, want invalid_totp_code", got)
		}
	})

	t.Run("requires the current password to disable TOTP", func(t *testing.T) {
		t.Run("missing password", func(t *testing.T) {
			account := &identityAccountService{
				disableTOTPWithPasswordFn: func(context.Context, int, string) error {
					t.Fatal("service should not be called without a current password")
					return nil
				},
			}
			req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/disable", strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			identityMux(user, account, false).ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			if got := decodeErrEnvelope(t, rec).Code; got != "invalid_password" {
				t.Fatalf("error code = %q, want invalid_password", got)
			}
		})

		t.Run("wrong password", func(t *testing.T) {
			var gotUserID int
			var gotPassword string
			account := &identityAccountService{
				disableTOTPWithPasswordFn: func(_ context.Context, userID int, password string) error {
					gotUserID, gotPassword = userID, password
					return accountsvc.ErrInvalidPassword
				},
			}
			req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/disable", strings.NewReader(`{"current_password":"wrong"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			identityMux(user, account, false).ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401; body=%s", rec.Code, rec.Body.String())
			}
			if got := decodeErrEnvelope(t, rec).Code; got != "invalid_password" {
				t.Fatalf("error code = %q, want invalid_password", got)
			}
			if gotUserID != 7 || gotPassword != "wrong" {
				t.Fatalf("DisableTOTPWithPassword args = (%d, %q), want (7, wrong)", gotUserID, gotPassword)
			}
		})

		t.Run("valid password", func(t *testing.T) {
			var gotUserID int
			var gotPassword string
			account := &identityAccountService{
				disableTOTPWithPasswordFn: func(_ context.Context, userID int, password string) error {
					gotUserID, gotPassword = userID, password
					return nil
				},
			}
			req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/disable", strings.NewReader(`{"current_password":"correct horse battery staple"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			identityMux(user, account, false).ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			if gotUserID != 7 || gotPassword != "correct horse battery staple" {
				t.Fatalf("DisableTOTPWithPassword args = (%d, %q), want (7, correct horse battery staple)", gotUserID, gotPassword)
			}
			data := decodeEnvelope[struct {
				TOTPEnabled bool `json:"totp_enabled"`
			}](t, rec)
			if data.TOTPEnabled {
				t.Fatal("totp_enabled = true, want false")
			}
		})
	})

	t.Run("regenerates recovery codes with the current password", func(t *testing.T) {
		t.Run("missing password", func(t *testing.T) {
			account := &identityAccountService{
				regenerateRecoveryCodesFn: func(context.Context, int, string) ([]string, error) {
					t.Fatal("service should not be called without a current password")
					return nil, nil
				},
			}
			req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/recovery-codes", strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			identityMux(user, account, false).ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			if got := decodeErrEnvelope(t, rec).Code; got != "invalid_password" {
				t.Fatalf("error code = %q, want invalid_password", got)
			}
		})

		t.Run("wrong password", func(t *testing.T) {
			var gotUserID int
			var gotPassword string
			account := &identityAccountService{
				regenerateRecoveryCodesFn: func(_ context.Context, userID int, password string) ([]string, error) {
					gotUserID, gotPassword = userID, password
					return nil, accountsvc.ErrInvalidPassword
				},
			}
			req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/recovery-codes", strings.NewReader(`{"current_password":"wrong"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			identityMux(user, account, false).ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401; body=%s", rec.Code, rec.Body.String())
			}
			if got := decodeErrEnvelope(t, rec).Code; got != "invalid_password" {
				t.Fatalf("error code = %q, want invalid_password", got)
			}
			if gotUserID != 7 || gotPassword != "wrong" {
				t.Fatalf("RegenerateRecoveryCodes args = (%d, %q), want (7, wrong)", gotUserID, gotPassword)
			}
		})

		t.Run("TOTP not enabled", func(t *testing.T) {
			account := &identityAccountService{
				regenerateRecoveryCodesFn: func(context.Context, int, string) ([]string, error) {
					return nil, accountsvc.ErrTOTPNotEnabled
				},
			}
			req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/recovery-codes", strings.NewReader(`{"current_password":"correct"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			identityMux(user, account, false).ServeHTTP(rec, req)
			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want 409; body=%s", rec.Code, rec.Body.String())
			}
			if got := decodeErrEnvelope(t, rec).Code; got != "totp_not_enabled" {
				t.Fatalf("error code = %q, want totp_not_enabled", got)
			}
		})

		t.Run("success", func(t *testing.T) {
			var gotUserID int
			var gotPassword string
			account := &identityAccountService{
				regenerateRecoveryCodesFn: func(_ context.Context, userID int, password string) ([]string, error) {
					gotUserID, gotPassword = userID, password
					return []string{"AAAA-BBBB", "CCCC-DDDD"}, nil
				},
			}
			req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/recovery-codes", strings.NewReader(`{"current_password":"correct horse battery staple"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			identityMux(user, account, false).ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			if gotUserID != 7 || gotPassword != "correct horse battery staple" {
				t.Fatalf("RegenerateRecoveryCodes args = (%d, %q), want (7, correct horse battery staple)", gotUserID, gotPassword)
			}
			data := decodeEnvelope[struct {
				RecoveryCodes []string `json:"recovery_codes"`
			}](t, rec)
			if len(data.RecoveryCodes) != 2 || data.RecoveryCodes[0] != "AAAA-BBBB" || data.RecoveryCodes[1] != "CCCC-DDDD" {
				t.Fatalf("recovery_codes = %v, want two regenerated codes", data.RecoveryCodes)
			}
		})
	})
}

func TestTOTPPasswordVerificationRateLimit(t *testing.T) {
	user := &auth.User{ID: 7, Role: domain.RoleUser}
	newHandler := func(account app.AccountService) *Handler {
		return &Handler{app: app.New(app.Dependencies{
			Account: account,
			Auth: auth.NewService(nil, auth.Config{
				AuthAbuseMaxFailures: 2,
				AuthAbuseBackoffBase: time.Minute,
				AuthAbuseBackoffMax:  time.Minute,
			}),
		})}
	}
	post := func(h *Handler, call func(*Handler, http.ResponseWriter, *http.Request), body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(auth.WithUser(req.Context(), user))
		rec := httptest.NewRecorder()
		call(h, rec, req)
		return rec
	}

	t.Run("disable locks out repeated wrong passwords", func(t *testing.T) {
		account := &identityAccountService{
			disableTOTPWithPasswordFn: func(context.Context, int, string) error {
				return accountsvc.ErrInvalidPassword
			},
		}
		h := newHandler(account)
		for i := 0; i < 2; i++ {
			rec := post(h, (*Handler).meTOTPDisable, `{"current_password":"wrong"}`)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d status = %d, want 401; body=%s", i+1, rec.Code, rec.Body.String())
			}
		}
		rec := post(h, (*Handler).meTOTPDisable, `{"current_password":"wrong"}`)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("locked status = %d, want 429; body=%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") == "" {
			t.Fatal("expected Retry-After header on locked attempt")
		}
		if got := decodeErrEnvelope(t, rec).Code; got != "rate_limited" {
			t.Fatalf("error code = %q, want rate_limited", got)
		}
	})

	t.Run("disable clears failures on success", func(t *testing.T) {
		passwordErr := accountsvc.ErrInvalidPassword
		account := &identityAccountService{
			disableTOTPWithPasswordFn: func(context.Context, int, string) error {
				return passwordErr
			},
		}
		h := newHandler(account)
		if rec := post(h, (*Handler).meTOTPDisable, `{"current_password":"wrong"}`); rec.Code != http.StatusUnauthorized {
			t.Fatalf("initial wrong password status = %d, want 401", rec.Code)
		}
		passwordErr = nil
		if rec := post(h, (*Handler).meTOTPDisable, `{"current_password":"correct"}`); rec.Code != http.StatusOK {
			t.Fatalf("successful password status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		passwordErr = accountsvc.ErrInvalidPassword
		for i := 0; i < 2; i++ {
			rec := post(h, (*Handler).meTOTPDisable, `{"current_password":"wrong"}`)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("post-success attempt %d status = %d, want 401; failures should have cleared", i+1, rec.Code)
			}
		}
	})

	t.Run("recovery codes lock out repeated wrong passwords", func(t *testing.T) {
		account := &identityAccountService{
			regenerateRecoveryCodesFn: func(context.Context, int, string) ([]string, error) {
				return nil, accountsvc.ErrInvalidPassword
			},
		}
		h := newHandler(account)
		for i := 0; i < 2; i++ {
			rec := post(h, (*Handler).meTOTPRecoveryCodes, `{"current_password":"wrong"}`)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d status = %d, want 401; body=%s", i+1, rec.Code, rec.Body.String())
			}
		}
		rec := post(h, (*Handler).meTOTPRecoveryCodes, `{"current_password":"wrong"}`)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("locked status = %d, want 429; body=%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") == "" {
			t.Fatal("expected Retry-After header on locked attempt")
		}
		if got := decodeErrEnvelope(t, rec).Code; got != "rate_limited" {
			t.Fatalf("error code = %q, want rate_limited", got)
		}
	})

	t.Run("recovery codes clear failures on success", func(t *testing.T) {
		passwordErr := accountsvc.ErrInvalidPassword
		account := &identityAccountService{
			regenerateRecoveryCodesFn: func(context.Context, int, string) ([]string, error) {
				if passwordErr != nil {
					return nil, passwordErr
				}
				return []string{"AAAA-BBBB"}, nil
			},
		}
		h := newHandler(account)
		if rec := post(h, (*Handler).meTOTPRecoveryCodes, `{"current_password":"wrong"}`); rec.Code != http.StatusUnauthorized {
			t.Fatalf("initial wrong password status = %d, want 401", rec.Code)
		}
		passwordErr = nil
		if rec := post(h, (*Handler).meTOTPRecoveryCodes, `{"current_password":"correct"}`); rec.Code != http.StatusOK {
			t.Fatalf("successful password status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		passwordErr = accountsvc.ErrInvalidPassword
		for i := 0; i < 2; i++ {
			rec := post(h, (*Handler).meTOTPRecoveryCodes, `{"current_password":"wrong"}`)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("post-success attempt %d status = %d, want 401; failures should have cleared", i+1, rec.Code)
			}
		}
	})
}

func TestIdentityEndpointsRequireAuthenticationAndHonorDemoMode(t *testing.T) {
	account := &identityAccountService{}

	unauthRec := httptest.NewRecorder()
	identityMux(nil, account, false).ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, apiPrefix+"/me", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", unauthRec.Code)
	}

	user := &auth.User{ID: 7, Role: domain.RoleUser}
	demoRec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/disable", nil)
	identityMux(user, account, true).ServeHTTP(demoRec, req)
	if demoRec.Code != http.StatusForbidden {
		t.Fatalf("demo status = %d, want 403", demoRec.Code)
	}
	if got := decodeErrEnvelope(t, demoRec).Code; got != "demo_mode" {
		t.Fatalf("demo error code = %q, want demo_mode", got)
	}
}
