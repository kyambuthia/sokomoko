package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	checkoutsvc "github.com/kyambuthia/sokomoko/internal/service/checkout"
	paymentsvc "github.com/kyambuthia/sokomoko/internal/service/payment"
)

type checkoutInput struct {
	Token           string `json:"token"`
	DeliveryAddress string `json:"delivery_address"`
	PaymentMethod   string `json:"payment_method"`
	Phone           string `json:"phone,omitempty"` // M-Pesa number, for methods that need one
}

type placedOrderDTO struct {
	OrderID     int64              `json:"order_id"`
	Summary     checkoutSummaryDTO `json:"summary"`
	Idempotency string             `json:"idempotency_key"`
	Payment     *paymentStartDTO   `json:"payment,omitempty"`
}

// paymentStartDTO tells an API client what to do after placing an order
// with an online method: follow redirect_url (hosted page) or poll
// status_url until the status is "paid".
type paymentStartDTO struct {
	Method      string `json:"method"`
	RedirectURL string `json:"redirect_url,omitempty"`
	StatusURL   string `json:"status_url"`
	Error       string `json:"error,omitempty"`
}

type checkoutSummaryDTO struct {
	Subtotal            float64 `json:"subtotal"`
	SubtotalMinor       int64   `json:"subtotal_minor"`
	DiscountCode        string  `json:"discount_code"`
	DiscountAmount      float64 `json:"discount_amount"`
	DiscountAmountMinor int64   `json:"discount_amount_minor"`
	ShippingFee         float64 `json:"shipping_fee"`
	ShippingFeeMinor    int64   `json:"shipping_fee_minor"`
	TaxAmount           float64 `json:"tax_amount"`
	TaxAmountMinor      int64   `json:"tax_amount_minor"`
	Total               float64 `json:"total"`
	TotalMinor          int64   `json:"total_minor"`
	Currency            string  `json:"currency"`
}

