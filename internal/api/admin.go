package api

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
)

type adminOrderInput struct {
	Status         string `json:"status"`
	PartnerStatus  string `json:"partner_status"`
	DeliveryStatus string `json:"delivery_status"`
	DeliveryNotice string `json:"delivery_notice"`
}

type teamMemberDTO struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	Active   bool   `json:"active"`
}

type auditLogDTO struct {
	CreatedAt   time.Time `json:"created_at"`
	ActorUserID *int      `json:"actor_user_id,omitempty"`
	Action      string    `json:"action"`
	TargetType  string    `json:"target_type"`
	TargetID    *int      `json:"target_id,omitempty"`
	Details     string    `json:"details"`
}

type workspaceMetricsDTO struct {
	ProductCount int `json:"product_count"`
	SessionCount int `json:"session_count"`
	AdminCount   int `json:"admin_count"`
	StaffCount   int `json:"staff_count"`
	UserCount    int `json:"user_count"`
}

type trafficBreakdownDTO struct {
	ClientKind       string `json:"client_kind"`
	Surface          string `json:"surface"`
	RequestCount     int64  `json:"request_count"`
	Error4xxCount    int64  `json:"error_4xx_count"`
	Error5xxCount    int64  `json:"error_5xx_count"`
	RateLimitedCount int64  `json:"rate_limited_count"`
}

type trafficSummaryDTO struct {
	ActiveAPITokens int                   `json:"active_api_tokens"`
	Last24h         []trafficBreakdownDTO `json:"last_24h"`
	Last7d          []trafficBreakdownDTO `json:"last_7d"`
}

type salesReportDTO struct {
	RevenueTotal   float64           `json:"revenue_total"`
	OrderCount     int               `json:"order_count"`
	PendingCount   int               `json:"pending_count"`
	ShippedCount   int               `json:"shipped_count"`
	DeliveredCount int               `json:"delivered_count"`
	CancelledCount int               `json:"cancelled_count"`
	Traffic        trafficSummaryDTO `json:"traffic"`
}

func (h *Handler) registerAdminRoutes(mux *http.ServeMux) {
	adminStaff := []string{domain.RoleAdmin, domain.RoleStaff}
	adminOnly := []string{domain.RoleAdmin}

	mux.Handle(apiPrefix+"/admin/{$}", h.role(adminStaff, http.HandlerFunc(h.adminMetrics)))
	mux.Handle(apiPrefix+"/admin/metrics", h.role(adminStaff, http.HandlerFunc(h.adminMetrics)))
	mux.Handle(apiPrefix+"/admin/products", h.role(adminStaff, http.HandlerFunc(h.adminProducts)))
	mux.Handle(apiPrefix+"/admin/orders", h.role(adminStaff, http.HandlerFunc(h.adminOrdersList)))
	mux.Handle(apiPrefix+"/admin/orders/export.csv", h.role(adminStaff, http.HandlerFunc(h.adminOrdersExport)))
	mux.Handle(apiPrefix+"/admin/orders/{id}", h.role(adminStaff, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.adminOrderUpdate)))))
	mux.Handle(apiPrefix+"/admin/reports", h.role(adminStaff, http.HandlerFunc(h.adminReports)))
	mux.Handle(apiPrefix+"/admin/team", h.role(adminOnly, http.HandlerFunc(h.adminTeamList)))
	mux.Handle(apiPrefix+"/admin/team/{id}", h.role(adminOnly, h.demoWriteDisabled(http.HandlerFunc(h.adminTeamDeactivate))))
	mux.Handle(apiPrefix+"/admin/audit", h.role(adminOnly, http.HandlerFunc(h.adminAudit)))
	h.registerAdminManagementRoutes(mux)
}

func (h *Handler) adminMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	metrics, err := h.app.Admin.Metrics(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "workspace_unavailable", "Unable to load admin metrics")
		return
	}
	writeData(w, http.StatusOK, workspaceMetricsDTO{
		ProductCount: metrics.ProductCount, SessionCount: metrics.SessionCount,
		AdminCount: metrics.AdminCount, StaffCount: metrics.StaffCount, UserCount: metrics.UserCount,
	})
}

