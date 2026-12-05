package auth

import (
	"errors"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
)

func TestLogin_NonTOTPDoesNotRequireMFA(t *testing.T) {
	clearAuthTables()
	user := createTestUser("plainlogin", "plainlogin@example.com", "password123", domain.RoleUser)
	tmpl := mfaLoginTemplate(t)
	svc := newTestService(Config{AuthAbuseKey: []byte("test-mfa-key")})
	handler := svc.Login(tmpl)

	rr := postLoginForm(handler, url.Values{
		"username": {user.Username},
		"password": {"password123"},
	})
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != "/" {
		t.Fatalf("status=%d location=%q, want redirect to /", rr.Code, rr.Header().Get("Location"))
	}
	if sessionCookieFromRecorder(rr) == nil {
		t.Fatal("expected a session cookie for a non-TOTP login")
	}
	if got := countUserSessions(t, user.ID); got != 1 {
		t.Fatalf("sessions=%d, want 1", got)
	}
}

func TestLogin_TOTPEnabledIssuesChallengeWithoutSession(t *testing.T) {
	clearAuthTables()
	user := createTestUser("totpchallenge", "totpchallenge@example.com", "password123", domain.RoleUser)
	enableTestTOTP(t, user)
	tmpl := mfaLoginTemplate(t)
	svc := newTestService(Config{AuthAbuseKey: []byte("test-mfa-key")})

	rr := postLoginForm(svc.Login(tmpl), url.Values{
		"username": {user.Username},
		"password": {"password123"},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d, want 200", rr.Code)
	}
	required, token, _ := parseMFAChallengeBody(t, rr.Body.String())
	if !required || token == "" {
		t.Fatalf("MFARequired=%v token=%q, want challenge", required, token)
	}
	if sessionCookieFromRecorder(rr) != nil {
		t.Fatal("password step must not issue a session cookie before MFA")
	}
	if got := countUserSessions(t, user.ID); got != 0 {
		t.Fatalf("sessions=%d, want 0 before MFA", got)
	}
}

func TestLogin_TOTPCodeLoginRejectsReplay(t *testing.T) {
	clearAuthTables()
	user := createTestUser("totplogin", "totplogin@example.com", "password123", domain.RoleUser)
	secret := enableTestTOTP(t, user)
	tmpl := mfaLoginTemplate(t)
	svc := newTestService(Config{AuthAbuseKey: []byte("test-mfa-key")})
	handler := svc.Login(tmpl)
	token := issueMFAChallenge(t, handler, user.Username, "password123")

	code, err := GenerateTOTPCode(secret, time.Now())
	if err != nil {
		t.Fatalf("GenerateTOTPCode: %v", err)
	}
	form := url.Values{
		"mfa_token": {token},
		"totp_code": {code},
		"next":      {"/orders"},
	}
	rr := postLoginForm(handler, form)
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != "/orders" {
		t.Fatalf("status=%d location=%q, want redirect to /orders", rr.Code, rr.Header().Get("Location"))
	}
	if sessionCookieFromRecorder(rr) == nil {
		t.Fatal("expected a session cookie after valid TOTP")
	}
	if got := countUserSessions(t, user.ID); got != 1 {
		t.Fatalf("sessions=%d, want 1", got)
	}

	replay := postLoginForm(handler, form)
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("replay status=%d, want 401", replay.Code)
	}
	required, replayToken, _ := parseMFAChallengeBody(t, replay.Body.String())
	if !required || replayToken != token {
		t.Fatalf("replay MFARequired=%v token=%q, want current challenge", required, replayToken)
	}
	if got := countUserSessions(t, user.ID); got != 1 {
		t.Fatalf("sessions after replay=%d, want 1", got)
	}
}

func TestLogin_RecoveryCodeIsSingleUse(t *testing.T) {
	clearAuthTables()
	user := createTestUser("recoverylogin", "recoverylogin@example.com", "password123", domain.RoleUser)
	enableTestTOTP(t, user)
	plain, hashes, err := GenerateRecoveryCodes(1)
	if err != nil {
		t.Fatalf("GenerateRecoveryCodes: %v", err)
	}
	if err := testStore.ReplaceRecoveryCodes(t.Context(), user.ID, hashes); err != nil {
		t.Fatalf("ReplaceRecoveryCodes: %v", err)
	}

	tmpl := mfaLoginTemplate(t)
	svc := newTestService(Config{AuthAbuseKey: []byte("test-mfa-key")})
	handler := svc.Login(tmpl)
	token := issueMFAChallenge(t, handler, user.Username, "password123")

	form := url.Values{
		"mfa_token":     {token},
		"recovery_code": {plain[0]},
	}
	rr := postLoginForm(handler, form)
	if rr.Code != http.StatusFound {
		t.Fatalf("status=%d, want 302", rr.Code)
	}
	if sessionCookieFromRecorder(rr) == nil {
		t.Fatal("expected a session cookie after recovery code login")
	}
	if got := countUserSessions(t, user.ID); got != 1 {
		t.Fatalf("sessions=%d, want 1", got)
	}

	replay := postLoginForm(handler, form)
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("recovery replay status=%d, want 401", replay.Code)
	}
	if got := countUserSessions(t, user.ID); got != 1 {
		t.Fatalf("sessions after recovery replay=%d, want 1", got)
	}
}

