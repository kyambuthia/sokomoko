package routes

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	catalogsvc "github.com/kyambuthia/sokomoko/internal/service/catalog"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

func newSearchFilterTestApp(t *testing.T, catalog app.CatalogService) *app.App {
	t.Helper()
	tmpls, err := ui.ParseTemplates()
	if err != nil {
		t.Fatalf("parse templates: %v", err)
	}
	return &app.App{
		Catalog:   catalog,
		Auth:      &stubSearchAuth{},
		Templates: tmpls,
	}
}

func searchFilterTestProduct(name string) catalogsvc.Product {
	return catalogsvc.Product{
		ID:            1,
		Name:          name,
		Slug:          "desk-lamp",
		Description:   "A practical desk lamp.",
		Price:         2500,
		StockQuantity: 3,
		Category:      "home",
		ImageURL:      "/images/lamp.png",
		ImageAlt:      name,
	}
}

func TestSearchForwardsFiltersAndRendersControls(t *testing.T) {
	var gotFilter catalogsvc.Filter
	var gotPage, gotLimit int
	called := false
	a := newSearchFilterTestApp(t, &stubRoutesCatalog{
		searchFilteredPageFn: func(_ context.Context, filter catalogsvc.Filter, page, limit int) ([]catalogsvc.Product, int, error) {
			called = true
			gotFilter = filter
			gotPage, gotLimit = page, limit
			return []catalogsvc.Product{searchFilterTestProduct("Desk Lamp")}, 1, nil
		},
	})

	rec := httptest.NewRecorder()
	Search(a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/search?sort=price_asc&min_price=10&max_price=50&in_stock=1", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !called {
		t.Fatal("SearchFilteredPage was not called")
	}
	if gotFilter.Query != "" || gotFilter.Category != "" {
		t.Fatalf("query/category = %q/%q, want empty", gotFilter.Query, gotFilter.Category)
	}
	if gotFilter.MinPrice == nil || *gotFilter.MinPrice != 1000 {
		t.Fatalf("MinPrice = %v, want 1000", gotFilter.MinPrice)
	}
	if gotFilter.MaxPrice == nil || *gotFilter.MaxPrice != 5000 {
		t.Fatalf("MaxPrice = %v, want 5000", gotFilter.MaxPrice)
	}
	if !gotFilter.InStockOnly {
		t.Fatal("InStockOnly = false, want true")
	}
	if gotFilter.Sort != catalogsvc.SortPriceAsc {
		t.Fatalf("Sort = %q, want %q", gotFilter.Sort, catalogsvc.SortPriceAsc)
	}
	if gotPage != 1 || gotLimit != searchPageSize {
		t.Fatalf("page/limit = %d/%d, want 1/%d", gotPage, gotLimit, searchPageSize)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`id="search-sort"`,
		`<option value="price_asc" selected>Price: low to high</option>`,
		`id="search-min-price" name="min_price" value="10"`,
		`id="search-max-price" name="max_price" value="50"`,
		`name="in_stock" value="1" checked`,
		`Desk Lamp`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("search page missing %q:\n%s", want, body)
		}
	}
}

func TestSearchFiltersWithoutQueryCallFilteredSearch(t *testing.T) {
	t.Run("in stock only returns results", func(t *testing.T) {
		var gotFilter catalogsvc.Filter
		a := newSearchFilterTestApp(t, &stubRoutesCatalog{
			searchFilteredPageFn: func(_ context.Context, filter catalogsvc.Filter, _, _ int) ([]catalogsvc.Product, int, error) {
				gotFilter = filter
				return []catalogsvc.Product{searchFilterTestProduct("Desk Lamp")}, 1, nil
			},
		})

		rec := httptest.NewRecorder()
		Search(a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/search?in_stock=1", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		if !gotFilter.InStockOnly || gotFilter.Query != "" || gotFilter.Category != "" {
			t.Fatalf("filter = %+v, want in-stock only with no query/category", gotFilter)
		}
		body := rec.Body.String()
		for _, want := range []string{"Desk Lamp", "1 result", `name="in_stock" value="1" checked`} {
			if !strings.Contains(body, want) {
				t.Fatalf("search page missing %q:\n%s", want, body)
			}
		}
	})

	t.Run("sort only renders empty notice", func(t *testing.T) {
		called := false
		a := newSearchFilterTestApp(t, &stubRoutesCatalog{
			searchFilteredPageFn: func(_ context.Context, filter catalogsvc.Filter, _, _ int) ([]catalogsvc.Product, int, error) {
				called = true
				if filter.Sort != catalogsvc.SortNewest {
					t.Fatalf("Sort = %q, want %q", filter.Sort, catalogsvc.SortNewest)
				}
				return nil, 0, nil
			},
		})

		rec := httptest.NewRecorder()
		Search(a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/search?sort=newest", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		if !called {
			t.Fatal("SearchFilteredPage was not called")
		}
		body := rec.Body.String()
		for _, want := range []string{
			`<option value="newest" selected>Newest</option>`,
			"0 results",
			"No matches",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("search page missing %q:\n%s", want, body)
			}
		}
	})
}

