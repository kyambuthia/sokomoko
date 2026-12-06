package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/domain"
	directorysvc "github.com/kyambuthia/sokomoko/internal/service/directory"
)

type discoveryDirectoryStub struct {
	app.DirectoryService
	browseFn func(context.Context, directorysvc.ServiceFilter, int) ([]directorysvc.ServiceListing, int, error)
	publicFn func(context.Context, string) (*directorysvc.ServiceListing, error)
	editFn   func(context.Context, *directorysvc.Actor, int) (*directorysvc.ServiceListing, error)
}

func (s *discoveryDirectoryStub) Browse(ctx context.Context, filter directorysvc.ServiceFilter, page int) ([]directorysvc.ServiceListing, int, error) {
	return s.browseFn(ctx, filter, page)
}

func (s *discoveryDirectoryStub) Public(ctx context.Context, slug string) (*directorysvc.ServiceListing, error) {
	return s.publicFn(ctx, slug)
}

func (s *discoveryDirectoryStub) Edit(ctx context.Context, actor *directorysvc.Actor, id int) (*directorysvc.ServiceListing, error) {
	return s.editFn(ctx, actor, id)
}

func discoveryTestListing() *directorysvc.ServiceListing {
	return &directorysvc.ServiceListing{
		ID: 7, Slug: "haircut", Title: "Haircut", PartnerName: "Salon", Category: "hair",
		DurationMinutes: 30, PriceMode: "fixed", PriceCents: 50000, Currency: "KES",
		PublicArea: "Westlands", DeliveryMode: "premises", State: "published",
		Timezone: "Africa/Nairobi", Version: 2,
	}
}

func TestRobotsTxt(t *testing.T) {
	a := app.New(app.Dependencies{PublicBaseURL: "https://asiliano.online"})

	req := httptest.NewRequest(http.MethodGet, "/robots.txt", nil)
	rec := httptest.NewRecorder()
	RobotsTxt(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "text/plain") {
		t.Fatalf("Content-Type = %q, want text/plain", got)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"User-agent: *",
		"Allow: /api/v1/openapi.json",
		"Disallow: /api/v1/checkout",
		"Sitemap: https://asiliano.online/sitemap.xml",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("robots.txt missing %q:\n%s", want, body)
		}
	}
}

func TestLLMsTxt(t *testing.T) {
	a := app.New(app.Dependencies{PublicBaseURL: "https://asiliano.online"})

	req := httptest.NewRequest(http.MethodGet, "/llms.txt", nil)
	rec := httptest.NewRecorder()
	LLMsTxt(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "text/plain") {
		t.Fatalf("Content-Type = %q, want text/plain", got)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"https://asiliano.online/api/v1/openapi.json",
		"https://asiliano.online/sitemap.xml",
		"Authorization: Bearer smk_",
		"POST /api/v1/checkout/{token}/place-order",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("llms.txt missing %q:\n%s", want, body)
		}
	}
}

func TestDiscoveryMethodNotAllowed(t *testing.T) {
	a := app.New(app.Dependencies{})
	for _, tc := range []struct {
		path string
		h    http.HandlerFunc
	}{
		{"/robots.txt", RobotsTxt(a)},
		{"/llms.txt", LLMsTxt(a)},
	} {
		rec := httptest.NewRecorder()
		tc.h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, tc.path, nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s POST status = %d, want 405", tc.path, rec.Code)
		}
	}
}

func TestServiceDetailRendersOpenStreetMapForCoordinates(t *testing.T) {
	lat, lng := -1.286389, 36.817223
	listing := discoveryTestListing()
	listing.PublicLat = &lat
	listing.PublicLng = &lng
	a := &app.App{
		Directory: &discoveryDirectoryStub{publicFn: func(context.Context, string) (*directorysvc.ServiceListing, error) {
			return listing, nil
		}},
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	req := httptest.NewRequest(http.MethodGet, "/services/haircut", nil)
	req.SetPathValue("slug", "haircut")
	rec := httptest.NewRecorder()
	ServiceDetail(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<ui-osm-map lat="-1.286389" lng="36.817223" zoom="15" readonly>`,
		`Open in OpenStreetMap`,
		`https://www.openstreetmap.org/?mlat=-1.286389`,
		`mlon=36.817223`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("service detail missing %q:\n%s", want, body)
		}
	}
}

