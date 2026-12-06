package routes

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	catalogsvc "github.com/kyambuthia/sokomoko/internal/service/catalog"
	partnersvc "github.com/kyambuthia/sokomoko/internal/service/partner"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type productGalleryPartnerStub struct {
	app.PartnerService
	optionsFn    func(context.Context, *partnersvc.Actor) (partnersvc.ProductsData, error)
	editFn       func(context.Context, *partnersvc.Actor, string) (int, partnersvc.ProductInput, error)
	listFn       func(context.Context, *partnersvc.Actor, int) ([]db.ProductImage, error)
	addFn        func(context.Context, *partnersvc.Actor, int, partnersvc.ProductImageUpload) (db.ProductImage, error)
	deleteFn     func(context.Context, *partnersvc.Actor, int, int) error
	reorderFn    func(context.Context, *partnersvc.Actor, int, []int) error
	listCalls    int
	reorderCalls int
}

func (s *productGalleryPartnerStub) ProductOptionsForActor(ctx context.Context, actor *partnersvc.Actor) (partnersvc.ProductsData, error) {
	if s.optionsFn != nil {
		return s.optionsFn(ctx, actor)
	}
	return partnersvc.ProductsData{}, nil
}

func (s *productGalleryPartnerStub) ProductForEdit(ctx context.Context, actor *partnersvc.Actor, id string) (int, partnersvc.ProductInput, error) {
	if s.editFn != nil {
		return s.editFn(ctx, actor, id)
	}
	return 0, partnersvc.ProductInput{}, partnersvc.ErrProductNotFound
}

func (s *productGalleryPartnerStub) ListProductImages(ctx context.Context, actor *partnersvc.Actor, productID int) ([]db.ProductImage, error) {
	s.listCalls++
	if s.listFn != nil {
		return s.listFn(ctx, actor, productID)
	}
	return nil, nil
}

func (s *productGalleryPartnerStub) AddProductImage(ctx context.Context, actor *partnersvc.Actor, productID int, upload partnersvc.ProductImageUpload) (db.ProductImage, error) {
	if s.addFn != nil {
		return s.addFn(ctx, actor, productID, upload)
	}
	return db.ProductImage{}, nil
}

func (s *productGalleryPartnerStub) DeleteProductImage(ctx context.Context, actor *partnersvc.Actor, productID, imageID int) error {
	if s.deleteFn != nil {
		return s.deleteFn(ctx, actor, productID, imageID)
	}
	return nil
}

func (s *productGalleryPartnerStub) ReorderProductImages(ctx context.Context, actor *partnersvc.Actor, productID int, imageIDs []int) error {
	s.reorderCalls++
	if s.reorderFn != nil {
		return s.reorderFn(ctx, actor, productID, imageIDs)
	}
	return nil
}

type productGalleryCatalogStub struct {
	app.CatalogService
	productBySlugFn func(context.Context, string) (*catalogsvc.Product, error)
}

func (s *productGalleryCatalogStub) ProductBySlug(ctx context.Context, slug string) (*catalogsvc.Product, error) {
	return s.productBySlugFn(ctx, slug)
}

type productGalleryAuthStub struct {
	app.AuthService
}

func (s *productGalleryAuthStub) CSRFToken(*http.Request) string { return "csrf-test" }

func productGalleryTestTemplates(t *testing.T) *ui.Templates {
	t.Helper()
	templates, err := ui.ParseTemplatesWithDemo(false)
	if err != nil {
		t.Fatal(err)
	}
	return templates
}

func productGalleryTestUser(r *http.Request, role string) *http.Request {
	return r.WithContext(auth.WithUser(r.Context(), &auth.User{ID: 5, Role: role}))
}

