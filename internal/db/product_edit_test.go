package db

import (
	"database/sql"
	"errors"
	"testing"
)

func mustCreatePartnerNamed(t *testing.T, s *Store, status string) (int, string) {
	t.Helper()
	suffix := nextSuffix()
	name := "Partner " + suffix
	id, err := s.UpsertPartner(t.Context(), Partner{
		Name:   name,
		Slug:   "partner-" + suffix,
		Status: status,
	})
	if err != nil {
		t.Fatalf("create partner: %v", err)
	}
	return int(id), name
}

func mustCreatePartnerMember(t *testing.T, s *Store, partnerID int) int {
	t.Helper()
	userID := mustCreateUser(t, s, RolePartner)
	if _, err := s.DB.Exec(`INSERT INTO partner_users (user_id, partner_id) VALUES ($1, $2)`, userID, partnerID); err != nil {
		t.Fatalf("assign partner member: %v", err)
	}
	return userID
}

func mustCreatePartnerProduct(t *testing.T, s *Store, partnerID int) int {
	t.Helper()
	suffix := nextSuffix()
	id, err := s.CreateProduct(t.Context(), Product{
		Name:          "Partner Product " + suffix,
		Slug:          "partner-product-" + suffix,
		Description:   "partner product",
		Price:         1000,
		StockQuantity: 5,
		PartnerID:     sql.NullInt64{Int64: int64(partnerID), Valid: true},
	})
	if err != nil {
		t.Fatalf("create partner product: %v", err)
	}
	return int(id)
}

func TestUpdateProduct_ReassignsActivePartner(t *testing.T) {
	s := newTestStore(t)
	firstPartner, firstName := mustCreatePartnerNamed(t, s, "active")
	secondPartner, secondName := mustCreatePartnerNamed(t, s, "active")
	admin := mustCreateUser(t, s, RoleAdmin)
	staff := mustCreateUser(t, s, RoleStaff)
	productID := mustCreatePartnerProduct(t, s, firstPartner)

	product, err := s.GetProductByID(t.Context(), productID)
	if err != nil || product == nil {
		t.Fatalf("get product: %v", err)
	}
	if !product.PartnerID.Valid || int(product.PartnerID.Int64) != firstPartner || product.PartnerName != firstName {
		t.Fatalf("initial partner = %+v name=%q", product.PartnerID, product.PartnerName)
	}

	product.Name = "Reassigned by admin"
	product.PartnerID = sql.NullInt64{Int64: int64(secondPartner), Valid: true}
	if err := s.UpdateProductForActor(t.Context(), *product, admin, RoleAdmin); err != nil {
		t.Fatalf("admin reassign: %v", err)
	}
	updated, _ := s.GetProductByID(t.Context(), productID)
	if updated.Name != product.Name || !updated.PartnerID.Valid ||
		int(updated.PartnerID.Int64) != secondPartner || updated.PartnerName != secondName {
		t.Fatalf("after admin reassign = %+v partner=%+v name=%q", updated, updated.PartnerID, updated.PartnerName)
	}

	updated.Name = "Reassigned by staff"
	updated.PartnerID = sql.NullInt64{Int64: int64(firstPartner), Valid: true}
	if err := s.UpdateProductForActor(t.Context(), *updated, staff, RoleStaff); err != nil {
		t.Fatalf("staff reassign: %v", err)
	}
	updated, _ = s.GetProductByID(t.Context(), productID)
	if updated.Name != "Reassigned by staff" || !updated.PartnerID.Valid ||
		int(updated.PartnerID.Int64) != firstPartner || updated.PartnerName != firstName {
		t.Fatalf("after staff reassign = %+v partner=%+v name=%q", updated, updated.PartnerID, updated.PartnerName)
	}

	updated.PartnerID = sql.NullInt64{Int64: int64(secondPartner), Valid: true}
	if err := s.UpdateProduct(t.Context(), *updated); err != nil {
		t.Fatalf("unscoped reassign: %v", err)
	}
	updated, _ = s.GetProductByID(t.Context(), productID)
	if !updated.PartnerID.Valid || int(updated.PartnerID.Int64) != secondPartner || updated.PartnerName != secondName {
		t.Fatalf("after unscoped reassign = %+v partner=%+v name=%q", updated, updated.PartnerID, updated.PartnerName)
	}
}