func TestSearchClearLinkPreservesQueryAndCategory(t *testing.T) {
	a := newSearchFilterTestApp(t, &stubRoutesCatalog{
		searchFilteredPageFn: func(context.Context, catalogsvc.Filter, int, int) ([]catalogsvc.Product, int, error) {
			return nil, 0, nil
		},
	})

	rec := httptest.NewRecorder()
	Search(a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/search?q=lamp&category=home&sort=newest", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	body := html.UnescapeString(rec.Body.String())
	for _, want := range []string{
		`<a class="btn btn-plain btn-sm" href="/search?q=lamp&category=home">Clear</a>`,
		`<input type="hidden" name="q" value="lamp">`,
		`<input type="hidden" name="category" value="home">`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("search page missing %q:\n%s", want, body)
		}
	}
}

func TestSearchInvalidPricesRenderInlineErrorWithoutCallingCatalog(t *testing.T) {
	for _, tc := range []struct {
		name string
		url  string
		want string
	}{
		{name: "invalid minimum", url: "/search?q=lamp&min_price=abc", want: "Enter a valid minimum price"},
		{name: "invalid maximum", url: "/search?q=lamp&max_price=abc", want: "Enter a valid maximum price"},
		{name: "minimum above maximum", url: "/search?q=lamp&min_price=100&max_price=10", want: "Minimum price cannot exceed maximum price"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newSearchFilterTestApp(t, &stubRoutesCatalog{
				searchFilteredPageFn: func(context.Context, catalogsvc.Filter, int, int) ([]catalogsvc.Product, int, error) {
					t.Fatal("SearchFilteredPage must not be called with an invalid price range")
					return nil, 0, nil
				},
			})

			rec := httptest.NewRecorder()
			Search(a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.url, nil))

			if rec.Code >= http.StatusInternalServerError {
				t.Fatalf("status = %d, want a rendered page without a server error: %s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			for _, want := range []string{tc.want, "notice-error"} {
				if !strings.Contains(body, want) {
					t.Fatalf("search page missing %q:\n%s", want, body)
				}
			}
		})
	}
}

func TestSearchServiceInvalidPriceRangeRendersInlineError(t *testing.T) {
	a := newSearchFilterTestApp(t, &stubRoutesCatalog{
		searchFilteredPageFn: func(context.Context, catalogsvc.Filter, int, int) ([]catalogsvc.Product, int, error) {
			return nil, 0, catalogsvc.ErrInvalidPriceRange
		},
	})

	rec := httptest.NewRecorder()
	Search(a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/search?q=lamp&min_price=10&max_price=50", nil))

	if rec.Code >= http.StatusInternalServerError {
		t.Fatalf("status = %d, want a rendered page without a server error: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"Minimum price cannot exceed maximum price", "notice-error"} {
		if !strings.Contains(body, want) {
			t.Fatalf("search page missing %q:\n%s", want, body)
		}
	}
}

func TestSearchPagerPreservesFilterQueryParameters(t *testing.T) {
	a := newSearchFilterTestApp(t, &stubRoutesCatalog{
		searchFilteredPageFn: func(_ context.Context, _ catalogsvc.Filter, page, _ int) ([]catalogsvc.Product, int, error) {
			if page != 2 {
				t.Fatalf("page = %d, want 2", page)
			}
			return []catalogsvc.Product{searchFilterTestProduct("Desk Lamp")}, 60, nil
		},
	})

	rec := httptest.NewRecorder()
	target := "/search?q=lamp&sort=price_asc&min_price=10&max_price=50&in_stock=1&page=2"
	Search(a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	body := html.UnescapeString(rec.Body.String())
	for _, want := range []string{
		`href="/search?in_stock=1&max_price=50&min_price=10&q=lamp&sort=price_asc" rel="prev"`,
		`href="/search?in_stock=1&max_price=50&min_price=10&page=3&q=lamp&sort=price_asc" rel="next"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("search pager missing %q:\n%s", want, body)
		}
	}
}