func productGalleryTestImage(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func productGalleryMultipart(t *testing.T, altText string, data []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("image", "gallery.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write image: %v", err)
	}
	if altText != "" {
		if err := writer.WriteField("alt_text", altText); err != nil {
			t.Fatalf("write alt_text: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/products/42/images", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func TestPartnerProductImageUploadStoresNormalizedGalleryImage(t *testing.T) {
	var gotActor *partnersvc.Actor
	var gotProductID int
	var gotUpload partnersvc.ProductImageUpload
	partner := &productGalleryPartnerStub{
		addFn: func(_ context.Context, actor *partnersvc.Actor, productID int, upload partnersvc.ProductImageUpload) (db.ProductImage, error) {
			gotActor, gotProductID, gotUpload = actor, productID, upload
			return db.ProductImage{ID: 9, ProductID: productID, URL: "/media/product-images/9"}, nil
		},
	}
	a := &app.App{Partner: partner}
	req := productGalleryTestUser(productGalleryMultipart(t, "Side view", productGalleryTestImage(t)), domain.RolePartner)
	req.SetPathValue("id", "42")
	rec := httptest.NewRecorder()
	PartnerProductImageUpload(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/products/42/edit" {
		t.Fatalf("redirect = %d %q; want 302 /products/42/edit", rec.Code, rec.Header().Get("Location"))
	}
	if flash := decodeFlash(t, rec); flash.Kind != "success" || !strings.Contains(flash.Message, "Gallery image added") {
		t.Fatalf("flash = %+v; want success gallery added", flash)
	}
	if gotActor == nil || gotActor.ID != 5 || gotActor.Role != domain.RolePartner || gotProductID != 42 {
		t.Fatalf("AddProductImage actor/product = %+v/%d; want partner 5/42", gotActor, gotProductID)
	}
	if gotUpload.AltText != "Side view" {
		t.Fatalf("upload alt text = %q; want Side view", gotUpload.AltText)
	}
	if gotUpload.ContentType != "image/png" || len(gotUpload.Data) == 0 {
		t.Fatalf("upload = %+v; want normalized PNG data", gotUpload)
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(gotUpload.Data)); err != nil || format != "png" {
		t.Fatalf("normalized format = %q, err = %v; want png", format, err)
	}
}

func TestPartnerProductImageUploadFlashesClearErrors(t *testing.T) {
	t.Run("image limit", func(t *testing.T) {
		partner := &productGalleryPartnerStub{
			addFn: func(context.Context, *partnersvc.Actor, int, partnersvc.ProductImageUpload) (db.ProductImage, error) {
				return db.ProductImage{}, db.ErrTooManyProductImages
			},
		}
		req := productGalleryTestUser(productGalleryMultipart(t, "", productGalleryTestImage(t)), domain.RolePartner)
		req.SetPathValue("id", "42")
		rec := httptest.NewRecorder()
		PartnerProductImageUpload(&app.App{Partner: partner}).ServeHTTP(rec, req)

		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/products/42/edit" {
			t.Fatalf("redirect = %d %q; want 302 /products/42/edit", rec.Code, rec.Header().Get("Location"))
		}
		flash := decodeFlash(t, rec)
		if flash.Kind != "danger" || !strings.Contains(flash.Message, "6") || !strings.Contains(strings.ToLower(flash.Message), "gallery") {
			t.Fatalf("flash = %+v; want clear six-image limit message", flash)
		}
	})

	t.Run("invalid image", func(t *testing.T) {
		addCalled := false
		partner := &productGalleryPartnerStub{
			addFn: func(context.Context, *partnersvc.Actor, int, partnersvc.ProductImageUpload) (db.ProductImage, error) {
				addCalled = true
				return db.ProductImage{}, nil
			},
		}
		req := productGalleryTestUser(productGalleryMultipart(t, "", []byte("not an image")), domain.RolePartner)
		req.SetPathValue("id", "42")
		rec := httptest.NewRecorder()
		PartnerProductImageUpload(&app.App{Partner: partner}).ServeHTTP(rec, req)

		if addCalled {
			t.Fatal("invalid image reached AddProductImage")
		}
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/products/42/edit" {
			t.Fatalf("redirect = %d %q; want 302 /products/42/edit", rec.Code, rec.Header().Get("Location"))
		}
		if flash := decodeFlash(t, rec); flash.Kind != "danger" || !strings.Contains(flash.Message, "JPEG or PNG") {
			t.Fatalf("flash = %+v; want invalid image message", flash)
		}
	})
}

func TestPartnerProductImageReorder(t *testing.T) {
	images := []db.ProductImage{
		{ID: 11, URL: "/media/product-images/11", DisplayOrder: 0},
		{ID: 22, URL: "/media/product-images/22", DisplayOrder: 1},
		{ID: 33, URL: "/media/product-images/33", DisplayOrder: 2},
	}

	for _, tc := range []struct {
		name      string
		form      url.Values
		wantOrder []int
	}{
		{name: "move up", form: url.Values{"image_id": {"33"}, "direction": {"up"}}, wantOrder: []int{11, 33, 22}},
		{name: "move down", form: url.Values{"image_id": {"22"}, "direction": {"down"}}, wantOrder: []int{11, 33, 22}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotOrder []int
			partner := &productGalleryPartnerStub{
				listFn: func(context.Context, *partnersvc.Actor, int) ([]db.ProductImage, error) {
					return images, nil
				},
				reorderFn: func(_ context.Context, _ *partnersvc.Actor, productID int, ids []int) error {
					if productID != 42 {
						t.Fatalf("productID = %d; want 42", productID)
					}
					gotOrder = append([]int(nil), ids...)
					return nil
				},
			}
			req := productGalleryTestUser(httptest.NewRequest(http.MethodPost, "/products/42/images/reorder", strings.NewReader(tc.form.Encode())), domain.RolePartner)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.SetPathValue("id", "42")
			rec := httptest.NewRecorder()
			PartnerProductImageReorder(&app.App{Partner: partner}).ServeHTTP(rec, req)

			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/products/42/edit" {
				t.Fatalf("redirect = %d %q; want 302 /products/42/edit", rec.Code, rec.Header().Get("Location"))
			}
			if flash := decodeFlash(t, rec); flash.Kind != "success" || !strings.Contains(flash.Message, "order updated") {
				t.Fatalf("flash = %+v; want success order updated", flash)
			}
			if len(gotOrder) != len(tc.wantOrder) {
				t.Fatalf("reorder = %v; want %v", gotOrder, tc.wantOrder)
			}
			for i := range tc.wantOrder {
				if gotOrder[i] != tc.wantOrder[i] {
					t.Fatalf("reorder = %v; want %v", gotOrder, tc.wantOrder)
				}
			}
			if partner.listCalls != 1 {
				t.Fatalf("ListProductImages calls = %d; want 1", partner.listCalls)
			}
		})
	}

	for _, tc := range []struct {
		name       string
		form       url.Values
		wantOrder  []int
		wantFlash  string
		wantReject bool
	}{
		{
			name:      "explicit full order keeps primary first",
			form:      url.Values{"order": {"11, 33,22"}},
			wantOrder: []int{11, 33, 22},
		},
		{
			name:      "explicit gallery order anchors primary",
			form:      url.Values{"order": {"33, 22"}},
			wantOrder: []int{11, 33, 22},
		},
		{
			name:       "explicit order cannot move primary later",
			form:       url.Values{"order": {"33, 11, 22"}},
			wantReject: true,
			wantFlash:  productPrimaryImageAnchoredMessage,
		},
		{
			name:       "move up cannot displace primary",
			form:       url.Values{"image_id": {"22"}, "direction": {"up"}},
			wantReject: true,
			wantFlash:  productPrimaryImageAnchoredMessage,
		},
		{
			name:       "move down cannot displace primary",
			form:       url.Values{"image_id": {"11"}, "direction": {"down"}},
			wantReject: true,
			wantFlash:  productPrimaryImageAnchoredMessage,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotOrder []int
			partner := &productGalleryPartnerStub{
				listFn: func(context.Context, *partnersvc.Actor, int) ([]db.ProductImage, error) {
					return images, nil
				},
				reorderFn: func(_ context.Context, _ *partnersvc.Actor, _ int, ids []int) error {
					gotOrder = append([]int(nil), ids...)
					return nil
				},
			}
			req := productGalleryTestUser(httptest.NewRequest(http.MethodPost, "/products/42/images/reorder", strings.NewReader(tc.form.Encode())), domain.RolePartner)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.SetPathValue("id", "42")
			rec := httptest.NewRecorder()
			PartnerProductImageReorder(&app.App{Partner: partner}).ServeHTTP(rec, req)

			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/products/42/edit" {
				t.Fatalf("redirect = %d %q; want 302 /products/42/edit", rec.Code, rec.Header().Get("Location"))
			}
			flash := decodeFlash(t, rec)
			if tc.wantReject {
				if flash.Kind != "danger" || !strings.Contains(flash.Message, tc.wantFlash) {
					t.Fatalf("flash = %+v; want danger %q", flash, tc.wantFlash)
				}
				if partner.reorderCalls != 0 {
					t.Fatalf("reorder calls = %d; want 0", partner.reorderCalls)
				}
				return
			}
			if flash.Kind != "success" || !strings.Contains(flash.Message, "order updated") {
				t.Fatalf("flash = %+v; want success order updated", flash)
			}
			if len(gotOrder) != len(tc.wantOrder) {
				t.Fatalf("reorder = %v; want %v", gotOrder, tc.wantOrder)
			}
			for i := range tc.wantOrder {
				if gotOrder[i] != tc.wantOrder[i] {
					t.Fatalf("reorder = %v; want %v", gotOrder, tc.wantOrder)
				}
			}
			if partner.listCalls != 1 {
				t.Fatalf("ListProductImages calls = %d; want 1", partner.listCalls)
			}
		})
	}

}

