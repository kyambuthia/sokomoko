package checkout

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/db/dbtest"
	"github.com/kyambuthia/sokomoko/internal/money"
	"github.com/kyambuthia/sokomoko/internal/payments"
	"github.com/kyambuthia/sokomoko/internal/secret"
	paymentsvc "github.com/kyambuthia/sokomoko/internal/service/payment"
)

func newTestService(t *testing.T) (*Service, *db.Store, func()) {
	t.Helper()

	store, err := db.OpenStore(dbtest.DSN(t))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := store.ApplySchema(); err != nil {
		t.Fatalf("apply schema: %v", err)
	}

	cleanup := func() { _ = store.Close() }

	paymentService := paymentsvc.New(store, payments.NewRegistry(payments.Options{}), secret.Development())
	return New(store, paymentService), store, cleanup
}

func createUserAndProduct(t *testing.T, store *db.Store, stock int) (int, int) {
	t.Helper()

	userID64, err := store.CreateUser(t.Context(), db.User{
		Username:     "u_test",
		Email:        "u_test@example.com",
		PasswordHash: "hash",
		Role:         "user",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	catID, err := store.CreateCategory(t.Context(), db.Category{
		Name: "Cat A",
		Slug: "cat-a",
	})
	if err != nil {
		t.Fatalf("create category: %v", err)
	}

	productID64, err := store.CreateProduct(t.Context(), db.Product{
		Name:          "Product A",
		Slug:          "product-a",
		Description:   "desc",
		Price:         1000,
		StockQuantity: stock,
		CategoryID:    sql.NullInt64{Int64: catID, Valid: true},
	})
	if err != nil {
		t.Fatalf("create product: %v", err)
	}

	return int(userID64), int(productID64)
}

func TestCheckout_ValidationErrors(t *testing.T) {
	svc, store, cleanup := newTestService(t)
	defer cleanup()

	userID, _ := createUserAndProduct(t, store, 3)

	if _, _, err := svc.CheckoutWithPayment(t.Context(), userID, " ", "", ""); err != ErrDeliveryAddress {
		t.Fatalf("delivery error = %v, want %v", err, ErrDeliveryAddress)
	}

	if _, _, err := svc.CheckoutWithPayment(t.Context(), userID, "Nairobi", "", ""); err != ErrCartEmpty {
		t.Fatalf("cart error = %v, want %v", err, ErrCartEmpty)
	}
}

func TestCalculateSummary(t *testing.T) {
	summary, err := CalculateSummary(2000, DefaultPricing())
	if err != nil {
		t.Fatal(err)
	}
	if summary.Subtotal != 2000 || summary.ShippingFee != 650 || summary.TaxAmount != 160 || summary.Total != 2810 {
		t.Fatalf("summary = %+v, want 20.00 + 6.50 + 1.60 = 28.10", summary)
	}

	free, err := CalculateSummary(8000, DefaultPricing())
	if err != nil {
		t.Fatal(err)
	}
	if free.ShippingFee != 0 || free.Total != 8640 {
		t.Fatalf("free shipping summary = %+v", free)
	}

	kes := Pricing{Currency: "KES", ShippingFlat: 20000, FreeShippingThreshold: 0, TaxRateBP: 1600}
	s, err := CalculateSummary(1000000, kes)
	if err != nil {
		t.Fatal(err)
	}
	if s.ShippingFee != 20000 || s.TaxAmount != 160000 || s.Total != 1180000 {
		t.Fatalf("KES summary with free shipping off = %+v", s)
	}
}

func TestCalculateSummaryWithDiscount(t *testing.T) {
	t.Run("percent discount", func(t *testing.T) {
		summary, err := CalculateSummaryWithDiscount(2000, DefaultPricing(), " SAVE10 ", 200)
		if err != nil {
			t.Fatal(err)
		}
		if summary.Currency != "USD" || summary.DiscountCode != "SAVE10" || summary.DiscountAmount != 200 ||
			summary.Subtotal != 2000 || summary.ShippingFee != 650 || summary.TaxAmount != 144 || summary.Total != 2594 {
			t.Fatalf("summary = %+v, want 20.00 - 2.00 + 6.50 + 1.44 = 25.94", summary)
		}
	})

	t.Run("fixed discount", func(t *testing.T) {
		summary, err := CalculateSummaryWithDiscount(2000, DefaultPricing(), "SAVE500", 500)
		if err != nil {
			t.Fatal(err)
		}
		if summary.DiscountAmount != 500 || summary.ShippingFee != 650 || summary.TaxAmount != 120 || summary.Total != 2270 {
			t.Fatalf("summary = %+v, want 20.00 - 5.00 + 6.50 + 1.20 = 22.70", summary)
		}
	})

	t.Run("discount clamped to subtotal", func(t *testing.T) {
		summary, err := CalculateSummaryWithDiscount(2000, DefaultPricing(), "FREE", 2000)
		if err != nil {
			t.Fatal(err)
		}
		if summary.DiscountAmount != 2000 || summary.ShippingFee != 650 || summary.TaxAmount != 0 || summary.Total != 650 {
			t.Fatalf("summary = %+v, want shipping-only total", summary)
		}
	})

	t.Run("discount drops below free-shipping threshold", func(t *testing.T) {
		pricing := Pricing{Currency: "USD", ShippingFlat: 500, FreeShippingThreshold: 1000, TaxRateBP: 1000}
		shipping, err := CalculateSummaryWithDiscount(1200, pricing, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if shipping.ShippingFee != 0 {
			t.Fatalf("undiscounted shipping = %d, want free shipping", shipping.ShippingFee)
		}

		summary, err := CalculateSummaryWithDiscount(1200, pricing, "SAVE300", 300)
		if err != nil {
			t.Fatal(err)
		}
		if summary.ShippingFee != 500 || summary.TaxAmount != 90 || summary.Total != 1490 {
			t.Fatalf("summary = %+v, want shipping restored at 5.00 and total 14.90", summary)
		}
	})

	t.Run("discounted subtotal at threshold keeps free shipping", func(t *testing.T) {
		pricing := Pricing{Currency: "USD", ShippingFlat: 500, FreeShippingThreshold: 1000, TaxRateBP: 1000}
		summary, err := CalculateSummaryWithDiscount(1200, pricing, "SAVE200", 200)
		if err != nil {
			t.Fatal(err)
		}
		if summary.ShippingFee != 0 || summary.TaxAmount != 100 || summary.Total != 1100 {
			t.Fatalf("summary = %+v, want free shipping and total 11.00", summary)
		}
	})

	t.Run("negative discount rejected", func(t *testing.T) {
		if _, err := CalculateSummaryWithDiscount(2000, DefaultPricing(), "BAD", -1); !errors.Is(err, ErrDiscountInvalid) {
			t.Fatalf("error = %v, want ErrDiscountInvalid", err)
		}
	})

	t.Run("discount exceeding subtotal rejected", func(t *testing.T) {
		if _, err := CalculateSummaryWithDiscount(2000, DefaultPricing(), "BAD", 2001); !errors.Is(err, ErrDiscountInvalid) {
			t.Fatalf("error = %v, want ErrDiscountInvalid", err)
		}
	})

	t.Run("discount precision rejected", func(t *testing.T) {
		pricing := Pricing{Currency: "UGX", ShippingFlat: 0, FreeShippingThreshold: 0, TaxRateBP: 0}
		if _, err := CalculateSummaryWithDiscount(100000, pricing, "BAD", 150); !errors.Is(err, ErrInvalidCurrencyPrecision) {
			t.Fatalf("error = %v, want ErrInvalidCurrencyPrecision", err)
		}
	})
}

func TestCheckoutWithPayment_InvalidMethod(t *testing.T) {
	svc, store, cleanup := newTestService(t)
	defer cleanup()

	userID, productID := createUserAndProduct(t, store, 3)
	if err := store.AddToCart(t.Context(), userID, productID, 1); err != nil {
		t.Fatalf("add to cart error = %v", err)
	}

	if _, _, err := svc.CheckoutWithPayment(t.Context(), userID, "Nairobi", "wire_transfer", ""); err != ErrInvalidPaymentMethod {
		t.Fatalf("error = %v, want %v", err, ErrInvalidPaymentMethod)
	}
}

func TestPrepare_CreatesCheckoutReservations(t *testing.T) {
	svc, store, cleanup := newTestService(t)
	defer cleanup()

	userID, productID := createUserAndProduct(t, store, 3)
	if err := store.AddToCart(t.Context(), userID, productID, 2); err != nil {
		t.Fatalf("add to cart error = %v", err)
	}

	key := "reservation-key"
	if err := svc.Prepare(t.Context(), userID, key); err != nil {
		t.Fatalf("prepare error = %v", err)
	}

	reservations, err := store.ListActiveStockReservationsByKey(t.Context(), userID, key)
	if err != nil {
		t.Fatalf("list reservations error = %v", err)
	}
	if len(reservations) != 1 {
		t.Fatalf("reservations length = %d, want 1", len(reservations))
	}
	if reservations[0].Quantity != 2 {
		t.Fatalf("reservation quantity = %d, want 2", reservations[0].Quantity)
	}

	product, err := store.GetProductByID(t.Context(), productID)
	if err != nil {
		t.Fatalf("get product error = %v", err)
	}
	if product.StockQuantity != 1 {
		t.Fatalf("projected stock = %d, want 1", product.StockQuantity)
	}

	checkout, err := store.GetCheckoutByToken(t.Context(), userID, key)
	if err != nil {
		t.Fatalf("get checkout error = %v", err)
	}
	if checkout == nil {
		t.Fatal("expected persisted checkout")
	}
	if checkout.Status != db.CheckoutStatusOpen {
		t.Fatalf("checkout status = %q, want %q", checkout.Status, db.CheckoutStatusOpen)
	}
	if len(checkout.Lines) != 1 {
		t.Fatalf("checkout lines length = %d, want 1", len(checkout.Lines))
	}
	if checkout.TotalAmount != 2810 {
		t.Fatalf("checkout total = %s, want 28.10", checkout.TotalAmount)
	}
}

func TestPreparedCheckout_ReturnsPersistedSnapshotState(t *testing.T) {
	svc, store, cleanup := newTestService(t)
	defer cleanup()

	userID, productID := createUserAndProduct(t, store, 4)
	if err := store.AddToCart(t.Context(), userID, productID, 2); err != nil {
		t.Fatalf("add to cart error = %v", err)
	}

	state, err := svc.PreparedCheckout(t.Context(), userID, "")
	if err != nil {
		t.Fatalf("prepared checkout error = %v", err)
	}
	if strings.TrimSpace(state.Token) == "" {
		t.Fatal("expected checkout token")
	}
	if !state.CanCheckout {
		t.Fatal("expected checkout to be allowed")
	}
	if len(state.Items) != 1 {
		t.Fatalf("items length = %d, want 1", len(state.Items))
	}
	if state.Items[0].Quantity != 2 {
		t.Fatalf("item quantity = %d, want 2", state.Items[0].Quantity)
	}
	if state.Summary.Total != 2810 {
		t.Fatalf("summary total = %s, want 28.10", state.Summary.Total)
	}

	checkout, err := store.GetCheckoutByToken(t.Context(), userID, state.Token)
	if err != nil {
		t.Fatalf("get checkout error = %v", err)
	}
	if checkout == nil {
		t.Fatal("expected persisted checkout")
	}
}

func TestSaveDraft_PersistsDeliveryAddressAndReusesOpenCheckout(t *testing.T) {
	svc, store, cleanup := newTestService(t)
	defer cleanup()

	userID, productID := createUserAndProduct(t, store, 4)
	if err := store.AddToCart(t.Context(), userID, productID, 2); err != nil {
		t.Fatalf("add to cart error = %v", err)
	}

	initialState, err := svc.PreparedCheckout(t.Context(), userID, "")
	if err != nil {
		t.Fatalf("prepared checkout error = %v", err)
	}

	draftState, err := svc.SaveDraft(t.Context(), userID, initialState.Token, "Saved Nairobi Lane", paymentsvc.MethodCashOnDelivery)
	if err != nil {
		t.Fatalf("save draft error = %v", err)
	}
	if draftState.Token != initialState.Token {
		t.Fatalf("draft token = %q, want %q", draftState.Token, initialState.Token)
	}
	if draftState.DeliveryAddress != "Saved Nairobi Lane" {
		t.Fatalf("draft address = %q, want %q", draftState.DeliveryAddress, "Saved Nairobi Lane")
	}
	if draftState.PaymentMethod != paymentsvc.MethodCashOnDelivery {
		t.Fatalf("draft payment method = %q, want %q", draftState.PaymentMethod, paymentsvc.MethodCashOnDelivery)
	}

	refreshedState, err := svc.PreparedCheckout(t.Context(), userID, "")
	if err != nil {
		t.Fatalf("refreshed checkout error = %v", err)
	}
	if refreshedState.Token != initialState.Token {
		t.Fatalf("refreshed token = %q, want %q", refreshedState.Token, initialState.Token)
	}
	if refreshedState.DeliveryAddress != "Saved Nairobi Lane" {
		t.Fatalf("refreshed address = %q, want %q", refreshedState.DeliveryAddress, "Saved Nairobi Lane")
	}
	if refreshedState.PaymentMethod != paymentsvc.MethodCashOnDelivery {
		t.Fatalf("refreshed payment method = %q, want %q", refreshedState.PaymentMethod, paymentsvc.MethodCashOnDelivery)
	}
}

func TestCheckoutWithPayment_PersistsComputedTotal(t *testing.T) {
	svc, store, cleanup := newTestService(t)
	defer cleanup()

	userID, productID := createUserAndProduct(t, store, 5)
	if err := store.AddToCart(t.Context(), userID, productID, 2); err != nil {
		t.Fatalf("add to cart error = %v", err)
	}

	orderID, summary, err := svc.CheckoutWithPayment(t.Context(), userID, "Nairobi", paymentsvc.MethodCashOnDelivery, "")
	if err != nil {
		t.Fatalf("checkout error = %v", err)
	}
	if orderID == 0 {
		t.Fatal("expected non-zero order id")
	}

	orders, err := store.ListOrdersByUser(t.Context(), userID)
	if err != nil {
		t.Fatalf("list orders error = %v", err)
	}
	if len(orders) != 1 {
		t.Fatalf("orders length = %d, want 1", len(orders))
	}
	if orders[0].TotalAmount != summary.Total {
		t.Fatalf("order total = %s, want %s", orders[0].TotalAmount, summary.Total)
	}
	if orders[0].DeliveryNotice == "" {
		t.Fatal("expected delivery notice to include payment/price context")
	}

	payments, err := store.ListPaymentsByOrderID(t.Context(), int(orderID))
	if err != nil {
		t.Fatalf("list payments error = %v", err)
	}
	if len(payments) != 1 {
		t.Fatalf("payments length = %d, want 1", len(payments))
	}
	if payments[0].Status != db.PaymentStatusPending {
		t.Fatalf("payment status = %q, want %q", payments[0].Status, db.PaymentStatusPending)
	}

	stocks, err := store.ListInventoryStocksByProductID(t.Context(), productID)
	if err != nil {
		t.Fatalf("list stocks error = %v", err)
	}
	if len(stocks) != 1 {
		t.Fatalf("stocks length = %d, want 1", len(stocks))
	}
	if stocks[0].ReservedQuantity != 0 {
		t.Fatalf("reserved quantity = %d, want 0", stocks[0].ReservedQuantity)
	}
	if stocks[0].AllocatedQuantity != 2 {
		t.Fatalf("allocated quantity = %d, want 2", stocks[0].AllocatedQuantity)
	}
}

func TestCheckoutWithPayment_ConvertsActiveReservations(t *testing.T) {
	svc, store, cleanup := newTestService(t)
	defer cleanup()

	userID, productID := createUserAndProduct(t, store, 5)
	if err := store.AddToCart(t.Context(), userID, productID, 2); err != nil {
		t.Fatalf("add to cart error = %v", err)
	}

	key := "convert-key"
	if err := svc.Prepare(t.Context(), userID, key); err != nil {
		t.Fatalf("prepare error = %v", err)
	}

	if _, _, err := svc.CheckoutWithPayment(t.Context(), userID, "Nairobi", paymentsvc.MethodCashOnDelivery, key); err != nil {
		t.Fatalf("checkout error = %v", err)
	}

	reservations, err := store.ListActiveStockReservationsByKey(t.Context(), userID, key)
	if err != nil {
		t.Fatalf("list reservations error = %v", err)
	}
	if len(reservations) != 0 {
		t.Fatalf("active reservations length = %d, want 0", len(reservations))
	}

	stocks, err := store.ListInventoryStocksByProductID(t.Context(), productID)
	if err != nil {
		t.Fatalf("list stocks error = %v", err)
	}
	if len(stocks) != 1 {
		t.Fatalf("stocks length = %d, want 1", len(stocks))
	}
	if stocks[0].ReservedQuantity != 0 {
		t.Fatalf("reserved quantity = %d, want 0", stocks[0].ReservedQuantity)
	}
	if stocks[0].AllocatedQuantity != 2 {
		t.Fatalf("allocated quantity = %d, want 2", stocks[0].AllocatedQuantity)
	}
}

func TestCheckoutWithPayment_IdempotentReplayReturnsExistingOrder(t *testing.T) {
	svc, store, cleanup := newTestService(t)
	defer cleanup()

	userID, productID := createUserAndProduct(t, store, 5)
	if err := store.AddToCart(t.Context(), userID, productID, 2); err != nil {
		t.Fatalf("add to cart error = %v", err)
	}

	key, err := svc.payments.GenerateIdempotencyKey()
	if err != nil {
		t.Fatalf("generate key error = %v", err)
	}

	orderID, _, err := svc.CheckoutWithPayment(t.Context(), userID, "Nairobi", paymentsvc.MethodCashOnDelivery, key)
	if err != nil {
		t.Fatalf("first checkout error = %v", err)
	}
	replayedOrderID, replaySummary, err := svc.CheckoutWithPayment(t.Context(), userID, "Nairobi", paymentsvc.MethodCashOnDelivery, key)
	if err != nil {
		t.Fatalf("replay checkout error = %v", err)
	}
	if replayedOrderID != orderID {
		t.Fatalf("replayed order id = %d, want %d", replayedOrderID, orderID)
	}
	if replaySummary.Total != 2810 {
		t.Fatalf("replayed total = %s, want 28.10", replaySummary.Total)
	}

	orders, err := store.ListOrdersByUser(t.Context(), userID)
	if err != nil {
		t.Fatalf("list orders error = %v", err)
	}
	if len(orders) != 1 {
		t.Fatalf("orders length = %d, want 1", len(orders))
	}

	payments, err := store.ListPaymentsByOrderID(t.Context(), int(orderID))
	if err != nil {
		t.Fatalf("list payments error = %v", err)
	}
	if len(payments) != 1 {
		t.Fatalf("payments length = %d, want 1", len(payments))
	}
}

func TestCheckoutWithPayment_IdempotentReplaySkipsCurrentRequestValidation(t *testing.T) {
	store := newFakeCheckoutStore(nil)
	store.existingPlacement = &db.CheckoutPlacement{
		OrderID:        77,
		Currency:       "USD",
		Subtotal:       2000,
		ShippingFee:    650,
		TaxAmount:      160,
		TotalAmount:    2810,
		DiscountCode:   "SAVE500",
		DiscountAmount: 500,
	}
	placed := false
	store.placeOrder = func(context.Context, int, string, string, string, db.PaymentRecordInput) (db.CheckoutPlacement, error) {
		placed = true
		return db.CheckoutPlacement{}, errors.New("should not place a replayed order")
	}
	svc := newWithStore(store, &fakePaymentService{supported: false})

	orderID, summary, err := svc.CheckoutWithPayment(t.Context(), 7, "", "retired_method", "idem-key")
	if err != nil {
		t.Fatalf("replay error = %v", err)
	}
	if orderID != 77 {
		t.Fatalf("order id = %d, want 77", orderID)
	}
	if summary.Total != 2810 || summary.DiscountCode != "SAVE500" || summary.DiscountAmount != 500 {
		t.Fatalf("summary = %+v, want replay totals", summary)
	}
	if placed {
		t.Fatal("replayed checkout attempted to place another order")
	}
}

// Changing the cart after a checkout was prepared must not place an order for
// the stale snapshot; the checkout is re-prepared from the current cart.
func TestCheckoutWithPayment_RepricesAfterCartChange(t *testing.T) {
	svc, store, cleanup := newTestService(t)
	defer cleanup()

	userID, productID := createUserAndProduct(t, store, 5)
	if err := store.AddToCart(t.Context(), userID, productID, 2); err != nil {
		t.Fatalf("add to cart error = %v", err)
	}

	key := "snapshot-key"
	if err := svc.Prepare(t.Context(), userID, key); err != nil {
		t.Fatalf("prepare error = %v", err)
	}

	if err := store.UpdateCartQuantity(t.Context(), userID, productID, 1); err != nil {
		t.Fatalf("update cart quantity error = %v", err)
	}

	orderID, summary, err := svc.CheckoutWithPayment(t.Context(), userID, "Nairobi", paymentsvc.MethodCashOnDelivery, key)
	if err != nil {
		t.Fatalf("checkout error = %v", err)
	}
	if orderID == 0 {
		t.Fatal("expected non-zero order id")
	}
	if summary.Total != 1730 {
		t.Fatalf("summary total = %s, want 17.30", summary.Total)
	}

	orders, err := store.ListOrdersByUser(t.Context(), userID)
	if err != nil {
		t.Fatalf("list orders error = %v", err)
	}
	if len(orders) != 1 {
		t.Fatalf("orders length = %d, want 1", len(orders))
	}
	if len(orders[0].Items) != 1 {
		t.Fatalf("order items length = %d, want 1", len(orders[0].Items))
	}
	if orders[0].Items[0].Quantity != 1 {
		t.Fatalf("order quantity = %d, want 1", orders[0].Items[0].Quantity)
	}

	checkout, err := store.GetCheckoutByToken(t.Context(), userID, key)
	if err != nil {
		t.Fatalf("get checkout error = %v", err)
	}
	if checkout == nil {
		t.Fatal("expected checkout after completion")
	}
	if checkout.Status != db.CheckoutStatusCompleted {
		t.Fatalf("checkout status = %q, want %q", checkout.Status, db.CheckoutStatusCompleted)
	}
	if !checkout.OrderID.Valid || int(checkout.OrderID.Int64) != int(orderID) {
		t.Fatalf("checkout order id = %v, want %d", checkout.OrderID, orderID)
	}
}

func TestCheckoutWithPayment_CompletedTokenCannotBeReused(t *testing.T) {
	svc, store, cleanup := newTestService(t)
	defer cleanup()

	userID, productID := createUserAndProduct(t, store, 5)
	_ = store.AddToCart(t.Context(), userID, productID, 1)
	key := "single-use"
	if _, _, err := svc.CheckoutWithPayment(t.Context(), userID, "Nairobi", "", key); err != nil {
		t.Fatalf("first checkout: %v", err)
	}
	state, err := svc.PreparedCheckout(t.Context(), userID, key)
	if err != ErrCartEmpty {
		t.Fatalf("prepared completed checkout = %+v, %v; want ErrCartEmpty", state, err)
	}
}

type fakeCheckoutStore struct {
	settings          db.CommerceSettings
	checkout          *db.Checkout
	latest            *db.Checkout
	existingPlacement *db.CheckoutPlacement
	validateDiscount  func(ctx context.Context, code string, subtotal money.Cents, now time.Time) (*db.DiscountCode, money.Cents, error)
	updateDiscount    func(ctx context.Context, userID int, token string, discountCode string, discountAmount, shippingFee, taxAmount, totalAmount money.Cents) (*db.Checkout, error)
	placeOrder        func(ctx context.Context, userID int, checkoutToken string, deliveryAddress string, deliveryNotice string, payment db.PaymentRecordInput) (db.CheckoutPlacement, error)
}

func (f *fakeCheckoutStore) GetCommerceSettings(context.Context) (db.CommerceSettings, error) {
	return f.settings, nil
}

func (f *fakeCheckoutStore) GetCartItemsForCheckout(context.Context, int, string) ([]db.CartItem, money.Cents, error) {
	return nil, 0, nil
}

func (f *fakeCheckoutStore) GetCheckoutByToken(context.Context, int, string) (*db.Checkout, error) {
	return f.checkout, nil
}

func (f *fakeCheckoutStore) GetLatestOpenCheckout(context.Context, int) (*db.Checkout, error) {
	if f.latest != nil {
		return f.latest, nil
	}
	return f.checkout, nil
}

func (f *fakeCheckoutStore) GetCheckoutPlacementByIdempotency(context.Context, int, string) (*db.CheckoutPlacement, error) {
	return f.existingPlacement, nil
}

func (f *fakeCheckoutStore) PlaceOrderFromCheckoutWithPayment(ctx context.Context, userID int, checkoutToken string, deliveryAddress string, deliveryNotice string, payment db.PaymentRecordInput) (db.CheckoutPlacement, error) {
	if f.placeOrder != nil {
		return f.placeOrder(ctx, userID, checkoutToken, deliveryAddress, deliveryNotice, payment)
	}
	return db.CheckoutPlacement{}, nil
}

func (f *fakeCheckoutStore) ReserveCartForCheckout(context.Context, int, string, time.Time) error {
	return nil
}

func (f *fakeCheckoutStore) InvalidateCheckoutForCurrencyPrecision(context.Context, int, string) error {
	return nil
}

func (f *fakeCheckoutStore) UpdateCheckoutDraft(context.Context, int, string, string, string) (*db.Checkout, error) {
	return f.checkout, nil
}

func (f *fakeCheckoutStore) ValidateDiscountCode(ctx context.Context, code string, subtotal money.Cents, now time.Time) (*db.DiscountCode, money.Cents, error) {
	if f.validateDiscount != nil {
		return f.validateDiscount(ctx, code, subtotal, now)
	}
	return nil, 0, db.ErrDiscountNotFound
}

func (f *fakeCheckoutStore) UpdateCheckoutDiscount(ctx context.Context, userID int, token string, discountCode string, discountAmount, shippingFee, taxAmount, totalAmount money.Cents) (*db.Checkout, error) {
	if f.updateDiscount != nil {
		return f.updateDiscount(ctx, userID, token, discountCode, discountAmount, shippingFee, taxAmount, totalAmount)
	}
	if f.checkout == nil {
		return nil, db.ErrCheckoutNotFound
	}
	updated := *f.checkout
	updated.DiscountCode = strings.TrimSpace(discountCode)
	updated.DiscountAmount = discountAmount
	updated.ShippingFee = shippingFee
	updated.TaxAmount = taxAmount
	updated.TotalAmount = totalAmount
	return &updated, nil
}

func (f *fakeCheckoutStore) UpsertCheckout(context.Context, int, db.CheckoutInput) (*db.Checkout, error) {
	return f.checkout, nil
}

type fakePaymentService struct {
	supported bool
	record    db.PaymentRecordInput
	buildErr  error
	key       string
	keyErr    error
}

func (f *fakePaymentService) BuildRecord(_ context.Context, method string, totalAmount money.Cents, currency string) (db.PaymentRecordInput, error) {
	if f.buildErr != nil {
		return db.PaymentRecordInput{}, f.buildErr
	}
	record := f.record
	if record.Method == "" {
		record.Method = method
		record.Amount = totalAmount
		record.Currency = currency
		record.Status = db.PaymentStatusPending
	}
	return record, nil
}

func (f *fakePaymentService) GenerateIdempotencyKey() (string, error) {
	if f.keyErr != nil {
		return "", f.keyErr
	}
	if f.key != "" {
		return f.key, nil
	}
	return "test-idempotency-key", nil
}

func (f *fakePaymentService) IsSupportedMethod(context.Context, string, string) bool {
	return f.supported
}

func newFakeCheckoutStore(checkout *db.Checkout) *fakeCheckoutStore {
	return &fakeCheckoutStore{
		settings: db.CommerceSettings{
			Currency:              "USD",
			ShippingFlat:          650,
			FreeShippingThreshold: 8000,
			TaxRateBP:             800,
		},
		checkout: checkout,
	}
}

func openTestCheckout(token string) *db.Checkout {
	return &db.Checkout{
		Token:          token,
		Status:         db.CheckoutStatusOpen,
		Currency:       "USD",
		SubtotalAmount: 2000,
		ShippingFee:    650,
		TaxAmount:      160,
		TotalAmount:    2810,
		ExpiresAt:      time.Now().Add(time.Hour),
		Lines: []db.CheckoutLine{{
			ProductID:   1,
			ProductName: "Product A",
			Quantity:    1,
			UnitPrice:   2000,
			LineTotal:   2000,
		}},
	}
}

func TestApplyDiscount_AppliesValidCode(t *testing.T) {
	store := newFakeCheckoutStore(openTestCheckout("tok-1"))
	var (
		updatedUserID   int
		updatedToken    string
		updatedCode     string
		updatedAmount   money.Cents
		updatedShipping money.Cents
		updatedTax      money.Cents
		updatedTotal    money.Cents
	)
	store.validateDiscount = func(_ context.Context, code string, subtotal money.Cents, _ time.Time) (*db.DiscountCode, money.Cents, error) {
		if code != "save500" {
			t.Errorf("validated code = %q, want save500", code)
		}
		if subtotal != 2000 {
			t.Errorf("validated subtotal = %d, want 2000", subtotal)
		}
		return &db.DiscountCode{ID: 1, Code: "SAVE500", Kind: db.DiscountKindFixed, AmountValue: 500, Active: true}, 500, nil
	}
	store.updateDiscount = func(_ context.Context, userID int, token string, code string, amount, shipping, tax, total money.Cents) (*db.Checkout, error) {
		updatedUserID, updatedToken, updatedCode = userID, token, code
		updatedAmount, updatedShipping, updatedTax, updatedTotal = amount, shipping, tax, total
		updated := *store.checkout
		updated.DiscountCode = code
		updated.DiscountAmount = amount
		updated.ShippingFee = shipping
		updated.TaxAmount = tax
		updated.TotalAmount = total
		return &updated, nil
	}

	svc := newWithStore(store, &fakePaymentService{supported: true})
	state, err := svc.ApplyDiscount(t.Context(), 7, " tok-1 ", " save500 ")
	if err != nil {
		t.Fatalf("apply discount: %v", err)
	}
	if state.Token != "tok-1" {
		t.Fatalf("state token = %q, want tok-1", state.Token)
	}
	if state.Summary.DiscountCode != "SAVE500" || state.Summary.DiscountAmount != 500 {
		t.Fatalf("summary discount = %q/%d, want SAVE500/500", state.Summary.DiscountCode, state.Summary.DiscountAmount)
	}
	if state.Summary.ShippingFee != 650 || state.Summary.TaxAmount != 120 || state.Summary.Total != 2270 {
		t.Fatalf("summary = %+v, want shipping 650 tax 120 total 2270", state.Summary)
	}
	if updatedUserID != 7 || updatedToken != "tok-1" || updatedCode != "SAVE500" ||
		updatedAmount != 500 || updatedShipping != 650 || updatedTax != 120 || updatedTotal != 2270 {
		t.Fatalf("update args = user %d token %q code %q amount %d shipping %d tax %d total %d",
			updatedUserID, updatedToken, updatedCode, updatedAmount, updatedShipping, updatedTax, updatedTotal)
	}
}

func TestApplyDiscount_ClearsWithEmptyCode(t *testing.T) {
	checkout := openTestCheckout("tok-clear")
	checkout.DiscountCode = "SAVE500"
	checkout.DiscountAmount = 500
	checkout.TaxAmount = 120
	checkout.TotalAmount = 2270
	store := newFakeCheckoutStore(checkout)
	var (
		updatedCode     string
		updatedAmount   money.Cents
		updatedShipping money.Cents
		updatedTax      money.Cents
		updatedTotal    money.Cents
	)
	store.updateDiscount = func(_ context.Context, _ int, _ string, code string, amount, shipping, tax, total money.Cents) (*db.Checkout, error) {
		updatedCode, updatedAmount = code, amount
		updatedShipping, updatedTax, updatedTotal = shipping, tax, total
		updated := *store.checkout
		updated.DiscountCode = code
		updated.DiscountAmount = amount
		updated.ShippingFee = shipping
		updated.TaxAmount = tax
		updated.TotalAmount = total
		return &updated, nil
	}

	svc := newWithStore(store, &fakePaymentService{supported: true})
	state, err := svc.ApplyDiscount(t.Context(), 7, "tok-clear", "   ")
	if err != nil {
		t.Fatalf("clear discount: %v", err)
	}
	if updatedCode != "" || updatedAmount != 0 || updatedShipping != 650 || updatedTax != 160 || updatedTotal != 2810 {
		t.Fatalf("update args = code %q amount %d shipping %d tax %d total %d",
			updatedCode, updatedAmount, updatedShipping, updatedTax, updatedTotal)
	}
	if state.Summary.DiscountCode != "" || state.Summary.DiscountAmount != 0 ||
		state.Summary.ShippingFee != 650 || state.Summary.TaxAmount != 160 || state.Summary.Total != 2810 {
		t.Fatalf("summary = %+v, want undiscounted totals", state.Summary)
	}
}

func TestApplyDiscount_ResolvesEmptyToken(t *testing.T) {
	store := newFakeCheckoutStore(openTestCheckout("latest-token"))
	store.latest = store.checkout
	store.validateDiscount = func(context.Context, string, money.Cents, time.Time) (*db.DiscountCode, money.Cents, error) {
		return &db.DiscountCode{Code: "SAVE500", Kind: db.DiscountKindFixed, AmountValue: 500, Active: true}, 500, nil
	}

	svc := newWithStore(store, &fakePaymentService{supported: true})
	state, err := svc.ApplyDiscount(t.Context(), 7, "", "SAVE500")
	if err != nil {
		t.Fatalf("apply discount: %v", err)
	}
	if state.Token != "latest-token" {
		t.Fatalf("state token = %q, want latest-token", state.Token)
	}
	if state.Summary.DiscountCode != "SAVE500" || state.Summary.DiscountAmount != 500 {
		t.Fatalf("summary discount = %q/%d, want SAVE500/500", state.Summary.DiscountCode, state.Summary.DiscountAmount)
	}
}

func TestApplyDiscount_RejectsMalformedCodeBeforeLookup(t *testing.T) {
	store := newFakeCheckoutStore(openTestCheckout("tok-malformed"))
	validated := false
	store.validateDiscount = func(context.Context, string, money.Cents, time.Time) (*db.DiscountCode, money.Cents, error) {
		validated = true
		return nil, 0, db.ErrDiscountNotFound
	}
	svc := newWithStore(store, &fakePaymentService{supported: true})

	for _, code := range []string{"bad code!", "x", "CAFÉ"} {
		state, err := svc.ApplyDiscount(t.Context(), 7, "tok-malformed", code)
		if !errors.Is(err, ErrDiscountInvalid) {
			t.Fatalf("ApplyDiscount(%q) error = %v, want ErrDiscountInvalid", code, err)
		}
		if state.Token != "" || len(state.Items) != 0 || state.Summary != (Summary{}) || !state.ExpiresAt.IsZero() {
			t.Fatalf("ApplyDiscount(%q) state = %+v, want empty", code, state)
		}
	}
	if validated {
		t.Fatal("malformed code reached the store lookup")
	}
}

func TestApplyDiscount_MapsValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{name: "not found", err: db.ErrDiscountNotFound, want: ErrDiscountNotFound},
		{name: "invalid", err: db.ErrDiscountInvalid, want: ErrDiscountInvalid},
		{name: "inactive", err: db.ErrDiscountInactive, want: ErrDiscountInactive},
		{name: "expired", err: db.ErrDiscountExpired, want: ErrDiscountExpired},
		{name: "minimum subtotal", err: db.ErrDiscountMinSubtotal, want: ErrDiscountMinSubtotal},
		{name: "usage limit", err: db.ErrDiscountUsageLimit, want: ErrDiscountUsageLimit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeCheckoutStore(openTestCheckout("tok-err"))
			store.validateDiscount = func(context.Context, string, money.Cents, time.Time) (*db.DiscountCode, money.Cents, error) {
				return nil, 0, fmt.Errorf("validate discount: %w", tc.err)
			}
			svc := newWithStore(store, &fakePaymentService{supported: true})
			state, err := svc.ApplyDiscount(t.Context(), 7, "tok-err", "BADCODE")
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if state.Token != "" || len(state.Items) != 0 || state.Summary != (Summary{}) {
				t.Fatalf("state = %+v, want empty", state)
			}
		})
	}
}

