package partner

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
)

type productEditStoreFake struct {
	store
	products        map[int]db.Product
	partnerIDs      map[int]int
	partners        []db.Partner
	listPartnersErr error
	updateErr       error
	updateCalls     []db.Product
	createCalls     []db.Product
	lastCtx         context.Context
}

func (s *productEditStoreFake) GetProductByID(_ context.Context, id int) (*db.Product, error) {
	product, ok := s.products[id]
	if !ok {
		return nil, nil
	}
	return &product, nil
}

func (s *productEditStoreFake) PartnerIDForUser(_ context.Context, userID int) (int, error) {
	return s.partnerIDs[userID], nil
}

func (s *productEditStoreFake) ListPartners(context.Context) ([]db.Partner, error) {
	return s.partners, s.listPartnersErr
}

func (s *productEditStoreFake) GetStoreSettings(context.Context) (*db.StoreSettings, error) {
	return &db.StoreSettings{StoreName: "Test Store", StoreSlug: "test-store"}, nil
}

func (s *productEditStoreFake) GetCommerceSettings(context.Context) (db.CommerceSettings, error) {
	return db.CommerceSettings{Currency: "USD"}, nil
}

func (s *productEditStoreFake) CreateProductForActor(_ context.Context, product db.Product, _ int, _ string) (int64, error) {
	s.createCalls = append(s.createCalls, product)
	return 99, nil
}

func (s *productEditStoreFake) UpdateProductForActor(ctx context.Context, product db.Product, _ int, _ string) error {
	s.lastCtx = ctx
	s.updateCalls = append(s.updateCalls, product)
	if s.updateErr != nil {
		return s.updateErr
	}
	s.products[product.ID] = product
	return nil
}

func productEditProduct(partnerID int) db.Product {
	return db.Product{
		ID:            42,
		Name:          "Original",
		Slug:          "original",
		Description:   "original description",
		Price:         1000,
		Currency:      "USD",
		StockQuantity: 5,
		PartnerID:     sql.NullInt64{Int64: int64(partnerID), Valid: partnerID > 0},
		PartnerName:   "Partner",
	}
}

func productEditFake(partnerID int) *productEditStoreFake {
	return &productEditStoreFake{
		products:   map[int]db.Product{42: productEditProduct(partnerID)},
		partnerIDs: map[int]int{},
		partners: []db.Partner{
			{ID: 7, Name: "Seven", Status: "active"},
			{ID: 8, Name: "Eight", Status: "active"},
			{ID: 9, Name: "Nine", Status: "suspended"},
		},
	}
}

func productEditInput(partnerID string) ProductInput {
	return ProductInput{
		Name:        "Updated",
		Description: "updated description",
		Price:       "12.50",
		Stock:       "3",
		PartnerID:   partnerID,
	}
}

func lastProductUpdate(t *testing.T, fake *productEditStoreFake) db.Product {
	t.Helper()
	if len(fake.updateCalls) != 1 {
		t.Fatalf("store update calls = %d, want 1", len(fake.updateCalls))
	}
	return fake.updateCalls[0]
}

func productAuditEntry(t *testing.T, ctx context.Context) db.AuditEntry {
	t.Helper()
	entry, ok := db.AuditEntryFromContext(ctx)
	if !ok {
		t.Fatal("update did not attach an audit entry")
	}
	return entry
}

func TestUpdateProductForActor_AdminAndStaffReassignPartner(t *testing.T) {
	for _, role := range []string{domain.RoleAdmin, domain.RoleStaff} {
		t.Run(role, func(t *testing.T) {
			fake := productEditFake(7)
			svc := newWithStore(fake)
			actor := &Actor{ID: 11, Role: role}

			if err := svc.UpdateProductForActor(t.Context(), actor, "42", productEditInput("8")); err != nil {
				t.Fatalf("update: %v", err)
			}
			updated := lastProductUpdate(t, fake)
			if !updated.PartnerID.Valid || updated.PartnerID.Int64 != 8 {
				t.Fatalf("partner = %+v, want 8", updated.PartnerID)
			}
			if updated.Name != "Updated" || updated.Price != 1250 || updated.StockQuantity != 3 {
				t.Fatalf("updated product = %+v", updated)
			}
			audit := productAuditEntry(t, fake.lastCtx)
			if audit.ActorUserID != actor.ID || audit.Action != "product.update" ||
				audit.TargetType != "product" || audit.TargetID != 42 ||
				!strings.Contains(audit.Details, "partner=7 -> 8") {
				t.Fatalf("audit = %+v", audit)
			}
		})
	}
}

