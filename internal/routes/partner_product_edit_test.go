package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	partnersvc "github.com/kyambuthia/sokomoko/internal/service/partner"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

type partnerProductEditTestStub struct {
	app.PartnerService
	options     partnersvc.ProductsData
	currentID   int
	current     partnersvc.ProductInput
	gallery     []db.ProductImage
	updateErr   error
	updateFn    func(context.Context, *partnersvc.Actor, string, partnersvc.ProductInput) error
	gotActor    *partnersvc.Actor
	gotID       string
	gotInput    partnersvc.ProductInput
	updateCalls int
}

func (s *partnerProductEditTestStub) ProductOptionsForActor(context.Context, *partnersvc.Actor) (partnersvc.ProductsData, error) {
	return s.options, nil
}

func (s *partnerProductEditTestStub) ProductForEdit(context.Context, *partnersvc.Actor, string) (int, partnersvc.ProductInput, error) {
	id := s.currentID
	if id == 0 {
		id = 42
	}
	return id, s.current, nil
}

func (s *partnerProductEditTestStub) ListProductImages(context.Context, *partnersvc.Actor, int) ([]db.ProductImage, error) {
	return s.gallery, nil
}

func (s *partnerProductEditTestStub) UpdateProductForActor(ctx context.Context, actor *partnersvc.Actor, id string, input partnersvc.ProductInput) error {
	s.updateCalls++
	s.gotActor = actor
	s.gotID = id
	s.gotInput = input
	if s.updateFn != nil {
		return s.updateFn(ctx, actor, id, input)
	}
	return s.updateErr
}

type partnerProductEditTestAuth struct {
	app.AuthService
}

func (s *partnerProductEditTestAuth) CSRFToken(*http.Request) string { return "csrf-test" }

func partnerProductEditTestTemplates(t *testing.T) *ui.Templates {
	t.Helper()
	templates, err := ui.ParseTemplatesWithDemo(false)
	if err != nil {
		t.Fatal(err)
	}
	return templates
}

func partnerProductEditTestOptions() partnersvc.ProductsData {
	return partnersvc.ProductsData{
		Settings: partnersvc.StoreSettings{StoreName: "Main Store"},
		Partners: []partnersvc.PartnerOption{
			{ID: 7, Name: "Seven"},
			{ID: 8, Name: "Eight"},
		},
	}
}

func partnerProductEditTestApp(t *testing.T, partner *partnerProductEditTestStub) *app.App {
	t.Helper()
	return &app.App{
		Partner:   partner,
		Auth:      &partnerProductEditTestAuth{},
		Templates: partnerProductEditTestTemplates(t),
	}
}

func partnerProductEditTestRequest(method, role string, form url.Values) *http.Request {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	var req *http.Request
	if body == nil {
		req = httptest.NewRequest(method, "/products/42/edit", nil)
	} else {
		req = httptest.NewRequest(method, "/products/42/edit", body)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.SetPathValue("id", "42")
	return req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 5, Role: role}))
}

func partnerProductEditTestForm(partnerID string) url.Values {
	return url.Values{
		"name":           {"Desk lamp"},
		"description":    {"A bright desk lamp"},
		"price":          {"10.00"},
		"stock_quantity": {"2"},
		"partner_id":     {partnerID},
	}
}

func TestPartnerProductEditAdminRendersPartnerSelectWithCurrentPartner(t *testing.T) {
	partner := &partnerProductEditTestStub{
		options: partnerProductEditTestOptions(),
		current: partnersvc.ProductInput{
			Name: "Desk lamp", Price: "10.00", Stock: "2", PartnerID: "7",
		},
	}
	req := partnerProductEditTestRequest(http.MethodGet, domain.RoleAdmin, nil)
	rec := httptest.NewRecorder()

	PartnerProductEdit(partnerProductEditTestApp(t, partner)).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<label class="label" for="partner_id">Partner</label>`,
		`<select class="select" id="partner_id" name="partner_id">`,
		`<option value="">Marketplace</option>`,
		`<option value="7" selected>Seven</option>`,
		`<option value="8">Eight</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("edit page missing %q:\n%s", want, body)
		}
	}
}