func TestPartnerProductImageDelete(t *testing.T) {
	var gotProductID, gotImageID int
	partner := &productGalleryPartnerStub{
		deleteFn: func(_ context.Context, actor *partnersvc.Actor, productID, imageID int) error {
			if actor == nil || actor.ID != 5 || actor.Role != domain.RolePartner {
				t.Fatalf("actor = %+v; want partner 5", actor)
			}
			gotProductID, gotImageID = productID, imageID
			return nil
		},
	}
	req := productGalleryTestUser(httptest.NewRequest(http.MethodPost, "/products/42/images/9/delete", nil), domain.RolePartner)
	req.SetPathValue("id", "42")
	req.SetPathValue("imageID", "9")
	rec := httptest.NewRecorder()
	PartnerProductImageDelete(&app.App{Partner: partner}).ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/products/42/edit" {
		t.Fatalf("redirect = %d %q; want 302 /products/42/edit", rec.Code, rec.Header().Get("Location"))
	}
	if gotProductID != 42 || gotImageID != 9 {
		t.Fatalf("DeleteProductImage ids = %d/%d; want 42/9", gotProductID, gotImageID)
	}
	if flash := decodeFlash(t, rec); flash.Kind != "success" || !strings.Contains(flash.Message, "image removed") {
		t.Fatalf("flash = %+v; want success image removed", flash)
	}
}