func TestUpdateProductForActor_AdminClearsPartnerToMarketplace(t *testing.T) {
	fake := productEditFake(7)
	svc := newWithStore(fake)
	actor := &Actor{ID: 11, Role: domain.RoleAdmin}

	if err := svc.UpdateProductForActor(t.Context(), actor, "42", productEditInput("")); err != nil {
		t.Fatalf("update: %v", err)
	}
	updated := lastProductUpdate(t, fake)
	if updated.PartnerID.Valid {
		t.Fatalf("partner = %+v, want marketplace", updated.PartnerID)
	}
	audit := productAuditEntry(t, fake.lastCtx)
	if !strings.Contains(audit.Details, "partner=7 -> marketplace") {
		t.Fatalf("audit details = %q", audit.Details)
	}
}

func TestUpdateProductForActor_RejectsInvalidPartner(t *testing.T) {
	cases := []struct {
		name      string
		partnerID string
	}{
		{"missing", "99"},
		{"suspended", "9"},
		{"non-numeric", "not-a-partner"},
		{"zero", "0"},
		{"negative", "-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := productEditFake(7)
			svc := newWithStore(fake)
			err := svc.UpdateProductForActor(t.Context(), &Actor{ID: 11, Role: domain.RoleAdmin}, "42", productEditInput(tc.partnerID))
			if !errors.Is(err, ErrInvalidPartner) {
				t.Fatalf("err = %v, want ErrInvalidPartner", err)
			}
			if len(fake.updateCalls) != 0 {
				t.Fatalf("invalid partner reached store: %+v", fake.updateCalls)
			}
		})
	}
}

func TestUpdateProductForActor_PartnerActorCannotChangeOwner(t *testing.T) {
	t.Run("empty partner input keeps current partner", func(t *testing.T) {
		fake := productEditFake(7)
		fake.partnerIDs[10] = 7
		svc := newWithStore(fake)
		actor := &Actor{ID: 10, Role: domain.RolePartner}

		if err := svc.UpdateProductForActor(t.Context(), actor, "42", productEditInput("")); err != nil {
			t.Fatalf("update: %v", err)
		}
		updated := lastProductUpdate(t, fake)
		if !updated.PartnerID.Valid || updated.PartnerID.Int64 != 7 {
			t.Fatalf("partner = %+v, want 7", updated.PartnerID)
		}
		if updated.Name != "Updated" || updated.Price != 1250 {
			t.Fatalf("editable fields not updated: %+v", updated)
		}
		audit := productAuditEntry(t, fake.lastCtx)
		if strings.Contains(audit.Details, "partner=") {
			t.Fatalf("partner change recorded for partner actor: %q", audit.Details)
		}
	})

	t.Run("matching partner input is allowed", func(t *testing.T) {
		fake := productEditFake(7)
		fake.partnerIDs[10] = 7
		svc := newWithStore(fake)
		actor := &Actor{ID: 10, Role: domain.RolePartner}

		if err := svc.UpdateProductForActor(t.Context(), actor, "42", productEditInput("7")); err != nil {
			t.Fatalf("update: %v", err)
		}
		updated := lastProductUpdate(t, fake)
		if !updated.PartnerID.Valid || updated.PartnerID.Int64 != 7 {
			t.Fatalf("partner = %+v, want 7", updated.PartnerID)
		}
	})

	for _, tc := range []struct {
		name      string
		partnerID string
	}{
		{"different partner", "8"},
		{"invalid partner", "not-a-partner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := productEditFake(7)
			fake.partnerIDs[10] = 7
			svc := newWithStore(fake)
			actor := &Actor{ID: 10, Role: domain.RolePartner}

			err := svc.UpdateProductForActor(t.Context(), actor, "42", productEditInput(tc.partnerID))
			if !errors.Is(err, ErrForbiddenProductEdit) {
				t.Fatalf("err = %v, want ErrForbiddenProductEdit", err)
			}
			if len(fake.updateCalls) != 0 {
				t.Fatalf("forbidden partner edit reached store: %+v", fake.updateCalls)
			}
		})
	}
}

func TestProductForEdit_PopulatesPartnerForRoundTripUpdates(t *testing.T) {
	fake := productEditFake(7)
	svc := newWithStore(fake)
	actor := &Actor{ID: 11, Role: domain.RoleAdmin}

	id, input, err := svc.ProductForEdit(t.Context(), actor, "42")
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if id != 42 || input.PartnerID != "7" {
		t.Fatalf("id=%d input partner=%q", id, input.PartnerID)
	}
	input.Name = "Round trip"
	input.Price = "13.00"
	input.Stock = "2"
	if err := svc.UpdateProductForActor(t.Context(), actor, "42", input); err != nil {
		t.Fatalf("update from edit input: %v", err)
	}
	updated := lastProductUpdate(t, fake)
	if !updated.PartnerID.Valid || updated.PartnerID.Int64 != 7 {
		t.Fatalf("partner = %+v, want preserved 7", updated.PartnerID)
	}
	if updated.Name != "Round trip" || updated.Price != 1300 {
		t.Fatalf("updated product = %+v", updated)
	}
}

