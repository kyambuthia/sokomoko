package routes

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"html/template"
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
	directorysvc "github.com/kyambuthia/sokomoko/internal/service/directory"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type stubServiceResourceBookings struct {
	app.BookingService
	listFn                    func(context.Context, int, bool) ([]bookingsvc.ServiceResource, error)
	listForActorFn            func(context.Context, *bookingsvc.Actor, int, bool) ([]bookingsvc.ServiceResource, error)
	requestForResourceFn      func(context.Context, *bookingsvc.Actor, string, int, int64, string, string) (bookingsvc.ServiceBooking, error)
	createFn                  func(context.Context, *bookingsvc.Actor, int, string) (bookingsvc.ServiceResource, error)
	updateFn                  func(context.Context, *bookingsvc.Actor, int, int64, string, bool) (bookingsvc.ServiceResource, error)
	availabilityForResourceFn func(context.Context, string, string, int64) (bookingsvc.Availability, error)
}

func (s *stubServiceResourceBookings) ListResources(ctx context.Context, listingID int, includeInactive bool) ([]bookingsvc.ServiceResource, error) {
	return s.listFn(ctx, listingID, includeInactive)
}

func (s *stubServiceResourceBookings) ListResourcesForActor(ctx context.Context, actor *bookingsvc.Actor, listingID int, includeInactive bool) ([]bookingsvc.ServiceResource, error) {
	if s.listForActorFn != nil {
		return s.listForActorFn(ctx, actor, listingID, includeInactive)
	}
	return s.listFn(ctx, listingID, includeInactive)
}

func (s *stubServiceResourceBookings) RequestForResource(ctx context.Context, actor *bookingsvc.Actor, listingSlug string, expectedListingVersion int, resourceID int64, localStart, idempotencyKey string) (bookingsvc.ServiceBooking, error) {
	return s.requestForResourceFn(ctx, actor, listingSlug, expectedListingVersion, resourceID, localStart, idempotencyKey)
}

func (s *stubServiceResourceBookings) CreateResource(ctx context.Context, actor *bookingsvc.Actor, listingID int, name string) (bookingsvc.ServiceResource, error) {
	return s.createFn(ctx, actor, listingID, name)
}

func (s *stubServiceResourceBookings) UpdateResource(ctx context.Context, actor *bookingsvc.Actor, listingID int, resourceID int64, name string, active bool) (bookingsvc.ServiceResource, error) {
	return s.updateFn(ctx, actor, listingID, resourceID, name, active)
}

func (s *stubServiceResourceBookings) AvailabilityForResource(ctx context.Context, listingSlug, localDate string, resourceID int64) (bookingsvc.Availability, error) {
	return s.availabilityForResourceFn(ctx, listingSlug, localDate, resourceID)
}

type stubServiceResourceDirectory struct {
	app.DirectoryService
	publicFn func(context.Context, string) (*directorysvc.ServiceListing, error)
	editFn   func(context.Context, *directorysvc.Actor, int) (*directorysvc.ServiceListing, error)
}

type stubServiceResourceAuth struct {
	app.AuthService
}

func (s *stubServiceResourceAuth) CSRFToken(*http.Request) string { return "csrf-test" }

func (s *stubServiceResourceDirectory) Public(ctx context.Context, slug string) (*directorysvc.ServiceListing, error) {
	return s.publicFn(ctx, slug)
}

func (s *stubServiceResourceDirectory) Edit(ctx context.Context, actor *directorysvc.Actor, id int) (*directorysvc.ServiceListing, error) {
	return s.editFn(ctx, actor, id)
}

func serviceResourceTestTemplates(t *testing.T) *ui.Templates {
	t.Helper()
	templates, err := ui.ParseTemplatesWithDemo(false)
	if err != nil {
		t.Fatal(err)
	}
	return templates
}

func serviceResourceTestUser(r *http.Request, role string) *http.Request {
	return r.WithContext(auth.WithUser(r.Context(), &auth.User{ID: 5, Role: role}))
}

