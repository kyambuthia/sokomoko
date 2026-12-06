package routes

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/money"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
	logisticsvc "github.com/kyambuthia/sokomoko/internal/service/logistics"
	paymentsvc "github.com/kyambuthia/sokomoko/internal/service/payment"
)

const (
	adminProductsPageSize = 50 // Number of products shown on each admin catalog page.
	adminOrdersPageSize   = 50 // Number of orders shown on each admin order page.
)

type AdminPageData struct {
	Title           string
	Description     string
	CSRFToken       string
	Message         string
	Role            string
	CurrentUserID   int
	ProductCount    int
	SessionCount    int
	AdminCount      int
	StaffCount      int
	UserCount       int
	Products        []adminsvc.Product
	ProductsPager   Pager
	TeamMembers     []adminsvc.TeamMember
	TeamQuery       string
	TeamPager       Pager
	Deactivated     []adminsvc.TeamMember
	Orders          []adminsvc.Order
	OrdersPager     Pager
	OrderFilter     adminsvc.OrderFilter
	Deliveries      adminsvc.DeliveryBoard
	DeliveriesPager Pager
	Dispatch        logisticsvc.DispatchBoard
	DispatchError   string
	CourierHostURL  string
	AuditLogs       []adminsvc.AuditLog
	OrderCount      int
	CancelledCount  int
	RevenueTotal    money.Cents
	PendingCount    int
	ShippedCount    int
	DeliveredCount  int
	Traffic         adminsvc.TrafficSummary
	TeamError       string
	TeamMessage     string
	OrderError      string
	OrderMessage    string
	FormError       string
	FormMessage     string
	Categories      []adminsvc.Category
	CategoryForm    adminsvc.CategoryInput
	EditCategoryID  int // the category form edits this category
	DiscountCodes   []AdminDiscountCodeView
	DiscountForm    AdminDiscountForm
	Partners        []adminsvc.Partner
	PartnerAccounts []adminsvc.PartnerAccount
	PartnerForm     adminsvc.PartnerInput
	EditPartnerID   int // the partner form edits this partner
	AccountForm     adminsvc.PartnerAccountInput

	Pricing           paymentsvc.Pricing
	Providers         []paymentsvc.ProviderView
	PaymentExceptions []paymentsvc.PaymentException
	Currencies        []money.Currency
	SecretsConfigured bool
	PublicBase        string
	FormProvider      string // provider whose form produced FormError
	OnlinePayments    bool   // an online payment method is enabled
	PaymentAttention  int    // payment exceptions waiting on an admin
}

type AdminOrderDetailPageData struct {
	Title         string
	Description   string
	CSRFToken     string
	Role          string
	Order         adminsvc.Order
	CourierName   string
	CourierStatus string
	Message       string
	Error         string
}

func renderAdminPage(a *app.App, w http.ResponseWriter, r *http.Request, status int, tmpl *template.Template, data AdminPageData) {
	data.CSRFToken = a.Auth.CSRFToken(r)
	if user := requestUserFromContext(r); user != nil {
		data.CurrentUserID = user.ID
	}
	a.RenderStatus(w, tmpl, status, data)
}

func loadAdminMetrics(ctx context.Context, svc app.AdminService) (adminsvc.Metrics, error) {
	return svc.Metrics(ctx)
}

// AdminDashboard serves the main admin dashboard.
func AdminDashboard(a *app.App) http.HandlerFunc {
	svc := a.Admin

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		metrics, err := loadAdminMetrics(r.Context(), svc)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		report, err := svc.Reports(r.Context())
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		page := adminDashboardPage(metrics, adminRoleFromContext(r))
		page.OrderCount = report.OrderCount
		page.PendingCount = report.PendingCount
		page.ShippedCount = report.ShippedCount
		for _, option := range a.Payment.MethodOptions(r.Context()) {
			page.OnlinePayments = page.OnlinePayments || option.Online
		}
		if page.Role == "admin" {
			if page.PaymentAttention, err = a.Payment.ExceptionsNeedingAttention(r.Context()); err != nil {
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}
		renderAdminPage(a, w, r, http.StatusOK, a.Templates.AdminDashboard, page)
	}
}

// AdminProducts handles product management.
func AdminProducts(a *app.App) http.HandlerFunc {
	svc := a.Admin

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		metrics, err := loadAdminMetrics(r.Context(), svc)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		requestedPage := pageParam(r)
		products, total, err := svc.ProductsPage(r.Context(), requestedPage, adminProductsPageSize)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if total == 0 && requestedPage > 1 {
			http.Redirect(w, r, pageHref(r, 1), http.StatusSeeOther)
			return
		}
		if redirectPastLastPage(w, r, requestedPage, adminProductsPageSize, total) {
			return
		}

		page := adminProductsPage(metrics, adminRoleFromContext(r), products)
		page.ProductsPager = newPager(r, requestedPage, adminProductsPageSize, total)
		renderAdminPage(a, w, r, http.StatusOK, a.Templates.AdminProducts, page)
	}
}

