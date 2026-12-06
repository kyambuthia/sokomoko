package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
	checkoutsvc "github.com/kyambuthia/sokomoko/internal/service/checkout"
	paymentsvc "github.com/kyambuthia/sokomoko/internal/service/payment"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type discountTestAuth struct {
	app.AuthService
	user *auth.User
}

func (s *discountTestAuth) CSRFToken(*http.Request) string { return "csrf-test" }

func (s *discountTestAuth) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.user != nil {
			r = r.WithContext(auth.WithUser(r.Context(), s.user))
		}
		next.ServeHTTP(w, r)
	})
}

type discountTestPayment struct {
	app.PaymentService
	options []paymentsvc.MethodOption
	online  bool
}

func (s *discountTestPayment) MethodOptions(context.Context) []paymentsvc.MethodOption {
	return s.options
}

func (s *discountTestPayment) IsOnline(string) bool { return s.online }

type discountTestCheckout struct {
	app.CheckoutService
	applyFn     func(context.Context, int, string, string) (checkoutsvc.PageState, error)
	preparedFn  func(context.Context, int, string) (checkoutsvc.PageState, error)
	saveDraftFn func(context.Context, int, string, string, string) (checkoutsvc.PageState, error)
	checkoutFn  func(context.Context, int, string, string, string) (int64, checkoutsvc.Summary, error)
	prepareFn   func(context.Context, int, string) error
}

func (s *discountTestCheckout) ApplyDiscount(ctx context.Context, userID int, key, code string) (checkoutsvc.PageState, error) {
	return s.applyFn(ctx, userID, key, code)
}

func (s *discountTestCheckout) PreparedCheckout(ctx context.Context, userID int, key string) (checkoutsvc.PageState, error) {
	if s.preparedFn != nil {
		return s.preparedFn(ctx, userID, key)
	}
	return discountTestPageState(key), nil
}

func (s *discountTestCheckout) SaveDraft(ctx context.Context, userID int, key, address, paymentMethod string) (checkoutsvc.PageState, error) {
	if s.saveDraftFn != nil {
		return s.saveDraftFn(ctx, userID, key, address, paymentMethod)
	}
	state := discountTestPageState(key)
	state.DeliveryAddress = address
	state.PaymentMethod = paymentMethod
	return state, nil
}

func (s *discountTestCheckout) CheckoutWithPayment(ctx context.Context, userID int, address, paymentMethod, key string) (int64, checkoutsvc.Summary, error) {
	return s.checkoutFn(ctx, userID, address, paymentMethod, key)
}

func (s *discountTestCheckout) Prepare(ctx context.Context, userID int, key string) error {
	if s.prepareFn != nil {
		return s.prepareFn(ctx, userID, key)
	}
	return nil
}

type discountTestAdmin struct {
	app.AdminService
	metrics  adminsvc.Metrics
	codes    []adminsvc.DiscountCode
	codesFn  func(context.Context) ([]adminsvc.DiscountCode, error)
	createFn func(context.Context, *adminsvc.Actor, adminsvc.CreateDiscountCodeInput) (adminsvc.DiscountCode, error)
	toggleFn func(context.Context, *adminsvc.Actor, int, bool) error
}

func (s *discountTestAdmin) Metrics(context.Context) (adminsvc.Metrics, error) {
	return s.metrics, nil
}

func (s *discountTestAdmin) DiscountCodes(ctx context.Context) ([]adminsvc.DiscountCode, error) {
	if s.codesFn != nil {
		return s.codesFn(ctx)
	}
	return s.codes, nil
}

func (s *discountTestAdmin) CreateDiscountCode(ctx context.Context, actor *adminsvc.Actor, input adminsvc.CreateDiscountCodeInput) (adminsvc.DiscountCode, error) {
	if s.createFn != nil {
		return s.createFn(ctx, actor, input)
	}
	return adminsvc.DiscountCode{Code: input.Code, Kind: input.Kind, AmountValue: input.AmountValue}, nil
}

func (s *discountTestAdmin) SetDiscountCodeActive(ctx context.Context, actor *adminsvc.Actor, id int, active bool) error {
	if s.toggleFn != nil {
		return s.toggleFn(ctx, actor, id, active)
	}
	return nil
}

