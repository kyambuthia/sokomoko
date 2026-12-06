package routes

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	accountsvc "github.com/kyambuthia/sokomoko/internal/service/account"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type stubIdentityAccountService struct {
	app.AccountService

	confirmExpectedUserID int
	confirmToken          string
	confirmResultUserID   int
	confirmEmail          string
	confirmErr            error

	requestToken string
	requestErr   error

	disablePassword string
	disableErr      error

	regeneratePassword string
	regenerateCodes    []string
	regenerateErr      error

	beginTOTPErr error

	totpEnabled bool
}

type stubEmailVerificationSender struct {
	email      string
	confirmURL string
	err        error
}

func (s *stubEmailVerificationSender) SendEmailVerification(_ context.Context, toEmail, confirmURL string) error {
	s.email = toEmail
	s.confirmURL = confirmURL
	return s.err
}

func (s *stubIdentityAccountService) OrdersForUserPage(context.Context, int, int, int) ([]accountsvc.Order, int, error) {
	return nil, 0, nil
}

func (s *stubIdentityAccountService) SavedProducts(context.Context, int) ([]accountsvc.SavedProduct, error) {
	return nil, nil
}

func (s *stubIdentityAccountService) GetProfile(_ context.Context, userID int) (*accountsvc.Profile, error) {
	return &accountsvc.Profile{
		ID:          userID,
		Username:    "alice",
		Email:       "alice@example.com",
		Role:        domain.RoleUser,
		TOTPEnabled: s.totpEnabled,
	}, nil
}

func (s *stubIdentityAccountService) RequestEmailVerification(_ context.Context, _ int, _ string) (string, time.Time, error) {
	return s.requestToken, time.Time{}, s.requestErr
}

func (s *stubIdentityAccountService) ConfirmEmailVerificationForUser(_ context.Context, expectedUserID int, rawToken string) (int, string, error) {
	s.confirmExpectedUserID = expectedUserID
	s.confirmToken = rawToken
	return s.confirmResultUserID, s.confirmEmail, s.confirmErr
}

func (s *stubIdentityAccountService) DisableTOTPWithPassword(_ context.Context, _ int, currentPassword string) error {
	s.disablePassword = currentPassword
	return s.disableErr
}

func (s *stubIdentityAccountService) RegenerateRecoveryCodes(_ context.Context, _ int, currentPassword string) ([]string, error) {
	s.regeneratePassword = currentPassword
	return s.regenerateCodes, s.regenerateErr
}

func (s *stubIdentityAccountService) BeginTOTPSetup(context.Context, int, string) (string, string, error) {
	return "", "", s.beginTOTPErr
}

func (s *stubIdentityAccountService) ConfirmTOTPSetup(context.Context, int, string) ([]string, error) {
	return nil, nil
}

func identityTestApp(t *testing.T, svc *stubIdentityAccountService) *app.App {
	t.Helper()
	tmpls, err := ui.ParseTemplatesWithDemo(false)
	if err != nil {
		t.Fatalf("ParseTemplatesWithDemo: %v", err)
	}
	return &app.App{
		Account:   svc,
		Auth:      &stubAccountAuth{revokeOK: true},
		Templates: tmpls,
	}
}

func identityRequest(method, target string, form url.Values, userID int) *http.Request {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return req.WithContext(auth.ContextWithUser(req.Context(), &db.User{
		ID:       userID,
		Username: "alice",
		Email:    "alice@example.com",
		Role:     domain.RoleUser,
	}))
}

func identityFlashFromResponse(rec *httptest.ResponseRecorder) Flash {
	req := httptest.NewRequest(http.MethodGet, "/account", nil)
	for _, cookie := range rec.Result().Cookies() {
		req.AddCookie(cookie)
	}
	return popFlash(httptest.NewRecorder(), req)
}

