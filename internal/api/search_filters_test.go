package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/money"
	catalogsvc "github.com/kyambuthia/sokomoko/internal/service/catalog"
)

func TestCatalogSearchForwardsFilters(t *testing.T) {
	var gotFilter catalogsvc.Filter
	var gotPage, gotLimit int
	h := &Handler{app: app.New(app.Dependencies{
		Catalog: &mockCatalogService{
			searchFilteredPageFn: func(_ context.Context, filter catalogsvc.Filter, page, limit int) ([]catalogsvc.Product, int, error) {
				gotFilter, gotPage, gotLimit = filter, page, limit
				return []catalogsvc.Product{{
					ID: 7, Name: "Desk", Slug: "desk",
					Price: money.Cents(1050), Currency: "KES", StockQuantity: 2,
				}}, 1, nil
			},
		},
	})}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, apiPrefix+"/catalog/search?q=desk&sort=price_asc&min_price=10.50&max_price=99&in_stock=1", nil)
	h.catalogSearch(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200; body=%s", rec.Code, rec.Body.String())
	}
	if gotFilter.Query != "desk" || gotFilter.Category != "" || gotFilter.Sort != catalogsvc.SortPriceAsc || !gotFilter.InStockOnly {
		t.Fatalf("unexpected filter: %+v", gotFilter)
	}
	if gotFilter.MinPrice == nil || *gotFilter.MinPrice != money.Cents(1050) {
		t.Fatalf("MinPrice = %v; want 1050", gotFilter.MinPrice)
	}
	if gotFilter.MaxPrice == nil || *gotFilter.MaxPrice != money.Cents(9900) {
		t.Fatalf("MaxPrice = %v; want 9900", gotFilter.MaxPrice)
	}
	if gotPage != 1 || gotLimit != defaultPageSize {
		t.Fatalf("page/limit = %d/%d; want 1/%d", gotPage, gotLimit, defaultPageSize)
	}
	data := decodeEnvelope[catalogListDTO](t, rec)
	if data.Total != 1 || len(data.Items) != 1 || data.Items[0].Slug != "desk" {
		t.Fatalf("unexpected search response: %+v", data)
	}
}

func TestCatalogSearchAllowsFilterOnlyRequests(t *testing.T) {
	called := false
	var gotFilter catalogsvc.Filter
	h := &Handler{app: app.New(app.Dependencies{
		Catalog: &mockCatalogService{
			searchFilteredPageFn: func(_ context.Context, filter catalogsvc.Filter, _, _ int) ([]catalogsvc.Product, int, error) {
				called = true
				gotFilter = filter
				return []catalogsvc.Product{{ID: 3, Name: "Lamp", Slug: "lamp", Currency: "KES"}}, 1, nil
			},
		},
	})}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, apiPrefix+"/catalog/search?min_price=20&sort=newest", nil)
	h.catalogSearch(rec, req)

	if !called {
		t.Fatal("SearchFilteredPage was not called for a filter-only search")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200; body=%s", rec.Code, rec.Body.String())
	}
	if gotFilter.Query != "" || gotFilter.Category != "" || gotFilter.Sort != catalogsvc.SortNewest {
		t.Fatalf("unexpected filter: %+v", gotFilter)
	}
	if gotFilter.MinPrice == nil || *gotFilter.MinPrice != money.Cents(2000) {
		t.Fatalf("MinPrice = %v; want 2000", gotFilter.MinPrice)
	}
	data := decodeEnvelope[catalogListDTO](t, rec)
	if len(data.Items) != 1 || data.Items[0].Slug != "lamp" {
		t.Fatalf("unexpected search response: %+v", data)
	}
}

func TestCatalogSearchAcceptsEverySortValue(t *testing.T) {
	for _, rawSort := range []string{"relevance", "price_asc", "price_desc", "newest", "name"} {
		t.Run(rawSort, func(t *testing.T) {
			var gotSort string
			h := &Handler{app: app.New(app.Dependencies{
				Catalog: &mockCatalogService{
					searchFilteredPageFn: func(_ context.Context, filter catalogsvc.Filter, _, _ int) ([]catalogsvc.Product, int, error) {
						gotSort = filter.Sort
						return []catalogsvc.Product{}, 0, nil
					},
				},
			})}
			rec := httptest.NewRecorder()
			h.catalogSearch(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/catalog/search?sort="+rawSort, nil))

			if rec.Code != http.StatusOK {
				t.Fatalf("sort=%s status = %d; want 200; body=%s", rawSort, rec.Code, rec.Body.String())
			}
			if gotSort != catalogsvc.NormalizeSort(rawSort) {
				t.Fatalf("sort=%s forwarded %q; want %q", rawSort, gotSort, catalogsvc.NormalizeSort(rawSort))
			}
		})
	}
}

func TestCatalogSearchRejectsInvalidFilters(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		wantCode  string
		wantError string
	}{
		{name: "invalid sort", query: "?q=desk&sort=bogus", wantCode: "invalid_sort", wantError: "Sort must be one of relevance, price_asc, price_desc, newest, name"},
		{name: "invalid min price", query: "?q=desk&min_price=abc", wantCode: "invalid_price", wantError: "Minimum price must be a non-negative decimal amount"},
		{name: "negative min price", query: "?q=desk&min_price=-1", wantCode: "invalid_price", wantError: "Minimum price must be a non-negative decimal amount"},
		{name: "invalid max price", query: "?q=desk&max_price=abc", wantCode: "invalid_price", wantError: "Maximum price must be a non-negative decimal amount"},
		{name: "min exceeds max", query: "?q=desk&min_price=100&max_price=50", wantCode: "invalid_price", wantError: "Minimum price cannot exceed maximum price"},
		{name: "invalid in stock", query: "?q=desk&in_stock=maybe", wantCode: "invalid_filter", wantError: "in_stock must be one of 1, true, 0, false"},
		{name: "uppercase in stock", query: "?q=desk&in_stock=TRUE", wantCode: "invalid_filter", wantError: "in_stock must be one of 1, true, 0, false"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			h := &Handler{app: app.New(app.Dependencies{
				Catalog: &mockCatalogService{
					searchFilteredPageFn: func(context.Context, catalogsvc.Filter, int, int) ([]catalogsvc.Product, int, error) {
						called = true
						return nil, 0, nil
					},
				},
			})}
			rec := httptest.NewRecorder()
			h.catalogSearch(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/catalog/search"+tc.query, nil))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d; want 400; body=%s", rec.Code, rec.Body.String())
			}
			if called {
				t.Fatal("SearchFilteredPage should not be called for invalid filters")
			}
			errBody := decodeErrEnvelope(t, rec)
			if errBody.Code != tc.wantCode {
				t.Fatalf("error code = %q; want %q", errBody.Code, tc.wantCode)
			}
			if errBody.Message != tc.wantError {
				t.Fatalf("error message = %q; want %q", errBody.Message, tc.wantError)
			}
		})
	}
}
