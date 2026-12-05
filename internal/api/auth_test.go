package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/db/dbtest"
	"github.com/kyambuthia/sokomoko/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

type mockAPIAuth struct {
	stubAuthService
	loginFn    func(context.Context, http.ResponseWriter, *http.Request, string, string, string, []string) (*db.User, string, int, string, string)
	mfaLoginFn func(context.Context, http.ResponseWriter, *http.Request, string, string, string, string, string) (*db.User, string, error)
	signupFn   func(context.Context, http.ResponseWriter, *http.Request, string, string, string) (*db.User, string, int, string, string)
	logoutFn   func(context.Context, http.ResponseWriter, *http.Request)
}

func (m *mockAPIAuth) LoginAPI(ctx context.Context, w http.ResponseWriter, r *http.Request, u, p, scope string, roles []string) (*db.User, string, int, string, string) {
	return m.loginFn(ctx, w, r, u, p, scope, roles)
}
func (m *mockAPIAuth) LoginAPIWithMFA(w http.ResponseWriter, r *http.Request, u, p, mfaToken, totpCode, recoveryCode string) (*db.User, string, error) {
	if m.mfaLoginFn != nil {
		return m.mfaLoginFn(r.Context(), w, r, u, p, mfaToken, totpCode, recoveryCode)
	}
	scope, roles := loginScopeForHost(r)
	user, csrfToken, status, errCode, errMsg := m.loginFn(r.Context(), w, r, u, p, scope, roles)
	if errCode != "" {
		return nil, "", &auth.LoginAPIError{Status: status, Code: errCode, Message: errMsg}
	}
	return user, csrfToken, nil
}
func (m *mockAPIAuth) SignUpAPI(ctx context.Context, w http.ResponseWriter, r *http.Request, u, e, p string) (*db.User, string, int, string, string) {
	return m.signupFn(ctx, w, r, u, e, p)
}
func (m *mockAPIAuth) LogoutAPI(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if m.logoutFn != nil {
		m.logoutFn(ctx, w, r)
	}
}

func TestAPIAuth_LoginEnforcesTOTP(t *testing.T) {
	env := newAPIMFAEnv(t)
	user, secret := env.createMFAUser(t, "apimfa", "apimfa@example.com", "password123")

	rec := env.postLogin(t, map[string]string{
		"username": user.Username,
		"password": "password123",
	})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("password-only login status=%d body=%s, want 401", rec.Code, rec.Body.String())
	}
	var challenge struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		MFAToken string `json:"mfa_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &challenge); err != nil {
		t.Fatalf("decode challenge: %v; body=%s", err, rec.Body.String())
	}
	if challenge.Error.Code != "mfa_required" ||
		challenge.Error.Message != "Multi-factor authentication code required" ||
		challenge.MFAToken == "" {
		t.Fatalf("unexpected MFA challenge: %+v", challenge)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("password-only login must not set a session cookie before MFA")
	}
	if got := env.sessionCount(t, user.ID); got != 0 {
		t.Fatalf("sessions=%d, want 0 before MFA", got)
	}

	code, err := auth.GenerateTOTPCode(secret, time.Now())
	if err != nil {
		t.Fatalf("GenerateTOTPCode: %v", err)
	}
	second := env.postLogin(t, map[string]string{
		"mfa_token": challenge.MFAToken,
		"totp_code": code,
	})
	if second.Code != http.StatusOK || !strings.Contains(second.Body.String(), "csrf_token") {
		t.Fatalf("TOTP login status=%d body=%s, want 200 with CSRF token", second.Code, second.Body.String())
	}
	if len(second.Result().Cookies()) == 0 {
		t.Fatal("TOTP login must set a session cookie")
	}
	if got := env.sessionCount(t, user.ID); got != 1 {
		t.Fatalf("sessions=%d, want 1 after TOTP", got)
	}
}

func TestAPIAuth_LoginAcceptsRecoveryCodeOnce(t *testing.T) {
	env := newAPIMFAEnv(t)
	user, _ := env.createMFAUser(t, "apirecovery", "apirecovery@example.com", "password123")
	plain, hashes, err := auth.GenerateRecoveryCodes(1)
	if err != nil {
		t.Fatalf("GenerateRecoveryCodes: %v", err)
	}
	if err := env.store.ReplaceRecoveryCodes(t.Context(), user.ID, hashes); err != nil {
		t.Fatalf("ReplaceRecoveryCodes: %v", err)
	}

	rec := env.postLogin(t, map[string]string{
		"username": user.Username,
		"password": "password123",
	})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("password-only login status=%d body=%s, want 401", rec.Code, rec.Body.String())
	}
	var challenge struct {
		MFAToken string `json:"mfa_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &challenge); err != nil || challenge.MFAToken == "" {
		t.Fatalf("decode challenge token: %v; body=%s", err, rec.Body.String())
	}

	body := map[string]string{"mfa_token": challenge.MFAToken, "recovery_code": plain[0]}
	second := env.postLogin(t, body)
	if second.Code != http.StatusOK {
		t.Fatalf("recovery login status=%d body=%s, want 200", second.Code, second.Body.String())
	}
	if len(second.Result().Cookies()) == 0 {
		t.Fatal("recovery login must set a session cookie")
	}
	if got := env.sessionCount(t, user.ID); got != 1 {
		t.Fatalf("sessions=%d, want 1 after recovery code", got)
	}

	replay := env.postLogin(t, body)
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("recovery replay status=%d body=%s, want 401", replay.Code, replay.Body.String())
	}
	if len(replay.Result().Cookies()) != 0 {
		t.Fatal("recovery replay must not set a session cookie")
	}
	if got := env.sessionCount(t, user.ID); got != 1 {
		t.Fatalf("sessions after recovery replay=%d, want 1", got)
	}
}

