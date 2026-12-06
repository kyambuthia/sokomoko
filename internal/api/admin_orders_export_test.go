package api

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

type adminOrdersExportAPICall struct {
	filter adminsvc.OrderFilter
	page   int
	limit  int
}

type adminOrdersExportAPIAdmin struct {
	app.AdminService
	orders []adminsvc.Order
	total  int
	calls  []adminOrdersExportAPICall
}

func (s *adminOrdersExportAPIAdmin) OrdersPageFiltered(_ context.Context, filter adminsvc.OrderFilter, page, limit int) ([]adminsvc.Order, int, error) {
	s.calls = append(s.calls, adminOrdersExportAPICall{filter: filter, page: page, limit: limit})
	if page != 1 {
		return nil, s.total, nil
	}
	return s.orders, s.total, nil
}

func adminOrdersExportAPIMux(admin app.AdminService, role string) *http.ServeMux {
	a := app.New(app.Dependencies{
		Admin: admin,
		Auth:  &stubAuthService{user: &auth.User{ID: 7, Role: role, Username: "admin"}},
	})
	h := &Handler{app: a}
	mux := http.NewServeMux()
	h.registerAdminRoutes(mux)
	return mux
}

func TestAdminOrdersExportEndpointCSV(t *testing.T) {
	created := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	admin := &adminOrdersExportAPIAdmin{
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
	mux := adminOrdersExportAPIMux(admin, domain.RoleAdmin)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodGet,
		apiPrefix+"/admin/orders/export.csv?q=alice&status=pending&payment=captured&delivery=shipped",
		nil,
	)
	mux.ServeHTTP(rec, req)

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

func TestAdminOrdersExportEndpointRBAC(t *testing.T) {
	for _, tc := range []struct {
		name       string
		role       string
		wantStatus int
		wantCalls  int
	}{
		{name: "admin allowed", role: domain.RoleAdmin, wantStatus: http.StatusOK, wantCalls: 1},
		{name: "staff allowed", role: domain.RoleStaff, wantStatus: http.StatusOK, wantCalls: 1},
		{name: "customer forbidden", role: domain.RoleUser, wantStatus: http.StatusForbidden},
		{name: "partner forbidden", role: domain.RolePartner, wantStatus: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			admin := &adminOrdersExportAPIAdmin{}
			mux := adminOrdersExportAPIMux(admin, tc.role)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/admin/orders/export.csv", nil))

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if len(admin.calls) != tc.wantCalls {
				t.Fatalf("service calls = %d, want %d", len(admin.calls), tc.wantCalls)
			}
		})
	}
}
