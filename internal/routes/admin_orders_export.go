package routes

import (
	"context"
	"encoding/csv"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
)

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

// sanitizeCSVCell neutralises spreadsheet formula prefixes while preserving
// the original value for plain CSV readers.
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

func adminOrdersExportHref(filter adminsvc.OrderFilter) string {
	query := url.Values{}
	if filter.Query != "" {
		query.Set("q", filter.Query)
	}
	if filter.Status != "" {
		query.Set("status", filter.Status)
	}
	if filter.Payment != "" {
		query.Set("payment", filter.Payment)
	}
	if filter.Delivery != "" {
		query.Set("delivery", filter.Delivery)
	}
	if encoded := query.Encode(); encoded != "" {
		return "/orders/export.csv?" + encoded
	}
	return "/orders/export.csv"
}

func setOrdersCSVHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="orders.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func loadOrdersForExport(ctx context.Context, adminSvc app.AdminService, filter adminsvc.OrderFilter) ([]adminsvc.Order, error) {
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

func writeOrdersCSV(w io.Writer, orders []adminsvc.Order) error {
	writer := csv.NewWriter(w)
	if err := writer.Write(adminOrdersCSVHeader); err != nil {
		return err
	}
	for _, order := range orders {
		record := []string{
			strconv.Itoa(order.ID),
			formatOrdersCSVTime(order.CreatedAt),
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

func formatOrdersCSVTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func writeOrdersCSVResponse(w http.ResponseWriter, orders []adminsvc.Order) error {
	setOrdersCSVHeaders(w)
	w.WriteHeader(http.StatusOK)
	return writeOrdersCSV(w, orders)
}

// ExportOrdersCSV streams the filtered admin order list as CSV. Exports are
// bounded to 50 pages of 100 orders so they cannot exhaust request memory.
func ExportOrdersCSV(ctx context.Context, adminSvc app.AdminService, filter adminsvc.OrderFilter, w http.ResponseWriter) error {
	orders, err := loadOrdersForExport(ctx, adminSvc, filter)
	if err != nil {
		return err
	}
	return writeOrdersCSVResponse(w, orders)
}

// AdminOrdersExport serves the filtered admin order list as a CSV download.
func AdminOrdersExport(a *app.App) http.HandlerFunc {
	svc := a.Admin

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		filter := parseAdminOrderFilter(r)
		if r.Method == http.MethodHead {
			setOrdersCSVHeaders(w)
			w.WriteHeader(http.StatusOK)
			return
		}
		orders, err := loadOrdersForExport(r.Context(), svc, filter)
		if err != nil {
			serverError(w, r)
			return
		}
		if err := writeOrdersCSVResponse(w, orders); err != nil {
			slog.ErrorContext(r.Context(), "admin orders csv export", "error", err)
		}
	}
}
