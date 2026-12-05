package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	partnersvc "github.com/kyambuthia/sokomoko/internal/service/partner"
)

type stubProductGalleryService struct {
	app.PartnerService
	images       []domain.ProductImage
	listErr      error
	deleteErr    error
	reorderErr   error
	listCalls    int
	deleteCalls  int
	reorderCalls int
	lastActor    *partnersvc.Actor
	productID    int
	deleteIDs    [2]int
	reorderIDs   []int
}

func (s *stubProductGalleryService) ListProductImages(_ context.Context, actor *partnersvc.Actor, productID int) ([]domain.ProductImage, error) {
	s.listCalls++
	s.lastActor = actor
	s.productID = productID
	return s.images, s.listErr
}

func (s *stubProductGalleryService) DeleteProductImage(_ context.Context, actor *partnersvc.Actor, productID, imageID int) error {
	s.deleteCalls++
	s.lastActor = actor
	s.productID = productID
	s.deleteIDs = [2]int{productID, imageID}
	return s.deleteErr
}

func (s *stubProductGalleryService) ReorderProductImages(_ context.Context, actor *partnersvc.Actor, productID int, imageIDs []int) error {
	s.reorderCalls++
	s.lastActor = actor
	s.productID = productID
	s.reorderIDs = append([]int(nil), imageIDs...)
	return s.reorderErr
}

func productGalleryMux(service app.PartnerService, user *auth.User, demo bool) *http.ServeMux {
	h := &Handler{app: app.New(app.Dependencies{
		Auth:     &stubAuthService{user: user},
		Partner:  service,
		DemoMode: demo,
	})}
	mux := http.NewServeMux()
	h.registerPartnerRoutes(mux)
	return mux
}

func productGalleryRequest(method, path, body string) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func galleryImages() []domain.ProductImage {
	return []domain.ProductImage{
		{ID: 7, ProductID: 42, URL: "/media/product-images/7", AltText: "Front", DisplayOrder: 0},
		{ID: 9, ProductID: 42, URL: "/media/product-images/9", AltText: "Side", DisplayOrder: 1},
	}
}

