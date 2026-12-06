// Package checkout prices carts, holds stock for open checkouts, and converts
// them into orders.
package checkout

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/money"
	paymentsvc "github.com/kyambuthia/sokomoko/internal/service/payment"
)

var (
	ErrCartEmpty                = errors.New("cart is empty")
	ErrDeliveryAddress          = errors.New("delivery address is required")
	ErrInvalidPaymentMethod     = paymentsvc.ErrInvalidMethod
	ErrInsufficientStock        = errors.New("insufficient stock")
	ErrAmountOverflow           = money.ErrOverflow
	ErrInvalidCurrencyPrecision = money.ErrInvalidCurrencyPrecision

	ErrDiscountNotFound    = db.ErrDiscountNotFound
	ErrDiscountInvalid     = db.ErrDiscountInvalid
	ErrDiscountInactive    = db.ErrDiscountInactive
	ErrDiscountExpired     = db.ErrDiscountExpired
	ErrDiscountUsageLimit  = db.ErrDiscountUsageLimit
	ErrDiscountMinSubtotal = db.ErrDiscountMinSubtotal
)

const (
	defaultPaymentMethod  = paymentsvc.MethodCashOnDelivery
	deliveryNoticePrefix  = "Order received. Awaiting partner acceptance."
	maxDeliveryAddressLen = 500

	// ReservationHoldTTL is how long stock stays held for an open checkout.
	ReservationHoldTTL = 15 * time.Minute
)

// Pricing is the store's money rules for a checkout.
type Pricing struct {
	Currency              string
	ShippingFlat          money.Cents
	FreeShippingThreshold money.Cents // 0 disables free shipping
	TaxRateBP             int64
}

// DefaultPricing matches the defaults seeded by migration 0003.
func DefaultPricing() Pricing {
	return Pricing{Currency: "USD", ShippingFlat: 650, FreeShippingThreshold: 8000, TaxRateBP: 800}
}

func pricingFrom(settings db.CommerceSettings) Pricing {
	return Pricing{
		Currency:              settings.Currency,
		ShippingFlat:          settings.ShippingFlat,
		FreeShippingThreshold: settings.FreeShippingThreshold,
		TaxRateBP:             settings.TaxRateBP,
	}
}

type paymentService interface {
	BuildRecord(ctx context.Context, method string, totalAmount money.Cents, currency string) (db.PaymentRecordInput, error)
	GenerateIdempotencyKey() (string, error)
	IsSupportedMethod(ctx context.Context, method, currency string) bool
}

type Summary struct {
	Currency       string
	DiscountCode   string
	DiscountAmount money.Cents
	Subtotal       money.Cents
	ShippingFee    money.Cents
	TaxAmount      money.Cents
	Total          money.Cents
}

type Item struct {
	ProductID   int
	ProductName string
	Quantity    int
	UnitPrice   money.Cents
	LineTotal   money.Cents
}

type PageState struct {
	Token           string
	Currency        string
	Items           []Item
	Summary         Summary
	PaymentMethod   string
	DeliveryAddress string
	ExpiresAt       time.Time
	CanCheckout     bool
}

type Service struct {
	store    store
	payments paymentService
	now      func() time.Time
}

func New(store *db.Store, payments paymentService) *Service {
	return newWithStore(store, payments)
}

func newWithStore(store store, payments paymentService) *Service {
	return &Service{store: store, payments: payments, now: time.Now}
}

// CalculateSummary prices a subtotal: flat shipping below the free-shipping
// threshold plus estimated tax on the subtotal.
func CalculateSummary(subtotal money.Cents, pricing Pricing) (Summary, error) {
	return CalculateSummaryWithDiscount(subtotal, pricing, "", 0)
}

