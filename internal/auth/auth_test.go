package auth

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/db/dbtest"
	"golang.org/x/crypto/bcrypt"
)

var testStore *db.Store

func newTestService(cfg Config) *Service {
	return NewService(testStore, cfg)
}

func TestMain(m *testing.M) {
	dsn, cleanup, ok := dbtest.MainDSN()
	if !ok {
		fmt.Println("skipping auth tests: " + dbtest.EnvDatabaseURL + " is not set")
		os.Exit(0)
	}
	var err error
	testStore, err = db.OpenStore(dsn)
	if err != nil {
		panic(err)
	}
	if err := testStore.ApplySchema(); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = testStore.Close()
	cleanup()
	os.Exit(code)
}

func clearUsersTable() {
	_, err := testStore.DB.Exec("DELETE FROM users")
	if err != nil {
		panic(err)
	}
}

func clearAuthTables() {
	if _, err := testStore.DB.Exec("DELETE FROM password_reset_tokens"); err != nil {
		panic(err)
	}
	if _, err := testStore.DB.Exec("DELETE FROM sessions"); err != nil {
		panic(err)
	}
	clearUsersTable()
}

func createTestUser(username, email, password, role string) *db.User {
	user := db.User{
		Username: username,
		Email:    email,
		Role:     role,
	}

	hashedPassword, _ := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	user.PasswordHash = string(hashedPassword)

	id, err := testStore.CreateUser(context.Background(), user)
	if err != nil {
		panic(err)
	}
	user.ID = int(id)
	return &user
}

func TestSignUp(t *testing.T) {
	clearUsersTable()

	tmpl := template.New("signup.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}Sign Up Page{{end}}"))

	// Test successful signup
	data := url.Values{}
	data.Set("username", "testuser1")
	data.Set("email", "test1@example.com")
	data.Set("password", "password123")
	req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	newTestService(Config{}).SignUp(tmpl).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusFound {
		t.Errorf("handler returned wrong status code: got %v want %v", status, http.StatusFound)
	}
	if location := rr.Header().Get("Location"); location != "/login?registered=1" {
		t.Errorf("handler returned wrong redirect location: got %v want %v", location, "/login?registered=1")
	}

	user, err := testStore.GetUserByUsername(t.Context(), "testuser1")
	if err != nil || user == nil {
		t.Fatalf("User not found after signup: %v", err)
	}

	// Test signup with existing username
	data.Set("email", "test_new@example.com") // Change email to avoid email unique constraint
	req = httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr = httptest.NewRecorder()

	newTestService(Config{}).SignUp(tmpl).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusConflict {
		t.Errorf("handler returned wrong status code for existing user: got %v want %v", status, http.StatusConflict)
	}

	// Test signup with missing fields
	data = url.Values{}
	data.Set("username", "testuser3")
	data.Set("password", "password123") // Missing email
	req = httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr = httptest.NewRecorder()

	newTestService(Config{}).SignUp(tmpl).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusBadRequest {
		t.Errorf("handler returned wrong status code for missing fields: got %v want %v", status, http.StatusBadRequest)
	}
}

func TestSignUp_PreservesSafeNextAfterRegistration(t *testing.T) {
	clearUsersTable()

	tmpl := template.New("signup.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}Sign Up Page{{end}}"))

	t.Run("safe next", func(t *testing.T) {
		data := url.Values{}
		data.Set("username", "testusernext")
		data.Set("email", "testusernext@example.com")
		data.Set("password", "password123")
		data.Set("next", "/cart?from=signup")
		req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(data.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rr := httptest.NewRecorder()

		newTestService(Config{}).SignUp(tmpl).ServeHTTP(rr, req)

		if location := rr.Header().Get("Location"); location != "/login?registered=1&next=%2Fcart%3Ffrom%3Dsignup" {
			t.Fatalf("location = %q, want registered login with next", location)
		}
	})

	t.Run("unsafe next is dropped", func(t *testing.T) {
		data := url.Values{}
		data.Set("username", "testuserunsafe")
		data.Set("email", "testuserunsafe@example.com")
		data.Set("password", "password123")
		data.Set("next", "//evil.example/steal")
		req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(data.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rr := httptest.NewRecorder()

		newTestService(Config{}).SignUp(tmpl).ServeHTTP(rr, req)

		if location := rr.Header().Get("Location"); location != "/login?registered=1" {
			t.Fatalf("location = %q, want registered login without next", location)
		}
	})
}

func TestSignUp_InvalidUsername(t *testing.T) {
	clearUsersTable()

	tmpl := template.New("signup.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}Sign Up Page{{end}}"))

	data := url.Values{}
	data.Set("username", "x")
	data.Set("email", "valid@example.com")
	data.Set("password", "password123")
	req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	newTestService(Config{}).SignUp(tmpl).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d", status, http.StatusBadRequest)
	}
}