func TestProductMediaRequestLimitAllowsGalleryUploads(t *testing.T) {
	for _, tc := range []struct {
		name      string
		method    string
		host      string
		path      string
		wantLimit int64
	}{
		{name: "partner gallery upload", method: http.MethodPost, host: "partner.localhost:6969", path: "/products/42/images", wantLimit: maxProductMediaRequestBytes},
		{name: "gallery reorder is not an upload", method: http.MethodPost, host: "partner.localhost:6969", path: "/products/42/images/reorder", wantLimit: 0},
		{name: "gallery delete is not an upload", method: http.MethodPost, host: "partner.localhost:6969", path: "/products/42/images/9/delete", wantLimit: 0},
		{name: "non-numeric product id", method: http.MethodPost, host: "partner.localhost:6969", path: "/products/abc/images", wantLimit: 0},
		{name: "non-partner host", method: http.MethodPost, host: "localhost:6969", path: "/products/42/images", wantLimit: 0},
		{name: "get request", method: http.MethodGet, host: "partner.localhost:6969", path: "/products/42/images", wantLimit: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Host = tc.host
			req.Header.Set("Content-Type", "multipart/form-data; boundary=xyz")
			if got := ProductMediaRequestLimit(req); got != tc.wantLimit {
				t.Fatalf("ProductMediaRequestLimit() = %d; want %d", got, tc.wantLimit)
			}
		})
	}
}