func serviceResourceTestListing() *directorysvc.ServiceListing {
	return &directorysvc.ServiceListing{
		ID: 7, Slug: "haircut", Title: "Haircut", PartnerName: "Salon",
		DurationMinutes: 30, PriceMode: "fixed", PriceCents: 50000, Currency: "KES",
		PublicArea: "Westlands", DeliveryMode: "premises", State: "published",
		Timezone: "Africa/Nairobi", Version: 2,
		WeeklyHours: []directorysvc.ServiceWeeklyHour{{Weekday: 1, OpensAt: "09:00", ClosesAt: "17:00"}},
	}
}

func decodeFlash(t *testing.T, rec *httptest.ResponseRecorder) Flash {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name != flashCookieName || cookie.Value == "" {
			continue
		}
		raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
		if err != nil {
			t.Fatal(err)
		}
		var flash Flash
		if err := json.Unmarshal(raw, &flash); err != nil {
			t.Fatal(err)
		}
		return flash
	}
	t.Fatal("flash cookie not set")
	return Flash{}
}

func TestServiceDetailLoadsActiveResources(t *testing.T) {
	var gotListingID int
	var gotIncludeInactive bool
	bookings := &stubServiceResourceBookings{
		listFn: func(_ context.Context, listingID int, includeInactive bool) ([]bookingsvc.ServiceResource, error) {
			gotListingID, gotIncludeInactive = listingID, includeInactive
			return []bookingsvc.ServiceResource{{ID: 1, Name: "Chair 1", Active: true}, {ID: 2, Name: "Chair 2", Active: true}}, nil
		},
	}
	listing := serviceResourceTestListing()
	a := &app.App{
		Directory: &stubServiceResourceDirectory{publicFn: func(context.Context, string) (*directorysvc.ServiceListing, error) {
			return listing, nil
		}},
		Bookings:  bookings,
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodGet, "/services/haircut", nil), domain.RoleUser)
	req.SetPathValue("slug", "haircut")
	rec := httptest.NewRecorder()
	ServiceDetail(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if gotListingID != 7 || gotIncludeInactive {
		t.Fatalf("ListResources(%d, %v); want (7, false)", gotListingID, gotIncludeInactive)
	}
	body := rec.Body.String()
	for _, want := range []string{`name="resource_id"`, `value="1"`, `Chair 1`, `value="2"`, `Chair 2`} {
		if !strings.Contains(body, want) {
			t.Fatalf("service detail missing %q:\n%s", want, body)
		}
	}
}

func TestServiceDetailHidesResourcePickerForOneResource(t *testing.T) {
	bookings := &stubServiceResourceBookings{
		listFn: func(context.Context, int, bool) ([]bookingsvc.ServiceResource, error) {
			return []bookingsvc.ServiceResource{{ID: 1, Name: "Chair 1", Active: true}}, nil
		},
	}
	a := &app.App{
		Directory: &stubServiceResourceDirectory{publicFn: func(context.Context, string) (*directorysvc.ServiceListing, error) {
			return serviceResourceTestListing(), nil
		}},
		Bookings:  bookings,
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodGet, "/services/haircut", nil), domain.RoleUser)
	req.SetPathValue("slug", "haircut")
	rec := httptest.NewRecorder()
	ServiceDetail(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `name="resource_id"`) {
		t.Fatalf("single-resource service should not render a resource picker:\n%s", rec.Body.String())
	}
}

