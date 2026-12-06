package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	"github.com/kyambuthia/sokomoko/internal/money"
	accountsvc "github.com/kyambuthia/sokomoko/internal/service/account"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
	checkoutsvc "github.com/kyambuthia/sokomoko/internal/service/checkout"
	paymentsvc "github.com/kyambuthia/sokomoko/internal/service/payment"
)

func TestWriteCheckoutError_MalformedDiscountIsBadRequest(t *testing.T) {
	rec := httptest.NewRecorder()
	writeCheckoutError(rec, fmt.Errorf("validate discount: %w", checkoutsvc.ErrDiscountInvalid))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if body := decodeErrEnvelope(t, rec); body.Code != "invalid_discount_code" {
		t.Fatalf("error code = %q, want invalid_discount_code", body.Code)
	}
}

type stubDiscountCheckout struct {
	app.CheckoutService
	applyFn func(context.Context, int, string, string) (checkoutsvc.PageState, error)
	placeFn func(context.Context, int, string, string, string) (int64, checkoutsvc.Summary, error)
}

func (s *stubDiscountCheckout) ApplyDiscount(ctx context.Context, userID int, token, code string) (checkoutsvc.PageState, error) {
	return s.applyFn(ctx, userID, token, code)
}

func (s *stubDiscountCheckout) CheckoutWithPayment(ctx context.Context, userID int, address, method, token string) (int64, checkoutsvc.Summary, error) {
	return s.placeFn(ctx, userID, address, method, token)
}

type stubDiscountPayment struct {
	app.PaymentService
}

func (s *stubDiscountPayment) MethodOptions(context.Context) []paymentsvc.MethodOption {
	return []paymentsvc.MethodOption{{Value: paymentsvc.MethodCashOnDelivery, Label: "Cash on delivery"}}
}

func (s *stubDiscountPayment) IsOnline(string) bool { return false }

func discountState(code string, amount money.Cents) checkoutsvc.PageState {
	return checkoutsvc.PageState{
		Token:    "checkout-token",
		Currency: "USD",
		Items: []checkoutsvc.Item{{
			ProductID: 1, ProductName: "Sample", Quantity: 1, UnitPrice: 5000, LineTotal: 5000,
		}},
		Summary: checkoutsvc.Summary{
			Currency:       "USD",
			DiscountCode:   code,
			DiscountAmount: amount,
			Subtotal:       5000,
			ShippingFee:    0,
			TaxAmount:      400,
			Total:          5400 - amount,
		},
		CanCheckout: true,
	}
}

