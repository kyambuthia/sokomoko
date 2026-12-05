package auth

import (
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