func TestServiceBookingRequestUsesSelectedResource(t *testing.T) {
	var gotResourceID int64
	var gotVersion int
	var gotSlug, gotStart, gotKey string
	bookings := &stubServiceResourceBookings{
		requestForResourceFn: func(_ context.Context, actor *bookingsvc.Actor, listingSlug string, version int, resourceID int64, localStart, idempotencyKey string) (bookingsvc.ServiceBooking, error) {
			if actor.ID != 5 || actor.Role != domain.RoleUser {
				t.Fatalf("actor = %+v", actor)
			}
			gotSlug, gotVersion, gotResourceID, gotStart, gotKey = listingSlug, version, resourceID, localStart, idempotencyKey
			return bookingsvc.ServiceBooking{ID: 11}, nil
		},
	}
	a := &app.App{Bookings: bookings}
	form := url.Values{
		"listing_version": {"3"},
		"starts_at_local": {"2026-12-06T09:00"},
		"idempotency_key": {"0123456789abcdef"},
		"resource_id":     {"42"},
	}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodPost, "/services/haircut/bookings", strings.NewReader(form.Encode())), domain.RoleUser)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("slug", "haircut")
	rec := httptest.NewRecorder()
	ServiceBookingRequest(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/services/haircut" {
		t.Fatalf("redirect = %d %q; want 302 /services/haircut", rec.Code, rec.Header().Get("Location"))
	}
	if gotSlug != "haircut" || gotVersion != 3 || gotResourceID != 42 || gotStart != "2026-12-06T09:00" || gotKey != "0123456789abcdef" {
		t.Fatalf("RequestForResource args = %q %d %d %q %q", gotSlug, gotVersion, gotResourceID, gotStart, gotKey)
	}
	if flash := decodeFlash(t, rec); flash.Kind != "success" || !strings.Contains(flash.Message, "#11") {
		t.Fatalf("flash = %+v", flash)
	}
}

func TestServiceBookingRequestRejectsInvalidResource(t *testing.T) {
	called := false
	bookings := &stubServiceResourceBookings{
		requestForResourceFn: func(context.Context, *bookingsvc.Actor, string, int, int64, string, string) (bookingsvc.ServiceBooking, error) {
			called = true
			return bookingsvc.ServiceBooking{}, nil
		},
	}
	a := &app.App{Bookings: bookings}
	form := url.Values{
		"listing_version": {"3"},
		"starts_at_local": {"2026-12-06T09:00"},
		"idempotency_key": {"0123456789abcdef"},
		"resource_id":     {"nope"},
	}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodPost, "/services/haircut/bookings", strings.NewReader(form.Encode())), domain.RoleUser)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("slug", "haircut")
	rec := httptest.NewRecorder()
	ServiceBookingRequest(a).ServeHTTP(rec, req)

	if called {
		t.Fatal("RequestForResource called for an invalid resource id")
	}
	if flash := decodeFlash(t, rec); flash.Kind != "danger" {
		t.Fatalf("flash = %+v; want danger", flash)
	}
}