func TestCheckoutDiscountEndpoint(t *testing.T) {
	t.Run("applies and removes a discount", func(t *testing.T) {
		var gotToken, gotCode string
		h := &Handler{app: app.New(app.Dependencies{
			Checkout: &stubDiscountCheckout{
				applyFn: func(_ context.Context, _ int, token, code string) (checkoutsvc.PageState, error) {
					gotToken, gotCode = token, code
					if strings.TrimSpace(code) == "" {
						return discountState("", 0), nil
					}
					return discountState("SAVE500", 500), nil
				},
			},
			Payment: &stubDiscountPayment{},
		})}

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/checkout/checkout-token/discount", strings.NewReader(`{"code":" save500 "}`))
		req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 7, Role: domain.RoleUser}))
		h.checkoutSession(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("apply status = %d; want 200: %s", rec.Code, rec.Body.String())
		}
		if gotToken != "checkout-token" || gotCode != " save500 " {
			t.Fatalf("apply args = token %q code %q", gotToken, gotCode)
		}
		got := decodeEnvelope[checkoutDTO](t, rec)
		if got.DiscountCode != "SAVE500" || got.DiscountAmount != 5 || got.DiscountAmountMinor != 500 {
			t.Fatalf("discount = %q/%v/%d; want SAVE500/5/500", got.DiscountCode, got.DiscountAmount, got.DiscountAmountMinor)
		}

		removeRec := httptest.NewRecorder()
		removeReq := httptest.NewRequest(http.MethodPost, apiPrefix+"/checkout/checkout-token/discount", strings.NewReader(`{"code":""}`))
		removeReq = removeReq.WithContext(auth.WithUser(removeReq.Context(), &auth.User{ID: 7, Role: domain.RoleUser}))
		h.checkoutSession(removeRec, removeReq)
		if removeRec.Code != http.StatusOK {
			t.Fatalf("remove status = %d; want 200: %s", removeRec.Code, removeRec.Body.String())
		}
		if gotCode != "" {
			t.Fatalf("remove code = %q; want empty", gotCode)
		}
		removed := decodeEnvelope[checkoutDTO](t, removeRec)
		if removed.DiscountCode != "" || removed.DiscountAmount != 0 || removed.DiscountAmountMinor != 0 {
			t.Fatalf("removed discount = %q/%v/%d; want empty", removed.DiscountCode, removed.DiscountAmount, removed.DiscountAmountMinor)
		}
	})

	t.Run("maps discount errors", func(t *testing.T) {
		cases := []struct {
			name      string
			err       error
			status    int
			errorCode string
		}{
			{name: "not found", err: checkoutsvc.ErrDiscountNotFound, status: http.StatusNotFound, errorCode: "discount_not_found"},
			{name: "invalid", err: checkoutsvc.ErrDiscountInvalid, status: http.StatusBadRequest, errorCode: "invalid_discount_code"},
			{name: "inactive", err: checkoutsvc.ErrDiscountInactive, status: http.StatusUnprocessableEntity, errorCode: "discount_inactive"},
			{name: "expired", err: checkoutsvc.ErrDiscountExpired, status: http.StatusUnprocessableEntity, errorCode: "discount_expired"},
			{name: "usage limit", err: checkoutsvc.ErrDiscountUsageLimit, status: http.StatusUnprocessableEntity, errorCode: "discount_usage_limit"},
			{name: "minimum subtotal", err: checkoutsvc.ErrDiscountMinSubtotal, status: http.StatusUnprocessableEntity, errorCode: "discount_min_subtotal"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				h := &Handler{app: app.New(app.Dependencies{
					Checkout: &stubDiscountCheckout{
						applyFn: func(context.Context, int, string, string) (checkoutsvc.PageState, error) {
							return checkoutsvc.PageState{}, tc.err
						},
					},
					Payment: &stubDiscountPayment{},
				})}
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, apiPrefix+"/checkout/checkout-token/discount", strings.NewReader(`{"code":"BAD"}`))
				req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 7, Role: domain.RoleUser}))
				h.checkoutSession(rec, req)
				if rec.Code != tc.status {
					t.Fatalf("status = %d; want %d", rec.Code, tc.status)
				}
				if body := decodeErrEnvelope(t, rec); body.Code != tc.errorCode {
					t.Fatalf("error code = %q; want %q", body.Code, tc.errorCode)
				}
			})
		}
	})

	t.Run("placed order includes the discount", func(t *testing.T) {
		h := &Handler{app: app.New(app.Dependencies{
			Checkout: &stubDiscountCheckout{
				placeFn: func(context.Context, int, string, string, string) (int64, checkoutsvc.Summary, error) {
					return 42, checkoutsvc.Summary{
						Currency: "USD", DiscountCode: "SAVE500", DiscountAmount: 500,
						Subtotal: 5000, ShippingFee: 0, TaxAmount: 360, Total: 4860,
					}, nil
				},
			},
			Payment: &stubDiscountPayment{},
		})}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/checkout/checkout-token/place-order",
			strings.NewReader(`{"delivery_address":"1 Main St","payment_method":"cash_on_delivery"}`))
		req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 7, Role: domain.RoleUser}))
		h.checkoutSession(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("place order status = %d; want 201: %s", rec.Code, rec.Body.String())
		}
		placed := decodeEnvelope[placedOrderDTO](t, rec)
		if placed.Summary.DiscountCode != "SAVE500" || placed.Summary.DiscountAmount != 5 ||
			placed.Summary.DiscountAmountMinor != 500 {
			t.Fatalf("placed summary discount = %+v", placed.Summary)
		}
	})
}

