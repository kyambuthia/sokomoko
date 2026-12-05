package routes

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	directorysvc "github.com/kyambuthia/sokomoko/internal/service/directory"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type serviceImageDirectoryStub struct {
	app.DirectoryService
	browseFn      func(context.Context, directorysvc.ServiceFilter, int) ([]directorysvc.ServiceListing, int, error)
	publicFn      func(context.Context, string) (*directorysvc.ServiceListing, error)
	editFn        func(context.Context, *directorysvc.Actor, int) (*directorysvc.ServiceListing, error)
	publicImageFn func(context.Context, string) (string, []byte, time.Time, error)
	ownerImageFn  func(context.Context, *directorysvc.Actor, int) (string, []byte, time.Time, error)
	saveImageFn   func(context.Context, *directorysvc.Actor, int, string, []byte) error
	deleteImageFn func(context.Context, *directorysvc.Actor, int) error
}

func (s *serviceImageDirectoryStub) Browse(ctx context.Context, filter directorysvc.ServiceFilter, page int) ([]directorysvc.ServiceListing, int, error) {
	return s.browseFn(ctx, filter, page)
}

func (s *serviceImageDirectoryStub) Public(ctx context.Context, slug string) (*directorysvc.ServiceListing, error) {
	return s.publicFn(ctx, slug)
}

func (s *serviceImageDirectoryStub) Edit(ctx context.Context, actor *directorysvc.Actor, id int) (*directorysvc.ServiceListing, error) {
	return s.editFn(ctx, actor, id)
}

func (s *serviceImageDirectoryStub) PublicImage(ctx context.Context, slug string) (string, []byte, time.Time, error) {
	return s.publicImageFn(ctx, slug)
}

func (s *serviceImageDirectoryStub) OwnerImage(ctx context.Context, actor *directorysvc.Actor, id int) (string, []byte, time.Time, error) {
	return s.ownerImageFn(ctx, actor, id)
}

func (s *serviceImageDirectoryStub) SaveImage(ctx context.Context, actor *directorysvc.Actor, id int, contentType string, data []byte) error {
	return s.saveImageFn(ctx, actor, id, contentType, data)
}

func (s *serviceImageDirectoryStub) DeleteImage(ctx context.Context, actor *directorysvc.Actor, id int) error {
	return s.deleteImageFn(ctx, actor, id)
}

type serviceImageTestAuth struct {
	app.AuthService
}

func (s *serviceImageTestAuth) CSRFToken(*http.Request) string { return "csrf-test" }

func serviceImageTestTemplates(t *testing.T) *ui.Templates {
	t.Helper()
	templates, err := ui.ParseTemplatesWithDemo(false)
	if err != nil {
		t.Fatal(err)
	}
	return templates
}

func serviceImageTestUser(r *http.Request, role string) *http.Request {
	return r.WithContext(auth.WithUser(r.Context(), &auth.User{ID: 5, Role: role}))
}

func serviceImageTestListing() *directorysvc.ServiceListing {
	return &directorysvc.ServiceListing{
		ID: 7, Slug: "haircut", Title: "Haircut", PartnerName: "Salon", Category: "hair",
		DurationMinutes: 30, PriceMode: "fixed", PriceCents: 50000, Currency: "KES",
		PublicArea: "Westlands", DeliveryMode: "premises", State: "published",
		Timezone: "Africa/Nairobi", Version: 2,
		WeeklyHours: []directorysvc.ServiceWeeklyHour{{Weekday: 1, OpensAt: "09:00", ClosesAt: "17:00"}},
	}
}

func serviceImageTestBitmap(t *testing.T, format string, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, image.White)
		}
	}
	var buf bytes.Buffer
	switch format {
	case "png":
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("png.Encode: %v", err)
		}
	case "jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
			t.Fatalf("jpeg.Encode: %v", err)
		}
	default:
		t.Fatalf("unsupported format %q", format)
	}
	return buf.Bytes()
}

