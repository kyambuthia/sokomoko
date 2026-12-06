package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	"github.com/kyambuthia/sokomoko/internal/money"
	accountsvc "github.com/kyambuthia/sokomoko/internal/service/account"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
	catalogsvc "github.com/kyambuthia/sokomoko/internal/service/catalog"
	checkoutsvc "github.com/kyambuthia/sokomoko/internal/service/checkout"
	commerceSvc "github.com/kyambuthia/sokomoko/internal/service/commerce"
	partnersvc "github.com/kyambuthia/sokomoko/internal/service/partner"
)

const (
	apiPrefix       = "/api/v1"
	maxPageLimit    = 50
	defaultPageSize = 20
)

type Handler struct {
	app *app.App
}

func Register(a *app.App, mux *http.ServeMux) {
	h := &Handler{app: a}
	mux.HandleFunc("/", h.notFound)
	mux.HandleFunc(apiPrefix, h.notFound)
	mux.HandleFunc(apiPrefix+"/", h.notFound)
	mux.HandleFunc(apiPrefix+"/openapi.json", h.openAPI)

	// Service discovery and seller-owned offerings.
	mux.HandleFunc(apiPrefix+"/catalog/services", h.serviceList)
	mux.HandleFunc(apiPrefix+"/catalog/services/{slug}", h.serviceDetail)
	mux.HandleFunc(apiPrefix+"/catalog/services/{slug}/availability", h.serviceAvailability)
	mux.HandleFunc(apiPrefix+"/services", h.serviceList)
	mux.HandleFunc(apiPrefix+"/services/{slug}", h.serviceDetail)
	mux.HandleFunc(apiPrefix+"/services/{slug}/image", h.serviceImage)
	mux.HandleFunc(apiPrefix+"/services/{slug}/availability", h.serviceAvailability)
	mux.Handle(apiPrefix+"/services/{slug}/bookings", h.role([]string{domain.RoleUser}, h.requireJSON(http.HandlerFunc(h.createServiceBooking))))
	mux.Handle(apiPrefix+"/account/service-bookings", h.role([]string{domain.RoleUser}, http.HandlerFunc(h.accountServiceBookings)))
	mux.Handle(apiPrefix+"/account/service-bookings/{id}/cancel", h.role([]string{domain.RoleUser}, h.demoWriteDisabled(http.HandlerFunc(h.cancelServiceBooking))))
	mux.Handle(apiPrefix+"/partner/services", h.role([]string{domain.RolePartner}, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.ownServices)))))
	mux.Handle(apiPrefix+"/partner/services/{id}", h.role([]string{domain.RolePartner}, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.ownService)))))
	mux.Handle(apiPrefix+"/partner/service-bookings", h.role([]string{domain.RolePartner}, http.HandlerFunc(h.partnerServiceBookings)))
	mux.Handle(apiPrefix+"/partner/service-bookings/{id}/status", h.role([]string{domain.RolePartner}, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.partnerServiceBookingAction)))))

	// Public catalog reads.
	mux.HandleFunc(apiPrefix+"/catalog/products", h.catalogProducts)
	mux.HandleFunc(apiPrefix+"/catalog/products/", h.catalogProduct)
	mux.HandleFunc(apiPrefix+"/catalog/search", h.catalogSearch)
	mux.HandleFunc(apiPrefix+"/catalog/categories", h.catalogCategories)
	mux.HandleFunc(apiPrefix+"/catalog/stores", h.catalogStores)
	mux.HandleFunc(apiPrefix+"/catalog/stores/{slug}", h.catalogStore)

	// Customer session and commerce APIs.
	mux.Handle(apiPrefix+"/auth/login", h.requireJSON(http.HandlerFunc(h.authLogin)))
	mux.Handle(apiPrefix+"/auth/signup", h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.authSignUp))))
	mux.Handle(apiPrefix+"/auth/logout", h.authenticated(http.HandlerFunc(h.authLogout)))
	mux.Handle(apiPrefix+"/me", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.me)))))
	mux.Handle(apiPrefix+"/me/password", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.mePassword)))))
	mux.Handle(apiPrefix+"/me/tokens", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.meTokens)))))
	mux.Handle(apiPrefix+"/me/tokens/{id}", h.authenticated(h.demoWriteDisabled(http.HandlerFunc(h.meToken))))
	mux.Handle(apiPrefix+"/me/email/verify", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.meEmailVerify)))))
	mux.Handle(apiPrefix+"/me/email/confirm", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.meEmailConfirm)))))
	mux.Handle(apiPrefix+"/me/mfa/totp/setup", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.meTOTPSetup)))))
	mux.Handle(apiPrefix+"/me/mfa/totp/confirm", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.meTOTPConfirm)))))
	mux.Handle(apiPrefix+"/me/mfa/totp/disable", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.meTOTPDisable)))))
	mux.Handle(apiPrefix+"/me/mfa/totp/recovery-codes", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.meTOTPRecoveryCodes)))))
	mux.Handle(apiPrefix+"/me/saved-products", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.meSavedProducts)))))
	mux.Handle(apiPrefix+"/me/saved-products/{id}", h.authenticated(h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.meSavedProduct)))))
	mux.Handle(apiPrefix+"/encrypted-chat", h.authenticated(h.requireJSON(http.HandlerFunc(h.encryptedChat))))
	mux.Handle(apiPrefix+"/messages", h.authenticated(h.requireJSON(http.HandlerFunc(h.messages))))
	mux.Handle(apiPrefix+"/messages/contacts", h.authenticated(http.HandlerFunc(h.messageContacts)))
	mux.Handle(apiPrefix+"/messages/{id}", h.authenticated(http.HandlerFunc(h.messageThread)))
	mux.Handle(apiPrefix+"/messages/{id}/send", h.authenticated(h.requireJSON(http.HandlerFunc(h.messageSend))))
	mux.Handle(apiPrefix+"/messages/{id}/action", h.authenticated(h.requireJSON(http.HandlerFunc(h.messageAction))))
	mux.Handle(apiPrefix+"/cart", h.authenticated(http.HandlerFunc(h.cart)))
	mux.Handle(apiPrefix+"/cart/items", h.authenticated(h.requireJSON(http.HandlerFunc(h.cartItemCreate))))
	mux.Handle(apiPrefix+"/cart/items/", h.authenticated(h.requireJSON(http.HandlerFunc(h.cartItem))))
	if a.DemoMode {
		mux.Handle(apiPrefix+"/checkout", h.authenticated(http.HandlerFunc(h.demoCheckoutDisabled)))
		mux.Handle(apiPrefix+"/checkout/", h.authenticated(http.HandlerFunc(h.demoCheckoutDisabled)))
	} else {
		mux.Handle(apiPrefix+"/checkout", h.authenticated(h.requireJSON(http.HandlerFunc(h.checkout))))
		mux.Handle(apiPrefix+"/checkout/", h.authenticated(h.requireJSON(http.HandlerFunc(h.checkoutSession))))
	}
	mux.Handle(apiPrefix+"/account/orders", h.authenticated(http.HandlerFunc(h.accountOrders)))
	mux.Handle(apiPrefix+"/account/orders/", h.authenticated(h.demoWriteDisabled(http.HandlerFunc(h.accountOrder))))

	// Workspace APIs. Role checks are applied per resource so one mux can be
	// used on storefront, admin, and partner hosts without duplicating routes.
	h.registerAdminRoutes(mux)
	h.registerPartnerRoutes(mux)
	mux.Handle(apiPrefix+"/admin/deliveries", h.role([]string{domain.RoleAdmin, domain.RoleStaff}, http.HandlerFunc(h.adminCourierDeliveries)))
	mux.Handle(apiPrefix+"/admin/deliveries/assign", h.role([]string{domain.RoleAdmin, domain.RoleStaff}, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.adminCourierAssign)))))
	mux.Handle(apiPrefix+"/courier/deliveries", h.role([]string{domain.RoleCourier}, http.HandlerFunc(h.courierDeliveries)))
	mux.Handle(apiPrefix+"/courier/deliveries/", h.role([]string{domain.RoleCourier}, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.courierDeliveryUpdate)))))
}