func TestLogin_RejectsInvalidAndExpiredMFAToken(t *testing.T) {
	clearAuthTables()
	user := createTestUser("mfatokentest", "mfatokentest@example.com", "password123", domain.RoleUser)
	secret := enableTestTOTP(t, user)
	tmpl := mfaLoginTemplate(t)
	svc := newTestService(Config{AuthAbuseKey: []byte("test-mfa-key")})
	handler := svc.Login(tmpl)

	code, err := GenerateTOTPCode(secret, time.Now())
	if err != nil {
		t.Fatalf("GenerateTOTPCode: %v", err)
	}

	validToken, err := svc.signMFAChallenge(user.ID, "login:user")
	if err != nil {
		t.Fatalf("signMFAChallenge: %v", err)
	}
	dot := strings.IndexByte(validToken, '.')
	replacement := "A"
	if validToken[dot+1:dot+2] == "A" {
		replacement = "B"
	}
	tampered := validToken[:dot+1] + replacement + validToken[dot+2:]
	expired, err := svc.signMFAChallengeAt(user.ID, "login:user", time.Now().Add(-mfaChallengeDuration-time.Minute))
	if err != nil {
		t.Fatalf("signMFAChallengeAt expired: %v", err)
	}
	wrongScope, err := svc.signMFAChallenge(user.ID, "login:workspace")
	if err != nil {
		t.Fatalf("signMFAChallenge wrong scope: %v", err)
	}

	for name, token := range map[string]string{
		"garbage":     "not-a-token",
		"tampered":    tampered,
		"expired":     expired,
		"wrong scope": wrongScope,
	} {
		t.Run(name, func(t *testing.T) {
			rr := postLoginForm(handler, url.Values{
				"mfa_token": {token},
				"totp_code": {code},
			})
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("status=%d, want 401; body=%s", rr.Code, rr.Body.String())
			}
			if sessionCookieFromRecorder(rr) != nil {
				t.Fatal("rejected token must not issue a session cookie")
			}
			if got := countUserSessions(t, user.ID); got != 0 {
				t.Fatalf("sessions=%d, want 0", got)
			}
		})
	}
}

func TestLoginAPIWithMFA_TOTPChallengeDoesNotCreateSession(t *testing.T) {
	clearAuthTables()
	user := createTestUser("apitotp", "apitotp@example.com", "password123", domain.RoleUser)
	enableTestTOTP(t, user)
	svc := newTestService(Config{})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "198.51.100.40:1234"
	rr := httptest.NewRecorder()
	gotUser, csrfToken, err := svc.LoginAPIWithMFA(rr, req, user.Username, "password123", "", "", "")
	if !errors.Is(err, ErrMFARequired) {
		t.Fatalf("LoginAPIWithMFA error = %v, want ErrMFARequired", err)
	}
	var challenge *MFAChallengeError
	if !errors.As(err, &challenge) || challenge.Token == "" {
		t.Fatalf("LoginAPIWithMFA error = %v, want a non-empty MFA challenge", err)
	}
	if gotUser != nil || csrfToken != "" {
		t.Fatalf("LoginAPIWithMFA returned user=%+v csrf=%q before MFA", gotUser, csrfToken)
	}
	if sessionCookieFromRecorder(rr) != nil {
		t.Fatal("password step must not issue a session cookie before MFA")
	}
	if got := countUserSessions(t, user.ID); got != 0 {
		t.Fatalf("sessions=%d, want 0 before MFA", got)
	}

	legacyReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	legacyReq.RemoteAddr = "198.51.100.41:1234"
	legacyRR := httptest.NewRecorder()
	_, _, status, code, _ := svc.LoginAPI(t.Context(), legacyRR, legacyReq, user.Username, "password123", "login:user", []string{domain.RoleUser})
	if status != http.StatusUnauthorized || code != "mfa_required" {
		t.Fatalf("LoginAPI status=%d code=%q, want 401 mfa_required", status, code)
	}
	if sessionCookieFromRecorder(legacyRR) != nil {
		t.Fatal("legacy LoginAPI must not bypass MFA")
	}
	if got := countUserSessions(t, user.ID); got != 0 {
		t.Fatalf("sessions after legacy LoginAPI=%d, want 0", got)
	}
}