func TestUpdateProduct_AdminClearsPartnerToMarketplace(t *testing.T) {
	s := newTestStore(t)
	partnerID, _ := mustCreatePartnerNamed(t, s, "active")
	admin := mustCreateUser(t, s, RoleAdmin)
	productID := mustCreatePartnerProduct(t, s, partnerID)

	product, _ := s.GetProductByID(t.Context(), productID)
	product.PartnerID = sql.NullInt64{}
	if err := s.UpdateProductForActor(t.Context(), *product, admin, RoleAdmin); err != nil {
		t.Fatalf("clear partner: %v", err)
	}
	updated, _ := s.GetProductByID(t.Context(), productID)
	if updated.PartnerID.Valid || updated.PartnerName != "" {
		t.Fatalf("partner after clear = %+v name=%q", updated.PartnerID, updated.PartnerName)
	}
}

func TestUpdateProduct_RejectsMissingOrSuspendedPartnerWithoutChanges(t *testing.T) {
	s := newTestStore(t)
	partnerID, _ := mustCreatePartnerNamed(t, s, "active")
	suspendedID, _ := mustCreatePartnerNamed(t, s, "suspended")
	admin := mustCreateUser(t, s, RoleAdmin)
	productID := mustCreatePartnerProduct(t, s, partnerID)

	cases := []struct {
		name      string
		partnerID sql.NullInt64
	}{
		{"missing", sql.NullInt64{Int64: 1 << 60, Valid: true}},
		{"suspended", sql.NullInt64{Int64: int64(suspendedID), Valid: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			product, _ := s.GetProductByID(t.Context(), productID)
			product.Name = "Should not change"
			product.Price = 9999
			product.PartnerID = tc.partnerID
			err := s.UpdateProductForActor(t.Context(), *product, admin, RoleAdmin)
			if !errors.Is(err, ErrInvalidPartner) {
				t.Fatalf("err = %v, want ErrInvalidPartner", err)
			}
			unchanged, _ := s.GetProductByID(t.Context(), productID)
			if unchanged.Name == "Should not change" || unchanged.Price != 1000 ||
				!unchanged.PartnerID.Valid || int(unchanged.PartnerID.Int64) != partnerID {
				t.Fatalf("product changed on rejected update: %+v partner=%+v", unchanged, unchanged.PartnerID)
			}
		})
	}
}

func TestUpdateProduct_PartnerCannotReassignOwnProduct(t *testing.T) {
	s := newTestStore(t)
	ownerID, _ := mustCreatePartnerNamed(t, s, "active")
	otherID, _ := mustCreatePartnerNamed(t, s, "active")
	memberID := mustCreatePartnerMember(t, s, ownerID)
	productID := mustCreatePartnerProduct(t, s, ownerID)

	product, _ := s.GetProductByID(t.Context(), productID)
	product.Name = "Renamed by owner"
	product.Price = 1500
	product.PartnerID = sql.NullInt64{Int64: int64(otherID), Valid: true}
	if err := s.UpdateProductForActor(t.Context(), *product, memberID, RolePartner); err != nil {
		t.Fatalf("owner update: %v", err)
	}
	updated, _ := s.GetProductByID(t.Context(), productID)
	if updated.Name != "Renamed by owner" || updated.Price != 1500 {
		t.Fatalf("editable fields not updated: %+v", updated)
	}
	if !updated.PartnerID.Valid || int(updated.PartnerID.Int64) != ownerID {
		t.Fatalf("partner changed by owner = %+v, want %d", updated.PartnerID, ownerID)
	}
}

