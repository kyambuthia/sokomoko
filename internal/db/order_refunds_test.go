package db

import (
	"errors"
	"fmt"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/money"
)

func insertTestOrder(t *testing.T, s *Store, userID int, status, partnerStatus, deliveryStatus string, total money.Cents) int {
	t.Helper()
	var orderID int
	if err := s.DB.QueryRowContext(t.Context(), `
		INSERT INTO orders
		    (user_id, status, partner_status, delivery_status, inventory_state, currency,
		     subtotal_cents, shipping_cents, tax_cents, total_cents, delivery_address)
		VALUES ($1, $2, $3, $4, 'allocated', 'KES', $5, 0, 0, $5, '1 Test Road')
		RETURNING id`,
		userID, status, partnerStatus, deliveryStatus, int64(total),
	).Scan(&orderID); err != nil {
		t.Fatalf("insert order: %v", err)
	}
	return orderID
}

func insertTestPayment(t *testing.T, s *Store, orderID, userID int, method, provider, status string, amount money.Cents) int {
	t.Helper()
	var paymentID int
	if err := s.DB.QueryRowContext(t.Context(), `
		INSERT INTO payments
		    (order_id, user_id, method, provider, status, currency, amount_cents)
		VALUES ($1, $2, $3, $4, $5, 'KES', $6)
		RETURNING id`,
		orderID, userID, method, provider, status, int64(amount),
	).Scan(&paymentID); err != nil {
		t.Fatalf("insert payment: %v", err)
	}
	return paymentID
}

func insertTestAttempt(t *testing.T, s *Store, paymentID int, status, requestReference string) int {
	t.Helper()
	var attemptID int
	if err := s.DB.QueryRowContext(t.Context(), `
		INSERT INTO payment_attempts (payment_id, status, request_reference)
		VALUES ($1, $2, $3)
		RETURNING id`,
		paymentID, status, requestReference,
	).Scan(&attemptID); err != nil {
		t.Fatalf("insert payment attempt: %v", err)
	}
	return attemptID
}

func insertTestException(t *testing.T, s *Store, paymentID, attemptID int, reason, status string, affectsPayment bool) int {
	t.Helper()
	var exceptionID int
	if err := s.DB.QueryRowContext(t.Context(), `
		INSERT INTO payment_exceptions
		    (payment_id, attempt_id, reason, status, affects_payment, provider, currency,
		     amount_cents, request_reference)
		VALUES ($1, $2, $3, $4, $5, 'mpesa', 'KES', 100, 'test-reference')
		RETURNING id`,
		paymentID, attemptID, reason, status, affectsPayment,
	).Scan(&exceptionID); err != nil {
		t.Fatalf("insert payment exception: %v", err)
	}
	return exceptionID
}

func TestPaymentExceptionReasonSupportsCancelledOrder(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)
	orderID := insertTestOrder(t, s, userID, OrderStatusPending, "new", "queued", 100)
	paymentID := insertTestPayment(t, s, orderID, userID, "mpesa", "mpesa", PaymentStatusCaptured, 100)
	attemptID := insertTestAttempt(t, s, paymentID, "completed", "valid-reference")

	insertTestException(t, s, paymentID, attemptID, "cancelled_order", "open", true)

	invalidAttemptID := insertTestAttempt(t, s, paymentID, "completed", "invalid-reference")
	_, err := s.DB.ExecContext(t.Context(), `
		INSERT INTO payment_exceptions
		    (payment_id, attempt_id, reason, provider, currency, amount_cents, request_reference)
		VALUES ($1, $2, 'not_a_reason', 'mpesa', 'KES', 100, 'invalid-reference')`,
		paymentID, invalidAttemptID)
	if err == nil {
		t.Fatal("payment exception reason check accepted an unknown reason")
	}
}

