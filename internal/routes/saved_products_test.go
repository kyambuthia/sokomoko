package routes

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	accountsvc "github.com/kyambuthia/sokomoko/internal/service/account"
	catalogsvc "github.com/kyambuthia/sokomoko/internal/service/catalog"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type savedProductsAccountStub struct {
	app.AccountService

	saved        []accountsvc.SavedProduct
	savedErr     error
	isSaved      bool
	isSavedErr   error
	isSavedCalls int

	saveErr           error
	lastSaveUserID    int
	lastSaveProductID int

	unsaveErr           error
	lastUnsaveUserID    int
	lastUnsaveProductID int
}

func (s *savedProductsAccountStub) OrdersForUserPage(context.Context, int, int, int) ([]accountsvc.Order, int, error) {
	return nil, 0, nil
}

func (s *savedProductsAccountStub) GetProfile(_ context.Context, userID int) (*accountsvc.Profile, error) {
	return &accountsvc.Profile{
		ID:       userID,
		Username: "alice",
		Email:    "alice@example.com",
		Role:     domain.RoleUser,
	}, nil
}

func (s *savedProductsAccountStub) SavedProducts(context.Context, int) ([]accountsvc.SavedProduct, error) {
	return s.saved, s.savedErr
}

func (s *savedProductsAccountStub) SaveProduct(_ context.Context, userID, productID int) error {
	s.lastSaveUserID = userID
	s.lastSaveProductID = productID
	return s.saveErr
}

func (s *savedProductsAccountStub) UnsaveProduct(_ context.Context, userID, productID int) error {
	s.lastUnsaveUserID = userID
	s.lastUnsaveProductID = productID
	return s.unsaveErr
}

func (s *savedProductsAccountStub) IsProductSaved(context.Context, int, int) (bool, error) {
	s.isSavedCalls++
	return s.isSaved, s.isSavedErr
}

type savedProductsAuthStub struct {
	app.AuthService
}

func (savedProductsAuthStub) CSRFToken(*http.Request) string { return "csrf-test" }

func (savedProductsAuthStub) ListAPITokens(context.Context, int) ([]db.APIToken, error) {
	return nil, nil
}

