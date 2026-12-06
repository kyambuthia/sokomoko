package routes

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	bookingsvc "github.com/kyambuthia/sokomoko/internal/service/booking"
)

type accountBookingCancelStub struct {
	app.BookingService
	cancelFn func(context.Context, *bookingsvc.Actor, int, int64) error
}

func (s *accountBookingCancelStub) Cancel(ctx context.Context, actor *bookingsvc.Actor, id int, version int64) error {
	if s.cancelFn != nil {
		return s.cancelFn(ctx, actor, id, version)
	}
	return nil
}

func accountBookingCancelRequest(target, next string, version string) *http.Request {
	form := url.Values{"version": {version}, "next": {next}}
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", "7")
	return req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 5, Role: domain.RoleUser}))
}

func TestAccountBookingCancelRedirectsToSafeNext(t *testing.T) {
	for _, tc := range []struct {
		name string
		next string
		want string
	}{
		{name: "appointments", next: "/account/service-bookings", want: "/account/service-bookings"},
		{name: "account", next: "/account", want: "/account"},
		{name: "unsafe", next: "https://evil.example/steal", want: "/account/service-bookings"},
		{name: "protocol relative", next: "//evil.example/steal", want: "/account/service-bookings"},
		{name: "missing", next: "", want: "/account/service-bookings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &app.App{Bookings: &accountBookingCancelStub{}}
			rec := httptest.NewRecorder()
			AccountBookingCancel(a).ServeHTTP(rec, accountBookingCancelRequest("/account/bookings/7/cancel", tc.next, "2"))
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != tc.want {
				t.Fatalf("redirect = %d %q; want 302 %q", rec.Code, rec.Header().Get("Location"), tc.want)
			}
		})
	}
}

func TestAccountBookingCancelUsesNextOnRetryErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		err     error
	}{
		{name: "invalid version", version: "0"},
		{name: "version conflict", version: "2", err: bookingsvc.ErrVersionConflict},
		{name: "invalid state", version: "2", err: bookingsvc.ErrInvalidState},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &app.App{Bookings: &accountBookingCancelStub{
				cancelFn: func(context.Context, *bookingsvc.Actor, int, int64) error {
					return tc.err
				},
			}}
			rec := httptest.NewRecorder()
			AccountBookingCancel(a).ServeHTTP(rec, accountBookingCancelRequest(
				"/account/bookings/7/cancel", "/account/service-bookings", tc.version,
			))
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account/service-bookings" {
				t.Fatalf("redirect = %d %q; want 302 /account/service-bookings",
					rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}

func TestAccountServiceBookingCancelFormPostsNext(t *testing.T) {
	booking := bookingsvc.ServiceBooking{
		ID: 7, ServiceTitle: "Haircut", Timezone: "Africa/Nairobi",
		StartsAt: time.Now().Add(time.Hour), Status: "requested", Version: 2,
	}
	var body bytes.Buffer
	if err := serviceResourceTestTemplates(t).AccountBookings.ExecuteTemplate(&body, "main-area", AccountServiceBookingsPage{
		CSRFToken: "csrf-test",
		Bookings: []AccountBookingView{{
			Booking: booking, StatusLabel: "Requested", LocalStart: "Mon 6 Dec 2026, 09:00", CanCancel: true,
		}},
		Pager: Pager{Pages: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body.String(), `<input type="hidden" name="next" value="/account/service-bookings">`) {
		t.Fatalf("cancel form missing service-bookings next target:\n%s", body.String())
	}
}