func TestDiscountOrderDTOs(t *testing.T) {
	accountOrder := mapAccountOrder(accountsvc.Order{ID: 7, DiscountCode: "SAVE500", DiscountAmount: 500})
	if accountOrder.DiscountCode != "SAVE500" || accountOrder.DiscountAmount != 5 || accountOrder.DiscountAmountMinor != 500 {
		t.Fatalf("account order discount = %+v", accountOrder)
	}
	adminOrder := mapAdminOrder(adminsvc.Order{ID: 9, DiscountCode: "SAVE100", DiscountAmount: 100})
	if adminOrder.DiscountCode != "SAVE100" || adminOrder.DiscountAmount != 1 || adminOrder.DiscountAmountMinor != 100 {
		t.Fatalf("admin order discount = %+v", adminOrder)
	}
}

type stubDiscountAdmin struct {
	app.AdminService
	listFn   func(context.Context) ([]adminsvc.DiscountCode, error)
	createFn func(context.Context, *adminsvc.Actor, adminsvc.CreateDiscountCodeInput) (adminsvc.DiscountCode, error)
	setFn    func(context.Context, *adminsvc.Actor, int, bool) error
}

func (s *stubDiscountAdmin) DiscountCodes(ctx context.Context) ([]adminsvc.DiscountCode, error) {
	return s.listFn(ctx)
}

func (s *stubDiscountAdmin) CreateDiscountCode(ctx context.Context, actor *adminsvc.Actor, input adminsvc.CreateDiscountCodeInput) (adminsvc.DiscountCode, error) {
	return s.createFn(ctx, actor, input)
}

func (s *stubDiscountAdmin) SetDiscountCodeActive(ctx context.Context, actor *adminsvc.Actor, id int, active bool) error {
	return s.setFn(ctx, actor, id, active)
}

func newDiscountAdminMux(t *testing.T, role string, admin app.AdminService) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	Register(app.New(app.Dependencies{
		Auth:  &stubAuthService{user: &auth.User{ID: 1, Role: role}},
		Admin: admin,
	}), mux)
	return mux
}