type apiMFAEnv struct {
	store *db.Store
	mux   *http.ServeMux
	auth  *auth.Service
}

func newAPIMFAEnv(t *testing.T) *apiMFAEnv {
	t.Helper()
	store, err := db.OpenStore(dbtest.DSN(t))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.ApplySchema(); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	svc := auth.NewService(store, auth.Config{})
	mux := http.NewServeMux()
	Register(app.New(app.Dependencies{Auth: svc}), mux)
	return &apiMFAEnv{store: store, mux: mux, auth: svc}
}

func (e *apiMFAEnv) createMFAUser(t *testing.T, username, email, password string) (*db.User, string) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	id, err := e.store.CreateUser(t.Context(), db.User{
		Username:     username,
		Email:        email,
		PasswordHash: string(hash),
		Role:         domain.RoleUser,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	user, err := e.store.GetUserByID(t.Context(), int(id))
	if err != nil || user == nil {
		t.Fatalf("get user: %v", err)
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	if err := e.store.SetUserTOTP(t.Context(), user.ID, secret, true); err != nil {
		t.Fatalf("SetUserTOTP: %v", err)
	}
	return user, secret
}

func (e *apiMFAEnv) postLogin(t *testing.T, body map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal login body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, apiPrefix+"/auth/login", strings.NewReader(string(payload)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *apiMFAEnv) sessionCount(t *testing.T, userID int) int {
	t.Helper()
	var count int
	if err := e.store.DB.QueryRow("SELECT count(*) FROM sessions WHERE user_id = $1", userID).Scan(&count); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	return count
}

func TestAPIAuth_LoginSignupLogout(t *testing.T) {
	ma := &mockAPIAuth{
		loginFn: func(_ context.Context, _ http.ResponseWriter, _ *http.Request, u, p, scope string, roles []string) (*db.User, string, int, string, string) {
			if scope != "login:workspace" || len(roles) != 2 {
				t.Fatalf("unexpected scope=%q roles=%v", scope, roles)
			}
			return &db.User{ID: 7, Username: u, Email: "a@b.c", Role: domain.RoleAdmin}, "csrf-123", http.StatusOK, "", ""
		},
		signupFn: func(_ context.Context, _ http.ResponseWriter, _ *http.Request, u, e, p string) (*db.User, string, int, string, string) {
			return &db.User{ID: 8, Username: u, Email: e, Role: domain.RoleUser}, "signup-csrf-456", http.StatusCreated, "", ""
		},
	}
	mux := http.NewServeMux()
	Register(app.New(app.Dependencies{Auth: ma}), mux)

	loginReq := httptest.NewRequest(http.MethodPost, apiPrefix+"/auth/login", strings.NewReader(`{"username":"qaadmin","password":"secret"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Host = "admin.localhost:6969"
	loginRec := httptest.NewRecorder()
	mux.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK || !strings.Contains(loginRec.Body.String(), "csrf-123") {
		t.Fatalf("login status=%d body=%s", loginRec.Code, loginRec.Body.String())
	}

	signupReq := httptest.NewRequest(http.MethodPost, apiPrefix+"/auth/signup", strings.NewReader(`{"username":"newbuyer","email":"n@b.c","password":"LongPassword123"}`))
	signupReq.Header.Set("Content-Type", "application/json")
	signupRec := httptest.NewRecorder()
	mux.ServeHTTP(signupRec, signupReq)
	if signupRec.Code != http.StatusCreated || !strings.Contains(signupRec.Body.String(), "signup-csrf-456") {
		t.Fatalf("signup status=%d body=%s", signupRec.Code, signupRec.Body.String())
	}

	demoMux := http.NewServeMux()
	Register(app.New(app.Dependencies{Auth: ma, DemoMode: true}), demoMux)
	demoSignup := httptest.NewRequest(http.MethodPost, apiPrefix+"/auth/signup", strings.NewReader(`{"username":"x","email":"x@y.z","password":"LongPassword123"}`))
	demoSignup.Header.Set("Content-Type", "application/json")
	demoRec := httptest.NewRecorder()
	demoMux.ServeHTTP(demoRec, demoSignup)
	if demoRec.Code != http.StatusForbidden {
		t.Fatalf("demo signup status=%d, want 403", demoRec.Code)
	}
}
