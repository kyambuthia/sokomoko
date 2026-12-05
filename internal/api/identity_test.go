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
	getProfileFn               func(context.Context, int) (*accountsvc.Profile, error)
	requestEmailVerificationFn func(context.Context, int, string) (string, time.Time, error)
	confirmEmailVerificationFn func(context.Context, string) (int, string, error)
	beginTOTPSetupFn           func(context.Context, int, string) (string, string, error)
	confirmTOTPSetupFn         func(context.Context, int, string) ([]string, error)
	disableTOTPFn              func(context.Context, int) error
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

type identityAuthService struct {
	stubAuthService
}

func (s *identityAuthService) CSRFToken(*http.Request) string {
	return "csrf-identity"
}

func identityMux(user *auth.User, account app.AccountService, demo bool) *http.ServeMux {
	mux := http.NewServeMux()
	Register(app.New(app.Dependencies{
		Auth:     &identityAuthService{stubAuthService: stubAuthService{user: user}},
		Account:  account,
		DemoMode: demo,
	}), mux)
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
}

func TestEmailConfirmationEndpoint(t *testing.T) {
	user := &auth.User{ID: 7, Username: "alice", Email: "alice@example.com", Role: domain.RoleUser}

	t.Run("confirms a token owned by the signed-in user", func(t *testing.T) {
		var gotToken string
		account := &identityAccountService{
			confirmEmailVerificationFn: func(_ context.Context, token string) (int, string, error) {
				gotToken = token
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
		if gotToken != "raw-token" {
			t.Fatalf("token = %q, want raw-token", gotToken)
		}
		data := decodeEnvelope[struct {
			VerifiedEmail string `json:"verified_email"`
		}](t, rec)
		if data.VerifiedEmail != "verified@example.com" {
			t.Fatalf("verified_email = %q, want verified@example.com", data.VerifiedEmail)
		}
	})

	for _, tc := range []struct {
		name   string
		body   string
		userID int
		email  string
		err    error
		want   int
		code   string
	}{
		{name: "unknown or expired token", body: `{"token":"bad"}`, want: http.StatusBadRequest, code: "invalid_token"},
		{name: "missing token", body: `{"token":""}`, want: http.StatusBadRequest, code: "invalid_token"},
		{name: "store error", body: `{"token":"boom"}`, err: errors.New("db down"), want: http.StatusInternalServerError, code: "email_verification_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &identityAccountService{
				confirmEmailVerificationFn: func(context.Context, string) (int, string, error) {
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
		})
	}

	t.Run("requires JSON content type", func(t *testing.T) {
		account := &identityAccountService{
			confirmEmailVerificationFn: func(context.Context, string) (int, string, error) {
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

	t.Run("disables TOTP", func(t *testing.T) {
		var gotUserID int
		account := &identityAccountService{
			disableTOTPFn: func(_ context.Context, userID int) error {
				gotUserID = userID
				return nil
			},
		}
		rec := httptest.NewRecorder()
		identityMux(user, account, false).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, apiPrefix+"/me/mfa/totp/disable", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if gotUserID != 7 {
			t.Fatalf("DisableTOTP userID = %d, want 7", gotUserID)
		}
		data := decodeEnvelope[struct {
			TOTPEnabled bool `json:"totp_enabled"`
		}](t, rec)
		if data.TOTPEnabled {
			t.Fatal("totp_enabled = true, want false")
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