func discountTestPageState(token string) checkoutsvc.PageState {
	return checkoutsvc.PageState{
		Token:         token,
		Currency:      "USD",
		Items:         []checkoutsvc.Item{{ProductID: 1, ProductName: "Product A", Quantity: 1, UnitPrice: 1000, LineTotal: 1000}},
		Summary:       checkoutsvc.Summary{Currency: "USD", Subtotal: 1000, ShippingFee: 650, TaxAmount: 80, Total: 1730},
		PaymentMethod: "cod",
		ExpiresAt:     time.Now().Add(time.Hour),
		CanCheckout:   true,
	}
}

func discountTestTemplates(t *testing.T) *ui.Templates {
	t.Helper()
	tmpls, err := ui.ParseTemplates()
	if err != nil {
		t.Fatalf("parse templates: %v", err)
	}
	return tmpls
}

func discountTestApp(t *testing.T, checkout app.CheckoutService, payment app.PaymentService, admin app.AdminService, authSvc app.AuthService) *app.App {
	t.Helper()
	return app.New(app.Dependencies{
		Checkout:  checkout,
		Payment:   payment,
		Admin:     admin,
		Auth:      authSvc,
		Templates: discountTestTemplates(t),
	})
}

func discountTestRequest(method, target string, form url.Values, role string) *http.Request {
	var body string
	if form != nil {
		body = form.Encode()
	}
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return req.WithContext(auth.ContextWithUser(req.Context(), &db.User{ID: 7, Role: role, Username: "alice"}))
}

func TestCheckoutApplyDiscountRedirectsAndPreservesDraft(t *testing.T) {
	var appliedCode, savedAddress, savedPayment, savedToken string
	checkout := &discountTestCheckout{
		applyFn: func(_ context.Context, _ int, key, code string) (checkoutsvc.PageState, error) {
			appliedCode = code
			state := discountTestPageState(key)
			state.Summary.DiscountCode = "SAVE10"
			state.Summary.DiscountAmount = 100
			state.Summary.TaxAmount = 72
			state.Summary.Total = 1622
			return state, nil
		},
		saveDraftFn: func(_ context.Context, _ int, key, address, paymentMethod string) (checkoutsvc.PageState, error) {
			savedToken, savedAddress, savedPayment = key, address, paymentMethod
			state := discountTestPageState(key)
			state.DeliveryAddress = address
			state.PaymentMethod = paymentMethod
			state.Summary.DiscountCode = "SAVE10"
			state.Summary.DiscountAmount = 100
			return state, nil
		},
	}
	a := discountTestApp(t, checkout, &discountTestPayment{}, nil, &discountTestAuth{})
	form := url.Values{
		"intent":           {"apply_discount"},
		"discount_code":    {"save10"},
		"delivery_address": {"1 Main Street"},
		"payment_method":   {"cod"},
		"idempotency_key":  {"tok-1"},
	}
	rec := httptest.NewRecorder()
	Checkout(a).ServeHTTP(rec, discountTestRequest(http.MethodPost, "/checkout", form, domain.RoleUser))

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302; body: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/checkout?checkout=tok-1" {
		t.Fatalf("location = %q, want /checkout?checkout=tok-1", got)
	}
	if appliedCode != "save10" {
		t.Fatalf("applied code = %q, want save10", appliedCode)
	}
	if savedToken != "tok-1" || savedAddress != "1 Main Street" || savedPayment != "cod" {
		t.Fatalf("saved draft = token %q address %q payment %q", savedToken, savedAddress, savedPayment)
	}

	follow := discountTestRequest(http.MethodGet, "/checkout?checkout=tok-1", nil, domain.RoleUser)
	for _, cookie := range rec.Result().Cookies() {
		follow.AddCookie(cookie)
	}
	followRec := httptest.NewRecorder()
	Checkout(a).ServeHTTP(followRec, follow)
	if followRec.Code != http.StatusOK {
		t.Fatalf("follow status = %d, want 200", followRec.Code)
	}
	if !strings.Contains(followRec.Body.String(), "Promo code applied.") {
		t.Fatalf("expected flash notice after redirect")
	}
}

