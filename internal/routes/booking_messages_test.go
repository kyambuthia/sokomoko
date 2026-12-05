package routes

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	bookingsvc "github.com/kyambuthia/sokomoko/internal/service/booking"
	messagingSvc "github.com/kyambuthia/sokomoko/internal/service/messaging"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type stubBookingMessages struct {
	app.MessagingService
	contactsFn func(context.Context, *messagingSvc.Actor, messagingSvc.ChatTarget) ([]messagingSvc.ChatContact, error)
	inboxFn    func(context.Context, *messagingSvc.Actor, int) (messagingSvc.ChatInbox, error)
}

func (s *stubBookingMessages) Contacts(ctx context.Context, actor *messagingSvc.Actor, target messagingSvc.ChatTarget) ([]messagingSvc.ChatContact, error) {
	if s.contactsFn == nil {
		return nil, nil
	}
	return s.contactsFn(ctx, actor, target)
}

func (s *stubBookingMessages) Inbox(ctx context.Context, actor *messagingSvc.Actor, before int) (messagingSvc.ChatInbox, error) {
	if s.inboxFn == nil {
		return messagingSvc.ChatInbox{}, nil
	}
	return s.inboxFn(ctx, actor, before)
}

type stubBookingMessagesAuth struct {
	app.AuthService
}

func (s *stubBookingMessagesAuth) CSRFToken(*http.Request) string { return "csrf-test" }

func bookingMessagesTemplates(t *testing.T) *ui.Templates {
	t.Helper()
	templates, err := ui.ParseTemplatesWithDemo(false)
	if err != nil {
		t.Fatal(err)
	}
	return templates
}

func bookingMessagesRequest(method, target string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	return req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 5, Username: "buyer", Role: domain.RoleUser}))
}

func TestMessageTargetParsesServiceBookingID(t *testing.T) {
	target, err := messageTarget(url.Values{"service_booking_id": {"42"}})
	if err != nil {
		t.Fatal(err)
	}
	if target.ServiceBookingID != 42 {
		t.Fatalf("ServiceBookingID = %d; want 42", target.ServiceBookingID)
	}
	for _, raw := range []string{"-1", "not-a-number", "9223372036854775808"} {
		if _, err := messageTarget(url.Values{"service_booking_id": {raw}}); !errors.Is(err, messagingSvc.ErrChatInvalid) {
			t.Fatalf("service_booking_id=%q error = %v; want ErrChatInvalid", raw, err)
		}
	}
}

func TestMessagesPageUsesServiceBookingTarget(t *testing.T) {
	var got messagingSvc.ChatTarget
	contactsCalled := false
	messaging := &stubBookingMessages{contactsFn: func(_ context.Context, actor *messagingSvc.Actor, target messagingSvc.ChatTarget) ([]messagingSvc.ChatContact, error) {
		contactsCalled = true
		got = target
		if actor == nil || actor.ID != 5 || actor.Role != domain.RoleUser {
			t.Fatalf("actor = %+v", actor)
		}
		return []messagingSvc.ChatContact{{
			Target:  messagingSvc.ChatTarget{ServiceBookingID: 42},
			Name:    "Salon",
			Context: "Appointment #42 · Haircut",
			Request: true,
		}}, nil
	}}
	a := &app.App{Messaging: messaging, Auth: &stubBookingMessagesAuth{}, Templates: bookingMessagesTemplates(t)}
	rec := httptest.NewRecorder()

	messageInbox(a, "storefront").ServeHTTP(rec, bookingMessagesRequest(http.MethodGet, "/messages?service_booking_id=42"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if !contactsCalled {
		t.Fatal("Contacts was not called for a service booking target")
	}
	if got.ServiceBookingID != 42 {
		t.Fatalf("target = %+v; want service_booking_id 42", got)
	}
	body := rec.Body.String()
	for _, want := range []string{`name="service_booking_id"`, `value="42"`, "Salon", "Open encrypted conversation"} {
		if !strings.Contains(body, want) {
			t.Fatalf("messages page missing %q:\n%s", want, body)
		}
	}
}

func TestMessagesPageRejectsInvalidServiceBookingID(t *testing.T) {
	contactsCalled := false
	messaging := &stubBookingMessages{contactsFn: func(context.Context, *messagingSvc.Actor, messagingSvc.ChatTarget) ([]messagingSvc.ChatContact, error) {
		contactsCalled = true
		return nil, nil
	}}
	a := &app.App{Messaging: messaging, Auth: &stubBookingMessagesAuth{}, Templates: bookingMessagesTemplates(t)}
	rec := httptest.NewRecorder()

	messageInbox(a, "storefront").ServeHTTP(rec, bookingMessagesRequest(http.MethodGet, "/messages?service_booking_id=-2"))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d; want 400: %s", rec.Code, rec.Body.String())
	}
	if contactsCalled {
		t.Fatal("Contacts called for an invalid service booking id")
	}
}

func TestBookingViewsShowMessageLinks(t *testing.T) {
	templates := bookingMessagesTemplates(t)
	booking := bookingsvc.ServiceBooking{
		ID: 42, ServiceTitle: "Haircut", Timezone: "Africa/Nairobi", Status: "confirmed",
		Currency: "KES", PriceMode: "fixed", PriceCents: 50000,
	}
	customer := AccountBookingView{Booking: booking, StatusLabel: "Confirmed", LocalStart: "Mon 6 Dec 2026, 09:00"}
	partner := serviceBookingCard{Booking: booking, StatusLabel: "Confirmed", LocalStart: "Mon 6 Dec 2026, 09:00"}
	for _, tc := range []struct {
		name string
		tmpl *template.Template
		data any
		want string
	}{
		{
			name: "account",
			tmpl: templates.Account,
			data: AccountPageData{
				Bookings: []AccountBookingView{customer}, Viewer: Viewer{Role: domain.RoleUser}, Pager: Pager{Pages: 1},
			},
			want: `href="/messages?service_booking_id=42">Message provider</a>`,
		},
		{
			name: "account bookings",
			tmpl: templates.AccountBookings,
			data: AccountServiceBookingsPage{
				Bookings: []AccountBookingView{customer}, Viewer: Viewer{Role: domain.RoleUser}, Pager: Pager{Pages: 1},
			},
			want: `href="/messages?service_booking_id=42">Message provider</a>`,
		},
		{
			name: "partner bookings",
			tmpl: templates.PartnerBookings,
			data: serviceBookingsPage{
				Bookings: []serviceBookingCard{partner}, Pager: Pager{Pages: 1},
			},
			want: `href="/messages?service_booking_id=42">Message customer</a>`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			if err := tc.tmpl.ExecuteTemplate(&body, "main-area", tc.data); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(body.String(), tc.want) {
				t.Fatalf("booking view missing %q:\n%s", tc.want, body.String())
			}
		})
	}
}