// CalculateSummaryWithDiscount prices a subtotal after a discount, applying
// shipping and tax to the discounted subtotal.
func CalculateSummaryWithDiscount(subtotal money.Cents, pricing Pricing, discountCode string, discount money.Cents) (Summary, error) {
	if !subtotal.FitsCurrency(pricing.Currency) ||
		!discount.FitsCurrency(pricing.Currency) ||
		!pricing.ShippingFlat.FitsCurrency(pricing.Currency) ||
		!pricing.FreeShippingThreshold.FitsCurrency(pricing.Currency) {
		return Summary{}, ErrInvalidCurrencyPrecision
	}
	if discount < 0 || discount > subtotal {
		return Summary{}, ErrDiscountInvalid
	}
	discountedSubtotal, err := subtotal.Add(-discount)
	if err != nil {
		return Summary{}, err
	}
	shipping := pricing.ShippingFlat
	if subtotal == 0 || (pricing.FreeShippingThreshold > 0 && discountedSubtotal >= pricing.FreeShippingThreshold) {
		shipping = 0
	}
	tax := discountedSubtotal.MulBasisPointsForCurrency(pricing.TaxRateBP, pricing.Currency)
	subtotalWithShipping, err := discountedSubtotal.Add(shipping)
	if err != nil {
		return Summary{}, err
	}
	total, err := subtotalWithShipping.Add(tax)
	if err != nil {
		return Summary{}, err
	}
	return Summary{
		Currency:       pricing.Currency,
		DiscountCode:   strings.TrimSpace(discountCode),
		DiscountAmount: discount,
		Subtotal:       subtotal,
		ShippingFee:    shipping,
		TaxAmount:      tax,
		Total:          total,
	}, nil
}

// PreparedCheckout returns the open checkout for checkoutToken, creating (and
// reserving stock for) one when the token is empty, unknown, or no longer open.
// With an empty token the user's latest open checkout is resumed.
func (s *Service) PreparedCheckout(ctx context.Context, userID int, checkoutToken string) (PageState, error) {
	key := strings.TrimSpace(checkoutToken)
	if key == "" {
		latest, err := s.store.GetLatestOpenCheckout(ctx, userID)
		if err != nil {
			return PageState{}, err
		}
		if s.isOpen(latest) {
			return mapPageState(latest), nil
		}
		if key, err = s.payments.GenerateIdempotencyKey(); err != nil {
			return PageState{}, err
		}
	}

	record, err := s.ensureOpen(ctx, userID, key)
	if err != nil {
		return PageState{Token: key}, err
	}
	return mapPageState(record), nil
}

// SaveDraft stores the delivery address and payment method on the checkout so
// a failed submission does not lose what the customer typed.
func (s *Service) SaveDraft(ctx context.Context, userID int, checkoutToken string, deliveryAddress string, paymentMethod string) (PageState, error) {
	key := strings.TrimSpace(checkoutToken)
	if key == "" {
		state, err := s.PreparedCheckout(ctx, userID, "")
		if err != nil {
			return state, err
		}
		key = state.Token
	}
	if paymentMethod != "" && !s.payments.IsSupportedMethod(ctx, paymentMethod, "") {
		paymentMethod = ""
	}
	address := truncate(strings.TrimSpace(deliveryAddress), maxDeliveryAddressLen)

	record, err := s.store.UpdateCheckoutDraft(ctx, userID, key, address, paymentMethod)
	if errors.Is(err, db.ErrCheckoutNotFound) {
		if _, err = s.ensureOpen(ctx, userID, key); err != nil {
			return PageState{Token: key}, err
		}
		record, err = s.store.UpdateCheckoutDraft(ctx, userID, key, address, paymentMethod)
	}
	if err != nil {
		return PageState{Token: key}, err
	}
	return mapPageState(record), nil
}