func TestPartnerProductGalleryList(t *testing.T) {
	service := &stubProductGalleryService{images: galleryImages()}
	mux := productGalleryMux(service, &auth.User{ID: 11, Role: domain.RolePartner}, false)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, productGalleryRequest(http.MethodGet, apiPrefix+"/partner/products/42/images", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	data := decodeEnvelope[struct {
		Items []partnerProductImageDTO `json:"items"`
	}](t, rec)
	if len(data.Items) != 2 {
		t.Fatalf("items = %+v; want 2", data.Items)
	}
	if data.Items[0] != (partnerProductImageDTO{ID: 7, URL: "/media/product-images/7", AltText: "Front", Position: 0}) {
		t.Fatalf("first item = %+v", data.Items[0])
	}
	if data.Items[1] != (partnerProductImageDTO{ID: 9, URL: "/media/product-images/9", AltText: "Side", Position: 1}) {
		t.Fatalf("second item = %+v", data.Items[1])
	}
	if service.listCalls != 1 || service.productID != 42 {
		t.Fatalf("list calls = %d product = %d; want 1 and 42", service.listCalls, service.productID)
	}
	if service.lastActor == nil || service.lastActor.ID != 11 || service.lastActor.Role != domain.RolePartner {
		t.Fatalf("actor = %+v; want partner 11", service.lastActor)
	}
}

func TestPartnerProductGalleryReorder(t *testing.T) {
	t.Run("reorders the full gallery", func(t *testing.T) {
		service := &stubProductGalleryService{images: galleryImages()}
		mux := productGalleryMux(service, &auth.User{ID: 11, Role: domain.RolePartner}, false)

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, productGalleryRequest(http.MethodPut, apiPrefix+"/partner/products/42/images/order", `{"image_ids":[9,7]}`))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
		}
		data := decodeEnvelope[struct {
			Items []partnerProductImageDTO `json:"items"`
		}](t, rec)
		if len(data.Items) != 2 || data.Items[0].ID != 9 || data.Items[0].Position != 0 ||
			data.Items[1].ID != 7 || data.Items[1].Position != 1 {
			t.Fatalf("items = %+v; want ids 9 and 7 with positions 0 and 1", data.Items)
		}
		if service.reorderCalls != 1 || service.productID != 42 {
			t.Fatalf("reorder calls = %d product = %d; want 1 and 42", service.reorderCalls, service.productID)
		}
		if len(service.reorderIDs) != 2 || service.reorderIDs[0] != 9 || service.reorderIDs[1] != 7 {
			t.Fatalf("reorder ids = %v; want [9 7]", service.reorderIDs)
		}
	})

	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "missing image", body: `{"image_ids":[7]}`},
		{name: "duplicate image", body: `{"image_ids":[7,7]}`},
		{name: "unknown image", body: `{"image_ids":[7,999]}`},
		{name: "empty gallery list", body: `{"image_ids":[]}`},
		{name: "missing image_ids", body: `{}`},
	} {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			service := &stubProductGalleryService{images: galleryImages()}
			mux := productGalleryMux(service, &auth.User{ID: 11, Role: domain.RolePartner}, false)

			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, productGalleryRequest(http.MethodPut, apiPrefix+"/partner/products/42/images/order", tc.body))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d; want 400: %s", rec.Code, rec.Body.String())
			}
			if errBody := decodeErrEnvelope(t, rec); errBody.Code != "invalid_image_order" {
				t.Fatalf("error code = %q; want invalid_image_order", errBody.Code)
			}
			if service.reorderCalls != 0 {
				t.Fatalf("reorder calls = %d; want 0", service.reorderCalls)
			}
		})
	}

	t.Run("returns not found when the product is missing", func(t *testing.T) {
		service := &stubProductGalleryService{listErr: partnersvc.ErrProductNotFound}
		mux := productGalleryMux(service, &auth.User{ID: 11, Role: domain.RolePartner}, false)

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, productGalleryRequest(http.MethodPut, apiPrefix+"/partner/products/42/images/order", `{"image_ids":[7]}`))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d; want 404: %s", rec.Code, rec.Body.String())
		}
		if errBody := decodeErrEnvelope(t, rec); errBody.Code != "resource_not_found" {
			t.Fatalf("error code = %q; want resource_not_found", errBody.Code)
		}
		if service.reorderCalls != 0 {
			t.Fatalf("reorder calls = %d; want 0", service.reorderCalls)
		}
	})

	t.Run("returns not found when reorder loses the product", func(t *testing.T) {
		service := &stubProductGalleryService{images: galleryImages(), reorderErr: partnersvc.ErrProductNotFound}
		mux := productGalleryMux(service, &auth.User{ID: 11, Role: domain.RolePartner}, false)

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, productGalleryRequest(http.MethodPut, apiPrefix+"/partner/products/42/images/order", `{"image_ids":[9,7]}`))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d; want 404: %s", rec.Code, rec.Body.String())
		}
		if service.reorderCalls != 1 {
			t.Fatalf("reorder calls = %d; want 1", service.reorderCalls)
		}
	})
}

func TestPartnerProductGalleryDelete(t *testing.T) {
	t.Run("deletes an owned image", func(t *testing.T) {
		service := &stubProductGalleryService{images: galleryImages()}
		mux := productGalleryMux(service, &auth.User{ID: 11, Role: domain.RolePartner}, false)

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, productGalleryRequest(http.MethodDelete, apiPrefix+"/partner/products/42/images/7", ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
		}
		data := decodeEnvelope[struct {
			Deleted bool `json:"deleted"`
		}](t, rec)
		if !data.Deleted {
			t.Fatalf("deleted = %v; want true", data.Deleted)
		}
		if service.deleteCalls != 1 || service.deleteIDs != [2]int{42, 7} {
			t.Fatalf("delete calls = %d ids = %v; want 1 and [42 7]", service.deleteCalls, service.deleteIDs)
		}
	})

	t.Run("returns not found for a missing image", func(t *testing.T) {
		service := &stubProductGalleryService{deleteErr: partnersvc.ErrProductNotFound}
		mux := productGalleryMux(service, &auth.User{ID: 11, Role: domain.RolePartner}, false)

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, productGalleryRequest(http.MethodDelete, apiPrefix+"/partner/products/42/images/999", ""))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d; want 404: %s", rec.Code, rec.Body.String())
		}
		if errBody := decodeErrEnvelope(t, rec); errBody.Code != "resource_not_found" {
			t.Fatalf("error code = %q; want resource_not_found", errBody.Code)
		}
	})

	t.Run("rejects an invalid image id", func(t *testing.T) {
		service := &stubProductGalleryService{}
		mux := productGalleryMux(service, &auth.User{ID: 11, Role: domain.RolePartner}, false)

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, productGalleryRequest(http.MethodDelete, apiPrefix+"/partner/products/42/images/not-a-number", ""))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d; want 400: %s", rec.Code, rec.Body.String())
		}
		if service.deleteCalls != 0 {
			t.Fatalf("delete calls = %d; want 0", service.deleteCalls)
		}
	})
}