func TestLoginAPIWithMFA_TOTPCodeCompletesLoginAndRejectsReplay(t *testing.T) {
	clearAuthTables()
	user := createTestUser("apitotpstep2", "apitotpstep2@example.com", "password123", domain.RoleUser)
	secret := enableTestTOTP(t, user)
	svc := newTestService(Config{})

	challenge := loginAPIChallenge(t, svc, user.Username, "password123")
	code, err := GenerateTOTPCode(secret, time.Now())
	if err != nil {
		t.Fatalf("GenerateTOTPCode: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "198.51.100.42:1234"
	rr := httptest.NewRecorder()
	gotUser, csrfToken, err := svc.LoginAPIWithMFA(rr, req, "", "", challenge, code, "")
	if err != nil {
		t.Fatalf("LoginAPIWithMFA second step: %v", err)
	}
	if gotUser == nil || gotUser.ID != user.ID || csrfToken == "" {
		t.Fatalf("second step returned user=%+v csrf=%q", gotUser, csrfToken)
	}
	if sessionCookieFromRecorder(rr) == nil {
		t.Fatal("expected a session cookie after a valid TOTP code")
	}
	if got := countUserSessions(t, user.ID); got != 1 {
		t.Fatalf("sessions=%d, want 1", got)
	}

	replayReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	replayReq.RemoteAddr = "198.51.100.43:1234"
	replayRR := httptest.NewRecorder()
	if _, _, err := svc.LoginAPIWithMFA(replayRR, replayReq, "", "", challenge, code, ""); err == nil {
		t.Fatal("replayed TOTP code unexpectedly succeeded")
	}
	if sessionCookieFromRecorder(replayRR) != nil {
		t.Fatal("replayed TOTP code must not issue another session cookie")
	}
	if got := countUserSessions(t, user.ID); got != 1 {
		t.Fatalf("sessions after replay=%d, want 1", got)
	}
}

func TestLoginAPIWithMFA_RecoveryCodeIsSingleUse(t *testing.T) {
	clearAuthTables()
	user := createTestUser("apirecovery", "apirecovery@example.com", "password123", domain.RoleUser)
	enableTestTOTP(t, user)
	plain, hashes, err := GenerateRecoveryCodes(1)
	if err != nil {
		t.Fatalf("GenerateRecoveryCodes: %v", err)
	}
	if err := testStore.ReplaceRecoveryCodes(t.Context(), user.ID, hashes); err != nil {
		t.Fatalf("ReplaceRecoveryCodes: %v", err)
	}
	svc := newTestService(Config{})

	challenge := loginAPIChallenge(t, svc, user.Username, "password123")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "198.51.100.44:1234"
	rr := httptest.NewRecorder()
	if _, csrfToken, err := svc.LoginAPIWithMFA(rr, req, "", "", challenge, "", plain[0]); err != nil || csrfToken == "" {
		t.Fatalf("recovery login: csrf=%q err=%v", csrfToken, err)
	}
	if sessionCookieFromRecorder(rr) == nil {
		t.Fatal("expected a session cookie after a valid recovery code")
	}
	if got := countUserSessions(t, user.ID); got != 1 {
		t.Fatalf("sessions=%d, want 1", got)
	}

	replayReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	replayReq.RemoteAddr = "198.51.100.45:1234"
	replayRR := httptest.NewRecorder()
	if _, _, err := svc.LoginAPIWithMFA(replayRR, replayReq, "", "", challenge, "", plain[0]); err == nil {
		t.Fatal("replayed recovery code unexpectedly succeeded")
	}
	if sessionCookieFromRecorder(replayRR) != nil {
		t.Fatal("replayed recovery code must not issue another session cookie")
	}
	if got := countUserSessions(t, user.ID); got != 1 {
		t.Fatalf("sessions after recovery replay=%d, want 1", got)
	}
}

func TestLoginAPIWithMFA_RejectsInvalidCodeWithoutSession(t *testing.T) {
	clearAuthTables()
	user := createTestUser("apiinvalidmfa", "apiinvalidmfa@example.com", "password123", domain.RoleUser)
	enableTestTOTP(t, user)
	svc := newTestService(Config{})

	for _, tc := range []struct {
		name         string
		mfaToken     string
		totpCode     string
		recoveryCode string
	}{
		{name: "invalid code with password", totpCode: "not-a-code"},
		{name: "invalid second-step code", mfaToken: "not-a-token", totpCode: "not-a-code"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
			req.RemoteAddr = "198.51.100.46:1234"
			rr := httptest.NewRecorder()
			username, password := user.Username, "password123"
			if tc.mfaToken != "" {
				username, password = "", ""
			}
			if _, _, err := svc.LoginAPIWithMFA(rr, req, username, password, tc.mfaToken, tc.totpCode, tc.recoveryCode); err == nil {
				t.Fatal("invalid MFA code unexpectedly succeeded")
			}
			if sessionCookieFromRecorder(rr) != nil {
				t.Fatal("invalid MFA code must not issue a session cookie")
			}
			if got := countUserSessions(t, user.ID); got != 0 {
				t.Fatalf("sessions=%d, want 0", got)
			}
		})
	}
}

func TestLoginAPIWithMFA_NonTOTPLoginStillSucceeds(t *testing.T) {
	clearAuthTables()
	user := createTestUser("apinototp", "apinototp@example.com", "password123", domain.RoleUser)
	svc := newTestService(Config{})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "198.51.100.47:1234"
	rr := httptest.NewRecorder()
	gotUser, csrfToken, err := svc.LoginAPIWithMFA(rr, req, user.Username, "password123", "", "", "")
	if err != nil {
		t.Fatalf("LoginAPIWithMFA: %v", err)
	}
	if gotUser == nil || gotUser.ID != user.ID || csrfToken == "" {
		t.Fatalf("LoginAPIWithMFA returned user=%+v csrf=%q", gotUser, csrfToken)
	}
	if sessionCookieFromRecorder(rr) == nil {
		t.Fatal("expected a session cookie for a non-TOTP login")
	}
	if got := countUserSessions(t, user.ID); got != 1 {
		t.Fatalf("sessions=%d, want 1", got)
	}
}

func loginAPIChallenge(t *testing.T, svc *Service, username, password string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "198.51.100.48:1234"
	rr := httptest.NewRecorder()
	_, _, err := svc.LoginAPIWithMFA(rr, req, username, password, "", "", "")
	var challenge *MFAChallengeError
	if !errors.As(err, &challenge) || challenge.Token == "" {
		t.Fatalf("LoginAPIWithMFA challenge error = %v", err)
	}
	return challenge.Token
}

func mfaLoginTemplate(t *testing.T) *template.Template {
	t.Helper()
	tmpl, err := template.New("login.html").Parse(`{{define "root_template"}}{{.MFARequired}}|{{.MFAToken}}|{{.Error}}{{end}}`)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	return tmpl
}

func postLoginForm(handler http.Handler, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

func issueMFAChallenge(t *testing.T, handler http.Handler, username, password string) string {
	t.Helper()
	rr := postLoginForm(handler, url.Values{
		"username": {username},
		"password": {password},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("challenge status=%d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	required, token, _ := parseMFAChallengeBody(t, rr.Body.String())
	if !required || token == "" {
		t.Fatalf("MFARequired=%v token=%q, want challenge", required, token)
	}
	return token
}

func parseMFAChallengeBody(t *testing.T, body string) (required bool, token, message string) {
	t.Helper()
	parts := strings.SplitN(body, "|", 3)
	if len(parts) != 3 {
		t.Fatalf("unexpected login body %q", body)
	}
	required, err := strconv.ParseBool(parts[0])
	if err != nil {
		t.Fatalf("parse MFARequired from %q: %v", parts[0], err)
	}
	return required, parts[1], parts[2]
}

func sessionCookieFromRecorder(rr *httptest.ResponseRecorder) *http.Cookie {
	for _, cookie := range rr.Result().Cookies() {
		if cookie.Name == sessionCookieName || cookie.Name == hostOnlySessionCookieName || cookie.Name == sharedDomainSessionCookieName {
			if cookie.Value != "" {
				return cookie
			}
		}
	}
	return nil
}

func countUserSessions(t *testing.T, userID int) int {
	t.Helper()
	var count int
	if err := testStore.DB.QueryRow("SELECT count(*) FROM sessions WHERE user_id = $1", userID).Scan(&count); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	return count
}

func enableTestTOTP(t *testing.T, user *db.User) string {
	t.Helper()
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	if err := testStore.SetUserTOTP(t.Context(), user.ID, secret, true); err != nil {
		t.Fatalf("SetUserTOTP: %v", err)
	}
	return secret
}
