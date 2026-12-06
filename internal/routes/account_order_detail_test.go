package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	accountsvc "github.com/kyambuthia/sokomoko/internal/service/account"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type stubOrderDetailAccountService struct {
	app.AccountService
	orderFn func(context.Context, int, int) (*accountsvc.Order, error)
}

func (s *stubOrderDetailAccountService) OrderForUser(ctx context.Context, userID, orderID int) (*accountsvc.Order, error) {
	return s.orderFn(ctx, userID, orderID)
}

func (s *stubOrderDetailAccountService) SavedProducts(context.Context, int) ([]accountsvc.SavedProduct, error) {
	return nil, nil
}

func (s *stubOrderDetailAccountService) SaveProduct(context.Context, int, int) error {
	return nil
}

func (s *stubOrderDetailAccountService) UnsaveProduct(context.Context, int, int) error {
	return nil
}

func (s *stubOrderDetailAccountService) IsProductSaved(context.Context, int, int) (bool, error) {
	return false, nil
}

type stubOrderDetailAuth struct {
	app.AuthService
}

func (stubOrderDetailAuth) CSRFToken(*http.Request) string { return "csrf-test" }

func newAccountOrderDetailTestApp(t *testing.T, svc app.AccountService) *app.App {
	t.Helper()
	tmpls, err := ui.ParseTemplatesWithDemo(false)
	if err != nil {
		t.Fatalf("ParseTemplatesWithDemo: %v", err)
	}
	return &app.App{
		Account:   svc,
		Auth:      stubOrderDetailAuth{},
		Templates: tmpls,
	}
}

func accountOrderDetailRequest(method, orderID string, userID int) *http.Request {
	req := httptest.NewRequest(method, "/account/orders/"+orderID, nil)
	req.SetPathValue("id", orderID)
	return req.WithContext(auth.ContextWithUser(req.Context(), &db.User{
		ID: userID, Username: "alice", Email: "alice@example.com", Role: domain.RoleUser,
	}))
}

func testAccountOrder() accountsvc.Order {
	return accountsvc.Order{
		ID:              42,
		Currency:        "USD",
		Status:          "pending",
		PartnerStatus:   "new",
		DeliveryStatus:  "queued",
		DeliveryNotice:  "Ring the bell at the blue door.",
		DeliveryAddress: "12 Market Street, Accra",
		Subtotal:        26500,
		DiscountCode:    "SAVE10",
		DiscountAmount:  2650,
		ShippingFee:     0,
		TaxAmount:       1000,
		TotalAmount:     24850,
		CreatedAt:       time.Date(2026, time.December, 1, 10, 30, 0, 0, time.UTC),
		PaymentMethod:   "paystack",
		PaymentStatus:   "captured",
		Cancellable:     true,
		Items: []accountsvc.OrderItem{
			{ProductID: 1, ProductName: "Woven Basket", Quantity: 2, UnitPrice: 12500, LineTotal: 25000},
			{ProductID: 2, ProductName: "Clay Mug", Quantity: 1, UnitPrice: 1500, LineTotal: 1500},
		},
	}
}

func TestAccountOrderDetailRendersPrintableReceipt(t *testing.T) {
	previousCurrency := ui.Currency()
	ui.SetCurrency("USD")
	t.Cleanup(func() { ui.SetCurrency(previousCurrency) })

	order := testAccountOrder()
	svc := &stubOrderDetailAccountService{
		orderFn: func(_ context.Context, userID, orderID int) (*accountsvc.Order, error) {
			if userID == 7 && orderID == order.ID {
				return &order, nil
			}
			return nil, nil
		},
	}
	a := newAccountOrderDetailTestApp(t, svc)
	rec := httptest.NewRecorder()

	AccountOrderDetail(a)(rec, accountOrderDetailRequest(http.MethodGet, "42", 7))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /account/orders/42 code=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Order #42",
		"Woven Basket",
		"Clay Mug",
		"$125.00",
		"$250.00",
		"Subtotal",
		"$265.00",
		"Discount (SAVE10)",
		"-$26.50",
		"Shipping",
		"Free",
		"Tax",
		"$10.00",
		"Total",
		"$248.50",
		"12 Market Street, Accra",
		"Ring the bell at the blue door.",
		"data-print",
		"Print receipt",
		`href="/messages/new?order_id=42"`,
		`action="/account/orders/42/cancel"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("order detail missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "onclick") {
		t.Fatal("print button must not use inline onclick")
	}
}

func TestAccountOrderDetailMissingOrUnownedOrderReturnsNotFound(t *testing.T) {
	order := testAccountOrder()
	svc := &stubOrderDetailAccountService{
		orderFn: func(_ context.Context, userID, orderID int) (*accountsvc.Order, error) {
			if userID == 7 && orderID == order.ID {
				return &order, nil
			}
			return nil, nil
		},
	}
	a := newAccountOrderDetailTestApp(t, svc)

	for _, tc := range []struct {
		name   string
		id     string
		userID int
	}{
		{"other customer's order", "42", 8},
		{"missing order", "99", 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			AccountOrderDetail(a)(rec, accountOrderDetailRequest(http.MethodGet, tc.id, tc.userID))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET /account/orders/%s code=%d, want 404", tc.id, rec.Code)
			}
		})
	}
}

func TestAccountOrderDetailInvalidIDReturnsNotFound(t *testing.T) {
	calls := 0
	svc := &stubOrderDetailAccountService{
		orderFn: func(context.Context, int, int) (*accountsvc.Order, error) {
			calls++
			return nil, nil
		},
	}
	a := newAccountOrderDetailTestApp(t, svc)

	for _, id := range []string{"abc", "0", "-1"} {
		t.Run(id, func(t *testing.T) {
			rec := httptest.NewRecorder()
			AccountOrderDetail(a)(rec, accountOrderDetailRequest(http.MethodGet, id, 7))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET /account/orders/%s code=%d, want 404", id, rec.Code)
			}
		})
	}
	if calls != 0 {
		t.Fatalf("OrderForUser called %d times for invalid ids, want 0", calls)
	}
}

func TestAccountOrderDetailRequiresAuthentication(t *testing.T) {
	svc := &stubOrderDetailAccountService{
		orderFn: func(context.Context, int, int) (*accountsvc.Order, error) {
			t.Fatal("OrderForUser should not run for a signed-out request")
			return nil, nil
		},
	}
	a := newAccountOrderDetailTestApp(t, svc)
	a.Auth = auth.NewService(nil, auth.Config{})
	handler := withAuth(a, AccountOrderDetail(a))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/account/orders/42", nil))

	if rec.Code != http.StatusFound {
		t.Fatalf("signed-out GET code=%d, want 302", rec.Code)
	}
	if location := rec.Header().Get("Location"); !strings.HasPrefix(location, "/login") {
		t.Fatalf("signed-out GET location=%q, want /login redirect", location)
	}
}

func TestAccountOrderDetailRejectsPost(t *testing.T) {
	a := newAccountOrderDetailTestApp(t, &stubOrderDetailAccountService{
		orderFn: func(context.Context, int, int) (*accountsvc.Order, error) {
			t.Fatal("OrderForUser should not run for POST")
			return nil, nil
		},
	})
	rec := httptest.NewRecorder()

	AccountOrderDetail(a)(rec, accountOrderDetailRequest(http.MethodPost, "42", 7))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /account/orders/42 code=%d, want 405", rec.Code)
	}
	if allow := strings.Join(rec.Header().Values("Allow"), ","); allow != "GET,HEAD" {
		t.Fatalf("Allow=%q, want GET,HEAD", allow)
	}
}
