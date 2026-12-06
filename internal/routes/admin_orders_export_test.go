package routes

import (
	"context"
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
)

type adminOrdersExportTestAuth struct {
	app.AuthService
	user *auth.User
}

func (s *adminOrdersExportTestAuth) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.user != nil {
			r = r.WithContext(auth.WithUser(r.Context(), s.user))
		}
		next.ServeHTTP(w, r)
	})
}

func (s *adminOrdersExportTestAuth) CSRFToken(*http.Request) string { return "csrf-test" }

type adminOrdersExportTestCall struct {
	filter adminsvc.OrderFilter
	page   int
	limit  int
}

type adminOrdersExportTestAdmin struct {
	app.AdminService
	metrics adminsvc.Metrics
	orders  []adminsvc.Order
	total   int
	calls   []adminOrdersExportTestCall
}

func (s *adminOrdersExportTestAdmin) Metrics(context.Context) (adminsvc.Metrics, error) {
	return s.metrics, nil
}

func (s *adminOrdersExportTestAdmin) OrdersPageFiltered(_ context.Context, filter adminsvc.OrderFilter, page, limit int) ([]adminsvc.Order, int, error) {
	s.calls = append(s.calls, adminOrdersExportTestCall{filter: filter, page: page, limit: limit})
	if page != 1 {
		return nil, s.total, nil
	}
	return s.orders, s.total, nil
}

func adminOrdersExportTestHandler(admin app.AdminService, role string) http.Handler {
	a := app.New(app.Dependencies{
		Admin: admin,
		Auth:  &adminOrdersExportTestAuth{user: &auth.User{ID: 7, Role: role, Username: "admin"}},
	})
	return withAnyRole(a, roleAdminStaff, AdminOrdersExport(a))
}

func TestAdminOrdersExportCSVAndFilterForwarding(t *testing.T) {
	created := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	admin := &adminOrdersExportTestAdmin{
		orders: []adminsvc.Order{{
			ID:              42,
			CreatedAt:       created,
			CustomerName:    "=CMD()",
			Status:          "+1",
			PartnerStatus:   "-1",
			DeliveryStatus:  "@SUM",
			PaymentMethod:   "\t=cmd",
			PaymentStatus:   " \r=EVIL",
			Currency:        "=USD",
			Subtotal:        1234,
			DiscountCode:    " =SAVE10",
			DiscountAmount:  -100,
			ShippingFee:     500,
			TaxAmount:       75,
			TotalAmount:     1709,
			DeliveryAddress: "-1 Main St",
			ItemSummary:     "@SUM(A1)",
		}},
		total: 1,
	}
	handler := adminOrdersExportTestHandler(admin, domain.RoleStaff)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/orders/export.csv?q=alice&status=pending&payment=captured&delivery=shipped", nil)
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	for header, want := range map[string]string{
		"Content-Type":           "text/csv; charset=utf-8",
		"Content-Disposition":    `attachment; filename="orders.csv"`,
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Fatalf("%s = %q, want %q", header, got, want)
		}
	}

	rows, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2; body: %s", len(rows), rec.Body.String())
	}
	if !reflect.DeepEqual(rows[0], adminOrdersCSVHeader) {
		t.Fatalf("header = %#v, want %#v", rows[0], adminOrdersCSVHeader)
	}
	wantRow := []string{
		"42", "2025-01-02T03:04:05Z", "'=CMD()", "'+1", "'-1", "'@SUM",
		"'\t=cmd", "' \r=EVIL", "'=USD", "12.34", "' =SAVE10", "'-1.00",
		"5.00", "0.75", "17.09", "'-1 Main St", "'@SUM(A1)",
	}
	if !reflect.DeepEqual(rows[1], wantRow) {
		t.Fatalf("row = %#v, want %#v", rows[1], wantRow)
	}

	if len(admin.calls) != 1 {
		t.Fatalf("service calls = %d, want 1", len(admin.calls))
	}
	gotCall := admin.calls[0]
	wantFilter := adminsvc.OrderFilter{Query: "alice", Status: "pending", Payment: "captured", Delivery: "shipped"}
	if gotCall.filter != wantFilter || gotCall.page != 1 || gotCall.limit != adminOrdersExportPageSize {
		t.Fatalf("service call = %+v, want filter %+v page 1 limit %d", gotCall, wantFilter, adminOrdersExportPageSize)
	}
}

