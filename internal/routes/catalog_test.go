package routes

import (
	"context"
	"html/template"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	catalogsvc "github.com/kyambuthia/sokomoko/internal/service/catalog"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type stubRoutesCatalog struct {
	app.CatalogService
	searchPageFn         func(context.Context, string, string, int, int) ([]catalogsvc.Product, int, error)
	searchFilteredPageFn func(context.Context, catalogsvc.Filter, int, int) ([]catalogsvc.Product, int, error)
	productBySlugFn      func(context.Context, string) (*catalogsvc.Product, error)
}

func (s *stubRoutesCatalog) SearchPage(ctx context.Context, query, category string, page, limit int) ([]catalogsvc.Product, int, error) {
	if s.searchPageFn != nil {
		return s.searchPageFn(ctx, query, category, page, limit)
	}
	return nil, 0, nil
}

func (s *stubRoutesCatalog) SearchFilteredPage(ctx context.Context, filter catalogsvc.Filter, page, limit int) ([]catalogsvc.Product, int, error) {
	if s.searchFilteredPageFn != nil {
		return s.searchFilteredPageFn(ctx, filter, page, limit)
	}
	return s.SearchPage(ctx, filter.Query, filter.Category, page, limit)
}

func (s *stubRoutesCatalog) ProductBySlug(ctx context.Context, slug string) (*catalogsvc.Product, error) {
	if s.productBySlugFn != nil {
		return s.productBySlugFn(ctx, slug)
	}
	return nil, nil
}

type stubSearchAuth struct {
	app.AuthService
}

func (s *stubSearchAuth) CSRFToken(*http.Request) string { return "csrf-test" }

func TestSearch_SanitizesNULAndInvalidUTF8(t *testing.T) {
	searchTmpl := template.Must(template.New("root_template").Parse("q={{.Query}} cat={{.Category}}"))

	for _, tc := range []struct {
		name     string
		rawURL   string
		wantCall bool
		wantQ    string
		wantCat  string
	}{
		{name: "nul only", rawURL: "/search?q=%00", wantCall: false},
		{name: "invalid utf8 ff", rawURL: "/search?q=%FF", wantCall: false},
		{name: "nul suffix", rawURL: "/search?q=lamp%00", wantCall: true, wantQ: "lamp"},
		{name: "invalid utf8 sequence", rawURL: "/search?q=%C3%28", wantCall: true, wantQ: "("},
		{name: "nul in category", rawURL: "/search?category=home%00", wantCall: true, wantCat: "home"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			a := &app.App{
				Catalog: &stubRoutesCatalog{
					searchPageFn: func(_ context.Context, q, cat string, _, _ int) ([]catalogsvc.Product, int, error) {
						called = true
						if !utf8.ValidString(q) || strings.ContainsRune(q, '\x00') {
							t.Fatalf("unsanitized query reached DB: %q", q)
						}
						if !utf8.ValidString(cat) || strings.ContainsRune(cat, '\x00') {
							t.Fatalf("unsanitized category reached DB: %q", cat)
						}
						if q != tc.wantQ || cat != tc.wantCat {
							t.Fatalf("got q=%q cat=%q, want q=%q cat=%q", q, cat, tc.wantQ, tc.wantCat)
						}
						return nil, 0, nil
					},
				},
				Auth:      &stubSearchAuth{},
				Templates: &ui.Templates{Search: searchTmpl},
			}
			rec := httptest.NewRecorder()
			Search(a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.rawURL, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; want 200", rec.Code)
			}
			if called != tc.wantCall {
				t.Fatalf("DB called = %v; want %v", called, tc.wantCall)
			}
		})
	}
}

func TestProductDetailCapsQuantityAndGuardsSellerMessage(t *testing.T) {
	tmpls, err := ui.ParseTemplatesWithDemo(false)
	if err != nil {
		t.Fatalf("ParseTemplatesWithDemo: %v", err)
	}

	product := &catalogsvc.Product{
		ID:               42,
		Name:             "Desk lamp",
		Slug:             "desk-lamp",
		Price:            1500,
		Currency:         "USD",
		StockQuantity:    150,
		Category:         "Home",
		CanMessageSeller: true,
		ImageURL:         "/media/product-images/42",
		ImageAlt:         "Desk lamp",
	}
	a := &app.App{
		Catalog: &stubRoutesCatalog{
			productBySlugFn: func(_ context.Context, slug string) (*catalogsvc.Product, error) {
				if slug != "desk-lamp" {
					t.Fatalf("slug = %q; want desk-lamp", slug)
				}
				return product, nil
			},
		},
		Auth:      &stubSearchAuth{},
		Templates: tmpls,
	}

	render := func(t *testing.T, role string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/products/desk-lamp", nil)
		if role != "" {
			req = req.WithContext(auth.ContextWithUser(req.Context(), &db.User{
				ID: 7, Username: "alice", Email: "alice@example.com", Role: role,
			}))
		}
		rec := httptest.NewRecorder()
		ProductDetail(a).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /products/desk-lamp code=%d, want 200: %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	t.Run("quantity max is capped at 99", func(t *testing.T) {
		body := render(t, "")
		match := regexp.MustCompile(`name="quantity"[^>]*\bmax="(\d+)"`).FindStringSubmatch(body)
		if match == nil {
			t.Fatalf("quantity input missing max attribute:\n%s", body)
		}
		if match[1] != "99" {
			t.Fatalf("quantity max = %s; want 99 when stock is 150", match[1])
		}
	})

	t.Run("message seller hidden for non-user roles", func(t *testing.T) {
		for _, role := range []string{domain.RolePartner, domain.RoleAdmin, domain.RoleStaff} {
			t.Run(role, func(t *testing.T) {
				if body := render(t, role); strings.Contains(body, "Message seller") {
					t.Fatalf("%s product page must not link to the user-only messaging route", role)
				}
			})
		}
	})

	t.Run("message seller visible to guests and users", func(t *testing.T) {
		for _, role := range []string{"", domain.RoleUser} {
			if body := render(t, role); !strings.Contains(body, "Message seller") {
				t.Fatalf("role %q product page missing Message seller link", role)
			}
		}
	})
}
