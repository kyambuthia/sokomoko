package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/kyambuthia/sokomoko/internal/auth"
	accountsvc "github.com/kyambuthia/sokomoko/internal/service/account"
	paymentsvc "github.com/kyambuthia/sokomoko/internal/service/payment"
)

type savedProductDTO struct {
	ID            int     `json:"id"`
	Name          string  `json:"name"`
	Slug          string  `json:"slug"`
	Price         float64 `json:"price"`
	PriceMinor    int64   `json:"price_minor"`
	Currency      string  `json:"currency"`
	StockQuantity int     `json:"stock_quantity"`
	InStock       bool    `json:"in_stock"`
	Category      string  `json:"category,omitempty"`
	PartnerName   string  `json:"partner_name,omitempty"`
	ImageURL      string  `json:"image_url,omitempty"`
}

func mapSavedProduct(product accountsvc.SavedProduct) savedProductDTO {
	return savedProductDTO{
		ID:            product.ID,
		Name:          product.Name,
		Slug:          product.Slug,
		Price:         product.Price.Float64(),
		PriceMinor:    int64(product.Price),
		Currency:      product.Currency,
		StockQuantity: product.StockQuantity,
		InStock:       product.InStock,
		Category:      product.Category,
		PartnerName:   product.PartnerName,
		ImageURL:      product.ImageURL,
	}
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	user := auth.GetUserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	if r.Method == http.MethodGet {
		profile, err := h.app.Account.GetProfile(r.Context(), user.ID)
		switch {
		case err == nil:
		case errors.Is(err, accountsvc.ErrUserNotFound):
			writeError(w, http.StatusNotFound, "user_not_found", "User not found")
			return
		default:
			writeError(w, http.StatusInternalServerError, "profile_unavailable", "Unable to load profile")
			return
		}
		writeData(w, http.StatusOK, struct {
			ID            int    `json:"id"`
			Username      string `json:"username"`
			Email         string `json:"email"`
			Role          string `json:"role"`
			EmailVerified bool   `json:"email_verified"`
			PendingEmail  string `json:"pending_email,omitempty"`
			TOTPEnabled   bool   `json:"totp_enabled"`
			CSRFToken     string `json:"csrf_token,omitempty"`
		}{
			ID:            profile.ID,
			Username:      profile.Username,
			Email:         profile.Email,
			Role:          profile.Role,
			EmailVerified: profile.EmailVerified,
			PendingEmail:  profile.PendingEmail,
			TOTPEnabled:   profile.TOTPEnabled,
			CSRFToken:     h.app.Auth.CSRFToken(r),
		})
		return
	}
	if r.Method != http.MethodPatch {
		methodNotAllowed(w, http.MethodGet, http.MethodPatch)
		return
	}
	var input struct {
		Username string `json:"username"`
		Email    string `json:"email"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	profile, err := h.app.Account.UpdateProfile(r.Context(), user.ID, input.Username, input.Email)
	var validation *accountsvc.ValidationError
	switch {
	case err == nil:
		writeData(w, http.StatusOK, struct {
			ID       int    `json:"id"`
			Username string `json:"username"`
			Email    string `json:"email"`
			Role     string `json:"role"`
		}{ID: profile.ID, Username: profile.Username, Email: profile.Email, Role: profile.Role})
	case errors.As(err, &validation):
		writeError(w, http.StatusBadRequest, "invalid_profile", validation.Message)
	case errors.Is(err, accountsvc.ErrProfileConflict):
		writeError(w, http.StatusConflict, "profile_conflict", "That username or email is already in use")
	case errors.Is(err, accountsvc.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "user_not_found", "User not found")
	default:
		writeError(w, http.StatusInternalServerError, "profile_update_failed", "Unable to update profile")
	}
}

func (h *Handler) meSavedProducts(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		rw, ok := requireGetOrHead(w, r)
		if !ok {
			return
		}
		saved, err := h.app.Account.SavedProducts(r.Context(), uid)
		if err != nil {
			writeError(rw, http.StatusInternalServerError, "saved_products_unavailable", "Unable to load saved products")
			return
		}
		items := make([]savedProductDTO, 0, len(saved))
		for _, product := range saved {
			items = append(items, mapSavedProduct(product))
		}
		writeData(rw, http.StatusOK, struct {
			Items []savedProductDTO `json:"items"`
		}{Items: items})
	case http.MethodPost:
		var input struct {
			ProductID int `json:"product_id"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
			return
		}
		if input.ProductID <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_product", "Product id must be a positive integer")
			return
		}
		switch err := h.app.Account.SaveProduct(r.Context(), uid, input.ProductID); {
		case errors.Is(err, accountsvc.ErrProductNotFound):
			writeError(w, http.StatusNotFound, "product_not_found", "Product not found")
			return
		case err != nil:
			writeError(w, http.StatusInternalServerError, "save_failed", "Unable to save product")
			return
		}
		writeData(w, http.StatusCreated, struct {
			ProductID int  `json:"product_id"`
			Saved     bool `json:"saved"`
		}{ProductID: input.ProductID, Saved: true})
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodHead, http.MethodPost)
	}
}