func TestPartnerProductGalleryGuards(t *testing.T) {
	endpoints := []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodGet, path: apiPrefix + "/partner/products/42/images"},
		{method: http.MethodPut, path: apiPrefix + "/partner/products/42/images/order", body: `{"image_ids":[7]}`},
		{method: http.MethodDelete, path: apiPrefix + "/partner/products/42/images/7"},
	}
	for _, tc := range []struct {
		name     string
		user     *auth.User
		wantCode int
		wantErr  string
	}{
		{name: "unauthenticated", wantCode: http.StatusUnauthorized, wantErr: "authentication_required"},
		{name: "customer", user: &auth.User{ID: 3, Role: domain.RoleUser}, wantCode: http.StatusForbidden, wantErr: "forbidden"},
		{name: "courier", user: &auth.User{ID: 4, Role: domain.RoleCourier}, wantCode: http.StatusForbidden, wantErr: "forbidden"},
		{name: "partner", user: &auth.User{ID: 11, Role: domain.RolePartner}, wantCode: http.StatusOK},
		{name: "admin", user: &auth.User{ID: 1, Role: domain.RoleAdmin}, wantCode: http.StatusOK},
		{name: "staff", user: &auth.User{ID: 2, Role: domain.RoleStaff}, wantCode: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &stubProductGalleryService{images: []domain.ProductImage{
				{ID: 7, ProductID: 42, URL: "/media/product-images/7", AltText: "Front"},
			}}
			mux := productGalleryMux(service, tc.user, false)
			for _, endpoint := range endpoints {
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, productGalleryRequest(endpoint.method, endpoint.path, endpoint.body))
				if rec.Code != tc.wantCode {
					t.Fatalf("%s %s status = %d; want %d: %s", endpoint.method, endpoint.path, rec.Code, tc.wantCode, rec.Body.String())
				}
				if tc.wantErr != "" {
					if errBody := decodeErrEnvelope(t, rec); errBody.Code != tc.wantErr {
						t.Fatalf("%s %s error code = %q; want %q", endpoint.method, endpoint.path, errBody.Code, tc.wantErr)
					}
				}
			}
		})
	}
}

func TestPartnerProductGalleryDemoReadOnly(t *testing.T) {
	service := &stubProductGalleryService{images: []domain.ProductImage{
		{ID: 7, ProductID: 42, URL: "/media/product-images/7", AltText: "Front"},
	}}
	mux := productGalleryMux(service, &auth.User{ID: 11, Role: domain.RolePartner}, true)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, productGalleryRequest(http.MethodGet, apiPrefix+"/partner/products/42/images", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d; want 200: %s", rec.Code, rec.Body.String())
	}

	for _, endpoint := range []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodPut, path: apiPrefix + "/partner/products/42/images/order", body: `{"image_ids":[7]}`},
		{method: http.MethodDelete, path: apiPrefix + "/partner/products/42/images/7"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, productGalleryRequest(endpoint.method, endpoint.path, endpoint.body))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s status = %d; want 403: %s", endpoint.method, rec.Code, rec.Body.String())
		}
		if errBody := decodeErrEnvelope(t, rec); errBody.Code != "demo_mode" {
			t.Fatalf("%s error code = %q; want demo_mode", endpoint.method, errBody.Code)
		}
	}
	if service.reorderCalls != 0 || service.deleteCalls != 0 {
		t.Fatalf("demo writes reached service: reorder=%d delete=%d", service.reorderCalls, service.deleteCalls)
	}
}
