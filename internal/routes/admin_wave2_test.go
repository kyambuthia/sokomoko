package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
	logisticsvc "github.com/kyambuthia/sokomoko/internal/service/logistics"
)

type adminRouteTestAuth struct {
	app.AuthService
	user *auth.User
}

func (s *adminRouteTestAuth) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.user != nil {
			r = r.WithContext(auth.WithUser(r.Context(), s.user))
		}
		next.ServeHTTP(w, r)
	})
}

func (adminRouteTestAuth) AdminSetup(auth.TemplateRenderer) http.HandlerFunc {
	return http.NotFound
}

func (adminRouteTestAuth) AdminLogin(auth.TemplateRenderer) http.HandlerFunc {
	return http.NotFound
}

func (adminRouteTestAuth) Logout() http.HandlerFunc {
	return http.NotFound
}

func (adminRouteTestAuth) StaffSignUp(auth.TemplateRenderer) http.HandlerFunc {
	return http.NotFound
}

func (adminRouteTestAuth) CourierSignUp(auth.TemplateRenderer) http.HandlerFunc {
	return http.NotFound
}

func (adminRouteTestAuth) PasswordChange(auth.TemplateRenderer, string, string) http.HandlerFunc {
	return http.NotFound
}

func TestUnknownAdminRouteReturnsNotFound(t *testing.T) {
	a := app.New(app.Dependencies{
		Auth:                  &adminRouteTestAuth{user: &auth.User{ID: 1, Role: domain.RoleAdmin}},
		PasswordResetDisabled: true,
		Templates:             discountTestTemplates(t),
	})
	mux := http.NewServeMux()
	RegisterAdmin(a, mux, false)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/not-a-real-admin-page", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body.String())
	}
}

type deliveriesTestAdmin struct {
	app.AdminService
	board adminsvc.DeliveryBoard
}

func (s *deliveriesTestAdmin) Metrics(context.Context) (adminsvc.Metrics, error) {
	return adminsvc.Metrics{}, nil
}

func (s *deliveriesTestAdmin) DeliveriesPage(context.Context, int, int) (adminsvc.DeliveryBoard, int, error) {
	return s.board, 0, nil
}

type deliveriesTestLogistics struct {
	app.LogisticsService
	board logisticsvc.DispatchBoard
}

func (s *deliveriesTestLogistics) DispatchBoard(context.Context, *logisticsvc.Actor) (logisticsvc.DispatchBoard, error) {
	return s.board, nil
}

func TestAdminDeliveriesStaffAndStartedDeliveryUI(t *testing.T) {
	templates := discountTestTemplates(t)
	render := func(t *testing.T, role string, board logisticsvc.DispatchBoard) string {
		t.Helper()
		a := app.New(app.Dependencies{
			Admin:     &deliveriesTestAdmin{},
			Logistics: &deliveriesTestLogistics{board: board},
			Auth:      &discountTestAuth{},
			Templates: templates,
		})
		rec := httptest.NewRecorder()
		AdminDeliveries(a).ServeHTTP(rec, discountTestRequest(http.MethodGet, "/deliveries", nil, role))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	t.Run("staff cannot open add courier", func(t *testing.T) {
		body := render(t, domain.RoleStaff, logisticsvc.DispatchBoard{
			Orders: []db.CourierDelivery{{OrderID: 50, CustomerName: "buyer", DeliveryAddress: "3 Main Street"}},
		})
		if strings.Contains(body, "/couriers/new") {
			t.Fatal("staff page links to /couriers/new")
		}
		if !strings.Contains(body, "An admin must create a courier account") {
			t.Fatal("staff page is missing the admin-only courier note")
		}
	})

	t.Run("admin can open add courier", func(t *testing.T) {
		body := render(t, domain.RoleAdmin, logisticsvc.DispatchBoard{
			Orders: []db.CourierDelivery{{OrderID: 50, CustomerName: "buyer", DeliveryAddress: "3 Main Street"}},
		})
		if !strings.Contains(body, "/couriers/new") {
			t.Fatal("admin page is missing the add courier link")
		}
	})

	for _, status := range []string{db.CourierDeliveryPickedUp, db.CourierDeliveryOutForDelivery} {
		t.Run("started delivery "+status+" has no reassign form", func(t *testing.T) {
			body := render(t, domain.RoleAdmin, logisticsvc.DispatchBoard{
				Couriers: []db.CourierUser{{ID: 7, Username: "rider"}},
				Orders: []db.CourierDelivery{{
					OrderID: 42, CourierUserID: 7, CourierName: "rider", Status: status,
					CustomerName: "buyer", DeliveryAddress: "1 Main Street",
				}},
			})
			if !strings.Contains(body, "Delivery already started") {
				t.Fatal("started delivery is missing the muted explanation")
			}
			if strings.Contains(body, `name="order_id" value="42"`) {
				t.Fatal("started delivery still renders the reassign form")
			}
		})
	}

	t.Run("assigned delivery keeps reassign form", func(t *testing.T) {
		body := render(t, domain.RoleAdmin, logisticsvc.DispatchBoard{
			Couriers: []db.CourierUser{{ID: 7, Username: "rider"}},
			Orders: []db.CourierDelivery{{
				OrderID: 43, CourierUserID: 7, CourierName: "rider", Status: db.CourierDeliveryAssigned,
				CustomerName: "buyer", DeliveryAddress: "2 Main Street",
			}},
		})
		if !strings.Contains(body, `name="order_id" value="43"`) {
			t.Fatal("assigned delivery is missing the reassign form")
		}
	})
}