func serviceImageTestMultipart(t *testing.T, filename string, data []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("image", filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write multipart image: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/services/7/image", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func serviceImageTestServe(t *testing.T, method, target, pathName, pathValue string, handler http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.SetPathValue(pathName, pathValue)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestServiceImagePublicServesImage(t *testing.T) {
	data := []byte("public service image")
	updatedAt := time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC)
	var gotSlug string
	a := &app.App{Directory: &serviceImageDirectoryStub{publicImageFn: func(_ context.Context, slug string) (string, []byte, time.Time, error) {
		gotSlug = slug
		return "image/png", data, updatedAt, nil
	}}}

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := serviceImageTestServe(t, method, "/services/haircut/image", "slug", "haircut", ServiceImage(a))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d; want 200: %s", method, rec.Code, rec.Body.String())
		}
		if gotSlug != "haircut" {
			t.Fatalf("PublicImage slug = %q; want haircut", gotSlug)
		}
		if got := rec.Header().Get("Content-Type"); got != "image/png" {
			t.Fatalf("Content-Type = %q; want image/png", got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("X-Content-Type-Options = %q; want nosniff", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=60, must-revalidate" {
			t.Fatalf("Cache-Control = %q", got)
		}
		if got := rec.Header().Get("ETag"); got == "" {
			t.Fatal("ETag is empty")
		}
		if got, want := rec.Header().Get("Last-Modified"), updatedAt.Format(http.TimeFormat); got != want {
			t.Fatalf("Last-Modified = %q; want %q", got, want)
		}
		if method == http.MethodGet && !bytes.Equal(rec.Body.Bytes(), data) {
			t.Fatalf("body = %q; want %q", rec.Body.Bytes(), data)
		}
		if method == http.MethodHead && rec.Body.Len() != 0 {
			t.Fatalf("HEAD body length = %d; want 0", rec.Body.Len())
		}
	}
}

func TestServiceImagePublicNotFound(t *testing.T) {
	a := &app.App{Directory: &serviceImageDirectoryStub{publicImageFn: func(context.Context, string) (string, []byte, time.Time, error) {
		return "", nil, time.Time{}, directorysvc.ErrServiceNotFound
	}}}
	rec := serviceImageTestServe(t, http.MethodGet, "/services/missing/image", "slug", "missing", ServiceImage(a))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d; want 404", rec.Code)
	}
}

func TestPartnerServiceImageServesPrivatePreview(t *testing.T) {
	data := []byte("owner service image")
	updatedAt := time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC)
	var gotActor *directorysvc.Actor
	var gotID int
	a := &app.App{Directory: &serviceImageDirectoryStub{ownerImageFn: func(_ context.Context, actor *directorysvc.Actor, id int) (string, []byte, time.Time, error) {
		gotActor, gotID = actor, id
		return "image/jpeg", data, updatedAt, nil
	}}}

	req := serviceImageTestUser(httptest.NewRequest(http.MethodGet, "/services/7/image", nil), domain.RolePartner)
	req.SetPathValue("id", "7")
	rec := httptest.NewRecorder()
	PartnerServiceImage(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if gotActor == nil || gotActor.ID != 5 || gotActor.Role != domain.RolePartner || gotID != 7 {
		t.Fatalf("OwnerImage actor/id = %+v/%d; want 5/partner/7", gotActor, gotID)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatalf("Content-Type = %q; want image/jpeg", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q; want private, no-store", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q; want nosniff", got)
	}
	if !bytes.Equal(rec.Body.Bytes(), data) {
		t.Fatalf("body = %q; want %q", rec.Body.Bytes(), data)
	}
}

func TestPartnerServiceImageOwnerNotFound(t *testing.T) {
	a := &app.App{Directory: &serviceImageDirectoryStub{ownerImageFn: func(context.Context, *directorysvc.Actor, int) (string, []byte, time.Time, error) {
		return "", nil, time.Time{}, directorysvc.ErrServiceNotFound
	}}}
	req := serviceImageTestUser(httptest.NewRequest(http.MethodGet, "/services/7/image", nil), domain.RolePartner)
	req.SetPathValue("id", "7")
	rec := httptest.NewRecorder()
	PartnerServiceImage(a).ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d; want 404", rec.Code)
	}
}

