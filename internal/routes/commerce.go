package routes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/money"
	"github.com/kyambuthia/sokomoko/internal/payments"
	checkoutsvc "github.com/kyambuthia/sokomoko/internal/service/checkout"
	commerceSvc "github.com/kyambuthia/sokomoko/internal/service/commerce"
	paymentsvc "github.com/kyambuthia/sokomoko/internal/service/payment"
)

type CartPageData struct {
	Title     string
	Items     []commerceSvc.CartItem
	Subtotal  money.Cents
	ItemCount int
	Flash     Flash
	CSRFToken string
	MaxQty    int
	Viewer    Viewer
}

type CheckoutPageData struct {
	Title           string
	Items           []checkoutsvc.Item
	Subtotal        money.Cents
	DiscountCode    string
	DiscountAmount  money.Cents
	ShippingFee     money.Cents
	TaxAmount       money.Cents
	TotalAmount     money.Cents
	DeliveryAddress string
	PaymentMethod   string
	PaymentMethods  []PaymentMethodOption
	IdempotencyKey  string
	FormAction      string
	ExpiresAt       string
	Error           string
	Flash           Flash
	CanCheckout     bool
	CSRFToken       string
	Viewer          Viewer
	Phone           string
	NeedsPhone      bool // some offered method collects a mobile number
	DemoMode        bool
}

type PaymentMethodOption struct {
	Value      string
	Label      string
	Summary    string
	NeedsPhone bool
	TestMode   bool
}

var errInvalidPhone = errors.New("invalid phone")

// cartJSON is returned by cart endpoints to JSON clients.
type cartJSON struct {
	OK        bool          `json:"ok"`
	Message   string        `json:"message,omitempty"`
	Error     string        `json:"error,omitempty"`
	ItemCount int           `json:"itemCount"`
	Subtotal  string        `json:"subtotal"`
	Lines     []cartLineDTO `json:"lines"`
}

type cartLineDTO struct {
	ProductID int    `json:"productId"`
	Quantity  int    `json:"quantity"`
	LineTotal string `json:"lineTotal"`
	Available int    `json:"available"`
}

func newCartJSON(cart commerceSvc.Cart) cartJSON {
	out := cartJSON{OK: true, ItemCount: cart.ItemCount, Subtotal: cart.Subtotal.String(), Lines: []cartLineDTO{}}
	for _, item := range cart.Items {
		out.Lines = append(out.Lines, cartLineDTO{
			ProductID: item.ProductID, Quantity: item.Quantity, LineTotal: item.LineTotal.String(), Available: item.StockQuantity,
		})
	}
	return out
}

func CartPage(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		userID, _ := requestUserID(r)
		cart, err := a.Commerce.Cart(r.Context(), userID)
		if err != nil {
			slog.ErrorContext(r.Context(), "cart page", "error", err)
			serverError(w, r)
			return
		}
		a.Render(w, a.Templates.Cart, CartPageData{
			Title:     "Cart",
			Items:     cart.Items,
			Subtotal:  cart.Subtotal,
			ItemCount: cart.ItemCount,
			Flash:     popFlash(w, r),
			CSRFToken: a.Auth.CSRFToken(r),
			MaxQty:    commerceSvc.MaxLineQuantity,
			Viewer:    viewerFromRequest(r),
		})
	}
}

type cartMutation func(ctx context.Context, userID, productID, quantity int) error

// cartAction handles the add/update/remove form posts. Browsers get a redirect
// with a flash message; JSON clients get the updated cart.
func cartAction(a *app.App, mutate cartMutation, successMessage string, quantityRequired bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		userID, _ := requestUserID(r)

		productID, err := strconv.Atoi(strings.TrimSpace(r.FormValue("product_id")))
		if err != nil || productID <= 0 {
			respondCartError(a, w, r, userID, http.StatusBadRequest, "Invalid product")
			return
		}
		quantity := 1
		if raw := strings.TrimSpace(r.FormValue("quantity")); raw != "" {
			if quantity, err = strconv.Atoi(raw); err != nil {
				respondCartError(a, w, r, userID, http.StatusBadRequest, "Invalid quantity")
				return
			}
		} else if quantityRequired {
			respondCartError(a, w, r, userID, http.StatusBadRequest, "Invalid quantity")
			return
		}

		if err := mutate(r.Context(), userID, productID, quantity); err != nil {
			status, message := cartErrorMessage(err)
			if status == http.StatusInternalServerError {
				slog.ErrorContext(r.Context(), "cart mutation", "error", err)
			}
			respondCartError(a, w, r, userID, status, message)
			return
		}

		if auth.WantsJSON(r) {
			cart, err := a.Commerce.Cart(r.Context(), userID)
			if err != nil {
				app.JSON(w, http.StatusInternalServerError, cartJSON{Error: "cart unavailable"})
				return
			}
			body := newCartJSON(cart)
			body.Message = successMessage
			app.JSON(w, http.StatusOK, body)
			return
		}
		redirectWithFlash(w, r, "/cart", "success", successMessage)
	}
}