func TestServiceDetailOmitsOpenStreetMapWithoutCoordinates(t *testing.T) {
	listing := discoveryTestListing()
	a := &app.App{
		Directory: &discoveryDirectoryStub{publicFn: func(context.Context, string) (*directorysvc.ServiceListing, error) {
			return listing, nil
		}},
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	req := httptest.NewRequest(http.MethodGet, "/services/haircut", nil)
	req.SetPathValue("slug", "haircut")
	rec := httptest.NewRecorder()
	ServiceDetail(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); strings.Contains(body, "<ui-osm-map") {
		t.Fatalf("service detail without coordinates should not render a map:\n%s", body)
	}
}

func TestServicesRendersSearchAreaMap(t *testing.T) {
	listing := discoveryTestListing()
	a := &app.App{
		Directory: &discoveryDirectoryStub{browseFn: func(context.Context, directorysvc.ServiceFilter, int) ([]directorysvc.ServiceListing, int, error) {
			return []directorysvc.ServiceListing{*listing}, 1, nil
		}},
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	req := httptest.NewRequest(http.MethodGet, "/services?lat=-1.286389&lng=36.817223&radius_km=10", nil)
	rec := httptest.NewRecorder()
	Services(a, false).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<ui-osm-map lat="-1.286389" lng="36.817223" zoom="12">`,
		`Pick search area on map`,
		`Clear map pin`,
		`data-service-lat`,
		`data-service-lng`,
		`data-osm-clear`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("services page missing %q:\n%s", want, body)
		}
	}
}

func TestServicesDefaultsRadiusForExplicitCoordinates(t *testing.T) {
	var gotFilter directorysvc.ServiceFilter
	listing := discoveryTestListing()
	a := &app.App{
		Directory: &discoveryDirectoryStub{browseFn: func(_ context.Context, filter directorysvc.ServiceFilter, _ int) ([]directorysvc.ServiceListing, int, error) {
			gotFilter = filter
			return []directorysvc.ServiceListing{*listing}, 1, nil
		}},
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	rec := httptest.NewRecorder()
	Services(a, false).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/services?lat=-1.286389&lng=36.817223", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if gotFilter.Lat == nil || gotFilter.Lng == nil || gotFilter.RadiusKM != 10 {
		t.Fatalf("filter = lat %v lng %v radius %v; want explicit coordinates and radius 10",
			gotFilter.Lat, gotFilter.Lng, gotFilter.RadiusKM)
	}
}

func TestServicesUnknownAreaWithRadiusRendersTextMatches(t *testing.T) {
	var gotFilter directorysvc.ServiceFilter
	listing := discoveryTestListing()
	a := &app.App{
		Directory: &discoveryDirectoryStub{browseFn: func(_ context.Context, filter directorysvc.ServiceFilter, _ int) ([]directorysvc.ServiceListing, int, error) {
			gotFilter = filter
			return []directorysvc.ServiceListing{*listing}, 1, nil
		}},
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	rec := httptest.NewRecorder()
	Services(a, false).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/services?area=Atlantis&radius_km=5", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if gotFilter.Area != "Atlantis" || gotFilter.RadiusKM != 0 {
		t.Fatalf("filter area = %q radius = %v; want text area with radius dropped", gotFilter.Area, gotFilter.RadiusKM)
	}
	if body := rec.Body.String(); !strings.Contains(body, "We could not match that area to map coordinates; showing text matches instead.") {
		t.Fatalf("services page missing unknown-area notice:\n%s", body)
	}
}

func TestServicesResolvedAreaCentersMap(t *testing.T) {
	listing := discoveryTestListing()
	a := &app.App{
		Directory: &discoveryDirectoryStub{browseFn: func(context.Context, directorysvc.ServiceFilter, int) ([]directorysvc.ServiceListing, int, error) {
			return []directorysvc.ServiceListing{*listing}, 1, nil
		}},
		Auth:      &stubServiceResourceAuth{},
		Templates: serviceResourceTestTemplates(t),
	}
	rec := httptest.NewRecorder()
	Services(a, false).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/services?area=Westlands", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, `<ui-osm-map lat="-1.264700" lng="36.801900" zoom="12">`) {
		t.Fatalf("services page did not center on Westlands:\n%s", body)
	}
}

func TestServicesIgnoresRadiusForMobileAndRemote(t *testing.T) {
	for _, mode := range []string{"mobile", "remote"} {
		t.Run(mode, func(t *testing.T) {
			var gotFilter directorysvc.ServiceFilter
			listing := discoveryTestListing()
			a := &app.App{
				Directory: &discoveryDirectoryStub{browseFn: func(_ context.Context, filter directorysvc.ServiceFilter, _ int) ([]directorysvc.ServiceListing, int, error) {
					gotFilter = filter
					return []directorysvc.ServiceListing{*listing}, 1, nil
				}},
				Auth:      &stubServiceResourceAuth{},
				Templates: serviceResourceTestTemplates(t),
			}
			for _, tc := range []struct {
				query      string
				wantCoords bool
			}{
				{query: "/services?delivery_mode=" + mode + "&radius_km=5"},
				{query: "/services?delivery_mode=" + mode + "&radius_km=5&lat=-1.286389&lng=36.817223", wantCoords: true},
			} {
				gotFilter = directorysvc.ServiceFilter{}
				rec := httptest.NewRecorder()
				Services(a, false).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.query, nil))

				if rec.Code != http.StatusOK {
					t.Fatalf("%s: status = %d; want 200: %s", tc.query, rec.Code, rec.Body.String())
				}
				if gotFilter.DeliveryMode != mode || gotFilter.RadiusKM != 0 || gotFilter.Lat != nil || gotFilter.Lng != nil {
					t.Fatalf("%s: filter = %+v; want %s with radius/coordinates dropped", tc.query, gotFilter, mode)
				}
				body := rec.Body.String()
				if !strings.Contains(body, "Distance filtering applies to services at the business") {
					t.Fatalf("%s: services page missing mobile/remote radius notice:\n%s", tc.query, body)
				}
				if tc.wantCoords && !strings.Contains(body, `<ui-osm-map lat="-1.286389" lng="36.817223"`) {
					t.Fatalf("%s: services page did not preserve map coords:\n%s", tc.query, body)
				}
			}
		})
	}
}

func TestPartnerServiceEditRendersCoordinatePicker(t *testing.T) {
	lat, lng := -1.286389, 36.817223
	listing := discoveryTestListing()
	listing.PublicLat = &lat
	listing.PublicLng = &lng
	a := &app.App{
		Directory: &discoveryDirectoryStub{editFn: func(context.Context, *directorysvc.Actor, int) (*directorysvc.ServiceListing, error) {
			return listing, nil
		}},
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
	body := rec.Body.String()
	for _, want := range []string{
		`<ui-osm-picker`,
		`data-osm-lat`,
		`data-osm-lng`,
		`<ui-osm-map lat="-1.286389" lng="36.817223" zoom="15">`,
		`data-osm-clear`,
		`Clear pin`,
		`value="-1.286389"`,
		`value="36.817223"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("partner service edit missing %q:\n%s", want, body)
		}
	}
}