func TestCancelPaidOnlineOrderOpensRefundException(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)
	orderID := insertTestOrder(t, s, userID, OrderStatusPending, "new", "queued", 1250)
	paymentID := insertTestPayment(t, s, orderID, userID, "mpesa", "mpesa", PaymentStatusCaptured, 1250)
	succeededAttemptID := insertTestAttempt(t, s, paymentID, "completed", "succeeded-request")
	insertTestAttempt(t, s, paymentID, "failed", "later-request")

	if err := s.UpdateOrderByAdmin(t.Context(), orderID, OrderStatusCancelled, "cancelled", "queued", ""); err != nil {
		t.Fatalf("cancel paid order: %v", err)
	}

	var exceptionID, attemptID int
	var reason, status, provider, currency, requestReference string
	var amount int64
	var affectsPayment bool
	if err := s.DB.QueryRowContext(t.Context(), `
		SELECT id, attempt_id, reason, status, affects_payment, provider, currency,
		       amount_cents, request_reference
		FROM payment_exceptions
		WHERE payment_id = $1`, paymentID,
	).Scan(&exceptionID, &attemptID, &reason, &status, &affectsPayment, &provider, &currency, &amount, &requestReference); err != nil {
		t.Fatalf("load cancellation exception: %v", err)
	}
	if attemptID != succeededAttemptID || reason != "cancelled_order" || status != "open" || !affectsPayment {
		t.Fatalf("exception = attempt %d reason %q status %q affects %v", attemptID, reason, status, affectsPayment)
	}
	if provider != "mpesa" || currency != "KES" || amount != 1250 || requestReference != "succeeded-request" {
		t.Fatalf("exception payment fields = provider %q currency %q amount %d reference %q",
			provider, currency, amount, requestReference)
	}

	// Repeating the same cancellation must not queue a second refund.
	if err := s.UpdateOrderByAdmin(t.Context(), orderID, OrderStatusCancelled, "cancelled", "queued", ""); err != nil {
		t.Fatalf("repeat cancel: %v", err)
	}
	var count int
	if err := s.DB.QueryRowContext(t.Context(),
		"SELECT count(*) FROM payment_exceptions WHERE payment_id = $1", paymentID,
	).Scan(&count); err != nil || count != 1 {
		t.Fatalf("exception count after repeat cancel = %d, %v", count, err)
	}

	if err := s.SetPaymentExceptionStatus(t.Context(), exceptionID, "refunded", "refund-reference", ""); err != nil {
		t.Fatalf("mark cancellation exception refunded: %v", err)
	}
	var paymentStatus string
	if err := s.DB.QueryRowContext(t.Context(),
		"SELECT status FROM payments WHERE id = $1", paymentID,
	).Scan(&paymentStatus); err != nil || paymentStatus != PaymentStatusRefunded {
		t.Fatalf("payment status after refund = %q, %v", paymentStatus, err)
	}
}

func TestCancelPaidOnlineOrderKeepsExistingUnresolvedException(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)
	orderID := insertTestOrder(t, s, userID, OrderStatusPending, "new", "queued", 900)
	paymentID := insertTestPayment(t, s, orderID, userID, "mpesa", "mpesa", PaymentStatusCaptured, 900)
	attemptID := insertTestAttempt(t, s, paymentID, "completed", "existing-request")
	insertTestException(t, s, paymentID, attemptID, "amount_mismatch", "open", true)

	if err := s.UpdateOrderByAdmin(t.Context(), orderID, OrderStatusCancelled, "cancelled", "queued", ""); err != nil {
		t.Fatalf("cancel order with existing exception: %v", err)
	}

	var count int
	var reason string
	if err := s.DB.QueryRowContext(t.Context(), `
		SELECT count(*), min(reason) FROM payment_exceptions WHERE payment_id = $1`,
		paymentID,
	).Scan(&count, &reason); err != nil {
		t.Fatal(err)
	}
	if count != 1 || reason != "amount_mismatch" {
		t.Fatalf("exceptions = %d reason %q, want the existing unresolved exception", count, reason)
	}
}

