package db

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

func productGalleryImage(t *testing.T, index int) ProductImage {
	t.Helper()
	return ProductImage{
		AltText:     fmt.Sprintf("gallery image %d", index),
		ContentType: "image/jpeg",
		Data:        []byte(fmt.Sprintf("\xff\xd8\xff\xe0gallery-%d", index)),
	}
}

func mustAddProductImage(t *testing.T, s *Store, productID int, image ProductImage) ProductImage {
	t.Helper()
	added, err := s.AddProductImage(t.Context(), productID, image)
	if err != nil {
		t.Fatalf("add product image: %v", err)
	}
	return added
}

func TestProductGalleryAddEnforcesLimitAndOrdersImages(t *testing.T) {
	s := newTestStore(t)
	productID := mustCreateProduct(t, s, 1000, 5)

	added := make([]ProductImage, 0, MaxProductImages)
	for i := 0; i < MaxProductImages; i++ {
		image := mustAddProductImage(t, s, productID, productGalleryImage(t, i))
		if image.ID == 0 || image.ProductID != productID {
			t.Fatalf("added image %d = %+v", i, image)
		}
		if image.DisplayOrder != i {
			t.Fatalf("added image %d position = %d, want %d", i, image.DisplayOrder, i)
		}
		if want := fmt.Sprintf("/media/product-images/%d", image.ID); image.URL != want {
			t.Fatalf("added image %d url = %q, want %q", i, image.URL, want)
		}
		added = append(added, image)
	}

	images, err := s.ListProductImages(t.Context(), productID)
	if err != nil {
		t.Fatalf("list images: %v", err)
	}
	if len(images) != MaxProductImages {
		t.Fatalf("images = %d, want %d", len(images), MaxProductImages)
	}
	for i, image := range images {
		if image.ID != added[i].ID || image.DisplayOrder != i {
			t.Fatalf("image %d = %+v, want id %d position %d", i, image, added[i].ID, i)
		}
	}

	if _, err := s.AddProductImage(t.Context(), productID, productGalleryImage(t, MaxProductImages)); !errors.Is(err, ErrTooManyProductImages) {
		t.Fatalf("seventh image error = %v, want ErrTooManyProductImages", err)
	}
	images, err = s.ListProductImages(t.Context(), productID)
	if err != nil {
		t.Fatalf("list images after rejected add: %v", err)
	}
	if len(images) != MaxProductImages {
		t.Fatalf("images after rejected add = %d, want %d", len(images), MaxProductImages)
	}
}

func TestProductGalleryAddUsesConfiguredBlobStore(t *testing.T) {
	s := newTestStore(t)
	productID := mustCreateProduct(t, s, 1000, 5)
	image := mustAddProductImage(t, s, productID, productGalleryImage(t, 1))

	var blobKey string
	var inline []byte
	if err := s.DB.QueryRow(
		`SELECT COALESCE(blob_key, ''), data FROM product_image_blobs WHERE product_image_id = $1`,
		image.ID,
	).Scan(&blobKey, &inline); err != nil {
		t.Fatalf("read image blob: %v", err)
	}
	if blobKey == "" || len(inline) != 0 {
		t.Fatalf("blob-backed image key=%q inline=%d bytes", blobKey, len(inline))
	}
	exists, err := s.blobs.Exists(t.Context(), blobKey)
	if err != nil {
		t.Fatalf("check blob: %v", err)
	}
	if !exists {
		t.Fatalf("blob %q is missing", blobKey)
	}
}

func TestProductGalleryAddUsesInlineByteaWithoutBlobStore(t *testing.T) {
	s := newTestStore(t)
	s.blobs = nil
	productID := mustCreateProduct(t, s, 1000, 5)
	input := productGalleryImage(t, 1)
	image := mustAddProductImage(t, s, productID, input)

	var blobKey string
	var stored []byte
	if err := s.DB.QueryRow(
		`SELECT COALESCE(blob_key, ''), data FROM product_image_blobs WHERE product_image_id = $1`,
		image.ID,
	).Scan(&blobKey, &stored); err != nil {
		t.Fatalf("read inline image blob: %v", err)
	}
	if blobKey != "" || !bytes.Equal(stored, input.Data) {
		t.Fatalf("inline image key=%q stored=%d bytes", blobKey, len(stored))
	}
}