func TestCheckoutRemoveDiscountUsesEmptyCode(t *testing.T) {
	var appliedCode string
	checkout := &discountTestCheckout{
		applyFn: func(_ context.Context, _ int, key, code string) (checkoutsvc.PageState, error) {
			appliedCode = code
			return discountTestPageState(key), nil
		},
	}
	a := discountTestApp(t, checkout, &discountTestPayment{}, nil, &discountTestAuth{})
	form := url.Values{
		"intent":          {"remove_discount"},
		"discount_code":   {"SAVE10"},
		"idempotency_key": {"tok-2"},
	}
	rec := httptest.NewRecorder()
	Checkout(a).ServeHTTP(rec, discountTestRequest(http.MethodPost, "/checkout", form, domain.RoleUser))

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302; body: %s", rec.Code, rec.Body.String())
	}
	if appliedCode != "" {
		t.Fatalf("applied code = %q, want empty", appliedCode)
	}
	if got := rec.Header().Get("Location"); got != "/checkout?checkout=tok-2" {
		t.Fatalf("location = %q, want /checkout?checkout=tok-2", got)
	}
}

func TestCheckoutGETShowsAppliedDiscount(t *testing.T) {
	checkout := &discountTestCheckout{
		preparedFn: func(_ context.Context, _ int, key string) (checkoutsvc.PageState, error) {
			state := discountTestPageState(key)
			state.Summary.DiscountCode = "SAVE10"
			state.Summary.DiscountAmount = 100
			state.Summary.Total = 1622
			return state, nil
		},
	}
	a := discountTestApp(t, checkout, &discountTestPayment{}, nil, &discountTestAuth{})
	rec := httptest.NewRecorder()
	Checkout(a).ServeHTTP(rec, discountTestRequest(http.MethodGet, "/checkout?checkout=tok-5", nil, domain.RoleUser))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Discount (SAVE10)", "-$1.00", `name="discount_code" value="SAVE10"`, `value="remove_discount"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in checkout page", want)
		}
	}
}

func TestCheckoutInvalidDiscountRenders422AndKeepsCode(t *testing.T) {
	var saved bool
	checkout := &discountTestCheckout{
		applyFn: func(context.Context, int, string, string) (checkoutsvc.PageState, error) {
			return checkoutsvc.PageState{}, checkoutsvc.ErrDiscountInvalid
		},
		saveDraftFn: func(_ context.Context, _ int, key, _, _ string) (checkoutsvc.PageState, error) {
			saved = true
			return discountTestPageState(key), nil
		},
	}
	a := discountTestApp(t, checkout, &discountTestPayment{}, nil, &discountTestAuth{})
	form := url.Values{
		"intent":           {"apply_discount"},
		"discount_code":    {"badcode"},
		"delivery_address": {"1 Main Street"},
		"payment_method":   {"cod"},
		"idempotency_key":  {"tok-3"},
	}
	rec := httptest.NewRecorder()
	Checkout(a).ServeHTTP(rec, discountTestRequest(http.MethodPost, "/checkout", form, domain.RoleUser))

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body: %s", rec.Code, rec.Body.String())
	}
	if !saved {
		t.Fatal("expected draft reload after discount error")
	}
	body := rec.Body.String()
	if !strings.Contains(body, "That promo code is not valid for this order.") {
		t.Fatalf("missing friendly discount error in body")
	}
	if !strings.Contains(body, `name="discount_code" value="badcode"`) {
		t.Fatalf("missing preserved discount code in body")
	}
}

func TestCheckoutPlaceOrderWithDiscount(t *testing.T) {
	var (
		gotAddress string
		gotPayment string
		gotKey     string
	)
	checkout := &discountTestCheckout{
		checkoutFn: func(_ context.Context, _ int, address, paymentMethod, key string) (int64, checkoutsvc.Summary, error) {
			gotAddress, gotPayment, gotKey = address, paymentMethod, key
			return 42, checkoutsvc.Summary{DiscountCode: "SAVE10", DiscountAmount: 100, Total: 1622}, nil
		},
	}
	payment := &discountTestPayment{options: []paymentsvc.MethodOption{{Value: "cod", Label: "Cash on delivery"}}}
	a := discountTestApp(t, checkout, payment, nil, &discountTestAuth{})
	form := url.Values{
		"delivery_address": {"1 Main Street"},
		"payment_method":   {"cod"},
		"idempotency_key":  {"tok-4"},
	}
	rec := httptest.NewRecorder()
	Checkout(a).ServeHTTP(rec, discountTestRequest(http.MethodPost, "/checkout", form, domain.RoleUser))

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302; body: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/account#order-42" {
		t.Fatalf("location = %q, want /account#order-42", got)
	}
	if gotAddress != "1 Main Street" || gotPayment != "cod" || gotKey != "tok-4" {
		t.Fatalf("checkout args = address %q payment %q key %q", gotAddress, gotPayment, gotKey)
	}
}