func TestSignUp_InvalidEmail(t *testing.T) {
	clearUsersTable()

	tmpl := template.New("signup.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}Sign Up Page{{end}}"))

	data := url.Values{}
	data.Set("username", "valid_user")
	data.Set("email", "invalid-email")
	data.Set("password", "password123")
	req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	newTestService(Config{}).SignUp(tmpl).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d", status, http.StatusBadRequest)
	}
}

func TestLogin(t *testing.T) {
	clearAuthTables()
	createTestUser("loginuser", "login@example.com", "loginpass", "user")

	tmpl := template.New("login.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}Login Page{{end}}"))

	// Test successful login
	data := url.Values{}
	data.Set("username", "loginuser")
	data.Set("password", "loginpass")
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	newTestService(Config{}).Login(tmpl).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusFound {
		t.Errorf("handler returned wrong status code: got %v want %v", status, http.StatusFound)
	}
	if location := rr.Header().Get("Location"); location != "/" {
		t.Errorf("handler returned wrong redirect location: got %v want %v", location, "/")
	}
	cookie := rr.Result().Cookies()[0]
	if cookie.Name != "session_token" || cookie.Value == "" {
		t.Error("Session cookie not set or empty")
	}

	// Test login with incorrect password
	data.Set("password", "wrongpass")
	req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr = httptest.NewRecorder()

	newTestService(Config{}).Login(tmpl).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusUnauthorized {
		t.Errorf("handler returned wrong status code for incorrect password: got %v want %v", status, http.StatusUnauthorized)
	}

	// Test login with non-existent user
	data.Set("username", "nonexistentuser")
	data.Set("password", "anypass")
	req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr = httptest.NewRecorder()

	newTestService(Config{}).Login(tmpl).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusUnauthorized {
		t.Errorf("handler returned wrong status code for non-existent user: got %v want %v", status, http.StatusUnauthorized)
	}
}

func TestLogin_AbuseThrottlePerIPAndIdentifier(t *testing.T) {
	clearAuthTables()
	createTestUser("throttle_user", "throttle_user@example.com", "correctpass", "user")

	tmpl := template.New("login.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}{{.Error}}{{end}}"))

	svc := newTestService(Config{
		AuthAbuseMaxFailures: 2,
		AuthAbuseBackoffBase: time.Second,
		AuthAbuseBackoffMax:  8 * time.Second,
	})

	data := url.Values{}
	data.Set("username", "throttle_user")
	data.Set("password", "wrongpass")

	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "198.51.100.9:1234"
	rr := httptest.NewRecorder()
	svc.Login(tmpl).ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("first failure status=%d want=%d", rr.Code, http.StatusUnauthorized)
	}

	req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "198.51.100.9:1234"
	rr = httptest.NewRecorder()
	svc.Login(tmpl).ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("second failure status=%d want=%d", rr.Code, http.StatusUnauthorized)
	}

	req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "198.51.100.9:1234"
	rr = httptest.NewRecorder()
	svc.Login(tmpl).ServeHTTP(rr, req)
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("locked status=%d want=%d", rr.Code, http.StatusTooManyRequests)
	}
	if strings.TrimSpace(rr.Header().Get("Retry-After")) == "" {
		t.Fatal("expected Retry-After header while throttled")
	}

	data.Set("password", "correctpass")
	req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "198.51.100.10:1234"
	rr = httptest.NewRecorder()
	svc.Login(tmpl).ServeHTTP(rr, req)
	if rr.Code != http.StatusFound {
		t.Fatalf("different IP should not be throttled: status=%d want=%d", rr.Code, http.StatusFound)
	}
}