func TestUpdateOrderByAdminRejectsContradictoryStates(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)
	cases := []struct {
		name           string
		status         string
		partnerStatus  string
		deliveryStatus string
	}{
		{"cancelled partner completed", OrderStatusCancelled, "completed", "queued"},
		{"cancelled delivery delivered", OrderStatusCancelled, "cancelled", "delivered"},
		{"partner cancelled active order", OrderStatusShipped, "cancelled", "shipped"},
		{"delivered partner cancelled", OrderStatusDelivered, "cancelled", "shipped"},
		{"delivered delivery queued", OrderStatusDelivered, "completed", "queued"},
		{"pending delivery shipped", OrderStatusPending, "new", "shipped"},
		{"cancelled delivery shipped", OrderStatusCancelled, "cancelled", "shipped"},
		{"shipped delivery delivered", OrderStatusShipped, "dispatched", "delivered"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orderID := insertTestOrder(t, s, userID, OrderStatusPending, "new", "queued", 100)
			err := s.UpdateOrderByAdmin(t.Context(), orderID, tc.status, tc.partnerStatus, tc.deliveryStatus, "")
			if !errors.Is(err, ErrInvalidOrderState) {
				t.Fatalf("UpdateOrderByAdmin(%q,%q,%q) = %v, want ErrInvalidOrderState",
					tc.status, tc.partnerStatus, tc.deliveryStatus, err)
			}
			var status, partner, delivery string
			if err := s.DB.QueryRowContext(t.Context(),
				"SELECT status, partner_status, delivery_status FROM orders WHERE id = $1", orderID,
			).Scan(&status, &partner, &delivery); err != nil {
				t.Fatal(err)
			}
			if status != OrderStatusPending || partner != "new" || delivery != "queued" {
				t.Fatalf("rejected update changed order to %s/%s/%s", status, partner, delivery)
			}
		})
	}
}

func TestUpdateOrderByAdminKeepsLegitimateCrossAxisCompletion(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)

	deliveryCompleted := insertTestOrder(t, s, userID, OrderStatusPending, "new", "queued", 100)
	if err := s.UpdateOrderByAdmin(t.Context(), deliveryCompleted, OrderStatusShipped, "dispatched", "shipped", ""); err != nil {
		t.Fatalf("ship order: %v", err)
	}
	if err := s.UpdateOrderByAdmin(t.Context(), deliveryCompleted, OrderStatusShipped, "completed", "delivered", ""); err != nil {
		t.Fatalf("complete delivery without changing order status: %v", err)
	}

	cancelledAfterDispatch := insertTestOrder(t, s, userID, OrderStatusPending, "new", "queued", 100)
	if err := s.UpdateOrderByAdmin(t.Context(), cancelledAfterDispatch, OrderStatusShipped, "dispatched", "shipped", ""); err != nil {
		t.Fatalf("ship order before cancellation: %v", err)
	}
	if err := s.UpdateOrderByAdmin(t.Context(), cancelledAfterDispatch, OrderStatusCancelled, "cancelled", "shipped", ""); err != nil {
		t.Fatalf("cancel shipped order while retaining delivery history: %v", err)
	}
}