// ApplyDiscount validates a code against the open checkout and re-prices its
// totals. An empty code clears the applied discount.
func (s *Service) ApplyDiscount(ctx context.Context, userID int, checkoutToken string, rawCode string) (PageState, error) {
	rawCode = strings.TrimSpace(rawCode)
	if rawCode != "" && !db.IsValidDiscountCode(rawCode) {
		return PageState{}, ErrDiscountInvalid
	}

	key := strings.TrimSpace(checkoutToken)
	if key == "" {
		state, err := s.PreparedCheckout(ctx, userID, "")
		if err != nil {
			return state, err
		}
		key = state.Token
	}

	record, err := s.ensureOpen(ctx, userID, key)
	if err != nil {
		return PageState{}, mapStoreError(err)
	}

	settings, err := s.store.GetCommerceSettings(ctx)
	if err != nil {
		return PageState{}, mapStoreError(err)
	}
	pricing := pricingFrom(settings)

	if rawCode == "" {
		summary, err := CalculateSummaryWithDiscount(record.SubtotalAmount, pricing, "", 0)
		if err != nil {
			return PageState{}, err
		}
		updated, err := s.store.UpdateCheckoutDiscount(ctx, userID, record.Token, "",
			summary.DiscountAmount, summary.ShippingFee, summary.TaxAmount, summary.Total)
		if err != nil {
			return PageState{}, mapStoreError(err)
		}
		return mapPageState(updated), nil
	}

	discount, amount, err := s.store.ValidateDiscountCode(ctx, rawCode, record.SubtotalAmount, s.now())
	if err != nil {
		return PageState{}, mapStoreError(err)
	}
	summary, err := CalculateSummaryWithDiscount(record.SubtotalAmount, pricing, discount.Code, amount)
	if err != nil {
		return PageState{}, err
	}
	updated, err := s.store.UpdateCheckoutDiscount(ctx, userID, record.Token, summary.DiscountCode,
		summary.DiscountAmount, summary.ShippingFee, summary.TaxAmount, summary.Total)
	return mapPageState(updated), mapStoreError(err)
}

// Prepare reserves stock for the cart under reservationKey and snapshots the
// priced cart into an open checkout.
func (s *Service) Prepare(ctx context.Context, userID int, reservationKey string) error {
	for attempt := 0; attempt < 3; attempt++ {
		err := s.prepareOnce(ctx, userID, reservationKey)
		if !errors.Is(err, db.ErrCheckoutCurrencyChanged) {
			return err
		}
	}
	return ErrCartEmpty
}

func (s *Service) prepareOnce(ctx context.Context, userID int, reservationKey string) error {
	key := strings.TrimSpace(reservationKey)
	if key == "" {
		return nil
	}
	expiresAt := s.now().UTC().Add(ReservationHoldTTL)

	if err := s.store.ReserveCartForCheckout(ctx, userID, key, expiresAt); err != nil {
		return mapStoreError(err)
	}

	items, subtotal, err := s.store.GetCartItemsForCheckout(ctx, userID, key)
	if errors.Is(err, money.ErrOverflow) {
		return ErrAmountOverflow
	}
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return ErrCartEmpty
	}

	lines := make([]db.CheckoutLineInput, 0, len(items))
	for _, item := range items {
		if item.Quantity > item.StockQuantity {
			return ErrInsufficientStock
		}
		lines = append(lines, db.CheckoutLineInput{
			ProductID:   item.ProductID,
			ProductName: item.ProductName,
			Quantity:    item.Quantity,
			UnitPrice:   item.UnitPrice,
		})
	}

	settings, err := s.store.GetCommerceSettings(ctx)
	if err != nil {
		return err
	}
	pricing := pricingFrom(settings)
	for _, item := range items {
		if !item.UnitPrice.FitsCurrency(pricing.Currency) || !item.LineTotal.FitsCurrency(pricing.Currency) {
			return s.rejectCurrencyPrecision(ctx, userID, key)
		}
	}
	summary, err := CalculateSummary(subtotal, pricing)
	if errors.Is(err, ErrInvalidCurrencyPrecision) {
		return s.rejectCurrencyPrecision(ctx, userID, key)
	}
	if errors.Is(err, money.ErrOverflow) {
		return ErrAmountOverflow
	}
	if err != nil {
		return err
	}
	_, err = s.store.UpsertCheckout(ctx, userID, db.CheckoutInput{
		Token:          key,
		Currency:       pricing.Currency,
		PaymentMethod:  defaultPaymentMethod,
		SubtotalAmount: summary.Subtotal,
		ShippingFee:    summary.ShippingFee,
		TaxAmount:      summary.TaxAmount,
		TotalAmount:    summary.Total,
		ExpiresAt:      expiresAt,
		Lines:          lines,
	})
	if errors.Is(err, db.ErrCheckoutCurrencyChanged) {
		return err
	}
	return mapStoreError(err)
}