func TestCreateProduct_MissingPartnerIsInvalidPartner(t *testing.T) {
	s := newTestStore(t)
	suffix := nextSuffix()
	_, err := s.CreateProduct(t.Context(), Product{
		Name:          "Missing Partner Product",
		Slug:          "missing-partner-" + suffix,
		Price:         1000,
		StockQuantity: 1,
		PartnerID:     sql.NullInt64{Int64: 1 << 60, Valid: true},
	})
	if !errors.Is(err, ErrInvalidPartner) {
		t.Fatalf("err = %v, want ErrInvalidPartner", err)
	}
}

func TestUpdateProduct_KeepsCurrentSuspendedPartner(t *testing.T) {
	s := newTestStore(t)
	suspendedID, _ := mustCreatePartnerNamed(t, s, "suspended")
	activeID, _ := mustCreatePartnerNamed(t, s, "active")
	admin := mustCreateUser(t, s, RoleAdmin)
	staff := mustCreateUser(t, s, RoleStaff)
	productID := mustCreatePartnerProduct(t, s, suspendedID)

	for _, actor := range []struct {
		id   int
		role string
	}{
		{admin, RoleAdmin},
		{staff, RoleStaff},
	} {
		product, _ := s.GetProductByID(t.Context(), productID)
		product.Name = "Edited while suspended " + actor.role
		product.Price = 1500
		if err := s.UpdateProductForActor(t.Context(), *product, actor.id, actor.role); err != nil {
			t.Fatalf("%s update suspended product: %v", actor.role, err)
		}
		updated, _ := s.GetProductByID(t.Context(), productID)
		if updated.Name != product.Name || updated.Price != 1500 ||
			!updated.PartnerID.Valid || int(updated.PartnerID.Int64) != suspendedID {
			t.Fatalf("%s updated product = %+v partner=%+v", actor.role, updated, updated.PartnerID)
		}
	}

	product, _ := s.GetProductByID(t.Context(), productID)
	product.PartnerID = sql.NullInt64{Int64: int64(activeID), Valid: true}
	if err := s.UpdateProductForActor(t.Context(), *product, admin, RoleAdmin); err != nil {
		t.Fatalf("move suspended product to active partner: %v", err)
	}
	product, _ = s.GetProductByID(t.Context(), productID)
	if !product.PartnerID.Valid || int(product.PartnerID.Int64) != activeID {
		t.Fatalf("partner after active reassignment = %+v, want %d", product.PartnerID, activeID)
	}
	product.PartnerID = sql.NullInt64{}
	if err := s.UpdateProductForActor(t.Context(), *product, admin, RoleAdmin); err != nil {
		t.Fatalf("clear partner to marketplace: %v", err)
	}
}

func TestUpdateProduct_RejectsSwitchToDifferentSuspendedPartner(t *testing.T) {
	s := newTestStore(t)
	activeID, _ := mustCreatePartnerNamed(t, s, "active")
	suspendedID, _ := mustCreatePartnerNamed(t, s, "suspended")
	admin := mustCreateUser(t, s, RoleAdmin)
	productID := mustCreatePartnerProduct(t, s, activeID)

	product, _ := s.GetProductByID(t.Context(), productID)
	product.PartnerID = sql.NullInt64{Int64: int64(suspendedID), Valid: true}
	if err := s.UpdateProductForActor(t.Context(), *product, admin, RoleAdmin); !errors.Is(err, ErrInvalidPartner) {
		t.Fatalf("err = %v, want ErrInvalidPartner", err)
	}
	unchanged, _ := s.GetProductByID(t.Context(), productID)
	if !unchanged.PartnerID.Valid || int(unchanged.PartnerID.Int64) != activeID {
		t.Fatalf("partner changed on rejected update = %+v, want %d", unchanged.PartnerID, activeID)
	}
}