func respondCartError(a *app.App, w http.ResponseWriter, r *http.Request, userID, status int, message string) {
	if auth.WantsJSON(r) {
		body := cartJSON{Error: message, Lines: []cartLineDTO{}}
		if cart, err := a.Commerce.Cart(r.Context(), userID); err == nil {
			body = newCartJSON(cart)
			body.OK = false
			body.Error = message
		}
		app.JSON(w, status, body)
		return
	}
	redirectWithFlash(w, r, "/cart", "danger", message)
}

func cartErrorMessage(err error) (int, string) {
	switch {
	case errors.Is(err, commerceSvc.ErrInvalidProduct):
		return http.StatusBadRequest, "Invalid product"
	case errors.Is(err, commerceSvc.ErrInvalidQuantity):
		return http.StatusBadRequest, fmt.Sprintf("Quantity must be between 1 and %d", commerceSvc.MaxLineQuantity)
	case errors.Is(err, commerceSvc.ErrCartItemNotFound):
		return http.StatusNotFound, "Cart item not found"
	case errors.Is(err, commerceSvc.ErrProductNotFound):
		return http.StatusNotFound, "Product not found"
	case errors.Is(err, commerceSvc.ErrOutOfStock):
		return http.StatusConflict, "Product is out of stock"
	case errors.Is(err, commerceSvc.ErrInsufficientStock):
		return http.StatusConflict, "Requested quantity exceeds available stock"
	default:
		return http.StatusInternalServerError, "Unable to update your cart right now"
	}
}

func CartAdd(a *app.App) http.HandlerFunc {
	return cartAction(a, a.Commerce.AddToCart, "Item added to cart", false)
}

func CartUpdate(a *app.App) http.HandlerFunc {
	return cartAction(a, a.Commerce.UpdateCartItem, "Cart updated", true)
}

func CartRemove(a *app.App) http.HandlerFunc {
	return cartAction(a, func(ctx context.Context, userID, productID, _ int) error {
		return a.Commerce.RemoveFromCart(ctx, userID, productID)
	}, "Item removed", false)
}

func checkoutPaymentOptions(paymentOptions []paymentsvc.MethodOption) []PaymentMethodOption {
	options := make([]PaymentMethodOption, 0, len(paymentOptions))
	for _, option := range paymentOptions {
		options = append(options, PaymentMethodOption{
			Value: option.Value, Label: option.Label, Summary: option.Summary,
			NeedsPhone: option.NeedsPhone, TestMode: option.TestMode,
		})
	}
	return options
}

// findMethod returns the checkout option for method, if offered.
func findMethod(ctx context.Context, a *app.App, method string) (paymentsvc.MethodOption, bool) {
	for _, option := range a.Payment.MethodOptions(ctx) {
		if option.Value == method {
			return option, true
		}
	}
	return paymentsvc.MethodOption{}, false
}