func TestPartnerProductEditRendersGalleryControls(t *testing.T) {
	images := []db.ProductImage{
		{ID: 11, URL: "/media/product-images/11", AltText: "Front view", DisplayOrder: 0},
		{ID: 22, URL: "/media/product-images/22", AltText: "Side view", DisplayOrder: 1},
	}
	partner := &productGalleryPartnerStub{
		optionsFn: func(context.Context, *partnersvc.Actor) (partnersvc.ProductsData, error) {
			return partnersvc.ProductsData{Settings: partnersvc.StoreSettings{StoreName: "Lamp Shop"}}, nil
		},
		editFn: func(context.Context, *partnersvc.Actor, string) (int, partnersvc.ProductInput, error) {
			return 42, partnersvc.ProductInput{Name: "Desk lamp", Price: "10", Stock: "2", ImageURL: "/media/product-images/11"}, nil
		},
		listFn: func(context.Context, *partnersvc.Actor, int) ([]db.ProductImage, error) {
			return images, nil
		},
	}
	a := &app.App{
		Partner:   partner,
		Auth:      &productGalleryAuthStub{},
		Templates: productGalleryTestTemplates(t),
	}
	req := productGalleryTestUser(httptest.NewRequest(http.MethodGet, "/products/42/edit", nil), domain.RolePartner)
	req.SetPathValue("id", "42")
	rec := httptest.NewRecorder()
	PartnerProductEdit(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Product image gallery",
		`src="/media/product-images/11"`,
		`src="/media/product-images/22"`,
		`alt="Side view"`,
		`action="/products/42/images/reorder"`,
		`action="/products/42/images/22/delete"`,
		`action="/products/42/images"`,
		`enctype="multipart/form-data"`,
		`for="gallery-image"`,
		`name="alt_text"`,
		`for="gallery-alt-text"`,
		"Move earlier",
		"Move later",
		"Remove",
		"Add gallery image",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("partner product edit missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `action="/products/42/images/11/delete"`) {
		t.Fatalf("primary image is still in the sortable gallery list:\n%s", body)
	}
}

func TestPartnerProductEditShowsGalleryFlash(t *testing.T) {
	tooMany := &productGalleryPartnerStub{
		addFn: func(context.Context, *partnersvc.Actor, int, partnersvc.ProductImageUpload) (db.ProductImage, error) {
			return db.ProductImage{}, db.ErrTooManyProductImages
		},
	}
	uploadReq := productGalleryTestUser(productGalleryMultipart(t, "", productGalleryTestImage(t)), domain.RolePartner)
	uploadReq.SetPathValue("id", "42")
	uploadRec := httptest.NewRecorder()
	PartnerProductImageUpload(&app.App{Partner: tooMany}).ServeHTTP(uploadRec, uploadReq)

	var flashCookie *http.Cookie
	for _, cookie := range uploadRec.Result().Cookies() {
		if cookie.Name == flashCookieName {
			flashCookie = cookie
			break
		}
	}
	if flashCookie == nil {
		t.Fatal("upload did not set a flash cookie")
	}

	partner := &productGalleryPartnerStub{
		editFn: func(context.Context, *partnersvc.Actor, string) (int, partnersvc.ProductInput, error) {
			return 42, partnersvc.ProductInput{Name: "Desk lamp", Price: "10", Stock: "2"}, nil
		},
		listFn: func(context.Context, *partnersvc.Actor, int) ([]db.ProductImage, error) {
			return nil, nil
		},
	}
	a := &app.App{
		Partner:   partner,
		Auth:      &productGalleryAuthStub{},
		Templates: productGalleryTestTemplates(t),
	}
	req := productGalleryTestUser(httptest.NewRequest(http.MethodGet, "/products/42/edit", nil), domain.RolePartner)
	req.AddCookie(flashCookie)
	req.SetPathValue("id", "42")
	rec := httptest.NewRecorder()
	PartnerProductEdit(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, productGalleryLimitMessage) {
		t.Fatalf("edit page missing gallery flash %q:\n%s", productGalleryLimitMessage, body)
	}
	if !strings.Contains(body, "notice-error") {
		t.Fatalf("gallery error flash did not render as danger:\n%s", body)
	}
}

func TestPartnerProductEditHidesGalleryUploadWhenFull(t *testing.T) {
	images := make([]db.ProductImage, 6)
	for i := range images {
		images[i] = db.ProductImage{ID: i + 1, URL: "/media/product-images/" + string(rune('1'+i)), DisplayOrder: i}
	}
	partner := &productGalleryPartnerStub{
		editFn: func(context.Context, *partnersvc.Actor, string) (int, partnersvc.ProductInput, error) {
			return 42, partnersvc.ProductInput{Name: "Desk lamp", Price: "10", Stock: "2"}, nil
		},
		listFn: func(context.Context, *partnersvc.Actor, int) ([]db.ProductImage, error) {
			return images, nil
		},
	}
	a := &app.App{
		Partner:   partner,
		Auth:      &productGalleryAuthStub{},
		Templates: productGalleryTestTemplates(t),
	}
	req := productGalleryTestUser(httptest.NewRequest(http.MethodGet, "/products/42/edit", nil), domain.RolePartner)
	req.SetPathValue("id", "42")
	rec := httptest.NewRecorder()
	PartnerProductEdit(a).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, `action="/products/42/images"`) {
		t.Fatalf("full gallery still renders an upload form:\n%s", body)
	}
	if !strings.Contains(body, "This gallery is full") {
		t.Fatalf("full gallery missing limit guidance:\n%s", body)
	}
}

