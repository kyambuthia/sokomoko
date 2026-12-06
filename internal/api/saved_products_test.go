package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	"github.com/kyambuthia/sokomoko/internal/money"
	accountsvc "github.com/kyambuthia/sokomoko/internal/service/account"
)

func newSavedProductsMux(account *stubAccountService, demo bool, user *auth.User) *http.ServeMux {
	mux := http.NewServeMux()
	Register(app.New(app.Dependencies{
		Auth:     &stubAuthService{user: user},
		Account:  account,
		DemoMode: demo,
	}), mux)
	return mux
}

func savedProductsJSONRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func TestSavedProductsList(t *testing.T) {
	var gotUserID int
	mux := newSavedProductsMux(&stubAccountService{
		savedProductsFn: func(_ context.Context, userID int) ([]accountsvc.SavedProduct, error) {
			gotUserID = userID
			return []accountsvc.SavedProduct{
				{
					ID:            9,
					Name:          "Brass Lamp",
					Slug:          "brass-lamp",
					Price:         money.Cents(1250),
					Currency:      "KES",
					StockQuantity: 4,
					InStock:       true,
					Category:      "Lighting",
					PartnerName:   "Marketplace",
					ImageURL:      "https://example.com/brass-lamp.jpg",
				},
				{
					ID:       10,
					Name:     "Sold Out Stool",
					Slug:     "sold-out-stool",
					Price:    money.Cents(899),
					Currency: "KES",
				},
			}, nil
		},
	}, false, &auth.User{ID: 7, Role: domain.RoleUser})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/me/saved-products", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200; body=%s", rec.Code, rec.Body.String())
	}
	if gotUserID != 7 {
		t.Fatalf("SavedProducts userID = %d; want 7", gotUserID)
	}
	data := decodeEnvelope[struct {
		Items []savedProductDTO `json:"items"`
	}](t, rec)
	if len(data.Items) != 2 {
		t.Fatalf("items = %d; want 2", len(data.Items))
	}
	first := data.Items[0]
	if first.ID != 9 || first.Name != "Brass Lamp" || first.Slug != "brass-lamp" ||
		first.Price != 12.5 || first.PriceMinor != 1250 || first.Currency != "KES" ||
		first.StockQuantity != 4 || !first.InStock || first.Category != "Lighting" ||
		first.PartnerName != "Marketplace" || first.ImageURL != "https://example.com/brass-lamp.jpg" {
		t.Fatalf("unexpected saved product DTO: %+v", first)
	}
	second := data.Items[1]
	if second.ID != 10 || second.InStock || second.StockQuantity != 0 {
		t.Fatalf("unexpected second saved product DTO: %+v", second)
	}
	if second.Category != "" || second.PartnerName != "" || second.ImageURL != "" {
		t.Fatalf("optional fields should be empty: %+v", second)
	}
}

func TestSavedProductsSave(t *testing.T) {
	t.Run("saves a valid product", func(t *testing.T) {
		var gotUserID, gotProductID int
		mux := newSavedProductsMux(&stubAccountService{
			saveProductFn: func(_ context.Context, userID, productID int) error {
				gotUserID, gotProductID = userID, productID
				return nil
			},
		}, false, &auth.User{ID: 7, Role: domain.RoleUser})

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, savedProductsJSONRequest(http.MethodPost, apiPrefix+"/me/saved-products", `{"product_id":42}`))
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d; want 201; body=%s", rec.Code, rec.Body.String())
		}
		if gotUserID != 7 || gotProductID != 42 {
			t.Fatalf("SaveProduct(%d, %d); want (7, 42)", gotUserID, gotProductID)
		}
		data := decodeEnvelope[struct {
			ProductID int  `json:"product_id"`
			Saved     bool `json:"saved"`
		}](t, rec)
		if data.ProductID != 42 || !data.Saved {
			t.Fatalf("unexpected save response: %+v", data)
		}
	})

	t.Run("rejects non-positive product ids", func(t *testing.T) {
		called := false
		mux := newSavedProductsMux(&stubAccountService{
			saveProductFn: func(context.Context, int, int) error {
				called = true
				return nil
			},
		}, false, &auth.User{ID: 7, Role: domain.RoleUser})

		for _, body := range []string{`{}`, `{"product_id":0}`, `{"product_id":-3}`} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, savedProductsJSONRequest(http.MethodPost, apiPrefix+"/me/saved-products", body))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s status = %d; want 400", body, rec.Code)
			}
			if errBody := decodeErrEnvelope(t, rec); errBody.Code != "invalid_product" {
				t.Fatalf("%s error code = %q; want invalid_product", body, errBody.Code)
			}
		}
		if called {
			t.Fatal("SaveProduct should not be called for invalid product ids")
		}
	})

	t.Run("maps missing products to 404", func(t *testing.T) {
		mux := newSavedProductsMux(&stubAccountService{
			saveProductFn: func(context.Context, int, int) error {
				return accountsvc.ErrProductNotFound
			},
		}, false, &auth.User{ID: 7, Role: domain.RoleUser})

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, savedProductsJSONRequest(http.MethodPost, apiPrefix+"/me/saved-products", `{"product_id":404}`))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d; want 404", rec.Code)
		}
		if errBody := decodeErrEnvelope(t, rec); errBody.Code != "product_not_found" {
			t.Fatalf("error code = %q; want product_not_found", errBody.Code)
		}
	})

	t.Run("maps other save errors to 500", func(t *testing.T) {
		mux := newSavedProductsMux(&stubAccountService{
			saveProductFn: func(context.Context, int, int) error {
				return errors.New("database unavailable")
			},
		}, false, &auth.User{ID: 7, Role: domain.RoleUser})

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, savedProductsJSONRequest(http.MethodPost, apiPrefix+"/me/saved-products", `{"product_id":42}`))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d; want 500", rec.Code)
		}
	})
}