func TestApplyDiscount_MapsCheckoutStoreErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{name: "checkout not found", err: db.ErrCheckoutNotFound, want: ErrCartEmpty},
		{name: "checkout currency changed", err: db.ErrCheckoutCurrencyChanged, want: ErrCartEmpty},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeCheckoutStore(openTestCheckout("tok-update"))
			store.validateDiscount = func(context.Context, string, money.Cents, time.Time) (*db.DiscountCode, money.Cents, error) {
				return &db.DiscountCode{Code: "SAVE500", Kind: db.DiscountKindFixed, AmountValue: 500, Active: true}, 500, nil
			}
			store.updateDiscount = func(context.Context, int, string, string, money.Cents, money.Cents, money.Cents, money.Cents) (*db.Checkout, error) {
				return nil, tc.err
			}
			svc := newWithStore(store, &fakePaymentService{supported: true})
			_, err := svc.ApplyDiscount(t.Context(), 7, "tok-update", "SAVE500")
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCheckoutWithPayment_MapsDiscountUsageLimit(t *testing.T) {
	store := newFakeCheckoutStore(openTestCheckout("pay-token"))
	store.placeOrder = func(context.Context, int, string, string, string, db.PaymentRecordInput) (db.CheckoutPlacement, error) {
		return db.CheckoutPlacement{}, fmt.Errorf("place order: %w", db.ErrDiscountUsageLimit)
	}
	payments := &fakePaymentService{
		supported: true,
		record:    db.PaymentRecordInput{Method: paymentsvc.MethodCashOnDelivery, Status: db.PaymentStatusPending},
	}
	svc := newWithStore(store, payments)

	orderID, summary, err := svc.CheckoutWithPayment(t.Context(), 7, "Nairobi", paymentsvc.MethodCashOnDelivery, "idem-key")
	if !errors.Is(err, ErrDiscountUsageLimit) {
		t.Fatalf("error = %v, want ErrDiscountUsageLimit", err)
	}
	if orderID != 0 || summary != (Summary{}) {
		t.Fatalf("order/summary = %d/%+v, want zero values", orderID, summary)
	}
}
