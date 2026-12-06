package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	partnersvc "github.com/kyambuthia/sokomoko/internal/service/partner"
)

type stubProductPartnerService struct {
	app.PartnerService
	current     partnersvc.ProductInput
	editErr     error
	updateErr   error
	createErr   error
	updateCalls int
	createCalls int
	lastActor   *partnersvc.Actor
	lastProduct string
	lastUpdate  partnersvc.ProductInput
	lastCreate  partnersvc.CreateProductInput
}

func (s *stubProductPartnerService) ProductForEdit(_ context.Context, actor *partnersvc.Actor, id string) (int, partnersvc.ProductInput, error) {
	s.lastActor = actor
	s.lastProduct = id
	if s.editErr != nil {
		return 0, partnersvc.ProductInput{}, s.editErr
	}
	return 42, s.current, nil
}

func (s *stubProductPartnerService) UpdateProductForActor(_ context.Context, actor *partnersvc.Actor, id string, input partnersvc.ProductInput) error {
	s.updateCalls++
	s.lastActor = actor
	s.lastProduct = id
	s.lastUpdate = input
	if s.updateErr != nil {
		return s.updateErr
	}
	s.current = input
	return nil
}

func (s *stubProductPartnerService) CreateProductForActor(_ context.Context, actor *partnersvc.Actor, input partnersvc.CreateProductInput) error {
	s.createCalls++
	s.lastActor = actor
	s.lastCreate = input
	return s.createErr
}

func partnerProductInputWithPartner(partnerID string) partnersvc.ProductInput {
	return partnersvc.ProductInput{
		Name:        "Original name",
		Description: "Original description",
		Price:       "12.50",
		Stock:       "5",
		CategoryID:  "3",
		PartnerID:   partnerID,
	}
}

func patchPartnerProduct(t *testing.T, service app.PartnerService, user *auth.User, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := productGalleryMux(service, user, false)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, productGalleryRequest(http.MethodPatch, apiPrefix+"/partner/products/42", body))
	return rec
}

func TestPartnerProductPatchReassignsPartner(t *testing.T) {
	for _, role := range []string{domain.RoleAdmin, domain.RoleStaff} {
		t.Run(role+" reassigns to another partner", func(t *testing.T) {
			service := &stubProductPartnerService{current: partnerProductInputWithPartner("1")}
			rec := patchPartnerProduct(t, service, &auth.User{ID: 1, Role: role}, `{"partner_id":"2"}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
			}
			if service.updateCalls != 1 {
				t.Fatalf("update calls = %d; want 1", service.updateCalls)
			}
			if service.lastUpdate.PartnerID != "2" || service.current.PartnerID != "2" {
				t.Fatalf("partner = %q current = %q; want 2", service.lastUpdate.PartnerID, service.current.PartnerID)
			}
			if service.lastUpdate.Name != "Original name" || service.lastUpdate.Price != "12.50" {
				t.Fatalf("unrelated fields changed: %+v", service.lastUpdate)
			}
			if service.lastActor == nil || service.lastActor.ID != 1 || service.lastActor.Role != role {
				t.Fatalf("actor = %+v; want user 1 with role %s", service.lastActor, role)
			}
		})
	}
}

func TestPartnerProductPatchClearsPartner(t *testing.T) {
	service := &stubProductPartnerService{current: partnerProductInputWithPartner("1")}
	rec := patchPartnerProduct(t, service, &auth.User{ID: 1, Role: domain.RoleAdmin}, `{"partner_id":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if service.updateCalls != 1 {
		t.Fatalf("update calls = %d; want 1", service.updateCalls)
	}
	if service.lastUpdate.PartnerID != "" || service.current.PartnerID != "" {
		t.Fatalf("partner = %q current = %q; want empty Marketplace partner", service.lastUpdate.PartnerID, service.current.PartnerID)
	}
}

func TestPartnerProductPatchPreservesPartnerWhenOmitted(t *testing.T) {
	service := &stubProductPartnerService{current: partnerProductInputWithPartner("7")}
	rec := patchPartnerProduct(t, service, &auth.User{ID: 1, Role: domain.RoleAdmin}, `{"name":"Renamed"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if service.updateCalls != 1 {
		t.Fatalf("update calls = %d; want 1", service.updateCalls)
	}
	if service.lastUpdate.PartnerID != "7" || service.current.PartnerID != "7" {
		t.Fatalf("partner = %q current = %q; want preserved 7", service.lastUpdate.PartnerID, service.current.PartnerID)
	}
	if service.lastUpdate.Name != "Renamed" {
		t.Fatalf("name = %q; want Renamed", service.lastUpdate.Name)
	}
}

func TestPartnerProductPatchRejectsInvalidPartner(t *testing.T) {
	service := &stubProductPartnerService{
		current:   partnerProductInputWithPartner("1"),
		updateErr: partnersvc.ErrInvalidPartner,
	}
	rec := patchPartnerProduct(t, service, &auth.User{ID: 1, Role: domain.RoleAdmin}, `{"partner_id":"999"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d; want 400: %s", rec.Code, rec.Body.String())
	}
	if errBody := decodeErrEnvelope(t, rec); errBody.Code != "invalid_input" {
		t.Fatalf("error code = %q; want invalid_input", errBody.Code)
	}
	if service.updateCalls != 1 {
		t.Fatalf("update calls = %d; want 1", service.updateCalls)
	}
}

func TestPartnerUserProductPatchCannotReassignPartner(t *testing.T) {
	service := &stubProductPartnerService{
		current:   partnerProductInputWithPartner("1"),
		updateErr: partnersvc.ErrForbiddenProductEdit,
	}
	rec := patchPartnerProduct(t, service, &auth.User{ID: 11, Role: domain.RolePartner}, `{"partner_id":"2"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d; want 403: %s", rec.Code, rec.Body.String())
	}
	if errBody := decodeErrEnvelope(t, rec); errBody.Code != "forbidden" {
		t.Fatalf("error code = %q; want forbidden", errBody.Code)
	}
	if service.updateCalls != 1 {
		t.Fatalf("update calls = %d; want 1", service.updateCalls)
	}
	if service.lastUpdate.PartnerID != "2" {
		t.Fatalf("partner = %q; want request forwarded for service authorization", service.lastUpdate.PartnerID)
	}
}

func TestPartnerProductCreatePassesPartnerID(t *testing.T) {
	service := &stubProductPartnerService{}
	mux := productGalleryMux(service, &auth.User{ID: 1, Role: domain.RoleAdmin}, false)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, productGalleryRequest(http.MethodPost, apiPrefix+"/partner/products", `{"name":"New product","price":"12.50","stock":"5","partner_id":"2"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; want 201: %s", rec.Code, rec.Body.String())
	}
	if service.createCalls != 1 {
		t.Fatalf("create calls = %d; want 1", service.createCalls)
	}
	if service.lastCreate.PartnerID != "2" {
		t.Fatalf("partner = %q; want 2", service.lastCreate.PartnerID)
	}
}