func TestLogin_ThrottleDisabledByDefault(t *testing.T) {
	clearAuthTables()
	createTestUser("default_user", "default_user@example.com", "correctpass", "user")

	tmpl := template.New("login.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}{{.Error}}{{end}}"))

	svc := newTestService(Config{})
	data := url.Values{}
	data.Set("username", "default_user")
	data.Set("password", "wrongpass")

	for i := 0; i < 4; i++ {
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(data.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "203.0.113.22:1234"
		rr := httptest.NewRecorder()
		svc.Login(tmpl).ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status=%d want=%d", i+1, rr.Code, http.StatusUnauthorized)
		}
	}
}

func TestValidAdminSetupToken_LengthMismatchReturnsFalse(t *testing.T) {
	svc := newTestService(Config{AdminSetupToken: "expected-token"})
	req := httptest.NewRequest(http.MethodGet, "/admin/setup", nil)
	req.Header.Set("X-Admin-Setup-Token", "short")

	if svc.validAdminSetupToken(req) {
		t.Fatal("expected length-mismatched token to be rejected")
	}
}

func TestPasswordResetRequest_SendsEmailWithConfiguredBaseURL(t *testing.T) {
	clearUsersTable()
	user := createTestUser("reset_email_user", "reset_email_user@example.com", "resetpass123", "user")

	var sentTo string
	var sentLink string
	sendDone := make(chan struct{}, 1)
	svc := newTestService(Config{
		Environment:          "development",
		PasswordResetBaseURL: "https://shop.example.com",
		PasswordResetEmailSender: func(ctx context.Context, recipientEmail string, resetLink string) error {
			sentTo = recipientEmail
			sentLink = resetLink
			sendDone <- struct{}{}
			return nil
		},
	})

	tmpl := template.New("password_reset_request.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}{{.Message}}|{{.Error}}|{{.ResetLink}}{{end}}"))

	data := url.Values{}
	data.Set("identifier", user.Email)
	req := httptest.NewRequest(http.MethodPost, "/password-reset/request", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	svc.PasswordResetRequest(tmpl, []string{"user"}, "Reset Password", "helper").ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d", rr.Code, http.StatusOK)
	}

	select {
	case <-sendDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reset email dispatch")
	}
	if sentTo != user.Email {
		t.Fatalf("sentTo=%q want=%q", sentTo, user.Email)
	}
	if !strings.HasPrefix(sentLink, "https://shop.example.com/password-reset/confirm?token=") {
		t.Fatalf("unexpected reset link: %q", sentLink)
	}
	if !strings.Contains(rr.Body.String(), sentLink) {
		t.Fatal("expected reset link to be rendered in development mode")
	}

	parsedLink, err := url.Parse(sentLink)
	if err != nil {
		t.Fatalf("parse sent reset link: %v", err)
	}
	token := parsedLink.Query().Get("token")
	if token == "" {
		t.Fatal("expected reset token in sent link")
	}
	resetToken, err := testStore.GetValidPasswordResetToken(t.Context(), token)
	if err != nil {
		t.Fatalf("get reset token from db: %v", err)
	}
	if resetToken == nil || resetToken.UserID != user.ID {
		t.Fatal("expected valid reset token for requesting user")
	}
}