func (savedProductsAuthStub) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth.GetUserFromContext(r.Context()) == nil {
			target := "/login"
			if r.Method == http.MethodGet && r.URL.Path != "/" {
				target += "?next=" + url.QueryEscape(r.URL.RequestURI())
			}
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type savedProductsCatalogStub struct {
	app.CatalogService
	product *catalogsvc.Product
}

func (s *savedProductsCatalogStub) ProductBySlug(context.Context, string) (*catalogsvc.Product, error) {
	return s.product, nil
}

func newSavedProductsTestApp(t *testing.T, account app.AccountService, catalog app.CatalogService) *app.App {
	t.Helper()
	tmpls, err := ui.ParseTemplatesWithDemo(false)
	if err != nil {
		t.Fatalf("ParseTemplatesWithDemo: %v", err)
	}
	return &app.App{
		Account:   account,
		Catalog:   catalog,
		Auth:      savedProductsAuthStub{},
		Templates: tmpls,
	}
}

func savedProductsUserRequest(method, target, next string, userID int) *http.Request {
	var body io.Reader
	if method == http.MethodPost {
		form := url.Values{}
		if next != "" {
			form.Set("next", next)
		}
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if userID > 0 {
		req = req.WithContext(auth.ContextWithUser(req.Context(), &db.User{
			ID:       userID,
			Username: "alice",
			Email:    "alice@example.com",
			Role:     domain.RoleUser,
		}))
	}
	return req
}

func savedProductsTestMux(a *app.App) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/account/saved/{id}", withAuth(a, demoReadOnly(a, "/account", AccountSavedProductAdd(a))))
	mux.Handle("/account/saved/{id}/remove", withAuth(a, demoReadOnly(a, "/account", AccountSavedProductRemove(a))))
	return mux
}

func savedProductsFlash(rec *httptest.ResponseRecorder) Flash {
	req := httptest.NewRequest(http.MethodGet, "/account", nil)
	for _, cookie := range rec.Result().Cookies() {
		req.AddCookie(cookie)
	}
	return popFlash(httptest.NewRecorder(), req)
}

func savedProductsTestProduct() *catalogsvc.Product {
	return &catalogsvc.Product{
		ID:            42,
		Name:          "Desk lamp",
		Slug:          "desk-lamp",
		Price:         1299,
		Currency:      "USD",
		StockQuantity: 3,
		ImageURL:      "/media/product-images/42",
		ImageAlt:      "Desk lamp",
	}
}

func TestProductDetailSavedToggle(t *testing.T) {
	product := savedProductsTestProduct()

	t.Run("guest sees sign-in Save link", func(t *testing.T) {
		account := &savedProductsAccountStub{isSaved: true}
		a := newSavedProductsTestApp(t, account, &savedProductsCatalogStub{product: product})
		rec := httptest.NewRecorder()

		ProductDetail(a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/products/desk-lamp", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("GET /products/desk-lamp code=%d, want 200: %s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `href="/login?next=/products/desk-lamp"`) {
			t.Fatalf("guest Save link missing:\n%s", body)
		}
		if !strings.Contains(body, "Save</a>") {
			t.Fatalf("guest Save label missing:\n%s", body)
		}
		if strings.Contains(body, "aria-pressed") {
			t.Fatalf("guest page must not render pressed saved control:\n%s", body)
		}
		if account.isSavedCalls != 0 {
			t.Fatalf("guest product detail called IsProductSaved %d times; want 0", account.isSavedCalls)
		}
	})

	t.Run("signed-in unsaved product shows Save", func(t *testing.T) {
		account := &savedProductsAccountStub{isSaved: false}
		a := newSavedProductsTestApp(t, account, &savedProductsCatalogStub{product: product})
		rec := httptest.NewRecorder()

		ProductDetail(a).ServeHTTP(rec, savedProductsUserRequest(http.MethodGet, "/products/desk-lamp", "", 7))

		if rec.Code != http.StatusOK {
			t.Fatalf("GET /products/desk-lamp code=%d, want 200: %s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		for _, want := range []string{
			`action="/account/saved/42"`,
			`name="next" value="/products/desk-lamp"`,
			`aria-pressed="false"`,
			"Save</button>",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("signed-in unsaved product missing %q:\n%s", want, body)
			}
		}
		if account.isSavedCalls != 1 {
			t.Fatalf("IsProductSaved calls = %d; want 1", account.isSavedCalls)
		}
	})

	t.Run("signed-in saved product shows Saved", func(t *testing.T) {
		account := &savedProductsAccountStub{isSaved: true}
		a := newSavedProductsTestApp(t, account, &savedProductsCatalogStub{product: product})
		rec := httptest.NewRecorder()

		ProductDetail(a).ServeHTTP(rec, savedProductsUserRequest(http.MethodGet, "/products/desk-lamp", "", 7))

		if rec.Code != http.StatusOK {
			t.Fatalf("GET /products/desk-lamp code=%d, want 200: %s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		for _, want := range []string{
			`action="/account/saved/42/remove"`,
			`name="next" value="/products/desk-lamp"`,
			`aria-pressed="true"`,
			"Saved</button>",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("signed-in saved product missing %q:\n%s", want, body)
			}
		}
	})

	t.Run("saved lookup errors do not break the page", func(t *testing.T) {
		account := &savedProductsAccountStub{isSavedErr: errors.New("lookup failed")}
		a := newSavedProductsTestApp(t, account, &savedProductsCatalogStub{product: product})
		rec := httptest.NewRecorder()

		ProductDetail(a).ServeHTTP(rec, savedProductsUserRequest(http.MethodGet, "/products/desk-lamp", "", 7))

		if rec.Code != http.StatusOK {
			t.Fatalf("GET /products/desk-lamp code=%d, want 200: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `aria-pressed="false"`) {
			t.Fatalf("failed saved lookup should fall back to Save:\n%s", rec.Body.String())
		}
	})
}

func TestSafeSavedRedirectTarget(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{name: "product path", raw: "/products/desk-lamp", want: "/products/desk-lamp"},
		{name: "trimmed product path", raw: "  /products/desk-lamp  ", want: "/products/desk-lamp"},
		{name: "account anchor", raw: "/account#saved", want: "/account#saved"},
		{name: "empty", raw: "", want: "/account#saved"},
		{name: "protocol relative", raw: "//evil.example/products", want: "/account#saved"},
		{name: "backslash", raw: "/\\evil.example/products", want: "/account#saved"},
		{name: "absolute URL", raw: "https://evil.example/products", want: "/account#saved"},
		{name: "relative path", raw: "products/desk-lamp", want: "/account#saved"},
		{name: "carriage return", raw: "/products\r\nLocation: https://evil.example", want: "/account#saved"},
		{name: "newline", raw: "/products\n", want: "/account#saved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := safeSavedRedirectTarget(tc.raw); got != tc.want {
				t.Fatalf("safeSavedRedirectTarget(%q) = %q; want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestAccountSavedProductHandlers(t *testing.T) {
	t.Run("only POST is allowed", func(t *testing.T) {
		account := &savedProductsAccountStub{}
		a := newSavedProductsTestApp(t, account, nil)
		mux := savedProductsTestMux(a)

		for _, target := range []string{"/account/saved/42", "/account/saved/42/remove"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, savedProductsUserRequest(http.MethodGet, target, "", 7))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("GET %s code=%d, want 405", target, rec.Code)
			}
			if allow := rec.Header().Get("Allow"); allow != http.MethodPost {
				t.Fatalf("GET %s Allow=%q, want POST", target, allow)
			}
		}
		if account.lastSaveProductID != 0 || account.lastUnsaveProductID != 0 {
			t.Fatalf("GET request mutated saved products")
		}
	})

	t.Run("invalid product IDs return 404", func(t *testing.T) {
		account := &savedProductsAccountStub{}
		a := newSavedProductsTestApp(t, account, nil)
		mux := savedProductsTestMux(a)

		for _, id := range []string{"abc", "0", "-2"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, savedProductsUserRequest(http.MethodPost, "/account/saved/"+id, "", 7))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("POST /account/saved/%s code=%d, want 404", id, rec.Code)
			}
		}
		if account.lastSaveProductID != 0 || account.lastUnsaveProductID != 0 {
			t.Fatalf("invalid ID reached the account service")
		}
	})

	t.Run("missing products return 404", func(t *testing.T) {
		account := &savedProductsAccountStub{
			saveErr:   accountsvc.ErrProductNotFound,
			unsaveErr: accountsvc.ErrProductNotFound,
		}
		a := newSavedProductsTestApp(t, account, nil)
		mux := savedProductsTestMux(a)

		for _, target := range []string{"/account/saved/42", "/account/saved/42/remove"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, savedProductsUserRequest(http.MethodPost, target, "/products/desk-lamp", 7))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("POST %s code=%d, want 404", target, rec.Code)
			}
		}
	})

	t.Run("safe next redirects and flashes", func(t *testing.T) {
		account := &savedProductsAccountStub{}
		a := newSavedProductsTestApp(t, account, nil)
		mux := savedProductsTestMux(a)

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, savedProductsUserRequest(http.MethodPost, "/account/saved/42", "/products/desk-lamp", 7))
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/products/desk-lamp" {
			t.Fatalf("save redirect code=%d location=%q, want 302 /products/desk-lamp", rec.Code, rec.Header().Get("Location"))
		}
		if account.lastSaveUserID != 7 || account.lastSaveProductID != 42 {
			t.Fatalf("SaveProduct called with user=%d product=%d; want 7, 42", account.lastSaveUserID, account.lastSaveProductID)
		}
		if flash := savedProductsFlash(rec); flash.Kind != "success" || flash.Message != "Saved to your list" {
			t.Fatalf("save flash = %+v; want success Saved to your list", flash)
		}

		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, savedProductsUserRequest(http.MethodPost, "/account/saved/42/remove", "/products/desk-lamp", 7))
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/products/desk-lamp" {
			t.Fatalf("remove redirect code=%d location=%q, want 302 /products/desk-lamp", rec.Code, rec.Header().Get("Location"))
		}
		if account.lastUnsaveUserID != 7 || account.lastUnsaveProductID != 42 {
			t.Fatalf("UnsaveProduct called with user=%d product=%d; want 7, 42", account.lastUnsaveUserID, account.lastUnsaveProductID)
		}
		if flash := savedProductsFlash(rec); flash.Kind != "success" || flash.Message != "Removed from saved items" {
			t.Fatalf("remove flash = %+v; want success Removed from saved items", flash)
		}
	})

	t.Run("unsafe next redirects to saved section", func(t *testing.T) {
		account := &savedProductsAccountStub{}
		a := newSavedProductsTestApp(t, account, nil)
		mux := savedProductsTestMux(a)

		for _, next := range []string{"//evil.example/products", `/\evil.example/products`, "https://evil.example/products", "/products\r\nLocation: https://evil.example"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, savedProductsUserRequest(http.MethodPost, "/account/saved/42", next, 7))
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account#saved" {
				t.Fatalf("unsafe next %q redirect code=%d location=%q, want 302 /account#saved", next, rec.Code, rec.Header().Get("Location"))
			}
		}
	})

	t.Run("unauthenticated requests redirect to login", func(t *testing.T) {
		account := &savedProductsAccountStub{}
		a := newSavedProductsTestApp(t, account, nil)
		mux := savedProductsTestMux(a)

		for _, target := range []string{"/account/saved/42", "/account/saved/42/remove"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, savedProductsUserRequest(http.MethodPost, target, "/products/desk-lamp", 0))
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
				t.Fatalf("unauthenticated POST %s code=%d location=%q, want 302 /login", target, rec.Code, rec.Header().Get("Location"))
			}
		}
		if account.lastSaveProductID != 0 || account.lastUnsaveProductID != 0 {
			t.Fatalf("unauthenticated request reached the account service")
		}
	})
}

func TestAccountPageRendersSavedProducts(t *testing.T) {
	previousCurrency := ui.Currency()
	ui.SetCurrency("USD")
	t.Cleanup(func() { ui.SetCurrency(previousCurrency) })

	account := &savedProductsAccountStub{
		saved: []accountsvc.SavedProduct{
			{
				ID:            42,
				Name:          "Woven Basket",
				Slug:          "woven-basket",
				Price:         12500,
				Currency:      "USD",
				StockQuantity: 2,
				InStock:       true,
				ImageURL:      "/media/product-images/42",
				ImageAlt:      "Woven basket",
			},
		},
	}
	a := newSavedProductsTestApp(t, account, nil)
	rec := httptest.NewRecorder()

	Account(a).ServeHTTP(rec, savedProductsUserRequest(http.MethodGet, "/account", "", 7))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /account code=%d, want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`id="saved"`,
		`id="saved-title"`,
		"Woven Basket",
		`href="/products/woven-basket"`,
		"$125.00",
		"2 in stock",
		`action="/cart/add"`,
		`action="/account/saved/42/remove"`,
		`name="next" value="/account#saved"`,
		"Remove</button>",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("GET /account missing %q:\n%s", want, body)
		}
	}
}
