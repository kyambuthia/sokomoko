package routes

import (
	"bytes"
	"strings"
	"testing"
	"time"

	bookingsvc "github.com/kyambuthia/sokomoko/internal/service/booking"
)

func TestPartnerBookingsRendersNoShowWhenStartWindowPassed(t *testing.T) {
	now := time.Now()
	card := serviceBookingCardFor(bookingsvc.ServiceBooking{
		ID:           42,
		ServiceTitle: "Haircut",
		Timezone:     "UTC",
		StartsAt:     now.Add(-2 * time.Hour),
		EndsAt:       now.Add(-time.Hour),
		Status:       "confirmed",
		Currency:     "KES",
	})
	if card.CanStart || !card.CanMarkNoShow {
		t.Fatalf("card flags = CanStart %v CanMarkNoShow %v; want false, true", card.CanStart, card.CanMarkNoShow)
	}

	var body bytes.Buffer
	if err := serviceResourceTestTemplates(t).PartnerBookings.ExecuteTemplate(&body, "main-area", serviceBookingsPage{
		CSRFToken: "csrf-test",
		Bookings:  []serviceBookingCard{card},
		Pager:     Pager{Pages: 1},
	}); err != nil {
		t.Fatal(err)
	}
	out := body.String()
	if !strings.Contains(out, `value="no_show"`) {
		t.Fatalf("confirmed booking past its start window missing no-show form:\n%s", out)
	}
	if strings.Contains(out, "The appointment is scheduled for a later time.") {
		t.Fatalf("confirmed booking past its start window rendered later-time message:\n%s", out)
	}
}