func TestPartnerServiceImageUploadStoresNormalizedImage(t *testing.T) {
	for _, tc := range []struct {
		name       string
		format     string
		filename   string
		wantType   string
		imageBytes []byte
	}{
		{name: "png", format: "png", filename: "listing.png", wantType: "image/png"},
		{name: "jpeg", format: "jpeg", filename: "listing.jpg", wantType: "image/jpeg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := serviceImageTestBitmap(t, tc.format, 160, 120)
			var gotType string
			var gotData []byte
			var gotActor *directorysvc.Actor
			var gotID int
			a := &app.App{Directory: &serviceImageDirectoryStub{saveImageFn: func(_ context.Context, actor *directorysvc.Actor, id int, contentType string, data []byte) error {
				gotActor, gotID, gotType, gotData = actor, id, contentType, append([]byte(nil), data...)
				return nil
			}}}

			req := serviceImageTestUser(serviceImageTestMultipart(t, tc.filename, data), domain.RolePartner)
			req.SetPathValue("id", "7")
			rec := httptest.NewRecorder()
			PartnerServiceImageUpload(a).ServeHTTP(rec, req)

			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/services/7/edit" {
				t.Fatalf("redirect = %d %q; want 302 /services/7/edit", rec.Code, rec.Header().Get("Location"))
			}
			if flash := decodeFlash(t, rec); flash.Kind != "success" || !strings.Contains(flash.Message, "image saved") {
				t.Fatalf("flash = %+v", flash)
			}
			if gotActor == nil || gotActor.ID != 5 || gotActor.Role != domain.RolePartner || gotID != 7 {
				t.Fatalf("SaveImage actor/id = %+v/%d; want 5/partner/7", gotActor, gotID)
			}
			if gotType != tc.wantType {
				t.Fatalf("SaveImage content type = %q; want %q", gotType, tc.wantType)
			}
			if len(gotData) == 0 || len(gotData) > maxProductImageInputBytes {
				t.Fatalf("normalized image length = %d; want 1..%d", len(gotData), maxProductImageInputBytes)
			}
			if _, format, err := image.DecodeConfig(bytes.NewReader(gotData)); err != nil || format != tc.format {
				t.Fatalf("normalized image format = %q, err = %v; want %q", format, err, tc.format)
			}
		})
	}
}

func TestPartnerServiceImageUploadRejectsInvalidImages(t *testing.T) {
	var oversizedGIF bytes.Buffer
	if err := gif.Encode(&oversizedGIF, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatalf("gif.Encode: %v", err)
	}
	tests := []struct {
		name     string
		filename string
		data     []byte
	}{
		{name: "gif type", filename: "listing.gif", data: oversizedGIF.Bytes()},
		{name: "corrupt image", filename: "listing.png", data: []byte("not an image")},
		{name: "too many bytes", filename: "listing.png", data: bytes.Repeat([]byte{0}, maxProductImageInputBytes+1)},
		{name: "too wide", filename: "listing.png", data: serviceImageTestBitmap(t, "png", maxProductImageDimension+1, 2)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			saveCalled := false
			a := &app.App{Directory: &serviceImageDirectoryStub{saveImageFn: func(context.Context, *directorysvc.Actor, int, string, []byte) error {
				saveCalled = true
				return nil
			}}}
			req := serviceImageTestUser(serviceImageTestMultipart(t, tc.filename, tc.data), domain.RolePartner)
			req.SetPathValue("id", "7")
			rec := httptest.NewRecorder()
			PartnerServiceImageUpload(a).ServeHTTP(rec, req)

			if saveCalled {
				t.Fatal("invalid image reached SaveImage")
			}
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/services/7/edit" {
				t.Fatalf("redirect = %d %q; want 302 /services/7/edit", rec.Code, rec.Header().Get("Location"))
			}
			if flash := decodeFlash(t, rec); flash.Kind != "danger" || !strings.Contains(flash.Message, "JPEG or PNG") {
				t.Fatalf("flash = %+v", flash)
			}
		})
	}
}

