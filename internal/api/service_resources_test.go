package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	bookingsvc "github.com/kyambuthia/sokomoko/internal/service/booking"
	directorysvc "github.com/kyambuthia/sokomoko/internal/service/directory"
)

type stubServiceResourceBookingService struct {
	app.BookingService
	availabilityForResourceFn func(context.Context, string, string, int64) (bookingsvc.Availability, error)
	requestForResourceFn      func(context.Context, *bookingsvc.Actor, string, int, int64, string, string) (bookingsvc.ServiceBooking, error)
	listResourcesFn           func(context.Context, int, bool) ([]bookingsvc.ServiceResource, error)
	listResourcesForActorFn   func(context.Context, *bookingsvc.Actor, int, bool) ([]bookingsvc.ServiceResource, error)
	createResourceFn          func(context.Context, *bookingsvc.Actor, int, string) (bookingsvc.ServiceResource, error)
	updateResourceFn          func(context.Context, *bookingsvc.Actor, int, int64, string, bool) (bookingsvc.ServiceResource, error)
}

func (s *stubServiceResourceBookingService) AvailabilityForResource(ctx context.Context, slug, date string, resourceID int64) (bookingsvc.Availability, error) {
	return s.availabilityForResourceFn(ctx, slug, date, resourceID)
}

func (s *stubServiceResourceBookingService) RequestForResource(ctx context.Context, actor *bookingsvc.Actor, slug string, version int, resourceID int64, startsAt, idempotencyKey string) (bookingsvc.ServiceBooking, error) {
	return s.requestForResourceFn(ctx, actor, slug, version, resourceID, startsAt, idempotencyKey)
}

func (s *stubServiceResourceBookingService) ListResources(ctx context.Context, listingID int, includeInactive bool) ([]bookingsvc.ServiceResource, error) {
	return s.listResourcesFn(ctx, listingID, includeInactive)
}

func (s *stubServiceResourceBookingService) ListResourcesForActor(ctx context.Context, actor *bookingsvc.Actor, listingID int, includeInactive bool) ([]bookingsvc.ServiceResource, error) {
	if s.listResourcesForActorFn != nil {
		return s.listResourcesForActorFn(ctx, actor, listingID, includeInactive)
	}
	return s.listResourcesFn(ctx, listingID, includeInactive)
}

func (s *stubServiceResourceBookingService) CreateResource(ctx context.Context, actor *bookingsvc.Actor, listingID int, name string) (bookingsvc.ServiceResource, error) {
	return s.createResourceFn(ctx, actor, listingID, name)
}

func (s *stubServiceResourceBookingService) UpdateResource(ctx context.Context, actor *bookingsvc.Actor, listingID int, resourceID int64, name string, active bool) (bookingsvc.ServiceResource, error) {
	return s.updateResourceFn(ctx, actor, listingID, resourceID, name, active)
}