func TestAccountEmailConfirmUsesSignedInUserScope(t *testing.T) {
	t.Run("mismatched token is rejected", func(t *testing.T) {
		svc := &stubIdentityAccountService{confirmResultUserID: 0}
		a := identityTestApp(t, svc)

		rec := httptest.NewRecorder()
		AccountEmailConfirm(a)(rec, identityRequest(http.MethodGet, "/account/email/confirm?token=tok-other", nil, 7))

		if rec.Code != http.StatusOK {
			t.Fatalf("GET /account/email/confirm code=%d, want 200", rec.Code)
		}
		if svc.confirmExpectedUserID != 7 {
			t.Fatalf("expected user id passed to service=%d, want 7", svc.confirmExpectedUserID)
		}
		if svc.confirmToken != "tok-other" {
			t.Fatalf("token passed to service=%q, want tok-other", svc.confirmToken)
		}
		if !strings.Contains(rec.Body.String(), "invalid or has expired") {
			t.Fatalf("expected invalid token message in response")
		}
	})

	t.Run("matching token is confirmed", func(t *testing.T) {
		svc := &stubIdentityAccountService{confirmResultUserID: 7, confirmEmail: "alice@example.com"}
		a := identityTestApp(t, svc)

		rec := httptest.NewRecorder()
		AccountEmailConfirm(a)(rec, identityRequest(http.MethodGet, "/account/email/confirm?token=tok-own", nil, 7))

		if rec.Code != http.StatusOK {
			t.Fatalf("GET /account/email/confirm code=%d, want 200", rec.Code)
		}
		if svc.confirmExpectedUserID != 7 || svc.confirmToken != "tok-own" {
			t.Fatalf("service called with user=%d token=%q, want 7/tok-own", svc.confirmExpectedUserID, svc.confirmToken)
		}
		if !strings.Contains(rec.Body.String(), "alice@example.com") || !strings.Contains(rec.Body.String(), "is verified") {
			t.Fatalf("expected confirmed email message in response")
		}
	})
}

func TestAccountEmailVerifyDelivery(t *testing.T) {
	const rawToken = "raw/token?value"
	const wantConfirmURL = "https://shop.example.com/account/email/confirm?token=raw%2Ftoken%3Fvalue"

	t.Run("configured sender receives the confirmation link", func(t *testing.T) {
		svc := &stubIdentityAccountService{requestToken: rawToken}
		sender := &stubEmailVerificationSender{}
		a := identityTestApp(t, svc)
		a.PublicBaseURL = "https://shop.example.com"
		a.EmailVerificationSender = sender

		rec := httptest.NewRecorder()
		form := url.Values{"email": {"new@example.com"}}
		AccountEmailVerify(a)(rec, identityRequest(http.MethodPost, "/account/email/verify", form, 7))

		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account" {
			t.Fatalf("POST /account/email/verify code=%d location=%q, want 302 /account", rec.Code, rec.Header().Get("Location"))
		}
		if sender.email != "new@example.com" {
			t.Fatalf("sent to %q, want new@example.com", sender.email)
		}
		if sender.confirmURL != wantConfirmURL {
			t.Fatalf("confirmation URL = %q, want %q", sender.confirmURL, wantConfirmURL)
		}
		flash := identityFlashFromResponse(rec)
		if flash.Kind != "success" || !strings.Contains(flash.Message, "Verification email sent") {
			t.Fatalf("flash=%+v, want success message about sent verification email", flash)
		}
		if strings.Contains(flash.Message, rawToken) {
			t.Fatalf("flash leaked the raw token: %q", flash.Message)
		}
	})

	t.Run("delivery failure shows a danger flash", func(t *testing.T) {
		svc := &stubIdentityAccountService{requestToken: rawToken}
		sender := &stubEmailVerificationSender{err: errors.New("smtp unavailable")}
		a := identityTestApp(t, svc)
		a.PublicBaseURL = "https://shop.example.com"
		a.EmailVerificationSender = sender

		rec := httptest.NewRecorder()
		form := url.Values{"email": {"new@example.com"}}
		AccountEmailVerify(a)(rec, identityRequest(http.MethodPost, "/account/email/verify", form, 7))

		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account" {
			t.Fatalf("POST /account/email/verify code=%d location=%q, want 302 /account", rec.Code, rec.Header().Get("Location"))
		}
		flash := identityFlashFromResponse(rec)
		if flash.Kind != "danger" || !strings.Contains(strings.ToLower(flash.Message), "unable to send") {
			t.Fatalf("flash=%+v, want danger message about failed delivery", flash)
		}
		if strings.Contains(flash.Message, rawToken) {
			t.Fatalf("flash leaked the raw token: %q", flash.Message)
		}
	})

	t.Run("development fallback shows the link when no sender is configured", func(t *testing.T) {
		svc := &stubIdentityAccountService{requestToken: rawToken}
		a := identityTestApp(t, svc)
		a.PublicBaseURL = "https://shop.example.com"

		rec := httptest.NewRecorder()
		form := url.Values{"email": {"new@example.com"}}
		AccountEmailVerify(a)(rec, identityRequest(http.MethodPost, "/account/email/verify", form, 7))

		flash := identityFlashFromResponse(rec)
		if flash.Kind != "success" || !strings.Contains(flash.Message, "development") || !strings.Contains(flash.Message, wantConfirmURL) {
			t.Fatalf("flash=%+v, want development verification link", flash)
		}
	})

	t.Run("production without a sender does not expose the token", func(t *testing.T) {
		svc := &stubIdentityAccountService{requestToken: rawToken}
		a := identityTestApp(t, svc)
		a.PublicBaseURL = "https://shop.example.com"
		a.Production = true

		rec := httptest.NewRecorder()
		form := url.Values{"email": {"new@example.com"}}
		AccountEmailVerify(a)(rec, identityRequest(http.MethodPost, "/account/email/verify", form, 7))

		flash := identityFlashFromResponse(rec)
		if flash.Kind != "danger" || !strings.Contains(strings.ToLower(flash.Message), "not configured") {
			t.Fatalf("flash=%+v, want danger message about missing delivery configuration", flash)
		}
		if strings.Contains(flash.Message, rawToken) {
			t.Fatalf("flash leaked the raw token: %q", flash.Message)
		}
	})
}

