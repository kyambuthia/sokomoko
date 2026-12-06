package db

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/money"
)

func TestIsValidDiscountCode(t *testing.T) {
	valid := []string{"AB", "save10", " SAVE-10 ", "A_B", "ABCDEFGHIJKLMNOPQRSTUVWXYZABCDEFGHIJKLMN"}
	for _, code := range valid {
		if !IsValidDiscountCode(code) {
			t.Fatalf("IsValidDiscountCode(%q) = false, want true", code)
		}
	}
	invalid := []string{"", "A", "ABCDEFGHIJKLMNOPQRSTUVWXYZABCDEFGHIJKLMNO", "bad code!", "CAFÉ", "SAVE.10"}
	for _, code := range invalid {
		if IsValidDiscountCode(code) {
			t.Fatalf("IsValidDiscountCode(%q) = true, want false", code)
		}
	}
}

func TestValidateDiscountCodeRejectsMalformedBeforeLookup(t *testing.T) {
	s := &Store{}
	for _, code := range []string{"bad code!", "A", "CAFÉ"} {
		if _, _, err := s.ValidateDiscountCode(t.Context(), code, 1000, time.Now()); !errors.Is(err, ErrDiscountInvalid) {
			t.Fatalf("ValidateDiscountCode(%q) error = %v, want ErrDiscountInvalid", code, err)
		}
	}
}

func TestCreateDiscountCode(t *testing.T) {
	s := newTestStore(t)

	created, err := s.CreateDiscountCode(t.Context(), DiscountCode{
		Code:             "  save10 ",
		Kind:             DiscountKindPercent,
		AmountValue:      10,
		MinSubtotalCents: 500,
		MaxUses:          sql.NullInt64{Int64: 5, Valid: true},
		Active:           true,
	})
	if err != nil {
		t.Fatalf("create discount code: %v", err)
	}
	if created.ID <= 0 || created.Code != "SAVE10" || created.Kind != DiscountKindPercent ||
		created.AmountValue != 10 || created.MinSubtotalCents != 500 ||
		!created.MaxUses.Valid || created.MaxUses.Int64 != 5 ||
		created.UsesCount != 0 || !created.Active ||
		created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("created discount code = %+v", created)
	}

	_, err = s.CreateDiscountCode(t.Context(), DiscountCode{
		Code:        "Save10",
		Kind:        DiscountKindPercent,
		AmountValue: 10,
		Active:      true,
	})
	if !errors.Is(err, ErrDiscountInvalid) {
		t.Fatalf("duplicate error = %v, want ErrDiscountInvalid", err)
	}
	if !IsUniqueConstraintError(err) {
		t.Fatalf("duplicate error = %v, want unique constraint", err)
	}

	_, err = s.CreateDiscountCode(t.Context(), DiscountCode{
		Code:        "TOOBIG",
		Kind:        DiscountKindPercent,
		AmountValue: 101,
		Active:      true,
	})
	if !errors.Is(err, ErrDiscountInvalid) {
		t.Fatalf("invalid percent error = %v, want ErrDiscountInvalid", err)
	}
}