func TestAdminDiscountsGETListsCodes(t *testing.T) {
	expires := time.Date(2030, 1, 2, 23, 59, 59, 0, time.UTC)
	expired := time.Date(2020, 1, 2, 23, 59, 59, 0, time.UTC)
	admin := &discountTestAdmin{codes: []adminsvc.DiscountCode{
		{ID: 1, Code: "SAVE15", Kind: "percent", AmountValue: 15, MinSubtotalCents: 1000, MaxUses: 100, HasMaxUses: true, UsesCount: 2, Active: true, ExpiresAt: &expires},
		{ID: 2, Code: "FIVE", Kind: "fixed", AmountValue: 500, Active: false},
		{ID: 3, Code: "OLD10", Kind: "percent", AmountValue: 10, Active: true, ExpiresAt: &expired},
	}}
	a := discountTestApp(t, nil, nil, admin, &discountTestAuth{})
	rec := httptest.NewRecorder()
	AdminDiscounts(a).ServeHTTP(rec, discountTestRequest(http.MethodGet, "/discounts", nil, domain.RoleAdmin))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`class="table-wrap"`, "Discount Codes", "SAVE15", "15%", "$10.00", "2 / 100", "2 Jan 2030", "Active",
		"FIVE", "$5.00", "0 / ∞", "Inactive",
		"OLD10", "2 Jan 2020", "Expired",
		`for="discount-code"`, `for="discount-kind"`, `for="discount-amount"`,
		`for="discount-min-subtotal"`, `for="discount-max-uses"`, `for="discount-expires"`,
		`action="/discounts"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in discounts page", want)
		}
	}
}

func TestAdminDiscountsCreate(t *testing.T) {
	t.Run("percent", func(t *testing.T) {
		var got adminsvc.CreateDiscountCodeInput
		admin := &discountTestAdmin{createFn: func(_ context.Context, _ *adminsvc.Actor, input adminsvc.CreateDiscountCodeInput) (adminsvc.DiscountCode, error) {
			got = input
			return adminsvc.DiscountCode{Code: input.Code}, nil
		}}
		a := discountTestApp(t, nil, nil, admin, &discountTestAuth{})
		form := url.Values{
			"action":       {"create"},
			"code":         {"save15"},
			"kind":         {"percent"},
			"amount":       {"15"},
			"min_subtotal": {"25"},
			"max_uses":     {"100"},
			"expires_at":   {"2030-01-02"},
		}
		rec := httptest.NewRecorder()
		AdminDiscounts(a).ServeHTTP(rec, discountTestRequest(http.MethodPost, "/discounts", form, domain.RoleAdmin))

		if rec.Code != http.StatusFound {
			t.Fatalf("status = %d, want 302; body: %s", rec.Code, rec.Body.String())
		}
		if loc := rec.Header().Get("Location"); loc != "/discounts" {
			t.Fatalf("location = %q, want /discounts", loc)
		}
		if got.Code != "save15" || got.Kind != "percent" || got.AmountValue != 15 ||
			got.MinSubtotalCents != 2500 || !got.HasMaxUses || got.MaxUses != 100 || !got.Active {
			t.Fatalf("input = %+v", got)
		}
		wantExpiry := time.Date(2030, 1, 2, 23, 59, 59, 0, time.UTC)
		if got.ExpiresAt == nil || !got.ExpiresAt.Equal(wantExpiry) {
			t.Fatalf("expires = %v, want %v", got.ExpiresAt, wantExpiry)
		}
	})

	t.Run("fixed", func(t *testing.T) {
		var got adminsvc.CreateDiscountCodeInput
		admin := &discountTestAdmin{createFn: func(_ context.Context, _ *adminsvc.Actor, input adminsvc.CreateDiscountCodeInput) (adminsvc.DiscountCode, error) {
			got = input
			return adminsvc.DiscountCode{Code: input.Code}, nil
		}}
		a := discountTestApp(t, nil, nil, admin, &discountTestAuth{})
		form := url.Values{
			"action": {"create"},
			"code":   {"FIVE50"},
			"kind":   {"fixed"},
			"amount": {"5.50"},
		}
		rec := httptest.NewRecorder()
		AdminDiscounts(a).ServeHTTP(rec, discountTestRequest(http.MethodPost, "/discounts", form, domain.RoleAdmin))

		if rec.Code != http.StatusFound {
			t.Fatalf("status = %d, want 302; body: %s", rec.Code, rec.Body.String())
		}
		if got.Code != "FIVE50" || got.Kind != "fixed" || got.AmountValue != 550 ||
			got.MinSubtotalCents != 0 || got.HasMaxUses || got.ExpiresAt != nil || !got.Active {
			t.Fatalf("input = %+v", got)
		}
	})

	t.Run("duplicate is a friendly 422", func(t *testing.T) {
		admin := &discountTestAdmin{createFn: func(context.Context, *adminsvc.Actor, adminsvc.CreateDiscountCodeInput) (adminsvc.DiscountCode, error) {
			return adminsvc.DiscountCode{}, adminsvc.ErrDuplicateDiscountCode
		}}
		a := discountTestApp(t, nil, nil, admin, &discountTestAuth{})
		form := url.Values{"action": {"create"}, "code": {"SAVE10"}, "kind": {"percent"}, "amount": {"10"}}
		rec := httptest.NewRecorder()
		AdminDiscounts(a).ServeHTTP(rec, discountTestRequest(http.MethodPost, "/discounts", form, domain.RoleAdmin))

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "already exists") || !strings.Contains(body, `value="SAVE10"`) {
			t.Fatalf("expected duplicate message and preserved code in body")
		}
	})

	t.Run("invalid percent is rejected before save", func(t *testing.T) {
		called := false
		admin := &discountTestAdmin{createFn: func(context.Context, *adminsvc.Actor, adminsvc.CreateDiscountCodeInput) (adminsvc.DiscountCode, error) {
			called = true
			return adminsvc.DiscountCode{}, nil
		}}
		a := discountTestApp(t, nil, nil, admin, &discountTestAuth{})
		form := url.Values{"action": {"create"}, "code": {"BAD"}, "kind": {"percent"}, "amount": {"150"}}
		rec := httptest.NewRecorder()
		AdminDiscounts(a).ServeHTTP(rec, discountTestRequest(http.MethodPost, "/discounts", form, domain.RoleAdmin))

		if called {
			t.Fatal("invalid discount reached the admin service")
		}
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "Percent discounts must be a whole number from 1 to 100.") {
			t.Fatalf("missing percent validation message")
		}
	})
}

func TestAdminDiscountsToggle(t *testing.T) {
	var gotID int
	var gotActive bool
	admin := &discountTestAdmin{toggleFn: func(_ context.Context, _ *adminsvc.Actor, id int, active bool) error {
		gotID, gotActive = id, active
		return nil
	}}
	a := discountTestApp(t, nil, nil, admin, &discountTestAuth{})
	form := url.Values{"action": {"toggle"}, "discount_id": {"7"}, "active": {"false"}}
	rec := httptest.NewRecorder()
	AdminDiscounts(a).ServeHTTP(rec, discountTestRequest(http.MethodPost, "/discounts", form, domain.RoleAdmin))

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302; body: %s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/discounts" {
		t.Fatalf("location = %q, want /discounts", loc)
	}
	if gotID != 7 || gotActive {
		t.Fatalf("toggle args = id %d active %v, want 7/false", gotID, gotActive)
	}
}

func TestAdminDiscountsRBAC(t *testing.T) {
	cases := []struct {
		name       string
		role       string
		wantStatus int
		wantCalls  bool
	}{
		{name: "admin allowed", role: domain.RoleAdmin, wantStatus: http.StatusOK, wantCalls: true},
		{name: "staff forbidden", role: domain.RoleStaff, wantStatus: http.StatusForbidden},
		{name: "customer forbidden", role: domain.RoleUser, wantStatus: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			admin := &discountTestAdmin{codesFn: func(context.Context) ([]adminsvc.DiscountCode, error) {
				calls++
				return nil, nil
			}}
			a := discountTestApp(t, nil, nil, admin, &discountTestAuth{user: &auth.User{ID: 1, Role: tc.role, Username: "user"}})
			handler := withAnyRole(a, roleAdminStaff, auth.RequireRole(domain.RoleAdmin, http.HandlerFunc(AdminDiscounts(a))))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/discounts", nil))

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if got := calls > 0; got != tc.wantCalls {
				t.Fatalf("calls = %d, want calls %v", calls, tc.wantCalls)
			}
		})
	}
}