func TestProductDetailRendersGalleryThumbnails(t *testing.T) {
	product := &catalogsvc.Product{
		ID:       42,
		Name:     "Desk lamp",
		Slug:     "desk-lamp",
		Price:    1000,
		Currency: "KES",
		ImageURL: "/media/product-images/11",
		ImageAlt: "Front view",
		Images: []db.ProductImage{
			{ID: 11, URL: "/media/product-images/11", AltText: "Front view"},
			{ID: 22, URL: "/media/product-images/22", AltText: "Side view"},
		},
	}
	catalog := &productGalleryCatalogStub{
		productBySlugFn: func(_ context.Context, slug string) (*catalogsvc.Product, error) {
			if slug != "desk-lamp" {
				t.Fatalf("slug = %q; want desk-lamp", slug)
			}
			return product, nil
		},
	}
	a := &app.App{
		Catalog:   catalog,
		Auth:      &productGalleryAuthStub{},
		Templates: productGalleryTestTemplates(t),
	}
	rec := httptest.NewRecorder()
	ProductDetail(a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/products/desk-lamp", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`class="detail__thumbs"`,
		`src="/media/product-images/11"`,
		`alt="Front view"`,
		`src="/media/product-images/22"`,
		`alt="Side view"`,
		`aria-current="true"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("product detail missing %q:\n%s", want, body)
		}
	}
}