func TestAccountMFADisableRequiresCurrentPassword(t *testing.T) {
	t.Run("wrong password", func(t *testing.T) {
		svc := &stubIdentityAccountService{disableErr: accountsvc.ErrInvalidPassword}
		a := identityTestApp(t, svc)

		rec := httptest.NewRecorder()
		form := url.Values{"current_password": {"wrong-password"}}
		AccountMFADisable(a)(rec, identityRequest(http.MethodPost, "/account/mfa/disable", form, 7))

		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account" {
			t.Fatalf("POST /account/mfa/disable code=%d location=%q, want 302 /account", rec.Code, rec.Header().Get("Location"))
		}
		if svc.disablePassword != "wrong-password" {
			t.Fatalf("DisableTOTPWithPassword password=%q, want wrong-password", svc.disablePassword)
		}
		flash := identityFlashFromResponse(rec)
		if flash.Kind != "danger" || !strings.Contains(strings.ToLower(flash.Message), "current password is incorrect") {
			t.Fatalf("flash=%+v, want danger message about incorrect current password", flash)
		}
	})

	t.Run("right password", func(t *testing.T) {
		svc := &stubIdentityAccountService{}
		a := identityTestApp(t, svc)

		rec := httptest.NewRecorder()
		form := url.Values{"current_password": {"correct-password"}}
		AccountMFADisable(a)(rec, identityRequest(http.MethodPost, "/account/mfa/disable", form, 7))

		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account" {
			t.Fatalf("POST /account/mfa/disable code=%d location=%q, want 302 /account", rec.Code, rec.Header().Get("Location"))
		}
		if svc.disablePassword != "correct-password" {
			t.Fatalf("DisableTOTPWithPassword password=%q, want correct-password", svc.disablePassword)
		}
		flash := identityFlashFromResponse(rec)
		if flash.Kind != "success" || !strings.Contains(flash.Message, "disabled") {
			t.Fatalf("flash=%+v, want success message about disabled TOTP", flash)
		}
	})
}

func TestAccountMFASetupAlreadyEnabled(t *testing.T) {
	svc := &stubIdentityAccountService{beginTOTPErr: accountsvc.ErrTOTPAlreadyEnabled}
	a := identityTestApp(t, svc)

	rec := httptest.NewRecorder()
	AccountMFASetup(a)(rec, identityRequest(http.MethodPost, "/account/mfa/setup", nil, 7))

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account" {
		t.Fatalf("POST /account/mfa/setup code=%d location=%q, want 302 /account", rec.Code, rec.Header().Get("Location"))
	}
	flash := identityFlashFromResponse(rec)
	if flash.Kind != "danger" || !strings.Contains(strings.ToLower(flash.Message), "already enabled") {
		t.Fatalf("flash=%+v, want danger message about TOTP already enabled", flash)
	}
}