func checkoutPage(a *app.App, r *http.Request, state checkoutsvc.PageState, paymentMethod string) CheckoutPageData {
	selected := strings.TrimSpace(paymentMethod)
	if selected == "" {
		selected = state.PaymentMethod
	}
	options := checkoutPaymentOptions(a.Payment.MethodOptions(r.Context()))
	if !hasOption(options, selected) && len(options) > 0 {
		selected = options[0].Value
	}
	needsPhone := false
	for _, option := range options {
		needsPhone = needsPhone || option.NeedsPhone
	}
	expires := ""
	if !state.ExpiresAt.IsZero() {
		expires = state.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return CheckoutPageData{
		Viewer:          viewerFromRequest(r),
		Title:           "Checkout",
		Items:           state.Items,
		Subtotal:        state.Summary.Subtotal,
		DiscountCode:    state.Summary.DiscountCode,
		DiscountAmount:  state.Summary.DiscountAmount,
		ShippingFee:     state.Summary.ShippingFee,
		TaxAmount:       state.Summary.TaxAmount,
		TotalAmount:     state.Summary.Total,
		DeliveryAddress: state.DeliveryAddress,
		PaymentMethod:   selected,
		PaymentMethods:  options,
		Phone:           strings.TrimSpace(r.FormValue("phone")),
		NeedsPhone:      needsPhone,
		IdempotencyKey:  state.Token,
		FormAction:      checkoutFormAction(state.Token),
		ExpiresAt:       expires,
		CanCheckout:     state.CanCheckout,
		CSRFToken:       a.Auth.CSRFToken(r),
	}
}

func hasOption(options []PaymentMethodOption, value string) bool {
	for _, option := range options {
		if option.Value == value {
			return true
		}
	}
	return false
}

func checkoutFormAction(token string) string {
	key := strings.TrimSpace(token)
	if key == "" {
		return "/checkout"
	}
	return "/checkout?checkout=" + urlQueryEscape(key)
}

func checkoutErrorMessage(err error) (string, bool) {
	switch {
	case errors.Is(err, checkoutsvc.ErrDeliveryAddress):
		return "Delivery address is required", true
	case errors.Is(err, checkoutsvc.ErrCartEmpty):
		return "Your cart is empty", true
	case errors.Is(err, checkoutsvc.ErrInvalidCurrencyPrecision):
		return "This store has a fractional amount that must be changed to whole units before checkout.", true
	case errors.Is(err, checkoutsvc.ErrInvalidPaymentMethod):
		return "Choose a supported payment method", true
	case errors.Is(err, checkoutsvc.ErrAmountOverflow):
		return "Order total is too large to process", true
	case errors.Is(err, errInvalidPhone):
		return "Enter a valid M-Pesa number, for example 0712 345 678", true
	case errors.Is(err, checkoutsvc.ErrInsufficientStock):
		return "One or more cart items exceed available stock. Review your cart quantities.", true
	case errors.Is(err, checkoutsvc.ErrDiscountNotFound):
		return "That promo code was not found. Check the code and try again.", true
	case errors.Is(err, checkoutsvc.ErrDiscountInvalid):
		return "That promo code is not valid for this order.", true
	case errors.Is(err, checkoutsvc.ErrDiscountInactive):
		return "That promo code is no longer available.", true
	case errors.Is(err, checkoutsvc.ErrDiscountExpired):
		return "That promo code has expired.", true
	case errors.Is(err, checkoutsvc.ErrDiscountUsageLimit):
		return "That promo code has reached its usage limit.", true
	case errors.Is(err, checkoutsvc.ErrDiscountMinSubtotal):
		return "Your subtotal is too low for that promo code.", true
	default:
		return "", false
	}
}

func Checkout(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.DemoMode {
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				a.Render(w, a.Templates.Checkout, CheckoutPageData{
					Title:    "Demo checkout",
					DemoMode: true,
					Viewer:   viewerFromRequest(r),
				})
			case http.MethodPost:
				redirectWithFlash(w, r, "/checkout", "danger", "This demo does not accept orders or payments.")
			default:
				methodNotAllowed(w, http.MethodGet, http.MethodHead, http.MethodPost)
			}
			return
		}

		userID, _ := requestUserID(r)
		paymentMethod := strings.TrimSpace(r.FormValue("payment_method"))

		switch r.Method {
		case http.MethodGet, http.MethodHead:
			state, err := a.Checkout.PreparedCheckout(r.Context(), userID, r.URL.Query().Get("checkout"))
			data := checkoutPage(a, r, state, paymentMethod)
			data.Flash = popFlash(w, r)
			if err != nil {
				message, known := checkoutErrorMessage(err)
				if !known {
					slog.ErrorContext(r.Context(), "checkout prepare", "error", err)
					serverError(w, r)
					return
				}
				data.Error = message
				data.CanCheckout = false
			}
			a.Render(w, a.Templates.Checkout, data)
			return
		case http.MethodPost:
		default:
			methodNotAllowed(w, http.MethodGet, http.MethodHead, http.MethodPost)
			return
		}

		address := strings.TrimSpace(r.FormValue("delivery_address"))
		key := strings.TrimSpace(r.FormValue("idempotency_key"))
		if key == "" {
			key = strings.TrimSpace(r.URL.Query().Get("checkout"))
		}
		intent := strings.TrimSpace(r.FormValue("intent"))
		if intent == "apply_discount" || intent == "remove_discount" {
			code := strings.TrimSpace(r.FormValue("discount_code"))
			if intent == "remove_discount" {
				code = ""
			}
			state, discountErr := a.Checkout.ApplyDiscount(r.Context(), userID, key, code)
			if discountErr != nil {
				message, known := checkoutErrorMessage(discountErr)
				if !known {
					slog.ErrorContext(r.Context(), "checkout apply discount", "error", discountErr)
					message = "We could not apply that promo code. Please try again."
				}
				var state checkoutsvc.PageState
				var stateErr error
				if address != "" || paymentMethod != "" {
					state, stateErr = a.Checkout.SaveDraft(r.Context(), userID, key, address, paymentMethod)
					if stateErr != nil {
						state, stateErr = a.Checkout.PreparedCheckout(r.Context(), userID, key)
					}
				} else {
					state, stateErr = a.Checkout.PreparedCheckout(r.Context(), userID, key)
				}
				data := checkoutPage(a, r, state, paymentMethod)
				if strings.TrimSpace(state.Token) == "" {
					data.IdempotencyKey = key
					data.FormAction = checkoutFormAction(key)
				}
				if stateErr != nil {
					if _, known := checkoutErrorMessage(stateErr); !known {
						slog.ErrorContext(r.Context(), "checkout reload after discount error", "error", stateErr)
					}
					data.CanCheckout = false
				}
				if code != "" {
					data.DiscountCode = code
				}
				data.Error = message
				a.RenderStatus(w, a.Templates.Checkout, http.StatusUnprocessableEntity, data)
				return
			}
			if address != "" || paymentMethod != "" {
				if saved, stateErr := a.Checkout.SaveDraft(r.Context(), userID, state.Token, address, paymentMethod); stateErr == nil {
					state = saved
				} else {
					slog.WarnContext(r.Context(), "checkout save draft after discount", "error", stateErr)
				}
			}
			target := checkoutFormAction(state.Token)
			if strings.TrimSpace(state.Token) == "" {
				target = checkoutFormAction(key)
			}
			if intent == "remove_discount" {
				redirectWithFlash(w, r, target, "success", "Promo code removed.")
			} else {
				redirectWithFlash(w, r, target, "success", "Promo code applied.")
			}
			return
		}

		phone := strings.TrimSpace(r.FormValue("phone"))
		var err error
		if option, ok := findMethod(r.Context(), a, paymentMethod); ok && option.NeedsPhone {
			if _, phoneErr := payments.NormalizePhone(phone); phoneErr != nil {
				err = errInvalidPhone
			}
		}
		var orderID int64
		if err == nil {
			orderID, _, err = a.Checkout.CheckoutWithPayment(r.Context(), userID, address, paymentMethod, key)
		}
		if err != nil {
			message, known := checkoutErrorMessage(err)
			if !known {
				slog.ErrorContext(r.Context(), "checkout place order", "error", err)
				message = "We could not place your order. Please try again."
			}
			state, stateErr := a.Checkout.SaveDraft(r.Context(), userID, key, address, paymentMethod)
			if stateErr != nil {
				if _, known := checkoutErrorMessage(stateErr); !known {
					slog.ErrorContext(r.Context(), "checkout save draft", "error", stateErr)
					serverError(w, r)
					return
				}
			}
			data := checkoutPage(a, r, state, paymentMethod)
			if strings.TrimSpace(state.Token) == "" {
				data.IdempotencyKey = key
				data.FormAction = checkoutFormAction(key)
			}
			if stateErr != nil {
				data.CanCheckout = false
			}
			data.Error = message
			a.RenderStatus(w, a.Templates.Checkout, http.StatusUnprocessableEntity, data)
			return
		}

		if !a.Payment.IsOnline(paymentMethod) {
			redirectWithFlash(w, r, fmt.Sprintf("/account#order-%d", orderID), "success", fmt.Sprintf("Order #%d placed", orderID))
			return
		}
		outcome, err := a.Payment.Start(r.Context(), paymentsvc.StartRequest{
			UserID: userID, OrderID: int(orderID), Phone: phone, BaseURL: a.PublicBase(r),
		})
		if err != nil {
			slog.ErrorContext(r.Context(), "start payment failed", "order_id", orderID, "error", err)
			if errors.Is(err, payments.ErrUnsupported) {
				redirectWithFlash(w, r, fmt.Sprintf("/payments/order/%d", orderID), "danger", "This payment method cannot charge this order.")
				return
			}
		}
		if err == nil && outcome.RedirectURL != "" {
			http.Redirect(w, r, outcome.RedirectURL, http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/payments/order/%d", orderID), http.StatusSeeOther)
	}
}