func TestPartnerProductEditAdminKeepsSuspendedCurrentPartnerSelected(t *testing.T) {
	partner := &partnerProductEditTestStub{
		options: partnerProductEditTestOptions(),
		current: partnersvc.ProductInput{
			Name: "Desk lamp", Price: "10.00", Stock: "2", PartnerID: "9", PartnerName: "Nine",
		},
	}
	req := partnerProductEditTestRequest(http.MethodGet, domain.RoleAdmin, nil)
	rec := httptest.NewRecorder()

	PartnerProductEdit(partnerProductEditTestApp(t, partner)).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<option value="9" selected>Nine (suspended)</option>`,
		`<option value="7">Seven</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("edit page missing %q:\n%s", want, body)
		}
	}
	if strings.Count(body, `value="9"`) != 1 {
		t.Fatalf("suspended partner rendered more than once:\n%s", body)
	}
}

func TestPartnerProductEditAdminReassignsProduct(t *testing.T) {
	partner := &partnerProductEditTestStub{
		options: partnerProductEditTestOptions(),
		current: partnersvc.ProductInput{
			Name: "Desk lamp", Price: "10.00", Stock: "2", PartnerID: "7",
		},
	}
	req := partnerProductEditTestRequest(http.MethodPost, domain.RoleAdmin, partnerProductEditTestForm("8"))
	rec := httptest.NewRecorder()

	PartnerProductEdit(partnerProductEditTestApp(t, partner)).ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/products" {
		t.Fatalf("redirect = %d %q; want 302 /products", rec.Code, rec.Header().Get("Location"))
	}
	flash := decodeFlash(t, rec)
	if flash.Kind != "success" || flash.Message != "Product updated" {
		t.Fatalf("flash = %+v; want success Product updated", flash)
	}
	if partner.updateCalls != 1 || partner.gotID != "42" {
		t.Fatalf("update calls/id = %d/%q; want 1/42", partner.updateCalls, partner.gotID)
	}
	if partner.gotActor == nil || partner.gotActor.ID != 5 || partner.gotActor.Role != domain.RoleAdmin {
		t.Fatalf("update actor = %+v; want admin 5", partner.gotActor)
	}
	if partner.gotInput.PartnerID != "8" {
		t.Fatalf("update partner = %q; want 8", partner.gotInput.PartnerID)
	}
}

func TestPartnerProductEditAdminClearsPartnerToMarketplace(t *testing.T) {
	partner := &partnerProductEditTestStub{
		options: partnerProductEditTestOptions(),
		current: partnersvc.ProductInput{
			Name: "Desk lamp", Price: "10.00", Stock: "2", PartnerID: "7",
		},
	}
	req := partnerProductEditTestRequest(http.MethodPost, domain.RoleAdmin, partnerProductEditTestForm(""))
	rec := httptest.NewRecorder()

	PartnerProductEdit(partnerProductEditTestApp(t, partner)).ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/products" {
		t.Fatalf("redirect = %d %q; want 302 /products", rec.Code, rec.Header().Get("Location"))
	}
	if flash := decodeFlash(t, rec); flash.Kind != "success" || flash.Message != "Product updated" {
		t.Fatalf("flash = %+v; want success Product updated", flash)
	}
	if partner.updateCalls != 1 {
		t.Fatalf("update calls = %d; want 1", partner.updateCalls)
	}
	if partner.gotInput.PartnerID != "" {
		t.Fatalf("update partner = %q; want marketplace", partner.gotInput.PartnerID)
	}
}