func TestAdminDiscountEndpoints(t *testing.T) {
	expires := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

	t.Run("lists discount codes", func(t *testing.T) {
		mux := newDiscountAdminMux(t, domain.RoleAdmin, &stubDiscountAdmin{
			listFn: func(context.Context) ([]adminsvc.DiscountCode, error) {
				return []adminsvc.DiscountCode{{
					ID: 2, Code: "SAVE20", Kind: "percent", AmountValue: 20,
					MinSubtotalCents: 1500, MaxUses: 5, HasMaxUses: true, UsesCount: 2,
					Active: true, ExpiresAt: &expires, CreatedAt: now, UpdatedAt: now,
				}}, nil
			},
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/admin/discounts", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
		}
		data := decodeEnvelope[struct {
			Discounts []discountDTO `json:"discounts"`
		}](t, rec)
		if len(data.Discounts) != 1 {
			t.Fatalf("discounts = %d; want 1", len(data.Discounts))
		}
		got := data.Discounts[0]
		if got.ID != 2 || got.Code != "SAVE20" || got.Kind != "percent" || got.AmountValue != 20 ||
			got.MinSubtotalMinor != 1500 || got.MaxUses == nil || *got.MaxUses != 5 ||
			got.UsesCount != 2 || !got.Active || got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
			t.Fatalf("discount = %+v", got)
		}
	})

	t.Run("creates a discount with default active and parsed expiry", func(t *testing.T) {
		var gotInput adminsvc.CreateDiscountCodeInput
		mux := newDiscountAdminMux(t, domain.RoleAdmin, &stubDiscountAdmin{
			createFn: func(_ context.Context, actor *adminsvc.Actor, input adminsvc.CreateDiscountCodeInput) (adminsvc.DiscountCode, error) {
				if actor == nil || actor.ID != 1 || actor.Role != domain.RoleAdmin {
					t.Fatalf("actor = %+v", actor)
				}
				gotInput = input
				return adminsvc.DiscountCode{
					ID: 9, Code: "SAVE10", Kind: "percent", AmountValue: 10,
					MinSubtotalCents: 1000, MaxUses: 3, HasMaxUses: true, Active: true,
					ExpiresAt: input.ExpiresAt, CreatedAt: now, UpdatedAt: now,
				}, nil
			},
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/admin/discounts",
			strings.NewReader(`{"code":"save10","kind":"percent","amount_value":10,"min_subtotal":1000,"max_uses":3,"expires_at":"2027-01-02"}`))
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d; want 201: %s", rec.Code, rec.Body.String())
		}
		if gotInput.Code != "save10" || gotInput.Kind != "percent" || gotInput.AmountValue != 10 ||
			gotInput.MinSubtotalCents != 1000 || !gotInput.Active ||
			!gotInput.HasMaxUses || gotInput.MaxUses != 3 || gotInput.ExpiresAt == nil ||
			!gotInput.ExpiresAt.Equal(time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)) {
			t.Fatalf("create input = %+v", gotInput)
		}
		got := decodeEnvelope[discountDTO](t, rec)
		if got.ID != 9 || got.Code != "SAVE10" || got.MaxUses == nil || *got.MaxUses != 3 {
			t.Fatalf("created = %+v", got)
		}
	})

	t.Run("maps create errors and non-admin access", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			err       error
			status    int
			errorCode string
		}{
			{name: "duplicate", err: adminsvc.ErrDuplicateDiscountCode, status: http.StatusConflict, errorCode: "discount_code_exists"},
			{name: "invalid", err: adminsvc.ErrDiscountInvalid, status: http.StatusBadRequest, errorCode: "invalid_discount_code"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				mux := newDiscountAdminMux(t, domain.RoleAdmin, &stubDiscountAdmin{
					createFn: func(context.Context, *adminsvc.Actor, adminsvc.CreateDiscountCodeInput) (adminsvc.DiscountCode, error) {
						return adminsvc.DiscountCode{}, tc.err
					},
				})
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, apiPrefix+"/admin/discounts",
					strings.NewReader(`{"code":"SAVE10","kind":"percent","amount_value":10}`))
				req.Header.Set("Content-Type", "application/json")
				mux.ServeHTTP(rec, req)
				if rec.Code != tc.status {
					t.Fatalf("status = %d; want %d", rec.Code, tc.status)
				}
				if body := decodeErrEnvelope(t, rec); body.Code != tc.errorCode {
					t.Fatalf("error code = %q; want %q", body.Code, tc.errorCode)
				}
			})
		}

		mux := newDiscountAdminMux(t, domain.RoleUser, &stubDiscountAdmin{
			listFn: func(context.Context) ([]adminsvc.DiscountCode, error) { return nil, nil },
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/admin/discounts", nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("non-admin status = %d; want 403", rec.Code)
		}
	})

	t.Run("patches active state and maps not found", func(t *testing.T) {
		var gotID int
		var gotActive bool
		mux := newDiscountAdminMux(t, domain.RoleAdmin, &stubDiscountAdmin{
			setFn: func(_ context.Context, actor *adminsvc.Actor, id int, active bool) error {
				if actor == nil || actor.Role != domain.RoleAdmin {
					t.Fatalf("actor = %+v", actor)
				}
				gotID, gotActive = id, active
				return nil
			},
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, apiPrefix+"/admin/discounts/12", strings.NewReader(`{"active":false}`))
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
		}
		if gotID != 12 || gotActive {
			t.Fatalf("set args = id %d active %v; want 12/false", gotID, gotActive)
		}
		got := decodeEnvelope[struct {
			ID     int  `json:"id"`
			Active bool `json:"active"`
		}](t, rec)
		if got.ID != 12 || got.Active {
			t.Fatalf("patch response = %+v", got)
		}

		missingMux := newDiscountAdminMux(t, domain.RoleAdmin, &stubDiscountAdmin{
			setFn: func(context.Context, *adminsvc.Actor, int, bool) error { return adminsvc.ErrDiscountNotFound },
		})
		missingRec := httptest.NewRecorder()
		missingReq := httptest.NewRequest(http.MethodPatch, apiPrefix+"/admin/discounts/99", strings.NewReader(`{"active":true}`))
		missingReq.Header.Set("Content-Type", "application/json")
		missingMux.ServeHTTP(missingRec, missingReq)
		if missingRec.Code != http.StatusNotFound {
			t.Fatalf("missing status = %d; want 404", missingRec.Code)
		}
		if body := decodeErrEnvelope(t, missingRec); body.Code != "discount_not_found" {
			t.Fatalf("error code = %q; want discount_not_found", body.Code)
		}
	})
}