func TestPublicServiceResources(t *testing.T) {
	t.Run("service detail includes active resources", func(t *testing.T) {
		var gotListingID int
		var gotIncludeInactive bool
		h := &Handler{app: app.New(app.Dependencies{
			Directory: &stubDirectoryService{
				publicFn: func(context.Context, string) (*directorysvc.ServiceListing, error) {
					return &directorysvc.ServiceListing{ID: 3, Slug: "tailor", Title: "Tailoring"}, nil
				},
			},
			Bookings: &stubServiceResourceBookingService{
				listResourcesFn: func(_ context.Context, listingID int, includeInactive bool) ([]bookingsvc.ServiceResource, error) {
					gotListingID, gotIncludeInactive = listingID, includeInactive
					return []bookingsvc.ServiceResource{
						{ID: 7, Name: "Chair", Active: true},
						{ID: 8, Name: "Chair 2", Active: true},
					}, nil
				},
			},
		})}

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, apiPrefix+"/services/tailor", nil)
		req.SetPathValue("slug", "tailor")
		h.serviceDetail(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
		}
		data := decodeEnvelope[struct {
			Slug      string `json:"slug"`
			Resources []struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
			} `json:"resources"`
		}](t, rec)
		if data.Slug != "tailor" {
			t.Fatalf("slug = %q; want tailor", data.Slug)
		}
		if gotListingID != 3 || gotIncludeInactive {
			t.Fatalf("ListResources args = listing %d includeInactive %v; want 3 and false", gotListingID, gotIncludeInactive)
		}
		if len(data.Resources) != 2 || data.Resources[0].ID != 7 || data.Resources[0].Name != "Chair" {
			t.Fatalf("resources = %+v; want ids 7 and 8", data.Resources)
		}
	})

	t.Run("availability passes the selected resource", func(t *testing.T) {
		var gotResourceID int64 = -1
		h := &Handler{app: app.New(app.Dependencies{
			Bookings: &stubServiceResourceBookingService{
				availabilityForResourceFn: func(_ context.Context, slug, date string, resourceID int64) (bookingsvc.Availability, error) {
					gotResourceID = resourceID
					return bookingsvc.Availability{
						ServiceSlug: slug, Date: date, Timezone: "Africa/Nairobi",
						Slots: []bookingsvc.AvailabilitySlot{},
					}, nil
				},
			},
		})}

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, apiPrefix+"/services/tailor/availability?date=2026-11-13&resource_id=7", nil)
		req.SetPathValue("slug", "tailor")
		h.serviceAvailability(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
		}
		if gotResourceID != 7 {
			t.Fatalf("resource id = %d; want 7", gotResourceID)
		}

		gotResourceID = -1
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, apiPrefix+"/services/tailor/availability?date=2026-11-13", nil)
		req.SetPathValue("slug", "tailor")
		h.serviceAvailability(rec, req)
		if rec.Code != http.StatusOK || gotResourceID != 0 {
			t.Fatalf("without resource_id: status = %d id = %d; want 200 and 0", rec.Code, gotResourceID)
		}

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, apiPrefix+"/services/tailor/availability?date=2026-11-13&resource_id=nope", nil)
		req.SetPathValue("slug", "tailor")
		h.serviceAvailability(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid resource_id status = %d; want 400", rec.Code)
		}
	})

	t.Run("booking request selects a resource", func(t *testing.T) {
		var gotResourceID int64 = -1
		h := &Handler{app: app.New(app.Dependencies{
			Bookings: &stubServiceResourceBookingService{
				requestForResourceFn: func(_ context.Context, actor *bookingsvc.Actor, slug string, version int, resourceID int64, startsAt, key string) (bookingsvc.ServiceBooking, error) {
					gotResourceID = resourceID
					return bookingsvc.ServiceBooking{
						ID: 99, ServiceListingID: 3, ResourceID: resourceID, ResourceName: "Chair",
						CustomerID: actor.ID, ServiceTitle: "Tailoring",
					}, nil
				},
			},
		})}

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, apiPrefix+"/services/tailor/bookings",
			strings.NewReader(`{"starts_at_local":"2026-11-13T09:00","listing_version":1,"idempotency_key":"request-key-12345","resource_id":7}`))
		req.SetPathValue("slug", "tailor")
		req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 4, Role: domain.RoleUser}))
		h.createServiceBooking(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d; want 201: %s", rec.Code, rec.Body.String())
		}
		if gotResourceID != 7 {
			t.Fatalf("resource id = %d; want 7", gotResourceID)
		}
		data := decodeEnvelope[struct {
			ResourceID   int64  `json:"resource_id"`
			ResourceName string `json:"resource_name"`
		}](t, rec)
		if data.ResourceID != 7 || data.ResourceName != "Chair" {
			t.Fatalf("booking resource = %d %q; want 7 Chair", data.ResourceID, data.ResourceName)
		}
	})
}