func TestPartnerServiceEditLoadsAllResources(t *testing.T) {
	var gotIncludeInactive bool
	var gotActor *bookingsvc.Actor
	bookings := &stubServiceResourceBookings{
		listForActorFn: func(_ context.Context, actor *bookingsvc.Actor, listingID int, includeInactive bool) ([]bookingsvc.ServiceResource, error) {
			if listingID != 7 {
				t.Fatalf("listing id = %d; want 7", listingID)
			}
			gotActor = actor
			gotIncludeInactive = includeInactive
			return []bookingsvc.ServiceResource{
				{ID: 12, Name: "Chair 1", Active: true},
				{ID: 13, Name: "Retired chair", Active: false},
			}, nil
		},
	}
	a := &app.App{
		Directory: &stubServiceResourceDirectory{editFn: func(context.Context, *directorysvc.Actor, int) (*directorysvc.ServiceListing, error) {
			return serviceResourceTestListing(), nil
		}},
		Bookings:  bookings,
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodGet, "/services/7/edit", nil), domain.RolePartner)
	req.SetPathValue("id", "7")
	rec := httptest.NewRecorder()
	PartnerServiceEdit(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if !gotIncludeInactive {
		t.Fatal("ListResources did not request inactive resources")
	}
	if gotActor == nil || gotActor.ID != 5 || gotActor.Role != domain.RolePartner {
		t.Fatalf("ListResourcesForActor actor = %+v; want partner 5", gotActor)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Bookable resources", "Chair 1", "Retired chair",
		`action="/partner/services/7/resources/12"`,
		`action="/partner/services/7/resources"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("partner service edit missing %q:\n%s", want, body)
		}
	}
}

func TestPartnerServiceEditDoesNotLoadForeignResources(t *testing.T) {
	bookings := &stubServiceResourceBookings{
		listForActorFn: func(context.Context, *bookingsvc.Actor, int, bool) ([]bookingsvc.ServiceResource, error) {
			return nil, directorysvc.ErrServiceNotFound
		},
	}
	a := &app.App{
		Directory: &stubServiceResourceDirectory{editFn: func(context.Context, *directorysvc.Actor, int) (*directorysvc.ServiceListing, error) {
			return serviceResourceTestListing(), nil
		}},
		Bookings:  bookings,
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodGet, "/services/7/edit", nil), domain.RolePartner)
	req.SetPathValue("id", "7")
	rec := httptest.NewRecorder()
	PartnerServiceEdit(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d; want 404: %s", rec.Code, rec.Body.String())
	}
}

func TestPartnerServiceResourceCreate(t *testing.T) {
	var gotListingID int
	var gotName string
	bookings := &stubServiceResourceBookings{
		createFn: func(_ context.Context, actor *bookingsvc.Actor, listingID int, name string) (bookingsvc.ServiceResource, error) {
			if actor.ID != 5 || actor.Role != domain.RolePartner {
				t.Fatalf("actor = %+v", actor)
			}
			gotListingID, gotName = listingID, name
			return bookingsvc.ServiceResource{ID: 12, Name: name, Active: true}, nil
		},
	}
	a := &app.App{Bookings: bookings}
	form := url.Values{"name": {"Chair 2"}}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodPost, "/partner/services/7/resources", strings.NewReader(form.Encode())), domain.RolePartner)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", "7")
	rec := httptest.NewRecorder()
	PartnerServiceResourceCreate(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/services/7/edit" {
		t.Fatalf("redirect = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if gotListingID != 7 || gotName != "Chair 2" {
		t.Fatalf("CreateResource args = %d %q", gotListingID, gotName)
	}
	if flash := decodeFlash(t, rec); flash.Kind != "success" || !strings.Contains(flash.Message, "Chair 2") {
		t.Fatalf("flash = %+v", flash)
	}
}

func TestPartnerServiceEditRendersFlashNotice(t *testing.T) {
	a := &app.App{
		Directory: &stubServiceResourceDirectory{editFn: func(context.Context, *directorysvc.Actor, int) (*directorysvc.ServiceListing, error) {
			return serviceResourceTestListing(), nil
		}},
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodGet, "/services/7/edit", nil), domain.RolePartner)
	req.SetPathValue("id", "7")
	flashRec := httptest.NewRecorder()
	setFlash(flashRec, "danger", "A resource with that name already exists.", false)
	cookies := flashRec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("flash cookie not set")
	}
	req.AddCookie(cookies[0])
	rec := httptest.NewRecorder()
	PartnerServiceEdit(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `class="notice notice-error"`) || !strings.Contains(body, "A resource with that name already exists.") {
		t.Fatalf("partner service edit missing flash notice:\n%s", body)
	}
}

func TestPartnerServiceResourceCreateReportsDuplicateName(t *testing.T) {
	bookings := &stubServiceResourceBookings{
		createFn: func(context.Context, *bookingsvc.Actor, int, string) (bookingsvc.ServiceResource, error) {
			return bookingsvc.ServiceResource{}, bookingsvc.ErrDuplicateResource
		},
	}
	a := &app.App{Bookings: bookings}
	form := url.Values{"name": {"Chair 2"}}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodPost, "/partner/services/7/resources", strings.NewReader(form.Encode())), domain.RolePartner)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", "7")
	rec := httptest.NewRecorder()
	PartnerServiceResourceCreate(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/services/7/edit" {
		t.Fatalf("redirect = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if flash := decodeFlash(t, rec); flash.Kind != "danger" || flash.Message != "A resource with that name already exists." {
		t.Fatalf("flash = %+v; want duplicate-name danger flash", flash)
	}
}

func TestPartnerServiceResourceUpdateTogglesActive(t *testing.T) {
	var gotResourceID int64
	var gotName string
	var gotActive bool
	bookings := &stubServiceResourceBookings{
		updateFn: func(_ context.Context, actor *bookingsvc.Actor, listingID int, resourceID int64, name string, active bool) (bookingsvc.ServiceResource, error) {
			gotResourceID, gotName, gotActive = resourceID, name, active
			return bookingsvc.ServiceResource{ID: resourceID, Name: name, Active: active}, nil
		},
	}
	a := &app.App{Bookings: bookings}
	form := url.Values{"name": {"Chair 2"}, "active": {"true"}, "action": {"deactivate"}}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodPost, "/partner/services/7/resources/12", strings.NewReader(form.Encode())), domain.RolePartner)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", "7")
	req.SetPathValue("resourceID", "12")
	rec := httptest.NewRecorder()
	PartnerServiceResourceUpdate(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/services/7/edit" {
		t.Fatalf("redirect = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if gotResourceID != 12 || gotName != "Chair 2" || gotActive {
		t.Fatalf("UpdateResource args = %d %q %v", gotResourceID, gotName, gotActive)
	}
	if flash := decodeFlash(t, rec); flash.Kind != "success" {
		t.Fatalf("flash = %+v", flash)
	}
}

func TestPartnerServiceResourceUpdateExplainsLastActiveResource(t *testing.T) {
	bookings := &stubServiceResourceBookings{
		updateFn: func(context.Context, *bookingsvc.Actor, int, int64, string, bool) (bookingsvc.ServiceResource, error) {
			return bookingsvc.ServiceResource{}, bookingsvc.ErrLastActiveResource
		},
	}
	a := &app.App{Bookings: bookings}
	form := url.Values{"name": {"Chair 1"}, "active": {"true"}, "action": {"deactivate"}}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodPost, "/partner/services/7/resources/12", strings.NewReader(form.Encode())), domain.RolePartner)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", "7")
	req.SetPathValue("resourceID", "12")
	rec := httptest.NewRecorder()
	PartnerServiceResourceUpdate(a).ServeHTTP(rec, req)

	if flash := decodeFlash(t, rec); flash.Kind != "danger" || !strings.Contains(flash.Message, "last active") {
		t.Fatalf("flash = %+v; want clear last-active error", flash)
	}
}

func TestPartnerServiceResourceUpdateRejectsForeignListing(t *testing.T) {
	updateCalled := false
	bookings := &stubServiceResourceBookings{
		listForActorFn: func(context.Context, *bookingsvc.Actor, int, bool) ([]bookingsvc.ServiceResource, error) {
			return nil, directorysvc.ErrServiceNotFound
		},
		updateFn: func(context.Context, *bookingsvc.Actor, int, int64, string, bool) (bookingsvc.ServiceResource, error) {
			updateCalled = true
			return bookingsvc.ServiceResource{}, nil
		},
	}
	a := &app.App{Bookings: bookings}
	form := url.Values{"name": {"Chair 1"}}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodPost, "/partner/services/7/resources/12", strings.NewReader(form.Encode())), domain.RolePartner)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", "7")
	req.SetPathValue("resourceID", "12")
	rec := httptest.NewRecorder()
	PartnerServiceResourceUpdate(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d; want 404: %s", rec.Code, rec.Body.String())
	}
	if updateCalled {
		t.Fatal("UpdateResource called for a foreign listing")
	}
}

func TestPartnerServiceResourceUpdateReportsDuplicateName(t *testing.T) {
	bookings := &stubServiceResourceBookings{
		updateFn: func(context.Context, *bookingsvc.Actor, int, int64, string, bool) (bookingsvc.ServiceResource, error) {
			return bookingsvc.ServiceResource{}, bookingsvc.ErrDuplicateResource
		},
	}
	a := &app.App{Bookings: bookings}
	form := url.Values{"name": {"Chair 2"}, "active": {"true"}, "action": {"save"}}
	req := serviceResourceTestUser(httptest.NewRequest(http.MethodPost, "/partner/services/7/resources/12", strings.NewReader(form.Encode())), domain.RolePartner)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", "7")
	req.SetPathValue("resourceID", "12")
	rec := httptest.NewRecorder()
	PartnerServiceResourceUpdate(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/services/7/edit" {
		t.Fatalf("redirect = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if flash := decodeFlash(t, rec); flash.Kind != "danger" || flash.Message != "A resource with that name already exists." {
		t.Fatalf("flash = %+v; want duplicate-name danger flash", flash)
	}
}

func TestServiceAvailabilityForwardsResource(t *testing.T) {
	var gotSlug, gotDate string
	var gotResourceID int64
	bookings := &stubServiceResourceBookings{
		availabilityForResourceFn: func(_ context.Context, slug, date string, resourceID int64) (bookingsvc.Availability, error) {
			gotSlug, gotDate, gotResourceID = slug, date, resourceID
			return bookingsvc.Availability{
				ServiceSlug: slug, Date: date, ListingVersion: 2, Timezone: "Africa/Nairobi", DurationMinutes: 30,
				Slots: []bookingsvc.AvailabilitySlot{{LocalStart: "2026-12-06T09:00", StartsAt: time.Date(2026, 12, 6, 6, 0, 0, 0, time.UTC), EndsAt: time.Date(2026, 12, 6, 6, 30, 0, 0, time.UTC)}},
			}, nil
		},
	}
	a := &app.App{Bookings: bookings}
	req := httptest.NewRequest(http.MethodGet, "/services/haircut/availability?date=2026-12-06&resource_id=42", nil)
	req.SetPathValue("slug", "haircut")
	rec := httptest.NewRecorder()
	ServiceAvailability(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if gotSlug != "haircut" || gotDate != "2026-12-06" || gotResourceID != 42 {
		t.Fatalf("AvailabilityForResource args = %q %q %d", gotSlug, gotDate, gotResourceID)
	}
	var payload struct {
		Slots []serviceAvailabilitySlot `json:"slots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Slots) != 1 || payload.Slots[0].LocalStart != "2026-12-06T09:00" {
		t.Fatalf("slots = %+v", payload.Slots)
	}
}

