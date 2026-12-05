package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/domain"
	directorysvc "github.com/kyambuthia/sokomoko/internal/service/directory"
)

func TestServiceListingImageMetadata(t *testing.T) {
	const imageURL = "/services/tailor/image"
	listing := directorysvc.ServiceListing{
		ID:       3,
		Slug:     "tailor",
		Title:    "Tailoring",
		HasImage: true,
		ImageURL: imageURL,
	}
	mux := http.NewServeMux()
	Register(app.New(app.Dependencies{
		Auth: &stubAuthService{},
		Directory: &stubDirectoryService{
			browseFn: func(context.Context, directorysvc.ServiceFilter, int) ([]directorysvc.ServiceListing, int, error) {
				return []directorysvc.ServiceListing{listing}, 1, nil
			},
			publicFn: func(context.Context, string) (*directorysvc.ServiceListing, error) {
				value := listing
				return &value, nil
			},
		},
	}), mux)

	t.Run("list", func(t *testing.T) {
		for _, path := range []string{apiPrefix + "/services", apiPrefix + "/catalog/services"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d; want 200", path, rec.Code)
			}
			page := decodeEnvelope[struct {
				Items []struct {
					HasImage bool   `json:"has_image"`
					ImageURL string `json:"image_url"`
				} `json:"items"`
			}](t, rec)
			if len(page.Items) != 1 || !page.Items[0].HasImage || page.Items[0].ImageURL != imageURL {
				t.Fatalf("%s items = %+v; want has_image and image_url", path, page.Items)
			}
		}
	})

	t.Run("detail", func(t *testing.T) {
		for _, path := range []string{apiPrefix + "/services/tailor", apiPrefix + "/catalog/services/tailor"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d; want 200", path, rec.Code)
			}
			value := decodeEnvelope[struct {
				HasImage bool   `json:"has_image"`
				ImageURL string `json:"image_url"`
			}](t, rec)
			if !value.HasImage || value.ImageURL != imageURL {
				t.Fatalf("%s data = %+v; want has_image and image_url", path, value)
			}
		}
	})
}

func TestServiceImageEndpoint(t *testing.T) {
	const (
		imageURL    = "/api/v1/services/tailor/image"
		cacheHeader = "public, max-age=60, must-revalidate"
	)
	png := []byte("\x89PNG\r\n\x1a\nservice image")
	updatedAt := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	mux := http.NewServeMux()
	Register(app.New(app.Dependencies{
		Auth: &stubAuthService{},
		Directory: &stubDirectoryService{
			publicImageFn: func(_ context.Context, slug string) (string, []byte, time.Time, error) {
				if slug != "tailor" {
					return "", nil, time.Time{}, domain.ErrServiceNotFound
				}
				return "image/png", png, updatedAt, nil
			},
		},
	}), mux)

	t.Run("serves published image", func(t *testing.T) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, imageURL, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "image/png" {
			t.Fatalf("Content-Type = %q; want image/png", got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("X-Content-Type-Options = %q; want nosniff", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != cacheHeader {
			t.Fatalf("Cache-Control = %q; want %q", got, cacheHeader)
		}
		if !bytes.Equal(rec.Body.Bytes(), png) {
			t.Fatalf("body = %q; want image bytes", rec.Body.Bytes())
		}
	})

	t.Run("missing image", func(t *testing.T) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/services/missing/image", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d; want 404", rec.Code)
		}
		if body := decodeErrEnvelope(t, rec); body.Code != "service_not_found" {
			t.Fatalf("error code = %q; want service_not_found", body.Code)
		}
	})
}
