package db

import (
	"errors"
	"testing"
)

func TestSaveProduct_IdempotentAndRejectsUnavailableProducts(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)
	activePartnerID, _ := mustCreatePartnerNamed(t, s, "active")
	activeProductID := mustCreatePartnerProduct(t, s, activePartnerID)

	if err := s.SaveProduct(t.Context(), userID, activeProductID); err != nil {
		t.Fatalf("save product: %v", err)
	}
	if err := s.SaveProduct(t.Context(), userID, activeProductID); err != nil {
		t.Fatalf("save duplicate product: %v", err)
	}
	saved, err := s.IsProductSaved(t.Context(), userID, activeProductID)
	if err != nil || !saved {
		t.Fatalf("IsProductSaved = %v, %v; want true, nil", saved, err)
	}

	deletedProductID := mustCreateProduct(t, s, 1000, 1)
	if err := s.SaveProduct(t.Context(), userID, deletedProductID); err != nil {
		t.Fatalf("save product before delete: %v", err)
	}
	if err := s.DeleteProduct(t.Context(), deletedProductID); err != nil {
		t.Fatalf("delete product: %v", err)
	}
	if err := s.SaveProduct(t.Context(), userID, deletedProductID); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("save deleted product err = %v; want ErrProductNotFound", err)
	}

	if err := s.SaveProduct(t.Context(), userID, 1<<60); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("save missing product err = %v; want ErrProductNotFound", err)
	}

	suspendedPartnerID, _ := mustCreatePartnerNamed(t, s, "suspended")
	suspendedProductID := mustCreatePartnerProduct(t, s, suspendedPartnerID)
	if err := s.SaveProduct(t.Context(), userID, suspendedProductID); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("save suspended-partner product err = %v; want ErrProductNotFound", err)
	}

	if err := s.SaveProduct(t.Context(), 0, activeProductID); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("save with invalid user err = %v; want ErrProductNotFound", err)
	}
	if err := s.SaveProduct(t.Context(), userID, 0); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("save with invalid product err = %v; want ErrProductNotFound", err)
	}
}

func TestIsProductSavedAndSavedProductIDs_HideUnavailableProducts(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)

	activePartnerID, _ := mustCreatePartnerNamed(t, s, "active")
	activeProductID := mustCreatePartnerProduct(t, s, activePartnerID)

	deletedProductID := mustCreateProduct(t, s, 1000, 1)

	suspendPartnerID, _ := mustCreatePartnerNamed(t, s, "active")
	suspendedProductID := mustCreatePartnerProduct(t, s, suspendPartnerID)

	for _, productID := range []int{activeProductID, deletedProductID, suspendedProductID} {
		if err := s.SaveProduct(t.Context(), userID, productID); err != nil {
			t.Fatalf("save product %d: %v", productID, err)
		}
	}
	if err := s.DeleteProduct(t.Context(), deletedProductID); err != nil {
		t.Fatalf("delete product: %v", err)
	}
	if _, err := s.SetPartnerStatus(t.Context(), suspendPartnerID, "suspended"); err != nil {
		t.Fatalf("suspend partner: %v", err)
	}

	if saved, err := s.IsProductSaved(t.Context(), userID, activeProductID); err != nil || !saved {
		t.Fatalf("active IsProductSaved = %v, %v; want true, nil", saved, err)
	}
	for _, productID := range []int{deletedProductID, suspendedProductID} {
		if saved, err := s.IsProductSaved(t.Context(), userID, productID); err != nil || saved {
			t.Fatalf("hidden product %d IsProductSaved = %v, %v; want false, nil", productID, saved, err)
		}
	}
	if saved, err := s.IsProductSaved(t.Context(), 0, activeProductID); err != nil || saved {
		t.Fatalf("invalid user IsProductSaved = %v, %v; want false, nil", saved, err)
	}
	if saved, err := s.IsProductSaved(t.Context(), userID, 0); err != nil || saved {
		t.Fatalf("invalid product IsProductSaved = %v, %v; want false, nil", saved, err)
	}

	ids, err := s.SavedProductIDs(t.Context(), userID)
	if err != nil {
		t.Fatalf("SavedProductIDs: %v", err)
	}
	if len(ids) != 1 || !ids[activeProductID] {
		t.Fatalf("SavedProductIDs = %v; want only %d", ids, activeProductID)
	}
	if empty, err := s.SavedProductIDs(t.Context(), 0); err != nil || len(empty) != 0 {
		t.Fatalf("invalid-user SavedProductIDs = %v, %v; want empty, nil", empty, err)
	}
}