// AdminOrders handles order management.
func AdminOrders(a *app.App) http.HandlerFunc {
	svc := a.Admin

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		metrics, err := loadAdminMetrics(r.Context(), svc)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		page := adminOrdersPage(metrics, adminRoleFromContext(r), nil)
		page.OrderFilter = adminsvc.OrderFilter{
			Status:   r.URL.Query().Get("status"),
			Payment:  r.URL.Query().Get("payment"),
			Delivery: r.URL.Query().Get("delivery"),
			Query:    r.URL.Query().Get("q"),
		}
		requestedPage := pageParam(r)

		responseStatus := http.StatusOK
		if r.Method == http.MethodPost {
			err := svc.UpdateOrder(r.Context(), adminActorFromContext(r), adminsvc.UpdateOrderInput{
				OrderID:        r.FormValue("order_id"),
				Status:         r.FormValue("status"),
				PartnerStatus:  r.FormValue("partner_status"),
				DeliveryStatus: r.FormValue("delivery_status"),
				DeliveryNotice: r.FormValue("delivery_notice"),
			})
			switch {
			case errors.Is(err, adminsvc.ErrForbiddenOrderUpdate):
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			case errors.Is(err, adminsvc.ErrInvalidOrderID):
				page.OrderError = "Invalid order id"
				responseStatus = http.StatusBadRequest
			case errors.Is(err, adminsvc.ErrOrderNotFound):
				page.OrderError = "Order does not exist"
				responseStatus = http.StatusBadRequest
			case errors.Is(err, adminsvc.ErrInvalidOrderState):
				page.OrderError = "Order state is invalid"
				responseStatus = http.StatusBadRequest
			case err != nil:
				page.OrderError = "Unable to update order state"
				responseStatus = http.StatusBadRequest
			default:
				redirectWithFlash(w, r, pageHref(r, requestedPage), "success", "Order updated")
				return
			}
		} else if flash := popFlash(w, r); flash.Message != "" {
			page.OrderMessage = flash.Message
		}

		orders, total, err := svc.OrdersPageFiltered(r.Context(), page.OrderFilter, requestedPage, adminOrdersPageSize)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		displayPage := min(requestedPage, pageCount(adminOrdersPageSize, total))
		if r.Method == http.MethodGet && displayPage != requestedPage {
			http.Redirect(w, r, pageHref(r, displayPage), http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost && responseStatus != http.StatusOK && total > 0 && displayPage != requestedPage {
			orders, total, err = svc.OrdersPageFiltered(r.Context(), page.OrderFilter, displayPage, adminOrdersPageSize)
			if err != nil {
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}
		page.Orders = orders
		page.OrdersPager = newPager(r, displayPage, adminOrdersPageSize, total)
		renderAdminPage(a, w, r, responseStatus, a.Templates.AdminOrders, page)
	}
}

// AdminOrderDetail shows one order and accepts fulfillment updates from admins.
func AdminOrderDetail(a *app.App) http.HandlerFunc {
	svc := a.Admin

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodGet, http.MethodPost)
			return
		}
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id <= 0 {
			NotFound(w, r)
			return
		}
		data := AdminOrderDetailPageData{
			Title:       fmt.Sprintf("Order #%d", id),
			Description: "Order details and fulfillment state",
			CSRFToken:   a.Auth.CSRFToken(r),
			Role:        adminRoleFromContext(r),
		}
		status := http.StatusOK

		if r.Method == http.MethodPost {
			err := svc.UpdateOrder(r.Context(), adminActorFromContext(r), adminsvc.UpdateOrderInput{
				OrderID:        strconv.Itoa(id),
				Status:         r.FormValue("status"),
				PartnerStatus:  r.FormValue("partner_status"),
				DeliveryStatus: r.FormValue("delivery_status"),
				DeliveryNotice: r.FormValue("delivery_notice"),
			})
			switch {
			case errors.Is(err, adminsvc.ErrForbiddenOrderUpdate):
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			case errors.Is(err, adminsvc.ErrInvalidOrderID), errors.Is(err, adminsvc.ErrOrderNotFound), errors.Is(err, adminsvc.ErrInvalidOrderState):
				data.Error = "Order state is invalid"
				status = http.StatusBadRequest
			case err != nil:
				data.Error = "Unable to update order state"
				status = http.StatusBadRequest
			default:
				redirectWithFlash(w, r, fmt.Sprintf("/orders/%d", id), "success", "Order updated")
				return
			}
		} else if flash := popFlash(w, r); flash.Message != "" {
			if flash.Kind == "danger" {
				data.Error = flash.Message
			} else {
				data.Message = flash.Message
			}
		}

		order, err := svc.Order(r.Context(), id)
		switch {
		case errors.Is(err, adminsvc.ErrOrderNotFound):
			NotFound(w, r)
			return
		case err != nil:
			serverError(w, r)
			return
		}
		data.Order = *order
		if dispatch, err := a.Logistics.DispatchBoard(r.Context(), logisticsActorFromContext(r)); err == nil {
			for _, job := range dispatch.Orders {
				if job.OrderID == id {
					data.CourierName = job.CourierName
					data.CourierStatus = job.Status
					break
				}
			}
		}
		a.RenderStatus(w, a.Templates.AdminOrderDetail, status, data)
	}
}

// AdminReports handles sales reports.
func AdminReports(a *app.App) http.HandlerFunc {
	svc := a.Admin

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		metrics, err := loadAdminMetrics(r.Context(), svc)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		report, err := svc.Reports(r.Context())
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		traffic, err := svc.TrafficSummary(r.Context())
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		renderAdminPage(a, w, r, http.StatusOK, a.Templates.AdminReports, adminReportsPage(metrics, adminRoleFromContext(r), report, traffic))
	}
}