func TestPartnerProductEditInvalidPartnerRendersBadRequest(t *testing.T) {
	partner := &partnerProductEditTestStub{
		options:   partnerProductEditTestOptions(),
		updateErr: partnersvc.ErrInvalidPartner,
		current: partnersvc.ProductInput{
			Name: "Desk lamp", Price: "10.00", Stock: "2", PartnerID: "7",
		},
	}
	req := partnerProductEditTestRequest(http.MethodPost, domain.RoleAdmin, partnerProductEditTestForm("9"))
	rec := httptest.NewRecorder()

	PartnerProductEdit(partnerProductEditTestApp(t, partner)).ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d; want 400: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "Selected partner is invalid or inactive.") {
		t.Fatalf("edit page missing invalid partner message:\n%s", body)
	}
}

func TestPartnerProductEditValidationErrorKeepsSubmittedPartner(t *testing.T) {
	partner := &partnerProductEditTestStub{
		options:   partnerProductEditTestOptions(),
		updateErr: partnersvc.ErrInvalidPartner,
		current: partnersvc.ProductInput{
			Name: "Desk lamp", Price: "10.00", Stock: "2", PartnerID: "7",
		},
	}
	req := partnerProductEditTestRequest(http.MethodPost, domain.RoleAdmin, partnerProductEditTestForm("8"))
	rec := httptest.NewRecorder()

	PartnerProductEdit(partnerProductEditTestApp(t, partner)).ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d; want 400: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `option value="8" selected`) {
		t.Fatalf("re-rendered form did not keep submitted partner:\n%s", body)
	}
	if !strings.Contains(body, "Selected partner is invalid or inactive.") {
		t.Fatalf("edit page missing invalid partner message:\n%s", body)
	}
}

func TestPartnerProductEditPartnerSeesReadOnlyStore(t *testing.T) {
	partner := &partnerProductEditTestStub{
		options: partnersvc.ProductsData{
			Settings: partnersvc.StoreSettings{StoreName: "Partner Shop"},
			Partners: []partnersvc.PartnerOption{{ID: 7, Name: "Partner Shop"}},
		},
		current: partnersvc.ProductInput{
			Name: "Desk lamp", Price: "10.00", Stock: "2", PartnerID: "7",
		},
	}
	req := partnerProductEditTestRequest(http.MethodGet, domain.RolePartner, nil)
	rec := httptest.NewRecorder()

	PartnerProductEdit(partnerProductEditTestApp(t, partner)).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<span class="label">Store</span>`) ||
		!strings.Contains(body, `<p class="small">Partner Shop</p>`) {
		t.Fatalf("partner edit missing read-only store name:\n%s", body)
	}
	if strings.Contains(body, `id="partner_id"`) || strings.Contains(body, `name="partner_id"`) {
		t.Fatalf("partner edit rendered partner selector:\n%s", body)
	}
}

func TestPartnerProductEditPartnerCannotChangePartner(t *testing.T) {
	partner := &partnerProductEditTestStub{
		options: partnersvc.ProductsData{
			Settings: partnersvc.StoreSettings{StoreName: "Partner Shop"},
			Partners: []partnersvc.PartnerOption{{ID: 7, Name: "Partner Shop"}},
		},
		current: partnersvc.ProductInput{
			Name: "Desk lamp", Price: "10.00", Stock: "2", PartnerID: "7",
		},
		updateErr: partnersvc.ErrForbiddenProductEdit,
	}
	req := partnerProductEditTestRequest(http.MethodPost, domain.RolePartner, partnerProductEditTestForm("8"))
	rec := httptest.NewRecorder()

	PartnerProductEdit(partnerProductEditTestApp(t, partner)).ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d; want 403: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Only platform admins and staff can change a product partner.") {
		t.Fatalf("edit page missing forbidden partner message:\n%s", body)
	}
	if partner.updateCalls != 1 || partner.gotInput.PartnerID != "8" {
		t.Fatalf("update calls/partner = %d/%q; want 1/8", partner.updateCalls, partner.gotInput.PartnerID)
	}
}