func TestPasswordResetRequest_ProductionDoesNotExposeLinkWhenEmailFails(t *testing.T) {
	clearAuthTables()
	user := createTestUser("reset_prod_user", "reset_prod_user@example.com", "resetpass123", "user")

	sendDone := make(chan struct{}, 1)
	svc := newTestService(Config{
		Environment:          "production",
		PasswordResetBaseURL: "https://shop.example.com",
		PasswordResetEmailSender: func(ctx context.Context, recipientEmail string, resetLink string) error {
			sendDone <- struct{}{}
			return errors.New("smtp unavailable")
		},
	})

	tmpl := template.New("password_reset_request.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}{{.Message}}|{{.Error}}|{{.ResetLink}}{{end}}"))

	data := url.Values{}
	data.Set("identifier", user.Email)
	req := httptest.NewRequest(http.MethodPost, "/password-reset/request", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	svc.PasswordResetRequest(tmpl, []string{"user"}, "Reset Password", "helper").ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d", rr.Code, http.StatusOK)
	}
	select {
	case <-sendDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reset email dispatch")
	}
	if strings.Contains(rr.Body.String(), "/password-reset/confirm?token=") {
		t.Fatal("expected reset link not to be exposed in production mode")
	}
}

func TestPasswordResetRequest_AbuseThrottle(t *testing.T) {
	clearAuthTables()

	svc := newTestService(Config{
		AuthAbuseMaxFailures: 2,
		AuthAbuseBackoffBase: time.Second,
		AuthAbuseBackoffMax:  4 * time.Second,
	})

	tmpl := template.New("password_reset_request.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}{{.Error}}{{end}}"))

	data := url.Values{}
	data.Set("identifier", "unknown-user")

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/password-reset/request", strings.NewReader(data.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "198.51.100.11:1234"
		rr := httptest.NewRecorder()
		svc.PasswordResetRequest(tmpl, []string{"user"}, "Reset", "helper").ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("attempt %d status=%d want=%d", i+1, rr.Code, http.StatusOK)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/password-reset/request", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "198.51.100.11:1234"
	rr := httptest.NewRecorder()
	svc.PasswordResetRequest(tmpl, []string{"user"}, "Reset", "helper").ServeHTTP(rr, req)
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("locked status=%d want=%d", rr.Code, http.StatusTooManyRequests)
	}
}

func TestPasswordResetConfirm_AbuseThrottle(t *testing.T) {
	clearAuthTables()

	svc := newTestService(Config{
		AuthAbuseMaxFailures: 2,
		AuthAbuseBackoffBase: time.Second,
		AuthAbuseBackoffMax:  4 * time.Second,
	})

	tmpl := template.New("password_reset_confirm.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}{{.Error}}{{end}}"))

	data := url.Values{}
	data.Set("token", "invalid-token")
	data.Set("password", "newpassword123")
	data.Set("confirm_password", "newpassword123")

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/password-reset/confirm", strings.NewReader(data.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "198.51.100.12:1234"
		rr := httptest.NewRecorder()
		svc.PasswordResetConfirm(tmpl, []string{"user"}, "Confirm", "helper", "/login").ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("attempt %d status=%d want=%d", i+1, rr.Code, http.StatusOK)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/password-reset/confirm", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "198.51.100.12:1234"
	rr := httptest.NewRecorder()
	svc.PasswordResetConfirm(tmpl, []string{"user"}, "Confirm", "helper", "/login").ServeHTTP(rr, req)
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("locked status=%d want=%d", rr.Code, http.StatusTooManyRequests)
	}
}

func TestStaffSignUp_InvalidEmail(t *testing.T) {
	clearUsersTable()

	tmpl := template.New("staff_signup.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}Staff Signup{{end}}"))

	data := url.Values{}
	data.Set("username", "staff_user")
	data.Set("email", "bad-email")
	data.Set("password", "password123")
	req := httptest.NewRequest(http.MethodPost, "/staff/signup", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	newTestService(Config{}).StaffSignUp(tmpl).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d", status, http.StatusBadRequest)
	}
}

