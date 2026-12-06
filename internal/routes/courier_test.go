package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	logisticsvc "github.com/kyambuthia/sokomoko/internal/service/logistics"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type courierTestAuth struct {
	app.AuthService
}

func (courierTestAuth) CSRFToken(*http.Request) string { return "csrf-test" }

type courierTestLogistics struct {
	app.LogisticsService
	delivery logisticsvc.CourierDelivery
}

func (s *courierTestLogistics) JobsByView(context.Context, *logisticsvc.Actor, string) ([]logisticsvc.CourierDelivery, error) {
	return []logisticsvc.CourierDelivery{s.delivery}, nil
}

func (s *courierTestLogistics) JobsSummary(context.Context, *logisticsvc.Actor) (logisticsvc.CourierJobSummary, error) {
	return logisticsvc.CourierJobSummary{}, nil
}

func TestCourierFailureFormUsesDeliveryID(t *testing.T) {
	tmpls, err := ui.ParseTemplates()
	if err != nil {
		t.Fatalf("ParseTemplates: %v", err)
	}

	for _, status := range []string{"assigned", "picked_up", "out_for_delivery"} {
		t.Run(status, func(t *testing.T) {
			a := app.New(app.Dependencies{
				Logistics: &courierTestLogistics{delivery: logisticsvc.CourierDelivery{
					ID:              3,
					OrderID:         28,
					Status:          status,
					CustomerName:    "buyer",
					DeliveryAddress: "1 Delivery Road",
					AssignedAt:      time.Now(),
					UpdatedAt:       time.Now(),
				}},
				Auth:      courierTestAuth{},
				Templates: tmpls,
			})

			req := httptest.NewRequest(http.MethodGet, "/deliveries", nil)
			req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 7, Role: domain.RoleCourier}))
			rec := httptest.NewRecorder()
			CourierDeliveries(a)(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			body := rec.Body.String()
			if !strings.Contains(body, `action="/deliveries/3" method="POST" class="courier-failure"`) {
				t.Fatalf("failure form does not post to the delivery ID:\n%s", body)
			}
			if strings.Contains(body, `action="/deliveries/28"`) {
				t.Fatalf("failure form posts to the order ID instead of the delivery ID:\n%s", body)
			}
		})
	}
}