func (h *Handler) adminProducts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	page, limit, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	products, total, err := h.app.Admin.ProductsPage(r.Context(), page, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "workspace_unavailable", "Unable to load products")
		return
	}
	items := make([]productDTO, 0, len(products))
	for _, product := range products {
		items = append(items, mapAdminProduct(product))
	}
	writeData(w, http.StatusOK, struct {
		Items []productDTO `json:"items"`
		Page  int          `json:"page"`
		Limit int          `json:"limit"`
		Total int          `json:"total"`
	}{Items: items, Page: page, Limit: limit, Total: total})
}

func (h *Handler) adminOrdersList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	page, limit, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	orders, total, err := h.app.Admin.OrdersPage(r.Context(), page, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "workspace_unavailable", "Unable to load orders")
		return
	}
	items := make([]orderDTO, 0, len(orders))
	for _, order := range orders {
		items = append(items, mapAdminOrder(order))
	}
	writeData(w, http.StatusOK, struct {
		Items []orderDTO `json:"items"`
		Page  int        `json:"page"`
		Limit int        `json:"limit"`
		Total int        `json:"total"`
	}{Items: items, Page: page, Limit: limit, Total: total})
}

const (
	adminOrdersExportPageSize = 100
	adminOrdersExportMaxPages = 50
)

var adminOrdersCSVHeader = []string{
	"order_id", "created_at", "customer", "status", "partner_status",
	"delivery_status", "payment_method", "payment_status", "currency",
	"subtotal", "discount_code", "discount", "shipping", "tax", "total",
	"delivery_address", "items",
}

func sanitizeCSVCell(value string) string {
	if value == "" {
		return value
	}
	trimmed := strings.TrimLeft(value, " ")
	if trimmed == "" {
		return value
	}
	switch trimmed[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + value
	default:
		return value
	}
}

func parseAdminOrderFilter(r *http.Request) adminsvc.OrderFilter {
	query := r.URL.Query()
	return adminsvc.OrderFilter{
		Status:   query.Get("status"),
		Payment:  query.Get("payment"),
		Delivery: query.Get("delivery"),
		Query:    query.Get("q"),
	}
}

func loadAdminOrdersForExport(ctx context.Context, adminSvc app.AdminService, filter adminsvc.OrderFilter) ([]adminsvc.Order, error) {
	orders := make([]adminsvc.Order, 0, adminOrdersExportPageSize)
	for page := 1; page <= adminOrdersExportMaxPages; page++ {
		pageOrders, total, err := adminSvc.OrdersPageFiltered(ctx, filter, page, adminOrdersExportPageSize)
		if err != nil {
			return nil, err
		}
		orders = append(orders, pageOrders...)
		if len(pageOrders) == 0 ||
			len(orders) >= adminOrdersExportPageSize*adminOrdersExportMaxPages ||
			page*adminOrdersExportPageSize >= total {
			break
		}
	}
	return orders, nil
}

func writeAdminOrdersCSV(w io.Writer, orders []adminsvc.Order) error {
	writer := csv.NewWriter(w)
	if err := writer.Write(adminOrdersCSVHeader); err != nil {
		return err
	}
	for _, order := range orders {
		record := []string{
			strconv.Itoa(order.ID),
			formatAdminOrdersCSVTime(order.CreatedAt),
			sanitizeCSVCell(order.CustomerName),
			sanitizeCSVCell(order.Status),
			sanitizeCSVCell(order.PartnerStatus),
			sanitizeCSVCell(order.DeliveryStatus),
			sanitizeCSVCell(order.PaymentMethod),
			sanitizeCSVCell(order.PaymentStatus),
			sanitizeCSVCell(order.Currency),
			sanitizeCSVCell(order.Subtotal.String()),
			sanitizeCSVCell(order.DiscountCode),
			sanitizeCSVCell(order.DiscountAmount.String()),
			sanitizeCSVCell(order.ShippingFee.String()),
			sanitizeCSVCell(order.TaxAmount.String()),
			sanitizeCSVCell(order.TotalAmount.String()),
			sanitizeCSVCell(order.DeliveryAddress),
			sanitizeCSVCell(order.ItemSummary),
		}
		if err := writer.Write(record); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

func formatAdminOrdersCSVTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func setAdminOrdersCSVHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="orders.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func (h *Handler) adminOrdersExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, http.MethodGet, http.MethodHead)
		return
	}
	if r.Method == http.MethodHead {
		setAdminOrdersCSVHeaders(w)
		w.WriteHeader(http.StatusOK)
		return
	}
	orders, err := loadAdminOrdersForExport(r.Context(), h.app.Admin, parseAdminOrderFilter(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "workspace_unavailable", "Unable to export orders")
		return
	}
	setAdminOrdersCSVHeaders(w)
	w.WriteHeader(http.StatusOK)
	if err := writeAdminOrdersCSV(w, orders); err != nil {
		slog.ErrorContext(r.Context(), "api admin orders csv export", "error", err)
	}
}