func TestServiceAvailabilityRejectsInvalidResource(t *testing.T) {
	called := false
	bookings := &stubServiceResourceBookings{
		availabilityForResourceFn: func(context.Context, string, string, int64) (bookingsvc.Availability, error) {
			called = true
			return bookingsvc.Availability{}, nil
		},
	}
	a := &app.App{Bookings: bookings}
	req := httptest.NewRequest(http.MethodGet, "/services/haircut/availability?date=2026-12-06&resource_id=-1", nil)
	req.SetPathValue("slug", "haircut")
	rec := httptest.NewRecorder()
	ServiceAvailability(a).ServeHTTP(rec, req)

	if called {
		t.Fatal("AvailabilityForResource called for an invalid resource id")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d; want 400", rec.Code)
	}
}

func TestBookingViewsShowResourceName(t *testing.T) {
	templates := serviceResourceTestTemplates(t)
	booking := bookingsvc.ServiceBooking{
		ID: 1, ServiceTitle: "Haircut", ResourceName: "Chair 2", Timezone: "Africa/Nairobi",
		StartsAt: time.Now().Add(time.Hour), Status: "requested", Currency: "KES",
	}
	for _, tc := range []struct {
		name string
		tmpl *template.Template
		data any
	}{
		{
			name: "customer",
			tmpl: templates.AccountBookings,
			data: AccountServiceBookingsPage{
				Bookings: []AccountBookingView{{Booking: booking, StatusLabel: "Requested", LocalStart: "Mon 6 Dec 2026, 09:00"}},
				Pager:    Pager{Pages: 1},
			},
		},
		{
			name: "partner",
			tmpl: templates.PartnerBookings,
			data: serviceBookingsPage{
				Bookings: []serviceBookingCard{{Booking: booking, StatusLabel: "Requested", LocalStart: "Mon 6 Dec 2026, 09:00"}},
				Pager:    Pager{Pages: 1},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			if err := tc.tmpl.ExecuteTemplate(&body, "main-area", tc.data); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(body.String(), "Resource: Chair 2") {
				t.Fatalf("booking view missing resource name:\n%s", body.String())
			}
		})
	}
}