func TestPartnerServiceResources(t *testing.T) {
	var gotListIncludeInactive bool
	var gotListActor *bookingsvc.Actor
	var gotCreate struct {
		listingID int
		name      string
	}
	var gotUpdate struct {
		listingID  int
		resourceID int64
		name       string
		active     bool
	}
	updateErr := error(nil)
	h := &Handler{app: app.New(app.Dependencies{
		Bookings: &stubServiceResourceBookingService{
			listResourcesForActorFn: func(_ context.Context, actor *bookingsvc.Actor, listingID int, includeInactive bool) ([]bookingsvc.ServiceResource, error) {
				gotListActor = actor
				gotListIncludeInactive = includeInactive
				return []bookingsvc.ServiceResource{
					{ID: 7, Name: "Chair", Active: true},
					{ID: 8, Name: "Old chair", Active: false},
				}, nil
			},
			createResourceFn: func(_ context.Context, actor *bookingsvc.Actor, listingID int, name string) (bookingsvc.ServiceResource, error) {
				if actor == nil || actor.ID != 11 || actor.Role != domain.RolePartner {
					t.Fatalf("create actor = %+v; want partner 11", actor)
				}
				gotCreate.listingID, gotCreate.name = listingID, name
				return bookingsvc.ServiceResource{ID: 9, Name: name, Active: true}, nil
			},
			updateResourceFn: func(_ context.Context, actor *bookingsvc.Actor, listingID int, resourceID int64, name string, active bool) (bookingsvc.ServiceResource, error) {
				if actor == nil || actor.ID != 11 || actor.Role != domain.RolePartner {
					t.Fatalf("update actor = %+v; want partner 11", actor)
				}
				gotUpdate.listingID, gotUpdate.resourceID, gotUpdate.name, gotUpdate.active = listingID, resourceID, name, active
				if updateErr != nil {
					return bookingsvc.ServiceResource{}, updateErr
				}
				return bookingsvc.ServiceResource{ID: resourceID, Name: name, Active: active}, nil
			},
		},
	})}

	partnerReq := func(method, target, body string) *http.Request {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		return req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 11, Role: domain.RolePartner}))
	}

	rec := httptest.NewRecorder()
	req := partnerReq(http.MethodGet, apiPrefix+"/partner/services/3/resources", "")
	req.SetPathValue("id", "3")
	h.partnerServiceResources(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if !gotListIncludeInactive {
		t.Fatal("partner resource list should include inactive resources")
	}
	if gotListActor == nil || gotListActor.ID != 11 || gotListActor.Role != domain.RolePartner {
		t.Fatalf("list actor = %+v; want partner 11", gotListActor)
	}
	listed := decodeEnvelope[struct {
		Items []struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			Active bool   `json:"active"`
		} `json:"items"`
	}](t, rec)
	if len(listed.Items) != 2 || listed.Items[1].ID != 8 || listed.Items[1].Active {
		t.Fatalf("items = %+v; want two resources with inactive id 8", listed.Items)
	}

	rec = httptest.NewRecorder()
	req = partnerReq(http.MethodPost, apiPrefix+"/partner/services/3/resources", `{"name":"Chair 3"}`)
	req.SetPathValue("id", "3")
	h.partnerServiceResources(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST status = %d; want 201: %s", rec.Code, rec.Body.String())
	}
	if gotCreate.listingID != 3 || gotCreate.name != "Chair 3" {
		t.Fatalf("create args = listing %d name %q; want 3 and Chair 3", gotCreate.listingID, gotCreate.name)
	}

	rec = httptest.NewRecorder()
	req = partnerReq(http.MethodPatch, apiPrefix+"/partner/services/3/resources/7", `{"name":"Senior chair","active":false}`)
	req.SetPathValue("id", "3")
	req.SetPathValue("resourceID", "7")
	h.partnerServiceResource(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if gotUpdate.listingID != 3 || gotUpdate.resourceID != 7 || gotUpdate.name != "Senior chair" || gotUpdate.active {
		t.Fatalf("update args = %+v; want listing 3 resource 7 name Senior chair inactive", gotUpdate)
	}

	updateErr = bookingsvc.ErrLastActiveResource
	rec = httptest.NewRecorder()
	req = partnerReq(http.MethodPatch, apiPrefix+"/partner/services/3/resources/7", `{"name":"Chair","active":false}`)
	req.SetPathValue("id", "3")
	req.SetPathValue("resourceID", "7")
	h.partnerServiceResource(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("last active resource status = %d; want 409: %s", rec.Code, rec.Body.String())
	}
	if errBody := decodeErrEnvelope(t, rec); errBody.Code != "last_active_resource" {
		t.Fatalf("error code = %q; want last_active_resource", errBody.Code)
	}
}