func TestCourierDeliveryCompletionMarksPartnerCompleted(t *testing.T) {
	s := newTestStore(t)
	buyer := mustCreateUser(t, s, RoleUser)
	admin := mustCreateUser(t, s, RoleAdmin)
	rider := mustCreateUser(t, s, RoleCourier)
	productID := mustCreateProduct(t, s, 100, 1)
	if err := s.AddToCart(t.Context(), buyer, productID, 1); err != nil {
		t.Fatal(err)
	}
	orderID, err := s.PlaceOrderFromCart(t.Context(), buyer, "1 Courier Road")
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"accepted", "packing", "dispatched"} {
		if err := s.UpdateOrderFulfillment(t.Context(), int(orderID), step, "queued", ""); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
	}
	if err := s.AssignCourierToOrder(t.Context(), int(orderID), rider, admin); err != nil {
		t.Fatalf("assign courier: %v", err)
	}
	deliveries, err := s.ListCourierDeliveries(t.Context(), rider)
	if err != nil || len(deliveries) != 1 {
		t.Fatalf("deliveries = %+v, %v", deliveries, err)
	}
	for _, step := range []string{CourierDeliveryPickedUp, CourierDeliveryOutForDelivery, CourierDeliveryDelivered} {
		if err := s.UpdateCourierDelivery(t.Context(), deliveries[0].ID, rider, step, ""); err != nil {
			t.Fatalf("courier %s: %v", step, err)
		}
	}

	var status, partnerStatus, deliveryStatus string
	if err := s.DB.QueryRowContext(t.Context(), `
		SELECT status, partner_status, delivery_status FROM orders WHERE id = $1`, orderID,
	).Scan(&status, &partnerStatus, &deliveryStatus); err != nil {
		t.Fatal(err)
	}
	if status != OrderStatusDelivered || partnerStatus != "completed" || deliveryStatus != "delivered" {
		t.Fatalf("delivered order = %s/%s/%s, want delivered/completed/delivered",
			status, partnerStatus, deliveryStatus)
	}
}

func TestSalesRevenueExcludesCancelledAndUnrefundedExceptions(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)

	onlineOrder := func(status string, amount money.Cents) (int, int, int) {
		orderID := insertTestOrder(t, s, userID, status, "new", "queued", amount)
		paymentID := insertTestPayment(t, s, orderID, userID, "mpesa", "mpesa", PaymentStatusCaptured, amount)
		attemptID := insertTestAttempt(t, s, paymentID, "completed", fmt.Sprintf("revenue-reference-%d", orderID))
		return orderID, paymentID, attemptID
	}

	_, _, _ = onlineOrder(OrderStatusProcessing, 1000)
	_, _, _ = onlineOrder(OrderStatusCancelled, 2000)
	_, latePayment, lateAttempt := onlineOrder(OrderStatusProcessing, 3000)
	insertTestException(t, s, latePayment, lateAttempt, "late_capture", "open", false)
	_, cancelledPayment, cancelledAttempt := onlineOrder(OrderStatusProcessing, 4000)
	insertTestException(t, s, cancelledPayment, cancelledAttempt, "cancelled_order", "open", true)
	_, mismatchPayment, mismatchAttempt := onlineOrder(OrderStatusProcessing, 5000)
	insertTestException(t, s, mismatchPayment, mismatchAttempt, "amount_mismatch", "open", true)
	_, nonAffectingMismatchPayment, nonAffectingMismatchAttempt := onlineOrder(OrderStatusProcessing, 6000)
	insertTestException(t, s, nonAffectingMismatchPayment, nonAffectingMismatchAttempt, "amount_mismatch", "open", false)
	_, duplicatePayment, duplicateAttempt := onlineOrder(OrderStatusProcessing, 7000)
	insertTestException(t, s, duplicatePayment, duplicateAttempt, "duplicate_charge", "open", false)

	cashOrderID := insertTestOrder(t, s, userID, OrderStatusProcessing, "accepted", "processing", 800)
	insertTestPayment(t, s, cashOrderID, userID, "cash_on_delivery", "manual", PaymentStatusPending, 800)
	cancelledCashOrderID := insertTestOrder(t, s, userID, OrderStatusCancelled, "cancelled", "queued", 900)
	insertTestPayment(t, s, cancelledCashOrderID, userID, "cash_on_delivery", "manual", PaymentStatusPending, 900)

	revenue, _, err := s.GetOrderReportData(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const want = money.Cents(1000 + 6000 + 7000 + 800)
	if revenue != want {
		t.Fatalf("revenue = %d, want %d", revenue, want)
	}
}