func (h *Handler) meSavedProduct(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		methodNotAllowed(w, http.MethodDelete)
		return
	}
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	id, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_product", "Product id must be a positive integer")
		return
	}
	if err := h.app.Account.UnsaveProduct(r.Context(), uid, id); err != nil {
		writeError(w, http.StatusInternalServerError, "unsave_failed", "Unable to remove saved product")
		return
	}
	writeData(w, http.StatusOK, struct {
		ProductID int  `json:"product_id"`
		Saved     bool `json:"saved"`
	}{ProductID: id, Saved: false})
}

func (h *Handler) accountOrders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	page, limit, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	orders, total, err := h.app.Account.OrdersForUserPage(r.Context(), uid, page, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "orders_unavailable", "Unable to load orders")
		return
	}
	items := make([]orderDTO, 0, len(orders))
	for _, order := range orders {
		items = append(items, mapAccountOrder(order))
	}
	writeData(w, http.StatusOK, struct {
		Items []orderDTO `json:"items"`
		Page  int        `json:"page"`
		Limit int        `json:"limit"`
		Total int        `json:"total"`
	}{Items: items, Page: page, Limit: limit, Total: total})
}

func (h *Handler) accountOrder(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required")
		return
	}
	tail := strings.Trim(pathTail(r.URL.Path, apiPrefix+"/account/orders/"), "/")
	if idPart, ok := strings.CutSuffix(tail, "/cancel"); ok {
		h.cancelAccountOrder(w, r, uid, idPart)
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	if idPart, ok := strings.CutSuffix(tail, "/payment"); ok {
		h.accountOrderPayment(w, r, uid, idPart)
		return
	}
	id, err := strconv.Atoi(tail)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_order_id", "Order id must be a positive integer")
		return
	}
	order, err := h.app.Account.OrderForUser(r.Context(), uid, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "orders_unavailable", "Unable to load order")
		return
	}
	if order != nil {
		writeData(w, http.StatusOK, mapAccountOrder(*order))
		return
	}
	writeError(w, http.StatusNotFound, "order_not_found", "Order not found")
}

// cancelAccountOrder cancels one of the customer's orders while it is still
// new and unpaid. It answers with the updated order.
func (h *Handler) cancelAccountOrder(w http.ResponseWriter, r *http.Request, uid int, idPart string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	id, err := strconv.Atoi(idPart)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_order_id", "Order id must be a positive integer")
		return
	}
	switch err := h.app.Account.CancelOrder(r.Context(), uid, id); {
	case errors.Is(err, accountsvc.ErrOrderNotFound):
		writeError(w, http.StatusNotFound, "order_not_found", "Order not found")
		return
	case errors.Is(err, accountsvc.ErrOrderNotCancellable):
		writeError(w, http.StatusConflict, "order_not_cancellable", "The order is already being prepared or paid")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "cancel_failed", "Unable to cancel the order")
		return
	}
	order, err := h.app.Account.OrderForUser(r.Context(), uid, id)
	if err != nil || order == nil {
		writeError(w, http.StatusInternalServerError, "orders_unavailable", "Unable to load order")
		return
	}
	writeData(w, http.StatusOK, mapAccountOrder(*order))
}

type paymentStatusDTO struct {
	OrderID      int     `json:"order_id"`
	Method       string  `json:"method"`
	Status       string  `json:"status"` // pending, paid, failed, cancelled, offline
	Message      string  `json:"message,omitempty"`
	Amount       float64 `json:"amount"`
	AmountMinor  int64   `json:"amount_minor"`
	ChargedMinor int64   `json:"charged_minor"`
	Currency     string  `json:"currency"`
}

// accountOrderPayment reports the payment state of one of the customer's
// orders. Polling it also confirms pending payments with the provider.
func (h *Handler) accountOrderPayment(w http.ResponseWriter, r *http.Request, uid int, idPart string) {
	id, err := strconv.Atoi(idPart)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_order_id", "Order id must be a positive integer")
		return
	}
	view, err := h.app.Payment.Status(r.Context(), uid, id)
	if errors.Is(err, paymentsvc.ErrPaymentNotFound) {
		writeError(w, http.StatusNotFound, "order_not_found", "Order not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "payment_unavailable", "Unable to load payment")
		return
	}
	writeData(w, http.StatusOK, paymentStatusDTO{
		OrderID: view.OrderID, Method: view.Method, Status: view.Status, Message: view.Message,
		Amount: view.Amount.Float64(), AmountMinor: int64(view.Amount), ChargedMinor: int64(view.Charged), Currency: view.Currency,
	})
}