// CheckoutWithPayment places the order for the checkout identified by
// idempotencyKey. Replaying a key that already produced an order returns that
// order instead of creating another.
func (s *Service) CheckoutWithPayment(ctx context.Context, userID int, deliveryAddress, paymentMethod, idempotencyKey string) (int64, Summary, error) {
	key := strings.TrimSpace(idempotencyKey)
	if key != "" {
		existing, err := s.store.GetCheckoutPlacementByIdempotency(ctx, userID, key)
		if err != nil {
			return 0, Summary{}, err
		}
		if existing != nil {
			return existing.OrderID, summaryFromPlacement(*existing), nil
		}
	}

	address := strings.TrimSpace(deliveryAddress)
	if address == "" {
		return 0, Summary{}, ErrDeliveryAddress
	}
	address = truncate(address, maxDeliveryAddressLen)

	method := strings.TrimSpace(strings.ToLower(paymentMethod))
	if method == "" {
		method = defaultPaymentMethod
	}
	if !s.payments.IsSupportedMethod(ctx, method, "") {
		return 0, Summary{}, ErrInvalidPaymentMethod
	}

	if key == "" {
		generated, err := s.payments.GenerateIdempotencyKey()
		if err != nil {
			return 0, Summary{}, err
		}
		key = generated
	}

	record, err := s.ensureOpen(ctx, userID, key)
	if err != nil {
		return 0, Summary{}, err
	}

	summary := summaryFromCheckout(record)
	if !s.payments.IsSupportedMethod(ctx, method, record.Currency) {
		return 0, Summary{}, ErrInvalidPaymentMethod
	}
	paymentRecord, err := s.payments.BuildRecord(ctx, method, summary.Total, record.Currency)
	if err != nil {
		return 0, Summary{}, err
	}
	// The payment method and totals live on the payment and order rows; the
	// notice is only the customer-facing fulfillment message.
	notice := deliveryNoticePrefix

	placement, err := s.store.PlaceOrderFromCheckoutWithPayment(ctx, userID, key, address, notice, paymentRecord)
	if err != nil {
		return 0, Summary{}, mapStoreError(err)
	}
	if placement.Reused {
		summary = summaryFromPlacement(placement)
	}
	return placement.OrderID, summary, nil
}

// ensureOpen returns the open checkout for key, re-preparing it when it is
// missing, expired, or was invalidated by a cart change.
func (s *Service) ensureOpen(ctx context.Context, userID int, key string) (*db.Checkout, error) {
	record, err := s.store.GetCheckoutByToken(ctx, userID, key)
	if err != nil {
		return nil, err
	}
	if record != nil && record.Status == db.CheckoutStatusCompleted {
		return nil, ErrCartEmpty
	}
	if !s.isOpen(record) {
		if err := s.Prepare(ctx, userID, key); err != nil {
			return nil, err
		}
		if record, err = s.store.GetCheckoutByToken(ctx, userID, key); err != nil {
			return nil, err
		}
	}
	if record == nil || len(record.Lines) == 0 {
		return nil, ErrCartEmpty
	}
	if !checkoutFitsCurrency(record) {
		return nil, s.rejectCurrencyPrecision(ctx, userID, record.Token)
	}
	return record, nil
}