func (h *Handler) adminOrderUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		methodNotAllowed(w, http.MethodPatch)
		return
	}
	if !isAdmin(r) {
		writeError(w, http.StatusForbidden, "forbidden", "Admin role is required to update order state")
		return
	}
	orderID := r.PathValue("id")
	if _, ok := parsePositiveID(orderID); !ok {
		writeError(w, http.StatusBadRequest, "invalid_order_id", "Order id must be a positive integer")
		return
	}
	var input adminOrderInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
		return
	}
	user := auth.GetUserFromContext(r.Context())
	err := h.app.Admin.UpdateOrder(r.Context(), &adminsvc.Actor{ID: user.ID, Role: user.Role}, adminsvc.UpdateOrderInput{
		OrderID: orderID, Status: input.Status, PartnerStatus: input.PartnerStatus,
		DeliveryStatus: input.DeliveryStatus, DeliveryNotice: input.DeliveryNotice,
	})
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]string{"message": "Order updated"})
}

func (h *Handler) adminReports(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	report, err := h.app.Admin.Reports(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "workspace_unavailable", "Unable to load sales report")
		return
	}
	traffic, err := h.app.Admin.TrafficSummary(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "workspace_unavailable", "Unable to load traffic summary")
		return
	}
	mapTraffic := func(rows []adminsvc.TrafficBreakdown) []trafficBreakdownDTO {
		out := make([]trafficBreakdownDTO, 0, len(rows))
		for _, row := range rows {
			out = append(out, trafficBreakdownDTO{
				ClientKind:       row.ClientKind,
				Surface:          row.Surface,
				RequestCount:     row.RequestCount,
				Error4xxCount:    row.Error4xxCount,
				Error5xxCount:    row.Error5xxCount,
				RateLimitedCount: row.RateLimitedCount,
			})
		}
		return out
	}
	writeData(w, http.StatusOK, salesReportDTO{
		RevenueTotal: report.RevenueTotal.Float64(), OrderCount: report.OrderCount,
		PendingCount: report.PendingCount, ShippedCount: report.ShippedCount, DeliveredCount: report.DeliveredCount,
		CancelledCount: report.CancelledCount,
		Traffic: trafficSummaryDTO{
			ActiveAPITokens: traffic.ActiveAPITokens,
			Last24h:         mapTraffic(traffic.Last24h),
			Last7d:          mapTraffic(traffic.Last7d),
		},
	})
}