func TestListSavedProducts_OrdersAndFiltersUnavailableProducts(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)
	partnerID, partnerName := mustCreatePartnerNamed(t, s, "active")

	firstID := mustCreatePartnerProduct(t, s, partnerID)
	secondID := mustCreatePartnerProduct(t, s, partnerID)
	thirdID := mustCreatePartnerProduct(t, s, partnerID)

	if _, err := s.AddProductImage(t.Context(), firstID, ProductImage{
		URL: "/media/product-images/1", AltText: "First image",
	}); err != nil {
		t.Fatalf("add first product image: %v", err)
	}

	for _, productID := range []int{firstID, secondID, thirdID} {
		if err := s.SaveProduct(t.Context(), userID, productID); err != nil {
			t.Fatalf("save product %d: %v", productID, err)
		}
	}
	if _, err := s.DB.ExecContext(t.Context(),
		`UPDATE saved_products
		 SET created_at = CASE product_id
		     WHEN $2 THEN now() - interval '3 minutes'
		     WHEN $3 THEN now() - interval '2 minutes'
		     ELSE now() - interval '1 minute'
		 END
		 WHERE user_id = $1`,
		userID, firstID, secondID,
	); err != nil {
		t.Fatalf("set saved timestamps: %v", err)
	}

	products, err := s.ListSavedProducts(t.Context(), userID)
	if err != nil {
		t.Fatalf("ListSavedProducts: %v", err)
	}
	if len(products) != 3 {
		t.Fatalf("ListSavedProducts returned %d products; want 3", len(products))
	}
	wantOrder := []int{thirdID, secondID, firstID}
	for i, productID := range wantOrder {
		if products[i].ID != productID {
			t.Fatalf("products[%d].ID = %d; want %d", i, products[i].ID, productID)
		}
	}
	if products[2].PartnerName != partnerName {
		t.Fatalf("partner name = %q; want %q", products[2].PartnerName, partnerName)
	}
	if len(products[2].Images) != 1 || products[2].Images[0].AltText != "First image" {
		t.Fatalf("first product images = %+v", products[2].Images)
	}

	if err := s.DeleteProduct(t.Context(), secondID); err != nil {
		t.Fatalf("delete second product: %v", err)
	}
	if _, err := s.SetPartnerStatus(t.Context(), partnerID, "suspended"); err != nil {
		t.Fatalf("suspend partner: %v", err)
	}
	products, err = s.ListSavedProducts(t.Context(), userID)
	if err != nil {
		t.Fatalf("ListSavedProducts after hiding: %v", err)
	}
	if len(products) != 0 {
		t.Fatalf("ListSavedProducts after hiding returned %d products; want 0", len(products))
	}
	if products == nil {
		t.Fatal("ListSavedProducts returned a nil slice; want an empty slice")
	}
	if empty, err := s.ListSavedProducts(t.Context(), 0); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("invalid-user ListSavedProducts = %v, %v; want empty non-nil, nil", empty, err)
	}
}

func TestUnsaveProduct_IsIdempotent(t *testing.T) {
	s := newTestStore(t)
	userID := mustCreateUser(t, s, RoleUser)
	productID := mustCreateProduct(t, s, 1000, 1)

	if err := s.UnsaveProduct(t.Context(), userID, productID); err != nil {
		t.Fatalf("unsave never-saved product: %v", err)
	}
	if err := s.SaveProduct(t.Context(), userID, productID); err != nil {
		t.Fatalf("save product: %v", err)
	}
	if err := s.UnsaveProduct(t.Context(), userID, productID); err != nil {
		t.Fatalf("unsave product: %v", err)
	}
	if err := s.UnsaveProduct(t.Context(), userID, productID); err != nil {
		t.Fatalf("unsave product again: %v", err)
	}
	if saved, err := s.IsProductSaved(t.Context(), userID, productID); err != nil || saved {
		t.Fatalf("IsProductSaved after unsave = %v, %v; want false, nil", saved, err)
	}
}