func TestSecurityCookieFlagsFollowHTTPS(t *testing.T) {
	t.Run("flash cookie is secure over HTTPS", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/account", nil)
		req.TLS = &tls.ConnectionState{}
		redirectWithFlash(rec, req, "/account", "success", "done")

		cookies := rec.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != flashCookieName || !cookies[0].Secure {
			t.Fatalf("flash cookies = %+v, want one secure flash cookie", cookies)
		}
	})

	t.Run("API token flash cookie is secure in production", func(t *testing.T) {
		rec := httptest.NewRecorder()
		setNewAPITokenFlash(rec, httptest.NewRequest(http.MethodGet, "/account", nil), "smk_token", true)

		cookies := rec.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != newAPITokenCookieName || !cookies[0].Secure {
			t.Fatalf("token flash cookies = %+v, want one secure cookie", cookies)
		}
	})

	t.Run("development flash cookie is not secure", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/account", nil)
		redirectWithFlash(rec, req, "/account", "success", "done")

		cookies := rec.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Secure {
			t.Fatalf("flash cookies = %+v, want plain development cookie", cookies)
		}
	})
}

func TestAccountMFARecoveryCodes(t *testing.T) {
	t.Run("wrong password", func(t *testing.T) {
		svc := &stubIdentityAccountService{regenerateErr: accountsvc.ErrInvalidPassword}
		a := identityTestApp(t, svc)

		rec := httptest.NewRecorder()
		form := url.Values{"current_password": {"wrong-password"}}
		AccountMFARecoveryCodes(a)(rec, identityRequest(http.MethodPost, "/account/mfa/recovery-codes", form, 7))

		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account" {
			t.Fatalf("POST /account/mfa/recovery-codes code=%d location=%q, want 302 /account", rec.Code, rec.Header().Get("Location"))
		}
		if svc.regeneratePassword != "wrong-password" {
			t.Fatalf("RegenerateRecoveryCodes password=%q, want wrong-password", svc.regeneratePassword)
		}
		flash := identityFlashFromResponse(rec)
		if flash.Kind != "danger" || !strings.Contains(strings.ToLower(flash.Message), "current password is incorrect") {
			t.Fatalf("flash=%+v, want danger message about incorrect current password", flash)
		}
	})

	t.Run("TOTP not enabled", func(t *testing.T) {
		svc := &stubIdentityAccountService{regenerateErr: accountsvc.ErrTOTPNotEnabled}
		a := identityTestApp(t, svc)

		rec := httptest.NewRecorder()
		form := url.Values{"current_password": {"correct-password"}}
		AccountMFARecoveryCodes(a)(rec, identityRequest(http.MethodPost, "/account/mfa/recovery-codes", form, 7))

		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account" {
			t.Fatalf("POST /account/mfa/recovery-codes code=%d location=%q, want 302 /account", rec.Code, rec.Header().Get("Location"))
		}
		flash := identityFlashFromResponse(rec)
		if flash.Kind != "danger" || !strings.Contains(strings.ToLower(flash.Message), "not enabled") {
			t.Fatalf("flash=%+v, want danger message about TOTP not enabled", flash)
		}
	})

	t.Run("success shows codes once", func(t *testing.T) {
		svc := &stubIdentityAccountService{
			totpEnabled:     true,
			regenerateCodes: []string{"aaaa-bbbb", "cccc-dddd"},
		}
		a := identityTestApp(t, svc)

		rec := httptest.NewRecorder()
		form := url.Values{"current_password": {"correct-password"}}
		AccountMFARecoveryCodes(a)(rec, identityRequest(http.MethodPost, "/account/mfa/recovery-codes", form, 7))

		if rec.Code != http.StatusOK {
			t.Fatalf("POST /account/mfa/recovery-codes code=%d, want 200", rec.Code)
		}
		if svc.regeneratePassword != "correct-password" {
			t.Fatalf("RegenerateRecoveryCodes password=%q, want correct-password", svc.regeneratePassword)
		}
		body := rec.Body.String()
		for _, code := range svc.regenerateCodes {
			if !strings.Contains(body, code) {
				t.Fatalf("expected recovery code %q in rendered account page", code)
			}
		}
		if !strings.Contains(body, "New recovery codes generated") {
			t.Fatalf("expected success flash about new recovery codes")
		}
	})

	t.Run("service errors bubble up as server errors", func(t *testing.T) {
		svc := &stubIdentityAccountService{regenerateErr: errors.New("boom")}
		a := identityTestApp(t, svc)

		rec := httptest.NewRecorder()
		form := url.Values{"current_password": {"correct-password"}}
		AccountMFARecoveryCodes(a)(rec, identityRequest(http.MethodPost, "/account/mfa/recovery-codes", form, 7))

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("POST /account/mfa/recovery-codes code=%d, want 500", rec.Code)
		}
	})
}