func TestSavedProductsUnsave(t *testing.T) {
	t.Run("unsaves a valid product", func(t *testing.T) {
		var gotUserID, gotProductID int
		mux := newSavedProductsMux(&stubAccountService{
			unsaveProductFn: func(_ context.Context, userID, productID int) error {
				gotUserID, gotProductID = userID, productID
				return nil
			},
		}, false, &auth.User{ID: 7, Role: domain.RoleUser})

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, apiPrefix+"/me/saved-products/42", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200; body=%s", rec.Code, rec.Body.String())
		}
		if gotUserID != 7 || gotProductID != 42 {
			t.Fatalf("UnsaveProduct(%d, %d); want (7, 42)", gotUserID, gotProductID)
		}
		data := decodeEnvelope[struct {
			ProductID int  `json:"product_id"`
			Saved     bool `json:"saved"`
		}](t, rec)
		if data.ProductID != 42 || data.Saved {
			t.Fatalf("unexpected unsave response: %+v", data)
		}
	})

	t.Run("rejects invalid product ids", func(t *testing.T) {
		called := false
		mux := newSavedProductsMux(&stubAccountService{
			unsaveProductFn: func(context.Context, int, int) error {
				called = true
				return nil
			},
		}, false, &auth.User{ID: 7, Role: domain.RoleUser})

		for _, id := range []string{"0", "-5", "abc"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, apiPrefix+"/me/saved-products/"+id, nil))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("id=%s status = %d; want 400", id, rec.Code)
			}
			if errBody := decodeErrEnvelope(t, rec); errBody.Code != "invalid_product" {
				t.Fatalf("id=%s error code = %q; want invalid_product", id, errBody.Code)
			}
		}
		if called {
			t.Fatal("UnsaveProduct should not be called for invalid product ids")
		}
	})

	t.Run("maps unsave errors to 500", func(t *testing.T) {
		mux := newSavedProductsMux(&stubAccountService{
			unsaveProductFn: func(context.Context, int, int) error {
				return errors.New("database unavailable")
			},
		}, false, &auth.User{ID: 7, Role: domain.RoleUser})

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, apiPrefix+"/me/saved-products/42", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d; want 500", rec.Code)
		}
	})
}

func TestSavedProductsAuthDemoAndMethods(t *testing.T) {
	t.Run("rejects unauthenticated requests", func(t *testing.T) {
		mux := newSavedProductsMux(&stubAccountService{}, false, nil)

		for _, tc := range []struct {
			method string
			target string
			body   string
		}{
			{http.MethodGet, apiPrefix + "/me/saved-products", ""},
			{http.MethodPost, apiPrefix + "/me/saved-products", ""},
			{http.MethodDelete, apiPrefix + "/me/saved-products/42", ""},
		} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, savedProductsJSONRequest(tc.method, tc.target, tc.body))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s status = %d; want 401", tc.method, tc.target, rec.Code)
			}
			if errBody := decodeErrEnvelope(t, rec); errBody.Code != "authentication_required" {
				t.Fatalf("%s %s error code = %q; want authentication_required", tc.method, tc.target, errBody.Code)
			}
		}
	})

	t.Run("allows reads but blocks writes in demo mode", func(t *testing.T) {
		mux := newSavedProductsMux(&stubAccountService{}, true, &auth.User{ID: 7, Role: domain.RoleUser})

		getRec := httptest.NewRecorder()
		mux.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, apiPrefix+"/me/saved-products", nil))
		if getRec.Code != http.StatusOK {
			t.Fatalf("demo GET status = %d; want 200", getRec.Code)
		}

		for _, tc := range []struct {
			method string
			target string
			body   string
		}{
			{http.MethodPost, apiPrefix + "/me/saved-products", `{"product_id":42}`},
			{http.MethodDelete, apiPrefix + "/me/saved-products/42", ""},
		} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, savedProductsJSONRequest(tc.method, tc.target, tc.body))
			if rec.Code != http.StatusForbidden {
				t.Fatalf("demo %s %s status = %d; want 403", tc.method, tc.target, rec.Code)
			}
			if errBody := decodeErrEnvelope(t, rec); errBody.Code != "demo_mode" {
				t.Fatalf("demo %s %s error code = %q; want demo_mode", tc.method, tc.target, errBody.Code)
			}
		}
	})

	t.Run("rejects unsupported collection methods", func(t *testing.T) {
		mux := newSavedProductsMux(&stubAccountService{}, false, &auth.User{ID: 7, Role: domain.RoleUser})

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, apiPrefix+"/me/saved-products", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d; want 405", rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != "GET, HEAD, POST" {
			t.Fatalf("Allow = %q; want GET, HEAD, POST", allow)
		}
	})

	t.Run("rejects unsupported saved product methods", func(t *testing.T) {
		mux := newSavedProductsMux(&stubAccountService{}, false, &auth.User{ID: 7, Role: domain.RoleUser})

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/me/saved-products/42", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d; want 405", rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != "DELETE" {
			t.Fatalf("Allow = %q; want DELETE", allow)
		}
	})
}