func TestProductGalleryReorder(t *testing.T) {
	s := newTestStore(t)
	productID := mustCreateProduct(t, s, 1000, 5)
	first := mustAddProductImage(t, s, productID, productGalleryImage(t, 1))
	second := mustAddProductImage(t, s, productID, productGalleryImage(t, 2))
	third := mustAddProductImage(t, s, productID, productGalleryImage(t, 3))

	if err := s.ReorderProductImages(t.Context(), productID, []int{third.ID, first.ID, second.ID}); err != nil {
		t.Fatalf("reorder: %v", err)
	}
	images, err := s.ListProductImages(t.Context(), productID)
	if err != nil {
		t.Fatalf("list after reorder: %v", err)
	}
	want := []int{third.ID, first.ID, second.ID}
	if len(images) != len(want) {
		t.Fatalf("images = %d, want %d", len(images), len(want))
	}
	for i, id := range want {
		if images[i].ID != id || images[i].DisplayOrder != i {
			t.Fatalf("image %d = %+v, want id %d position %d", i, images[i], id, i)
		}
	}

	otherProductID := mustCreateProduct(t, s, 1000, 5)
	foreign := mustAddProductImage(t, s, otherProductID, productGalleryImage(t, 4))
	invalid := [][]int{
		{third.ID, first.ID, first.ID},
		{third.ID, first.ID},
		{third.ID, first.ID, second.ID, foreign.ID},
		{foreign.ID, first.ID, second.ID},
	}
	for i, ids := range invalid {
		if err := s.ReorderProductImages(t.Context(), productID, ids); err == nil {
			t.Fatalf("invalid reorder %d (%v) succeeded", i, ids)
		}
		images, err := s.ListProductImages(t.Context(), productID)
		if err != nil {
			t.Fatalf("list after invalid reorder %d: %v", i, err)
		}
		for j, id := range want {
			if images[j].ID != id || images[j].DisplayOrder != j {
				t.Fatalf("invalid reorder %d changed gallery: %+v", i, images)
			}
		}
	}
}

func TestProductGalleryDeleteCompactsPositionsAndRemovesBlob(t *testing.T) {
	s := newTestStore(t)
	productID := mustCreateProduct(t, s, 1000, 5)
	first := mustAddProductImage(t, s, productID, productGalleryImage(t, 1))
	second := mustAddProductImage(t, s, productID, productGalleryImage(t, 2))
	third := mustAddProductImage(t, s, productID, productGalleryImage(t, 3))

	var blobKey string
	if err := s.DB.QueryRow(
		`SELECT COALESCE(blob_key, '') FROM product_image_blobs WHERE product_image_id = $1`,
		second.ID,
	).Scan(&blobKey); err != nil {
		t.Fatalf("read second image blob key: %v", err)
	}
	if err := s.DeleteProductImage(t.Context(), productID, second.ID); err != nil {
		t.Fatalf("delete image: %v", err)
	}

	images, err := s.ListProductImages(t.Context(), productID)
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	want := []int{first.ID, third.ID}
	if len(images) != len(want) {
		t.Fatalf("images = %d, want %d", len(images), len(want))
	}
	for i, id := range want {
		if images[i].ID != id || images[i].DisplayOrder != i {
			t.Fatalf("image %d = %+v, want id %d position %d", i, images[i], id, i)
		}
	}
	if blobKey != "" {
		exists, err := s.blobs.Exists(t.Context(), blobKey)
		if err != nil {
			t.Fatalf("check deleted blob: %v", err)
		}
		if exists {
			t.Fatalf("deleted blob %q still exists", blobKey)
		}
	}

	otherProductID := mustCreateProduct(t, s, 1000, 5)
	if err := s.DeleteProductImage(t.Context(), otherProductID, first.ID); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("delete foreign image error = %v, want ErrProductNotFound", err)
	}
	if err := s.DeleteProductImage(t.Context(), productID, second.ID); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("delete missing image error = %v, want ErrProductNotFound", err)
	}
}