func checkoutFitsCurrency(checkout *db.Checkout) bool {
	if checkout == nil ||
		!checkout.SubtotalAmount.FitsCurrency(checkout.Currency) ||
		!checkout.DiscountAmount.FitsCurrency(checkout.Currency) ||
		!checkout.ShippingFee.FitsCurrency(checkout.Currency) ||
		!checkout.TaxAmount.FitsCurrency(checkout.Currency) ||
		!checkout.TotalAmount.FitsCurrency(checkout.Currency) {
		return false
	}
	for _, line := range checkout.Lines {
		if !line.UnitPrice.FitsCurrency(checkout.Currency) || !line.LineTotal.FitsCurrency(checkout.Currency) {
			return false
		}
	}
	return true
}

func (s *Service) rejectCurrencyPrecision(ctx context.Context, userID int, token string) error {
	if err := s.store.InvalidateCheckoutForCurrencyPrecision(ctx, userID, token); err != nil {
		return fmt.Errorf("invalidate checkout with unsupported currency precision: %w", err)
	}
	return ErrInvalidCurrencyPrecision
}

func (s *Service) isOpen(checkout *db.Checkout) bool {
	return checkout != nil && checkout.Status == db.CheckoutStatusOpen && checkout.ExpiresAt.After(s.now())
}

func mapStoreError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, db.ErrCartEmpty), errors.Is(err, db.ErrCheckoutExpired), errors.Is(err, db.ErrCheckoutNotFound), errors.Is(err, db.ErrCheckoutCurrencyChanged):
		return ErrCartEmpty
	case errors.Is(err, db.ErrDeliveryAddressRequired):
		return ErrDeliveryAddress
	case errors.Is(err, db.ErrInsufficientStock):
		return ErrInsufficientStock
	case errors.Is(err, db.ErrDiscountNotFound):
		return ErrDiscountNotFound
	case errors.Is(err, db.ErrDiscountInvalid):
		return ErrDiscountInvalid
	case errors.Is(err, db.ErrDiscountInactive):
		return ErrDiscountInactive
	case errors.Is(err, db.ErrDiscountExpired):
		return ErrDiscountExpired
	case errors.Is(err, db.ErrDiscountUsageLimit):
		return ErrDiscountUsageLimit
	case errors.Is(err, db.ErrDiscountMinSubtotal):
		return ErrDiscountMinSubtotal
	default:
		return err
	}
}

func summaryFromCheckout(checkout *db.Checkout) Summary {
	if checkout == nil {
		return Summary{}
	}
	return Summary{
		Currency:       checkout.Currency,
		DiscountCode:   checkout.DiscountCode,
		DiscountAmount: checkout.DiscountAmount,
		Subtotal:       checkout.SubtotalAmount,
		ShippingFee:    checkout.ShippingFee,
		TaxAmount:      checkout.TaxAmount,
		Total:          checkout.TotalAmount,
	}
}

func summaryFromPlacement(placement db.CheckoutPlacement) Summary {
	return Summary{
		Currency:       placement.Currency,
		DiscountCode:   placement.DiscountCode,
		DiscountAmount: placement.DiscountAmount,
		Subtotal:       placement.Subtotal,
		ShippingFee:    placement.ShippingFee,
		TaxAmount:      placement.TaxAmount,
		Total:          placement.TotalAmount,
	}
}

func mapPageState(checkout *db.Checkout) PageState {
	if checkout == nil {
		return PageState{}
	}
	items := make([]Item, 0, len(checkout.Lines))
	for _, line := range checkout.Lines {
		items = append(items, Item{
			ProductID:   line.ProductID,
			ProductName: line.ProductName,
			Quantity:    line.Quantity,
			UnitPrice:   line.UnitPrice,
			LineTotal:   line.LineTotal,
		})
	}
	return PageState{
		Token:           checkout.Token,
		Currency:        checkout.Currency,
		Items:           items,
		Summary:         summaryFromCheckout(checkout),
		PaymentMethod:   checkout.PaymentMethod,
		DeliveryAddress: strings.TrimSpace(checkout.DeliveryAddress),
		ExpiresAt:       checkout.ExpiresAt,
		CanCheckout:     len(items) > 0,
	}
}

func truncate(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max])
}