func TestPartnerServiceImageDeleteRemovesImage(t *testing.T) {
	var gotActor *directorysvc.Actor
	var gotID int
	a := &app.App{Directory: &serviceImageDirectoryStub{deleteImageFn: func(_ context.Context, actor *directorysvc.Actor, id int) error {
		gotActor, gotID = actor, id
		return nil
	}}}
	req := serviceImageTestUser(httptest.NewRequest(http.MethodPost, "/services/7/image/delete", nil), domain.RolePartner)
	req.SetPathValue("id", "7")
	rec := httptest.NewRecorder()
	PartnerServiceImageDelete(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/services/7/edit" {
		t.Fatalf("redirect = %d %q; want 302 /services/7/edit", rec.Code, rec.Header().Get("Location"))
	}
	if gotActor == nil || gotActor.ID != 5 || gotActor.Role != domain.RolePartner || gotID != 7 {
		t.Fatalf("DeleteImage actor/id = %+v/%d; want 5/partner/7", gotActor, gotID)
	}
	if flash := decodeFlash(t, rec); flash.Kind != "success" || !strings.Contains(flash.Message, "image removed") {
		t.Fatalf("flash = %+v", flash)
	}
}

func TestServicesPageRendersListingImageWhenPresent(t *testing.T) {
	withImage := serviceImageTestListing()
	withImage.HasImage = true
	withImage.ImageURL = "/services/haircut/image"
	withoutImage := serviceImageTestListing()
	withoutImage.ID = 8
	withoutImage.Slug = "massage"
	withoutImage.Title = "Massage"
	withoutImage.ImageURL = ""
	a := &app.App{
		Directory: &serviceImageDirectoryStub{browseFn: func(context.Context, directorysvc.ServiceFilter, int) ([]directorysvc.ServiceListing, int, error) {
			return []directorysvc.ServiceListing{*withImage, *withoutImage}, 2, nil
		}},
		Auth:      &serviceImageTestAuth{},
		Templates: serviceImageTestTemplates(t),
	}
	rec := httptest.NewRecorder()
	Services(a, false).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/services", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if want := `<img src="/services/haircut/image" alt="Haircut" loading="lazy">`; !strings.Contains(body, want) {
		t.Fatalf("services page missing %q:\n%s", want, body)
	}
	if strings.Count(body, `class="service-card__media"`) != 1 {
		t.Fatalf("service-card__media count = %d; want 1", strings.Count(body, `class="service-card__media"`))
	}
}

func TestServiceDetailRendersListingImageWhenPresent(t *testing.T) {
	for _, tc := range []struct {
		name       string
		hasImage   bool
		wantInBody string
	}{
		{name: "with image", hasImage: true, wantInBody: `<img src="/services/haircut/image" alt="Photo of Haircut by Salon" loading="lazy">`},
		{name: "without image", hasImage: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing := serviceImageTestListing()
			listing.HasImage = tc.hasImage
			if tc.hasImage {
				listing.ImageURL = "/services/haircut/image"
			}
			a := &app.App{
				Directory: &serviceImageDirectoryStub{publicFn: func(context.Context, string) (*directorysvc.ServiceListing, error) {
					return listing, nil
				}},
				Auth:      &serviceImageTestAuth{},
				Templates: serviceImageTestTemplates(t),
			}
			req := httptest.NewRequest(http.MethodGet, "/services/haircut", nil)
			req.SetPathValue("slug", "haircut")
			rec := httptest.NewRecorder()
			ServiceDetail(a).ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if tc.wantInBody != "" && !strings.Contains(body, tc.wantInBody) {
				t.Fatalf("service detail missing %q:\n%s", tc.wantInBody, body)
			}
			if !tc.hasImage && strings.Contains(body, `src="/services/haircut/image"`) {
				t.Fatalf("service detail unexpectedly rendered a listing image:\n%s", body)
			}
		})
	}
}