func TestLogin_SetsConfiguredSessionCookieDomain(t *testing.T) {
	clearUsersTable()
	createTestUser("domainuser", "domain@example.com", "domainpass", "user")

	tmpl := template.New("login.html")
	template.Must(tmpl.Parse("{{define \"root_template\"}}Login Page{{end}}"))
	svc := newTestService(Config{SessionCookieDomain: ".example.com"})

	data := url.Values{}
	data.Set("username", "domainuser")
	data.Set("password", "domainpass")
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	svc.Login(tmpl).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusFound {
		t.Fatalf("handler returned wrong status code: got %v want %v", status, http.StatusFound)
	}
	result := rr.Result()
	defer result.Body.Close()

	var sessionCookie *http.Cookie
	for _, cookie := range result.Cookies() {
		if cookie.Name == "session_token" {
			sessionCookie = cookie
			break
		}
	}
	if sessionCookie == nil {
		t.Fatal("session cookie not set")
	}
	if sessionCookie.Domain != "example.com" {
		t.Fatalf("session cookie domain = %q, want %q", sessionCookie.Domain, "example.com")
	}
}

func TestMapAccountCreationError(t *testing.T) {
	status, _ := mapAccountCreationError(fmt.Errorf("%w: duplicate username", db.ErrUniqueConstraint), "conflict")
	if status != http.StatusConflict {
		t.Fatalf("unique constraint status=%d want=%d", status, http.StatusConflict)
	}

	status, _ = mapAccountCreationError(fmt.Errorf("%w: connection reset", db.ErrTransient), "conflict")
	if status != http.StatusServiceUnavailable {
		t.Fatalf("locked db status=%d want=%d", status, http.StatusServiceUnavailable)
	}

	status, _ = mapAccountCreationError(errors.New("unexpected failure"), "conflict")
	if status != http.StatusInternalServerError {
		t.Fatalf("generic error status=%d want=%d", status, http.StatusInternalServerError)
	}
}

func TestUsernameAndEmailValidationHelpers(t *testing.T) {
	if !isValidUsername("user_name-12") {
		t.Fatal("expected username to be valid")
	}
	if isValidUsername("x") {
		t.Fatal("expected short username to be invalid")
	}
	if !isValidEmail("person@example.com") {
		t.Fatal("expected email to be valid")
	}
	if isValidEmail("person@") {
		t.Fatal("expected malformed email to be invalid")
	}
}

func TestAuthMiddleware(t *testing.T) {
	clearUsersTable()
	user := createTestUser("authuser", "auth@example.com", "authpass", "user")

	var req *http.Request
	var rr *httptest.ResponseRecorder

	// Create a dummy handler to be protected
	protectedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userFromCtx := GetUserFromContext(r.Context())
		if userFromCtx == nil || userFromCtx.ID != user.ID {
			t.Errorf("User not correctly added to context")
		}
		fmt.Fprint(w, "Protected content")
	})

	// Test access with valid session
	sessionToken := "valid_session_token"
	_ = testStore.CreateSession(t.Context(), db.Session{ID: sessionToken, UserID: user.ID, CSRFToken: "csrf", ExpiresAt: time.Now().Add(time.Hour)})
	req = httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.AddCookie(&http.Cookie{Name: "session_token", Value: sessionToken})
	rr = httptest.NewRecorder()

	newTestService(Config{}).AuthMiddleware(protectedHandler).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusOK {
		t.Errorf("handler returned wrong status code for valid session: got %v want %v", status, http.StatusOK)
	}
	if body := rr.Body.String(); body != "Protected content" {
		t.Errorf("handler returned unexpected body: got %v want %v", body, "Protected content")
	}

	// Test access without session
	req = httptest.NewRequest(http.MethodGet, "/protected", nil)
	rr = httptest.NewRecorder()

	newTestService(Config{}).AuthMiddleware(protectedHandler).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusFound {
		t.Errorf("handler returned wrong status code for no session: got %v want %v", status, http.StatusFound)
	}
	if location := rr.Header().Get("Location"); location != "/login?next=%2Fprotected" {
		t.Errorf("handler returned wrong redirect location: got %v want %v", location, "/login?next=%2Fprotected")
	}

	// Test access with expired session
	sessionToken = "expired_session_token"
	_ = testStore.CreateSession(t.Context(), db.Session{ID: sessionToken, UserID: user.ID, CSRFToken: "csrf", ExpiresAt: time.Now().Add(-time.Hour)})
	req = httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.AddCookie(&http.Cookie{Name: "session_token", Value: sessionToken})
	rr = httptest.NewRecorder()

	newTestService(Config{}).AuthMiddleware(protectedHandler).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusFound {
		t.Errorf("handler returned wrong status code for expired session: got %v want %v", status, http.StatusFound)
	}
	if location := rr.Header().Get("Location"); location != "/login?next=%2Fprotected" {
		t.Errorf("handler returned wrong redirect location: got %v want %v", location, "/login?next=%2Fprotected")
	}
}