func TestSanitizeCSVCell(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty", input: "", want: ""},
		{name: "plain", input: "pending", want: "pending"},
		{name: "equals", input: "=1+1", want: "'=1+1"},
		{name: "plus", input: "+1", want: "'+1"},
		{name: "minus", input: "-1", want: "'-1"},
		{name: "at", input: "@SUM(A1)", want: "'@SUM(A1)"},
		{name: "tab", input: "\tcmd", want: "'\tcmd"},
		{name: "carriage return", input: "\rcmd", want: "'\rcmd"},
		{name: "space then equals", input: " =cmd", want: "' =cmd"},
		{name: "spaces then plus", input: "  +1", want: "'  +1"},
		{name: "spaces only", input: "   ", want: "   "},
		{name: "embedded formula", input: "safe =1", want: "safe =1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeCSVCell(tc.input); got != tc.want {
				t.Fatalf("sanitizeCSVCell(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestAdminOrdersExportHEADAndMethod(t *testing.T) {
	admin := &adminOrdersExportTestAdmin{total: 0}
	handler := adminOrdersExportTestHandler(admin, domain.RoleAdmin)

	headRec := httptest.NewRecorder()
	handler.ServeHTTP(headRec, httptest.NewRequest(http.MethodHead, "/orders/export.csv", nil))
	if headRec.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200", headRec.Code)
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("HEAD body = %q, want empty", headRec.Body.String())
	}
	if got := headRec.Header().Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Fatalf("HEAD Content-Type = %q", got)
	}
	if len(admin.calls) != 0 {
		t.Fatalf("HEAD service calls = %d, want 0", len(admin.calls))
	}

	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, "/orders/export.csv", nil))
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", postRec.Code)
	}
}

func TestAdminOrdersExportRBAC(t *testing.T) {
	for _, tc := range []struct {
		name       string
		role       string
		wantStatus int
		wantCalls  int
	}{
		{name: "admin allowed", role: domain.RoleAdmin, wantStatus: http.StatusOK, wantCalls: 1},
		{name: "staff allowed", role: domain.RoleStaff, wantStatus: http.StatusOK, wantCalls: 1},
		{name: "customer rejected", role: domain.RoleUser, wantStatus: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			admin := &adminOrdersExportTestAdmin{}
			handler := adminOrdersExportTestHandler(admin, tc.role)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/orders/export.csv", nil))

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if len(admin.calls) != tc.wantCalls {
				t.Fatalf("service calls = %d, want %d", len(admin.calls), tc.wantCalls)
			}
		})
	}
}

func TestAdminOrdersPageShowsFilteredExportHref(t *testing.T) {
	admin := &adminOrdersExportTestAdmin{
		orders: []adminsvc.Order{{ID: 42, Status: "pending"}},
		total:  1,
	}
	a := app.New(app.Dependencies{
		Admin:     admin,
		Auth:      &adminOrdersExportTestAuth{user: &auth.User{ID: 7, Role: domain.RoleStaff, Username: "admin"}},
		Templates: discountTestTemplates(t),
	})

	rec := httptest.NewRecorder()
	AdminOrders(a).ServeHTTP(rec, httptest.NewRequest(
		http.MethodGet,
		"/orders?q=alice&status=pending&payment=captured&delivery=shipped",
		nil,
	))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	want := `href="/orders/export.csv?delivery=shipped&amp;payment=captured&amp;q=alice&amp;status=pending"`
	if !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("export link %q missing from admin orders page", want)
	}
}