func TestPartnerServiceEditRendersListingImageControls(t *testing.T) {
	for _, tc := range []struct {
		name     string
		hasImage bool
	}{
		{name: "with image", hasImage: true},
		{name: "without image", hasImage: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing := serviceImageTestListing()
			listing.HasImage = tc.hasImage
			a := &app.App{
				Directory: &serviceImageDirectoryStub{editFn: func(context.Context, *directorysvc.Actor, int) (*directorysvc.ServiceListing, error) {
					return listing, nil
				}},
				Auth:      &serviceImageTestAuth{},
				Templates: serviceImageTestTemplates(t),
			}
			req := serviceImageTestUser(httptest.NewRequest(http.MethodGet, "/services/7/edit", nil), domain.RolePartner)
			req.SetPathValue("id", "7")
			rec := httptest.NewRecorder()
			PartnerServiceEdit(a).ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			for _, want := range []string{
				"Listing image",
				`action="/services/7/image"`,
				`enctype="multipart/form-data"`,
				`name="csrf_token"`,
				`type="file"`,
				`name="image"`,
				`accept="image/jpeg,image/png"`,
			} {
				if !strings.Contains(body, want) {
					t.Fatalf("partner service edit missing %q:\n%s", want, body)
				}
			}
			if tc.hasImage {
				for _, want := range []string{
					`src="/services/7/image"`,
					`alt="Current listing image"`,
					`action="/services/7/image/delete"`,
					"Remove image",
				} {
					if !strings.Contains(body, want) {
						t.Fatalf("partner service edit missing %q:\n%s", want, body)
					}
				}
			} else {
				if strings.Contains(body, `src="/services/7/image"`) {
					t.Fatalf("partner service edit unexpectedly rendered a preview:\n%s", body)
				}
				if strings.Contains(body, `action="/services/7/image/delete"`) {
					t.Fatalf("partner service edit unexpectedly rendered a remove form:\n%s", body)
				}
			}
		})
	}
}

func TestProductMediaRequestLimitAllowsServiceImageUploads(t *testing.T) {
	tests := []struct {
		name      string
		host      string
		path      string
		wantLimit int64
	}{
		{name: "partner service image", host: "partner.localhost:6969", path: "/services/7/image", wantLimit: maxProductMediaRequestBytes},
		{name: "partner legacy service image", host: "partner.localhost:6969", path: "/partner/services/7/image", wantLimit: maxProductMediaRequestBytes},
		{name: "non-numeric id", host: "partner.localhost:6969", path: "/services/abc/image", wantLimit: 0},
		{name: "delete is not a multipart upload", host: "partner.localhost:6969", path: "/services/7/image/delete", wantLimit: 0},
		{name: "non-partner host", host: "localhost:6969", path: "/services/7/image", wantLimit: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, nil)
			req.Host = tc.host
			req.Header.Set("Content-Type", "multipart/form-data; boundary=xyz")
			if got := ProductMediaRequestLimit(req); got != tc.wantLimit {
				t.Fatalf("ProductMediaRequestLimit() = %d; want %d", got, tc.wantLimit)
			}
		})
	}
}

func TestServiceImageUploadErrorsDoNotLeakIntoResponse(t *testing.T) {
	a := &app.App{Directory: &serviceImageDirectoryStub{saveImageFn: func(context.Context, *directorysvc.Actor, int, string, []byte) error {
		return errors.New("database unavailable")
	}}}
	req := serviceImageTestUser(serviceImageTestMultipart(t, "listing.png", serviceImageTestBitmap(t, "png", 20, 20)), domain.RolePartner)
	req.SetPathValue("id", "7")
	rec := httptest.NewRecorder()
	PartnerServiceImageUpload(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d; want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "database unavailable") {
		t.Fatalf("response leaked internal error: %s", rec.Body.String())
	}
}