func (h *Handler) notFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "not_found", "API route not found")
}

func (h *Handler) demoCheckoutDisabled(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusForbidden, "demo_mode", "This demo does not accept orders or payments")
}

func (h *Handler) demoWriteDisabled(next http.Handler) http.Handler {
	if !h.app.DemoMode {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusForbidden, "demo_mode", "Changes are disabled in demo mode")
	})
}

func (h *Handler) requireJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			ct := strings.TrimSpace(r.Header.Get("Content-Type"))
			if (hasRequestBody(r) || ct != "") && !isJSONContentType(ct) {
				writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func hasRequestBody(r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return false
	}
	if r.ContentLength > 0 {
		return true
	}
	return r.ContentLength < 0 && len(r.TransferEncoding) > 0
}

func isJSONContentType(raw string) bool {
	if raw == "" {
		return false
	}
	mediaType, params, err := mime.ParseMediaType(raw)
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		return false
	}
	for k, v := range params {
		if strings.EqualFold(k, "charset") {
			if !strings.EqualFold(v, "utf-8") {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func (h *Handler) authenticated(next http.Handler) http.Handler {
	return h.app.Auth.APIAuthMiddleware(next)
}

func (h *Handler) role(roles []string, next http.Handler) http.Handler {
	return h.authenticated(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := auth.GetUserFromContext(r.Context())
		if user == nil {
			writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
			return
		}
		for _, role := range roles {
			if user.Role == role {
				next.ServeHTTP(w, r)
				return
			}
		}
		writeError(w, http.StatusForbidden, "forbidden", "You do not have access to this resource")
	}))
}

const maxJSONBodyBytes = app.MaxRequestBodyBytes

func decodeJSON(r *http.Request, target any) error {
	limitedBody := &io.LimitedReader{R: r.Body, N: maxJSONBodyBytes + 1}
	rawDecoder := json.NewDecoder(limitedBody)
	var raw json.RawMessage
	if err := rawDecoder.Decode(&raw); err != nil {
		return err
	}
	if len(raw) == 0 || raw[0] != '{' {
		return errors.New("request body must contain one JSON object")
	}
	var extra any
	if err := rawDecoder.Decode(&extra); err != io.EOF {
		return errors.New("request body must contain one JSON object")
	}
	if limitedBody.N == 0 {
		return errors.New("request body exceeds 1 MiB")
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	return nil
}

func parsePositiveID(raw string) (int, bool) {
	id, err := strconv.Atoi(strings.TrimSpace(raw))
	return id, err == nil && id > 0
}

func pathTail(path, prefix string) string {
	return strings.Trim(strings.TrimPrefix(path, prefix), "/")
}

func userID(r *http.Request) (int, bool) {
	user := auth.GetUserFromContext(r.Context())
	if user == nil || user.ID <= 0 {
		return 0, false
	}
	return user.ID, true
}

type productDTO struct {
	ID            int     `json:"id"`
	Name          string  `json:"name"`
	Slug          string  `json:"slug"`
	Description   string  `json:"description"`
	Price         float64 `json:"price"`
	PriceMinor    int64   `json:"price_minor"`
	Currency      string  `json:"currency"`
	StockQuantity int     `json:"stock_quantity"`
	Category      string  `json:"category,omitempty"`
	StoreName     string  `json:"store_name,omitempty"`
	StoreSlug     string  `json:"store_slug,omitempty"`
	PrimaryImage  string  `json:"primary_image"`
}

func mapProduct(product catalogsvc.Product) productDTO {
	return productDTO{
		ID: product.ID, Name: product.Name, Slug: product.Slug,
		Description: product.Description, Price: product.Price.Float64(), PriceMinor: int64(product.Price), Currency: product.Currency,
		StockQuantity: product.StockQuantity, Category: product.Category,
		StoreName: product.PartnerName, StoreSlug: product.PartnerSlug,
		PrimaryImage: product.ImageURL,
	}
}

type cartItemDTO struct {
	ProductID      int     `json:"product_id"`
	ProductName    string  `json:"product_name"`
	ProductSlug    string  `json:"product_slug,omitempty"`
	ProductImage   string  `json:"product_image,omitempty"`
	UnitPrice      float64 `json:"unit_price"`
	UnitPriceMinor int64   `json:"unit_price_minor"`
	Quantity       int     `json:"quantity"`
	StockQuantity  int     `json:"stock_quantity"`
	LineTotal      float64 `json:"line_total"`
	LineTotalMinor int64   `json:"line_total_minor"`
}

type cartDTO struct {
	Items         []cartItemDTO `json:"items"`
	Subtotal      float64       `json:"subtotal"`
	SubtotalMinor int64         `json:"subtotal_minor"`
	Currency      string        `json:"currency"`
}

func mapCart(items []commerceSvc.CartItem, subtotal money.Cents, currency string) cartDTO {
	mapped := make([]cartItemDTO, 0, len(items))
	for _, item := range items {
		mapped = append(mapped, cartItemDTO{
			ProductID: item.ProductID, ProductName: item.ProductName,
			ProductSlug: item.ProductSlug, ProductImage: item.ImageURL,
			UnitPrice: item.UnitPrice.Float64(), UnitPriceMinor: int64(item.UnitPrice), Quantity: item.Quantity,
			StockQuantity: item.StockQuantity, LineTotal: item.LineTotal.Float64(), LineTotalMinor: int64(item.LineTotal),
		})
	}
	return cartDTO{Items: mapped, Subtotal: subtotal.Float64(), SubtotalMinor: int64(subtotal), Currency: currency}
}

type checkoutItemDTO struct {
	ProductID      int     `json:"product_id"`
	ProductName    string  `json:"product_name"`
	Quantity       int     `json:"quantity"`
	UnitPrice      float64 `json:"unit_price"`
	UnitPriceMinor int64   `json:"unit_price_minor"`
	LineTotal      float64 `json:"line_total"`
	LineTotalMinor int64   `json:"line_total_minor"`
}

type checkoutDTO struct {
	Token               string             `json:"token"`
	Items               []checkoutItemDTO  `json:"items"`
	Subtotal            float64            `json:"subtotal"`
	SubtotalMinor       int64              `json:"subtotal_minor"`
	DiscountCode        string             `json:"discount_code"`
	DiscountAmount      float64            `json:"discount_amount"`
	DiscountAmountMinor int64              `json:"discount_amount_minor"`
	ShippingFee         float64            `json:"shipping_fee"`
	ShippingFeeMinor    int64              `json:"shipping_fee_minor"`
	TaxAmount           float64            `json:"tax_amount"`
	TaxAmountMinor      int64              `json:"tax_amount_minor"`
	TotalAmount         float64            `json:"total_amount"`
	TotalAmountMinor    int64              `json:"total_amount_minor"`
	Currency            string             `json:"currency"`
	PaymentMethod       string             `json:"payment_method"`
	DeliveryAddress     string             `json:"delivery_address,omitempty"`
	CanCheckout         bool               `json:"can_checkout"`
	PaymentMethods      []paymentMethodDTO `json:"payment_methods,omitempty"`
}

type paymentMethodDTO struct {
	Value      string `json:"value"`
	Label      string `json:"label"`
	NeedsPhone bool   `json:"needs_phone,omitempty"`
}

func mapCheckout(state checkoutsvc.PageState, methods []paymentMethodDTO) checkoutDTO {
	items := make([]checkoutItemDTO, 0, len(state.Items))
	for _, item := range state.Items {
		items = append(items, checkoutItemDTO{
			ProductID: item.ProductID, ProductName: item.ProductName,
			Quantity: item.Quantity, UnitPrice: item.UnitPrice.Float64(), UnitPriceMinor: int64(item.UnitPrice),
			LineTotal: item.LineTotal.Float64(), LineTotalMinor: int64(item.LineTotal),
		})
	}
	return checkoutDTO{
		Token: state.Token, Items: items, Subtotal: state.Summary.Subtotal.Float64(), SubtotalMinor: int64(state.Summary.Subtotal),
		DiscountCode: state.Summary.DiscountCode, DiscountAmount: state.Summary.DiscountAmount.Float64(), DiscountAmountMinor: int64(state.Summary.DiscountAmount),
		ShippingFee: state.Summary.ShippingFee.Float64(), ShippingFeeMinor: int64(state.Summary.ShippingFee),
		TaxAmount: state.Summary.TaxAmount.Float64(), TaxAmountMinor: int64(state.Summary.TaxAmount),
		TotalAmount: state.Summary.Total.Float64(), TotalAmountMinor: int64(state.Summary.Total), Currency: state.Currency,
		PaymentMethod:   state.PaymentMethod,
		DeliveryAddress: state.DeliveryAddress, CanCheckout: state.CanCheckout,
		PaymentMethods: methods,
	}
}

type orderItemDTO struct {
	ProductID      int     `json:"product_id"`
	ProductName    string  `json:"product_name"`
	Quantity       int     `json:"quantity"`
	UnitPrice      float64 `json:"unit_price"`
	UnitPriceMinor int64   `json:"unit_price_minor"`
	LineTotal      float64 `json:"line_total"`
	LineTotalMinor int64   `json:"line_total_minor"`
}

type orderDTO struct {
	ID                  int            `json:"id"`
	Status              string         `json:"status"`
	PartnerStatus       string         `json:"partner_status"`
	DeliveryStatus      string         `json:"delivery_status"`
	DeliveryNotice      string         `json:"delivery_notice,omitempty"`
	DeliveryAddress     string         `json:"delivery_address,omitempty"`
	DiscountCode        string         `json:"discount_code"`
	DiscountAmount      float64        `json:"discount_amount"`
	DiscountAmountMinor int64          `json:"discount_amount_minor"`
	TotalAmount         float64        `json:"total_amount"`
	TotalAmountMinor    int64          `json:"total_amount_minor"`
	Currency            string         `json:"currency"`
	CreatedAt           time.Time      `json:"created_at"`
	Cancellable         *bool          `json:"cancellable,omitempty"` // account orders only
	Items               []orderItemDTO `json:"items,omitempty"`
}

func mapAccountOrder(order accountsvc.Order) orderDTO {
	items := make([]orderItemDTO, 0, len(order.Items))
	for _, item := range order.Items {
		items = append(items, orderItemDTO{
			ProductID: item.ProductID, ProductName: item.ProductName,
			Quantity: item.Quantity, UnitPrice: item.UnitPrice.Float64(), UnitPriceMinor: int64(item.UnitPrice),
			LineTotal: item.LineTotal.Float64(), LineTotalMinor: int64(item.LineTotal),
		})
	}
	return orderDTO{
		ID: order.ID, Status: order.Status, PartnerStatus: order.PartnerStatus,
		DeliveryStatus: order.DeliveryStatus, DeliveryNotice: order.DeliveryNotice,
		DeliveryAddress: order.DeliveryAddress, DiscountCode: order.DiscountCode,
		DiscountAmount: order.DiscountAmount.Float64(), DiscountAmountMinor: int64(order.DiscountAmount),
		TotalAmount: order.TotalAmount.Float64(), TotalAmountMinor: int64(order.TotalAmount), Currency: order.Currency,
		CreatedAt: order.CreatedAt, Cancellable: &order.Cancellable, Items: items,
	}
}

func mapAdminOrder(order adminsvc.Order) orderDTO {
	items := make([]orderItemDTO, 0, len(order.Items))
	for _, item := range order.Items {
		items = append(items, orderItemDTO{
			ProductID: item.ProductID, ProductName: item.ProductName, Quantity: item.Quantity,
			UnitPrice: item.UnitPrice.Float64(), UnitPriceMinor: int64(item.UnitPrice),
			LineTotal: item.LineTotal.Float64(), LineTotalMinor: int64(item.LineTotal),
		})
	}
	return orderDTO{
		ID: order.ID, Status: order.Status, PartnerStatus: order.PartnerStatus,
		DeliveryStatus: order.DeliveryStatus, DeliveryNotice: order.DeliveryNotice,
		DeliveryAddress: order.DeliveryAddress, DiscountCode: order.DiscountCode,
		DiscountAmount: order.DiscountAmount.Float64(), DiscountAmountMinor: int64(order.DiscountAmount),
		TotalAmount: order.TotalAmount.Float64(), TotalAmountMinor: int64(order.TotalAmount), Currency: order.Currency,
		CreatedAt: order.CreatedAt, Items: items,
	}
}

func mapPartnerOrder(order partnersvc.Order) orderDTO {
	items := make([]orderItemDTO, 0, len(order.Items))
	for _, item := range order.Items {
		items = append(items, orderItemDTO{
			ProductID: item.ProductID, ProductName: item.ProductName, Quantity: item.Quantity,
			UnitPrice: item.UnitPrice.Float64(), UnitPriceMinor: int64(item.UnitPrice),
			LineTotal: item.LineTotal.Float64(), LineTotalMinor: int64(item.LineTotal),
		})
	}
	return orderDTO{
		ID: order.ID, Status: order.Status, PartnerStatus: order.PartnerStatus,
		DeliveryStatus: order.DeliveryStatus, DeliveryNotice: order.DeliveryNotice,
		DeliveryAddress: order.DeliveryAddress, TotalAmount: order.TotalAmount.Float64(), TotalAmountMinor: int64(order.TotalAmount),
		Currency: order.Currency, CreatedAt: order.CreatedAt, Items: items,
	}
}

func mapPartnerProduct(product partnersvc.Product) productDTO {
	return productDTO{
		ID: product.ID, Name: product.Name, Slug: product.Slug, Description: product.Description,
		Category: product.Category, Price: product.Price.Float64(), PriceMinor: int64(product.Price),
		Currency: product.Currency, StockQuantity: product.StockQuantity, StoreName: product.PartnerName,
	}
}

func mapAdminProduct(product adminsvc.Product) productDTO {
	return productDTO{
		ID: product.ID, Name: product.Name, Slug: product.Slug, Description: product.Description,
		Category: product.Category, Price: product.Price.Float64(), PriceMinor: int64(product.Price),
		Currency: product.Currency, StockQuantity: product.StockQuantity, StoreName: product.PartnerName,
	}
}

// CORSMiddleware grants cross-origin credentialed API access only to origins
// whose host is explicitly listed in allowedHosts, allowing both https and http schemes.
func CORSMiddleware(allowedHosts map[string]struct{}, next http.Handler) http.Handler {
	return CORSMiddlewareWithScheme(allowedHosts, true, next)
}

// CORSMiddlewareWithScheme grants cross-origin credentialed API access only to
// valid origins whose host is explicitly listed in allowedHosts. When allowHTTP
// is false, only https origins are accepted.
func CORSMiddlewareWithScheme(allowedHosts map[string]struct{}, allowHTTP bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			w.Header().Add("Vary", "Origin")
			if !strings.ContainsAny(origin, "?#") {
				if parsed, err := url.Parse(origin); err == nil && isValidCORSOrigin(parsed, allowHTTP) {
					if _, ok := allowedHosts[app.CanonicalHost(parsed.Host)]; ok {
						w.Header().Set("Access-Control-Allow-Origin", origin)
						w.Header().Set("Access-Control-Allow-Credentials", "true")
						w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
						w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-CSRF-Token")
						if r.Method == http.MethodOptions {
							w.WriteHeader(http.StatusNoContent)
							return
						}
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isValidCORSOrigin(parsed *url.URL, allowHTTP bool) bool {
	if parsed == nil || parsed.Host == "" {
		return false
	}
	if parsed.Scheme != "https" && (!allowHTTP || parsed.Scheme != "http") {
		return false
	}
	return parsed.User == nil &&
		parsed.Path == "" &&
		!parsed.ForceQuery &&
		parsed.RawQuery == "" &&
		parsed.Fragment == ""
}