func TestRequireRole(t *testing.T) {
	clearUsersTable()
	adminUser := createTestUser("adminuser", "admin@example.com", "adminpass", "admin")
	regularUser := createTestUser("regularuser", "regular@example.com", "regularpass", "user")

	var req *http.Request
	var rr *httptest.ResponseRecorder

	// Dummy handler for protected content
	protectedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "Role-protected content")
	})

	// Test admin access to admin-only route
	ctx := context.WithValue(context.Background(), userContextKey, adminUser)
	req = httptest.NewRequest(http.MethodGet, "/admin", nil).WithContext(ctx)
	rr = httptest.NewRecorder()

	RequireRole("admin", protectedHandler).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusOK {
		t.Errorf("handler returned wrong status code for admin user: got %v want %v", status, http.StatusOK)
	}
	if body := rr.Body.String(); body != "Role-protected content" {
		t.Errorf("handler returned unexpected body: got %v want %v", body, "Role-protected content")
	}

	// Test regular user access to admin-only route
	ctx = context.WithValue(context.Background(), userContextKey, regularUser)
	req = httptest.NewRequest(http.MethodGet, "/admin", nil).WithContext(ctx)
	rr = httptest.NewRecorder()

	RequireRole("admin", protectedHandler).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusForbidden {
		t.Errorf("handler returned wrong status code for regular user on admin route: got %v want %v", status, http.StatusForbidden)
	}

	// Test unauthenticated access to admin-only route
	req = httptest.NewRequest(http.MethodGet, "/admin", nil)
	rr = httptest.NewRecorder()

	RequireRole("admin", protectedHandler).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusForbidden {
		t.Errorf("handler returned wrong status code for unauthenticated user on admin route: got %v want %v", status, http.StatusForbidden)
	}
}

func TestSignUpAPI_LoginAPISucceeds(t *testing.T) {
	clearAuthTables()
	svc := newTestService(Config{})

	const (
		username = "apiuser1"
		email    = "apiuser1@example.com"
		password = "correct-horse-battery"
	)
	signupReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/signup", nil)
	signupReq.RemoteAddr = "127.0.0.1:4321"
	signupRR := httptest.NewRecorder()
	signedUser, signupCSRF, status, code, msg := svc.SignUpAPI(t.Context(), signupRR, signupReq, username, email, password)
	if status != http.StatusCreated || code != "" || msg != "" || signedUser == nil || signupCSRF == "" {
		t.Fatalf("SignUpAPI() = (%+v, %q, %d, %q, %q), want 201 with user and csrf", signedUser, signupCSRF, status, code, msg)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "127.0.0.1:4321"
	rr := httptest.NewRecorder()
	user, csrfToken, status, code, msg := svc.LoginAPI(t.Context(), rr, req, username, password, "user_login", nil)
	if status != http.StatusOK || code != "" || msg != "" {
		t.Fatalf("LoginAPI() = (%d, %q, %q), want (200, \"\", \"\")", status, code, msg)
	}
	if user == nil || user.Username != username {
		t.Fatalf("LoginAPI() user = %+v, want username %q", user, username)
	}
	if csrfToken == "" {
		t.Fatal("LoginAPI() returned empty CSRF token")
	}
}