func TestPartnerServiceResourcesHidesForeignListing(t *testing.T) {
	h := &Handler{app: app.New(app.Dependencies{
		Bookings: &stubServiceResourceBookingService{
			listResourcesForActorFn: func(context.Context, *bookingsvc.Actor, int, bool) ([]bookingsvc.ServiceResource, error) {
				return nil, directorysvc.ErrServiceNotFound
			},
		},
	})}
	req := httptest.NewRequest(http.MethodGet, apiPrefix+"/partner/services/3/resources", nil)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 11, Role: domain.RolePartner}))
	req.SetPathValue("id", "3")
	rec := httptest.NewRecorder()
	h.partnerServiceResources(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d; want 404: %s", rec.Code, rec.Body.String())
	}
	if errBody := decodeErrEnvelope(t, rec); errBody.Code != "resource_not_found" {
		t.Fatalf("error code = %q; want resource_not_found", errBody.Code)
	}
}

func TestPartnerServiceResourcePatchRejectsForeignListing(t *testing.T) {
	updateCalled := false
	h := &Handler{app: app.New(app.Dependencies{
		Bookings: &stubServiceResourceBookingService{
			listResourcesForActorFn: func(context.Context, *bookingsvc.Actor, int, bool) ([]bookingsvc.ServiceResource, error) {
				return nil, directorysvc.ErrServiceNotFound
			},
			updateResourceFn: func(context.Context, *bookingsvc.Actor, int, int64, string, bool) (bookingsvc.ServiceResource, error) {
				updateCalled = true
				return bookingsvc.ServiceResource{}, nil
			},
		},
	})}
	req := httptest.NewRequest(http.MethodPatch, apiPrefix+"/partner/services/3/resources/7", strings.NewReader(`{"name":"Chair"}`))
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 11, Role: domain.RolePartner}))
	req.SetPathValue("id", "3")
	req.SetPathValue("resourceID", "7")
	rec := httptest.NewRecorder()
	h.partnerServiceResource(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d; want 404: %s", rec.Code, rec.Body.String())
	}
	if updateCalled {
		t.Fatal("UpdateResource called for a foreign listing")
	}
}

func TestPartnerServiceResourceDuplicateNameConflict(t *testing.T) {
	h := &Handler{app: app.New(app.Dependencies{
		Bookings: &stubServiceResourceBookingService{
			createResourceFn: func(context.Context, *bookingsvc.Actor, int, string) (bookingsvc.ServiceResource, error) {
				return bookingsvc.ServiceResource{}, bookingsvc.ErrDuplicateResource
			},
			updateResourceFn: func(context.Context, *bookingsvc.Actor, int, int64, string, bool) (bookingsvc.ServiceResource, error) {
				return bookingsvc.ServiceResource{}, bookingsvc.ErrDuplicateResource
			},
		},
	})}
	partnerReq := func(method, target, body string) *http.Request {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		return req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 11, Role: domain.RolePartner}))
	}

	rec := httptest.NewRecorder()
	req := partnerReq(http.MethodPost, apiPrefix+"/partner/services/3/resources", `{"name":"Chair"}`)
	req.SetPathValue("id", "3")
	h.partnerServiceResources(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("create duplicate status = %d; want 409: %s", rec.Code, rec.Body.String())
	}
	if errBody := decodeErrEnvelope(t, rec); errBody.Code != "resource_exists" || errBody.Message != "A resource with that name already exists" {
		t.Fatalf("create duplicate error = %+v", errBody)
	}

	rec = httptest.NewRecorder()
	req = partnerReq(http.MethodPatch, apiPrefix+"/partner/services/3/resources/7", `{"name":"Chair","active":true}`)
	req.SetPathValue("id", "3")
	req.SetPathValue("resourceID", "7")
	h.partnerServiceResource(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("update duplicate status = %d; want 409: %s", rec.Code, rec.Body.String())
	}
	if errBody := decodeErrEnvelope(t, rec); errBody.Code != "resource_exists" || errBody.Message != "A resource with that name already exists" {
		t.Fatalf("update duplicate error = %+v", errBody)
	}
}