func (h *Handler) adminTeamList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != "active" && status != "deactivated" {
		writeError(w, http.StatusBadRequest, "invalid_status", "Status must be active or deactivated")
		return
	}
	page, limit, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	query := r.URL.Query().Get("q")
	var members []adminsvc.TeamMember
	var total int
	active := true
	switch status {
	case "", "active":
		var err error
		members, total, err = h.app.Admin.TeamMembers(r.Context(), query, page, limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "workspace_unavailable", "Unable to load team")
			return
		}
	case "deactivated":
		active = false
		deactivated, err := h.app.Admin.DeactivatedMembers(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "workspace_unavailable", "Unable to load team")
			return
		}
		needle := strings.ToLower(strings.TrimSpace(query))
		filtered := make([]adminsvc.TeamMember, 0, len(deactivated))
		for _, member := range deactivated {
			if needle == "" ||
				strings.Contains(strings.ToLower(member.Username), needle) ||
				strings.Contains(strings.ToLower(member.Email), needle) {
				filtered = append(filtered, member)
			}
		}
		total = len(filtered)
		offset := (page - 1) * limit
		if offset > total {
			offset = total
		}
		end := offset + limit
		if end > total {
			end = total
		}
		members = filtered[offset:end]
	}
	items := make([]teamMemberDTO, 0, len(members))
	for _, member := range members {
		items = append(items, mapTeamMember(member, active))
	}
	writeData(w, http.StatusOK, struct {
		Items []teamMemberDTO `json:"items"`
		Page  int             `json:"page"`
		Limit int             `json:"limit"`
		Total int             `json:"total"`
	}{Items: items, Page: page, Limit: limit, Total: total})
}

func (h *Handler) adminTeamDeactivate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		methodNotAllowed(w, http.MethodDelete)
		return
	}
	userID := r.PathValue("id")
	if _, ok := parsePositiveID(userID); !ok {
		writeError(w, http.StatusBadRequest, "invalid_user_id", "User id must be a positive integer")
		return
	}
	user := auth.GetUserFromContext(r.Context())
	if err := h.app.Admin.DeactivateUser(r.Context(), &adminsvc.Actor{ID: user.ID, Role: user.Role}, userID); err != nil {
		writeAdminError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]string{"message": "User deactivated"})
}

func (h *Handler) adminAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	logs, err := h.app.Admin.AuditLogs(r.Context(), 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "workspace_unavailable", "Unable to load audit log")
		return
	}
	items := make([]auditLogDTO, 0, len(logs))
	for _, log := range logs {
		items = append(items, mapAuditLog(log))
	}
	writeData(w, http.StatusOK, items)
}

func mapTeamMember(member adminsvc.TeamMember, active bool) teamMemberDTO {
	return teamMemberDTO{ID: member.ID, Username: member.Username, Email: member.Email, Role: member.Role, Active: active}
}

func mapAuditLog(log adminsvc.AuditLog) auditLogDTO {
	result := auditLogDTO{
		CreatedAt: log.CreatedAt, Action: log.Action, TargetType: log.TargetType, Details: log.Details,
	}
	if log.ActorUserID.Valid {
		actorID := int(log.ActorUserID.Int64)
		result.ActorUserID = &actorID
	}
	if log.TargetID.Valid {
		targetID := int(log.TargetID.Int64)
		result.TargetID = &targetID
	}
	return result
}

func writeAdminError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, adminsvc.ErrForbiddenOrderUpdate), errors.Is(err, adminsvc.ErrForbiddenUserAction), errors.Is(err, adminsvc.ErrProtectedUser):
		writeError(w, http.StatusForbidden, "forbidden", "Action is not allowed")
	case errors.Is(err, adminsvc.ErrInvalidOrderID), errors.Is(err, adminsvc.ErrInvalidUserID):
		writeError(w, http.StatusBadRequest, "invalid_identifier", "Identifier is invalid")
	case errors.Is(err, adminsvc.ErrOrderNotFound), errors.Is(err, adminsvc.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "resource_not_found", "Resource not found")
	case errors.Is(err, adminsvc.ErrInvalidOrderState):
		writeError(w, http.StatusConflict, "invalid_order_state", "Order state transition is invalid")
	case errors.Is(err, adminsvc.ErrCourierHasActiveDeliveries):
		writeError(w, http.StatusConflict, "courier_has_active_deliveries", "Reassign active deliveries before deactivating this courier")
	default:
		writeError(w, http.StatusInternalServerError, "workspace_update_failed", "Unable to update workspace")
	}
}

func isAdmin(r *http.Request) bool {
	user := auth.GetUserFromContext(r.Context())
	return user != nil && user.Role == domain.RoleAdmin
}