func (h *Handler) checkout(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}

	switch r.Method {
	case http.MethodPost:
		var input checkoutInput
		if r.Body != http.NoBody {
			if err := decodeJSON(r, &input); err != nil {
				writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
				return
			}
		}
		state, err := h.app.Checkout.PreparedCheckout(r.Context(), uid, strings.TrimSpace(input.Token))
		if err != nil {
			writeCheckoutError(w, err)
			return
		}
		writeData(w, http.StatusCreated, h.checkoutDTO(r.Context(), state))
	case http.MethodGet:
		token := strings.TrimSpace(r.URL.Query().Get("token"))
		if token == "" {
			writeError(w, http.StatusBadRequest, "checkout_token_required", "Checkout token is required")
			return
		}
		state, err := h.app.Checkout.PreparedCheckout(r.Context(), uid, token)
		if err != nil {
			writeCheckoutError(w, err)
			return
		}
		writeData(w, http.StatusOK, h.checkoutDTO(r.Context(), state))
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (h *Handler) checkoutSession(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	parts := strings.Split(strings.Trim(pathTail(r.URL.Path, apiPrefix+"/checkout/"), "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "checkout_not_found", "Checkout not found")
		return
	}
	token := parts[0]

	if len(parts) == 1 {
		if r.Method != http.MethodPatch {
			if r.Method == http.MethodGet {
				state, err := h.app.Checkout.PreparedCheckout(r.Context(), uid, token)
				if err != nil {
					writeCheckoutError(w, err)
					return
				}
				writeData(w, http.StatusOK, h.checkoutDTO(r.Context(), state))
				return
			}
			methodNotAllowed(w, http.MethodGet, http.MethodPatch)
			return
		}
		var input checkoutInput
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
			return
		}
		state, err := h.app.Checkout.SaveDraft(r.Context(), uid, token, input.DeliveryAddress, input.PaymentMethod)
		if err != nil {
			writeCheckoutError(w, err)
			return
		}
		writeData(w, http.StatusOK, h.checkoutDTO(r.Context(), state))
		return
	}

	if len(parts) == 2 && parts[1] == "place-order" {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if idempotencyKey != "" && idempotencyKey != token {
			writeError(w, http.StatusBadRequest, "idempotency_key_mismatch", "Idempotency-Key must match the checkout token")
			return
		}
		var input checkoutInput
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
			return
		}
		orderID, summary, err := h.app.Checkout.CheckoutWithPayment(r.Context(), uid, input.DeliveryAddress, input.PaymentMethod, token)
		if err != nil {
			writeCheckoutError(w, err)
			return
		}
		w.Header().Set("Idempotency-Key", token)
		placed := placedOrderDTO{
			OrderID: orderID,
			Summary: checkoutSummaryDTO{
				Subtotal: summary.Subtotal.Float64(), SubtotalMinor: int64(summary.Subtotal),
				DiscountCode: summary.DiscountCode, DiscountAmount: summary.DiscountAmount.Float64(), DiscountAmountMinor: int64(summary.DiscountAmount),
				ShippingFee: summary.ShippingFee.Float64(), ShippingFeeMinor: int64(summary.ShippingFee),
				TaxAmount: summary.TaxAmount.Float64(), TaxAmountMinor: int64(summary.TaxAmount),
				Total: summary.Total.Float64(), TotalMinor: int64(summary.Total), Currency: summary.Currency,
			},
			Idempotency: token,
		}
		if h.app.Payment.IsOnline(input.PaymentMethod) {
			start := &paymentStartDTO{Method: input.PaymentMethod, StatusURL: fmt.Sprintf("%s/account/orders/%d/payment", apiPrefix, orderID)}
			outcome, err := h.app.Payment.Start(r.Context(), paymentsvc.StartRequest{
				UserID: uid, OrderID: int(orderID), Phone: input.Phone, BaseURL: h.app.PublicBase(r),
			})
			if err != nil {
				start.Error = paymentsvc.CustomerReason(err)
			}
			start.RedirectURL = outcome.RedirectURL
			placed.Payment = start
		}
		writeData(w, http.StatusCreated, placed)
		return
	}

	if len(parts) == 2 && parts[1] == "discount" {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		var input struct {
			Code string `json:"code"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
			return
		}
		state, err := h.app.Checkout.ApplyDiscount(r.Context(), uid, token, input.Code)
		if err != nil {
			writeCheckoutError(w, err)
			return
		}
		writeData(w, http.StatusOK, h.checkoutDTO(r.Context(), state))
		return
	}

	writeError(w, http.StatusNotFound, "checkout_not_found", "Checkout route not found")
}

func (h *Handler) checkoutDTO(ctx context.Context, state checkoutsvc.PageState) checkoutDTO {
	methods := make([]paymentMethodDTO, 0)
	for _, option := range h.app.Payment.MethodOptions(ctx) {
		methods = append(methods, paymentMethodDTO{Value: option.Value, Label: option.Label, NeedsPhone: option.NeedsPhone})
	}
	return mapCheckout(state, methods)
}

func writeCheckoutError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, checkoutsvc.ErrDeliveryAddress):
		writeError(w, http.StatusBadRequest, "delivery_address_required", "Delivery address is required")
	case errors.Is(err, checkoutsvc.ErrAmountOverflow):
		writeError(w, http.StatusUnprocessableEntity, "amount_too_large", "Order total is too large to process")
	case errors.Is(err, checkoutsvc.ErrInvalidPaymentMethod), errors.Is(err, paymentsvc.ErrInvalidMethod):
		writeError(w, http.StatusBadRequest, "invalid_payment_method", "Choose a supported payment method")
	case errors.Is(err, checkoutsvc.ErrCartEmpty):
		writeError(w, http.StatusConflict, "cart_empty", "Cart is empty or the checkout has expired")
	case errors.Is(err, checkoutsvc.ErrInvalidCurrencyPrecision):
		writeError(w, http.StatusConflict, "currency_precision_required", "Store pricing must use whole units before checkout")
	case errors.Is(err, checkoutsvc.ErrInsufficientStock), errors.Is(err, checkoutsvc.ErrInsufficientStock):
		writeError(w, http.StatusConflict, "insufficient_stock", "One or more items are unavailable")
	case errors.Is(err, checkoutsvc.ErrCheckoutNotFound):
		writeError(w, http.StatusNotFound, "checkout_not_found", "Checkout not found")
	case errors.Is(err, checkoutsvc.ErrDiscountNotFound):
		writeError(w, http.StatusNotFound, "discount_not_found", "Discount code not found")
	case errors.Is(err, checkoutsvc.ErrDiscountInvalid):
		writeError(w, http.StatusBadRequest, "invalid_discount_code", "Discount code is invalid")
	case errors.Is(err, checkoutsvc.ErrDiscountInactive):
		writeError(w, http.StatusUnprocessableEntity, "discount_inactive", "Discount code is inactive")
	case errors.Is(err, checkoutsvc.ErrDiscountExpired):
		writeError(w, http.StatusUnprocessableEntity, "discount_expired", "Discount code has expired")
	case errors.Is(err, checkoutsvc.ErrDiscountUsageLimit):
		writeError(w, http.StatusUnprocessableEntity, "discount_usage_limit", "Discount code has reached its usage limit")
	case errors.Is(err, checkoutsvc.ErrDiscountMinSubtotal):
		writeError(w, http.StatusUnprocessableEntity, "discount_min_subtotal", "Order subtotal does not meet the discount minimum")
	default:
		writeError(w, http.StatusInternalServerError, "checkout_failed", "Unable to process checkout")
	}
}