func TestCalculateDiscount(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	expired := sql.NullTime{Time: now.Add(-time.Minute), Valid: true}
	limited := sql.NullInt64{Int64: 2, Valid: true}

	cases := []struct {
		name     string
		discount DiscountCode
		subtotal money.Cents
		want     money.Cents
		wantErr  error
	}{
		{
			name:     "percent rounds half up",
			discount: DiscountCode{Kind: DiscountKindPercent, AmountValue: 10, Active: true},
			subtotal: 1999,
			want:     200,
		},
		{
			name:     "percent half cent rounds up",
			discount: DiscountCode{Kind: DiscountKindPercent, AmountValue: 10, Active: true},
			subtotal: 5,
			want:     1,
		},
		{
			name:     "fixed cents",
			discount: DiscountCode{Kind: DiscountKindFixed, AmountValue: 500, Active: true},
			subtotal: 1999,
			want:     500,
		},
		{
			name:     "fixed clamped to subtotal",
			discount: DiscountCode{Kind: DiscountKindFixed, AmountValue: 500, Active: true},
			subtotal: 300,
			want:     300,
		},
		{
			name:     "minimum subtotal",
			discount: DiscountCode{Kind: DiscountKindPercent, AmountValue: 10, MinSubtotalCents: 1000, Active: true},
			subtotal: 999,
			wantErr:  ErrDiscountMinSubtotal,
		},
		{
			name:     "expired",
			discount: DiscountCode{Kind: DiscountKindPercent, AmountValue: 10, Active: true, ExpiresAt: expired},
			subtotal: 999,
			wantErr:  ErrDiscountExpired,
		},
		{
			name:     "inactive",
			discount: DiscountCode{Kind: DiscountKindPercent, AmountValue: 10, Active: false},
			subtotal: 999,
			wantErr:  ErrDiscountInactive,
		},
		{
			name:     "max uses",
			discount: DiscountCode{Kind: DiscountKindPercent, AmountValue: 10, MaxUses: limited, UsesCount: 2, Active: true},
			subtotal: 999,
			wantErr:  ErrDiscountUsageLimit,
		},
		{
			name:     "invalid percent",
			discount: DiscountCode{Kind: DiscountKindPercent, AmountValue: 101, Active: true},
			subtotal: 999,
			wantErr:  ErrDiscountInvalid,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CalculateDiscount(tc.discount, tc.subtotal, now)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("amount = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestListDiscountCodes(t *testing.T) {
	s := newTestStore(t)
	first := mustCreateDiscount(t, s, "FIRST", DiscountKindPercent, 5)
	second := mustCreateDiscount(t, s, "SECOND", DiscountKindPercent, 10)
	third := mustCreateDiscount(t, s, "THIRD", DiscountKindFixed, 250)

	codes, err := s.ListDiscountCodes(t.Context())
	if err != nil {
		t.Fatalf("list discount codes: %v", err)
	}
	if len(codes) != 3 {
		t.Fatalf("discount codes = %d, want 3", len(codes))
	}
	want := []int{third.ID, second.ID, first.ID}
	for i, id := range want {
		if codes[i].ID != id {
			t.Fatalf("codes[%d].ID = %d, want %d", i, codes[i].ID, id)
		}
	}
}

func TestSetDiscountCodeActive(t *testing.T) {
	s := newTestStore(t)
	created := mustCreateDiscount(t, s, "TOGGLE", DiscountKindFixed, 100)

	if err := s.SetDiscountCodeActive(t.Context(), created.ID, false); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	got, err := s.GetDiscountCodeByCode(t.Context(), "toggle")
	if err != nil {
		t.Fatalf("get inactive code: %v", err)
	}
	if got.Active {
		t.Fatal("code is still active")
	}

	if err := s.SetDiscountCodeActive(t.Context(), created.ID, true); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	got, err = s.GetDiscountCodeByCode(t.Context(), "TOGGLE")
	if err != nil {
		t.Fatalf("get active code: %v", err)
	}
	if !got.Active {
		t.Fatal("code was not reactivated")
	}

	if err := s.SetDiscountCodeActive(t.Context(), created.ID+1, false); !errors.Is(err, ErrDiscountNotFound) {
		t.Fatalf("missing code error = %v, want ErrDiscountNotFound", err)
	}
}

func TestRedeemDiscountCodeAtomicMaxUses(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.CreateDiscountCode(t.Context(), DiscountCode{
		Code:        "ONEUSE",
		Kind:        DiscountKindFixed,
		AmountValue: 250,
		MaxUses:     sql.NullInt64{Int64: 1, Valid: true},
		Active:      true,
	}); err != nil {
		t.Fatalf("create discount: %v", err)
	}

	start := make(chan struct{})
	type redeemResult struct {
		discount *DiscountCode
		amount   money.Cents
		err      error
	}
	results := make(chan redeemResult, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			discount, amount, err := s.RedeemDiscountCode(context.Background(), "oneuse", 1000, time.Now().UTC())
			results <- redeemResult{discount: discount, amount: amount, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	successes, limited := 0, 0
	for result := range results {
		switch {
		case result.err == nil:
			successes++
			if result.discount == nil || result.discount.Code != "ONEUSE" ||
				result.discount.UsesCount != 1 || result.amount != 250 {
				t.Fatalf("redeemed discount = %+v amount=%d", result.discount, result.amount)
			}
		case errors.Is(result.err, ErrDiscountUsageLimit):
			limited++
		default:
			t.Fatalf("redeem error = %v", result.err)
		}
	}
	if successes != 1 || limited != 1 {
		t.Fatalf("successes = %d, limited = %d, want 1 and 1", successes, limited)
	}

	got, err := s.GetDiscountCodeByCode(t.Context(), "ONEUSE")
	if err != nil {
		t.Fatalf("get redeemed code: %v", err)
	}
	if got.UsesCount != 1 {
		t.Fatalf("uses_count = %d, want 1", got.UsesCount)
	}
}

func TestRedeemDiscountCodeDoesNotConsumeFailedValidation(t *testing.T) {
	s := newTestStore(t)
	created, err := s.CreateDiscountCode(t.Context(), DiscountCode{
		Code:             "MINSPEND",
		Kind:             DiscountKindFixed,
		AmountValue:      250,
		MinSubtotalCents: 1000,
		MaxUses:          sql.NullInt64{Int64: 2, Valid: true},
		Active:           true,
	})
	if err != nil {
		t.Fatalf("create discount: %v", err)
	}

	if _, _, err := s.RedeemDiscountCode(t.Context(), "MINSPEND", 999, time.Now().UTC()); !errors.Is(err, ErrDiscountMinSubtotal) {
		t.Fatalf("redeem error = %v, want ErrDiscountMinSubtotal", err)
	}
	got, err := s.GetDiscountCodeByCode(t.Context(), "MINSPEND")
	if err != nil {
		t.Fatalf("get discount: %v", err)
	}
	if got.UsesCount != 0 || got.ID != created.ID {
		t.Fatalf("discount after failed redemption = %+v", got)
	}
}

func prepareDiscountCheckout(t *testing.T, s *Store, userID int, token, code string, discount money.Cents) *Checkout {
	t.Helper()
	checkout := prepareCheckout(t, s, userID, token, 15*time.Minute)
	total := checkout.SubtotalAmount - discount + checkout.ShippingFee + checkout.TaxAmount
	updated, err := s.UpdateCheckoutDiscount(t.Context(), userID, token, code, discount,
		checkout.ShippingFee, checkout.TaxAmount, total)
	if err != nil {
		t.Fatalf("update checkout discount: %v", err)
	}
	return updated
}

func TestCheckoutDiscountPlacementPersistsAndRedeems(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)
	productID := mustCreateProduct(t, s, 2500, 4)
	if err := s.AddToCart(t.Context(), userID, productID, 2); err != nil {
		t.Fatalf("add to cart: %v", err)
	}
	if _, err := s.CreateDiscountCode(t.Context(), DiscountCode{
		Code:        "SAVE500",
		Kind:        DiscountKindFixed,
		AmountValue: 500,
		MaxUses:     sql.NullInt64{Int64: 2, Valid: true},
		Active:      true,
	}); err != nil {
		t.Fatalf("create discount: %v", err)
	}

	checkout := prepareDiscountCheckout(t, s, userID, "discount-placement", " save500 ", 500)
	if checkout.DiscountCode != "SAVE500" || checkout.DiscountAmount != 500 {
		t.Fatalf("checkout discount = %q/%d, want SAVE500/500", checkout.DiscountCode, checkout.DiscountAmount)
	}
	wantTotal := money.Cents(5000 - 500 + 650 + 400)
	if checkout.TotalAmount != wantTotal {
		t.Fatalf("checkout total = %d, want %d", checkout.TotalAmount, wantTotal)
	}

	placement, err := s.PlaceOrderFromCheckoutWithPayment(t.Context(), userID, checkout.Token, "1 Discount Road", "", codPayment)
	if err != nil {
		t.Fatalf("place order: %v", err)
	}
	if placement.Reused || placement.DiscountCode != "SAVE500" || placement.DiscountAmount != 500 ||
		placement.TotalAmount != wantTotal {
		t.Fatalf("placement = %+v", placement)
	}

	order, err := s.GetOrderForUser(t.Context(), userID, int(placement.OrderID))
	if err != nil || order == nil {
		t.Fatalf("get order: %+v, %v", order, err)
	}
	if order.DiscountCode != "SAVE500" || order.DiscountAmount != 500 || order.TotalAmount != wantTotal {
		t.Fatalf("order discount = %q/%d total=%d, want SAVE500/500 total=%d",
			order.DiscountCode, order.DiscountAmount, order.TotalAmount, wantTotal)
	}

	redeemed, err := s.GetDiscountCodeByCode(t.Context(), "save500")
	if err != nil {
		t.Fatalf("get discount: %v", err)
	}
	if redeemed.UsesCount != 1 {
		t.Fatalf("uses_count = %d, want 1", redeemed.UsesCount)
	}
}

func TestCheckoutDiscountPlacementReplayDoesNotDoubleRedeem(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)
	productID := mustCreateProduct(t, s, 1000, 3)
	if err := s.AddToCart(t.Context(), userID, productID, 1); err != nil {
		t.Fatalf("add to cart: %v", err)
	}
	if _, err := s.CreateDiscountCode(t.Context(), DiscountCode{
		Code:        "REPLAY10",
		Kind:        DiscountKindPercent,
		AmountValue: 10,
		MaxUses:     sql.NullInt64{Int64: 5, Valid: true},
		Active:      true,
	}); err != nil {
		t.Fatalf("create discount: %v", err)
	}

	checkout := prepareDiscountCheckout(t, s, userID, "discount-replay", "REPLAY10", 100)
	first, err := s.PlaceOrderFromCheckoutWithPayment(t.Context(), userID, checkout.Token, "2 Discount Road", "", codPayment)
	if err != nil {
		t.Fatalf("place order: %v", err)
	}
	again, err := s.PlaceOrderFromCheckoutWithPayment(t.Context(), userID, checkout.Token, "2 Discount Road", "", codPayment)
	if err != nil {
		t.Fatalf("replay order: %v", err)
	}
	if !again.Reused || again.OrderID != first.OrderID {
		t.Fatalf("replay = %+v, first = %+v", again, first)
	}
	if again.DiscountCode != "REPLAY10" || again.DiscountAmount != 100 {
		t.Fatalf("replay discount = %q/%d, want REPLAY10/100", again.DiscountCode, again.DiscountAmount)
	}

	redeemed, err := s.GetDiscountCodeByCode(t.Context(), "REPLAY10")
	if err != nil {
		t.Fatalf("get discount: %v", err)
	}
	if redeemed.UsesCount != 1 {
		t.Fatalf("uses_count after replay = %d, want 1", redeemed.UsesCount)
	}
	orders, err := s.ListOrdersByUser(t.Context(), userID)
	if err != nil || len(orders) != 1 {
		t.Fatalf("orders = %d, %v; want 1", len(orders), err)
	}
}

func TestCheckoutDiscountUsageLimitRollsBackPlacement(t *testing.T) {
	s := newTestStore(t)
	productID := mustCreateProduct(t, s, 1000, 5)
	if _, err := s.CreateDiscountCode(t.Context(), DiscountCode{
		Code:        "ONEUSE",
		Kind:        DiscountKindFixed,
		AmountValue: 100,
		MaxUses:     sql.NullInt64{Int64: 1, Valid: true},
		Active:      true,
	}); err != nil {
		t.Fatalf("create discount: %v", err)
	}

	userA := mustCreateUser(t, s, RoleUser)
	userB := mustCreateUser(t, s, RoleUser)
	for userID, token := range map[int]string{userA: "discount-limit-a", userB: "discount-limit-b"} {
		if err := s.AddToCart(t.Context(), userID, productID, 1); err != nil {
			t.Fatalf("add to cart: %v", err)
		}
		prepareDiscountCheckout(t, s, userID, token, "ONEUSE", 100)
	}

	if _, err := s.PlaceOrderFromCheckoutWithPayment(t.Context(), userA, "discount-limit-a", "3 Discount Road", "", codPayment); err != nil {
		t.Fatalf("first order: %v", err)
	}
	if _, err := s.PlaceOrderFromCheckoutWithPayment(t.Context(), userB, "discount-limit-b", "4 Discount Road", "", codPayment); !errors.Is(err, ErrDiscountUsageLimit) {
		t.Fatalf("second order error = %v, want ErrDiscountUsageLimit", err)
	}

	orders, err := s.ListOrdersByUser(t.Context(), userB)
	if err != nil || len(orders) != 0 {
		t.Fatalf("second user's orders = %d, %v; want none", len(orders), err)
	}
	if stock := mustStock(t, s, productID); stock.AllocatedQuantity != 1 {
		t.Fatalf("allocated quantity = %d, want 1", stock.AllocatedQuantity)
	}
	redeemed, err := s.GetDiscountCodeByCode(t.Context(), "ONEUSE")
	if err != nil {
		t.Fatalf("get discount: %v", err)
	}
	if redeemed.UsesCount != 1 {
		t.Fatalf("uses_count = %d, want 1", redeemed.UsesCount)
	}
}

func mustCreateDiscount(t *testing.T, s *Store, code, kind string, amount int64) DiscountCode {
	t.Helper()
	created, err := s.CreateDiscountCode(t.Context(), DiscountCode{
		Code:        code,
		Kind:        kind,
		AmountValue: amount,
		Active:      true,
	})
	if err != nil {
		t.Fatalf("create discount %s: %v", code, err)
	}
	return created
}