func TestUpdateProductForActor_MapsDatabaseInvalidPartner(t *testing.T) {
	fake := productEditFake(7)
	fake.updateErr = db.ErrInvalidPartner
	svc := newWithStore(fake)

	err := svc.UpdateProductForActor(t.Context(), &Actor{ID: 11, Role: domain.RoleAdmin}, "42", productEditInput("8"))
	if !errors.Is(err, ErrInvalidPartner) {
		t.Fatalf("err = %v, want ErrInvalidPartner", err)
	}
}

func TestCreateProductForActor_AdminValidatesPartner(t *testing.T) {
	input := CreateProductInput{Name: "New product", Price: "10.00", Stock: "1"}

	for _, tc := range []struct {
		name      string
		partnerID string
		wantID    int64
		wantErr   error
	}{
		{name: "active partner", partnerID: "8", wantID: 8},
		{name: "marketplace", partnerID: "", wantID: 0},
		{name: "suspended partner", partnerID: "9", wantErr: ErrInvalidPartner},
		{name: "missing partner", partnerID: "99", wantErr: ErrInvalidPartner},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := productEditFake(0)
			svc := newWithStore(fake)
			input.PartnerID = tc.partnerID

			err := svc.CreateProductForActor(t.Context(), &Actor{ID: 11, Role: domain.RoleAdmin}, input)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if len(fake.createCalls) != 0 {
					t.Fatalf("invalid partner reached store: %+v", fake.createCalls)
				}
				return
			}
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			if len(fake.createCalls) != 1 {
				t.Fatalf("create calls = %d, want 1", len(fake.createCalls))
			}
			got := fake.createCalls[0].PartnerID
			if tc.wantID == 0 {
				if got.Valid {
					t.Fatalf("partner = %+v, want marketplace", got)
				}
			} else if !got.Valid || got.Int64 != tc.wantID {
				t.Fatalf("partner = %+v, want %d", got, tc.wantID)
			}
		})
	}
}

func TestUpdateProductForActor_KeepsCurrentSuspendedPartner(t *testing.T) {
	fake := productEditFake(9)
	svc := newWithStore(fake)
	actor := &Actor{ID: 11, Role: domain.RoleAdmin}

	if err := svc.UpdateProductForActor(t.Context(), actor, "42", productEditInput("9")); err != nil {
		t.Fatalf("keep suspended partner: %v", err)
	}
	updated := lastProductUpdate(t, fake)
	if !updated.PartnerID.Valid || updated.PartnerID.Int64 != 9 {
		t.Fatalf("partner = %+v, want preserved 9", updated.PartnerID)
	}
	if audit := productAuditEntry(t, fake.lastCtx); strings.Contains(audit.Details, "partner=") {
		t.Fatalf("unchanged suspended partner recorded a partner change: %q", audit.Details)
	}

	input := productEditInput("8")
	if err := svc.UpdateProductForActor(t.Context(), actor, "42", input); err != nil {
		t.Fatalf("reassign to active partner: %v", err)
	}
	if len(fake.updateCalls) != 2 {
		t.Fatalf("store update calls = %d, want 2", len(fake.updateCalls))
	}
	updated = fake.updateCalls[1]
	if !updated.PartnerID.Valid || updated.PartnerID.Int64 != 8 {
		t.Fatalf("partner = %+v, want active 8", updated.PartnerID)
	}

	fake = productEditFake(9)
	svc = newWithStore(fake)
	if err := svc.UpdateProductForActor(t.Context(), actor, "42", productEditInput("")); err != nil {
		t.Fatalf("move suspended product to marketplace: %v", err)
	}
	updated = lastProductUpdate(t, fake)
	if updated.PartnerID.Valid {
		t.Fatalf("partner = %+v, want marketplace", updated.PartnerID)
	}
}

func TestProductForEdit_IncludesPartnerName(t *testing.T) {
	fake := productEditFake(9)
	svc := newWithStore(fake)

	_, input, err := svc.ProductForEdit(t.Context(), &Actor{ID: 11, Role: domain.RoleStaff}, "42")
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if input.PartnerID != "9" || input.PartnerName != "Partner" {
		t.Fatalf("partner input = %q/%q, want 9/Partner", input.PartnerID, input.PartnerName)
	}
}
