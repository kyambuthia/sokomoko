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

func productImageBlobKey(t *testing.T, s *Store, imageID int) string {
	t.Helper()
	var key string
	if err := s.DB.QueryRow(
		`SELECT COALESCE(blob_key, '') FROM product_image_blobs WHERE product_image_id = $1`,
		imageID,
	).Scan(&key); err != nil {
		t.Fatalf("read image blob key: %v", err)
	}
	return key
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

func TestUpdateProduct_ReplacingPrimaryUploadKeepsGalleryImages(t *testing.T) {
	s := newTestStore(t)
	productID := mustCreateProduct(t, s, 1000, 5)
	oldPrimary := mustAddProductImage(t, s, productID, productGalleryImage(t, 0))
	gallery := mustAddProductImage(t, s, productID, productGalleryImage(t, 1))
	bundled := mustAddProductImage(t, s, productID, ProductImage{URL: "/static/bundled.png", AltText: "Bundled"})
	oldPrimaryKey := productImageBlobKey(t, s, oldPrimary.ID)
	galleryKey := productImageBlobKey(t, s, gallery.ID)

	product, err := s.GetProductByID(t.Context(), productID)
	if err != nil || product == nil {
		t.Fatalf("get product: %v", err)
	}
	product.Images = append([]ProductImage{{
		AltText: "Replacement primary", ContentType: "image/jpeg", Data: []byte("\xff\xd8\xff\xe0replacement"),
	}}, product.Images...)
	if err := s.UpdateProduct(t.Context(), *product); err != nil {
		t.Fatalf("replace primary image: %v", err)
	}

	images, err := s.ListProductImages(t.Context(), productID)
	if err != nil {
		t.Fatalf("list images: %v", err)
	}
	if len(images) != 3 {
		t.Fatalf("images = %d, want 3: %+v", len(images), images)
	}
	if images[0].ID == oldPrimary.ID {
		t.Fatalf("old primary image %d was not replaced: %+v", oldPrimary.ID, images)
	}
	wantTail := []int{gallery.ID, bundled.ID}
	for i, wantID := range wantTail {
		if images[i+1].ID != wantID {
			t.Fatalf("image %d = %+v, want id %d", i+1, images[i+1], wantID)
		}
	}
	for i, image := range images {
		if image.DisplayOrder != i {
			t.Fatalf("image %d position = %d, want %d", i, image.DisplayOrder, i)
		}
	}
	if oldPrimaryKey == "" || galleryKey == "" {
		t.Fatal("uploaded images did not use blob keys")
	}
	if exists, err := s.blobs.Exists(t.Context(), oldPrimaryKey); err != nil || exists {
		t.Fatalf("old primary blob %q exists=%v err=%v", oldPrimaryKey, exists, err)
	}
	if exists, err := s.blobs.Exists(t.Context(), galleryKey); err != nil || !exists {
		t.Fatalf("gallery blob %q exists=%v err=%v", galleryKey, exists, err)
	}
	if exists, err := s.blobs.Exists(t.Context(), productImageBlobKey(t, s, images[0].ID)); err != nil || !exists {
		t.Fatalf("replacement primary blob exists=%v err=%v", exists, err)
	}
}

func TestUpdateProduct_UploadKeepsBundledPrimaryAsGalleryImage(t *testing.T) {
	s := newTestStore(t)
	productID := mustCreateProduct(t, s, 1000, 5)
	bundledPrimary := mustAddProductImage(t, s, productID, ProductImage{URL: "/static/primary.png", AltText: "Bundled primary"})
	gallery := mustAddProductImage(t, s, productID, productGalleryImage(t, 1))
	galleryKey := productImageBlobKey(t, s, gallery.ID)

	product, err := s.GetProductByID(t.Context(), productID)
	if err != nil || product == nil {
		t.Fatalf("get product: %v", err)
	}
	product.Images = append([]ProductImage{{
		AltText: "Uploaded primary", ContentType: "image/jpeg", Data: []byte("\xff\xd8\xff\xe0uploaded"),
	}}, product.Images...)
	if err := s.UpdateProduct(t.Context(), *product); err != nil {
		t.Fatalf("upload primary: %v", err)
	}

	images, err := s.ListProductImages(t.Context(), productID)
	if err != nil {
		t.Fatalf("list images: %v", err)
	}
	if len(images) != 3 || images[1].ID != bundledPrimary.ID || images[2].ID != gallery.ID {
		t.Fatalf("images = %+v, want uploaded primary, bundled %d, gallery %d", images, bundledPrimary.ID, gallery.ID)
	}
	for i, image := range images {
		if image.DisplayOrder != i {
			t.Fatalf("image %d position = %d, want %d", i, image.DisplayOrder, i)
		}
	}
	if images[1].URL != "/static/primary.png" {
		t.Fatalf("bundled primary URL = %q, want preserved", images[1].URL)
	}
	if exists, err := s.blobs.Exists(t.Context(), galleryKey); err != nil || !exists {
		t.Fatalf("gallery blob %q exists=%v err=%v", galleryKey, exists, err)
	}
}

func TestUpdateProduct_RemoveUploadedImagesKeepsGalleryImages(t *testing.T) {
	s := newTestStore(t)
	productID := mustCreateProduct(t, s, 1000, 5)
	oldPrimary := mustAddProductImage(t, s, productID, productGalleryImage(t, 0))
	gallery := mustAddProductImage(t, s, productID, productGalleryImage(t, 1))
	bundled := mustAddProductImage(t, s, productID, ProductImage{URL: "/static/bundled.png", AltText: "Bundled"})
	oldPrimaryKey := productImageBlobKey(t, s, oldPrimary.ID)
	galleryKey := productImageBlobKey(t, s, gallery.ID)

	product, err := s.GetProductByID(t.Context(), productID)
	if err != nil || product == nil {
		t.Fatalf("get product: %v", err)
	}
	product.RemoveUploadedImages = true
	if err := s.UpdateProduct(t.Context(), *product); err != nil {
		t.Fatalf("remove uploaded image: %v", err)
	}

	images, err := s.ListProductImages(t.Context(), productID)
	if err != nil {
		t.Fatalf("list images: %v", err)
	}
	want := []int{gallery.ID, bundled.ID}
	if len(images) != len(want) {
		t.Fatalf("images = %d, want %d: %+v", len(images), len(want), images)
	}
	for i, wantID := range want {
		if images[i].ID != wantID || images[i].DisplayOrder != i {
			t.Fatalf("image %d = %+v, want id %d position %d", i, images[i], wantID, i)
		}
	}
	if exists, err := s.blobs.Exists(t.Context(), oldPrimaryKey); err != nil || exists {
		t.Fatalf("old primary blob %q exists=%v err=%v", oldPrimaryKey, exists, err)
	}
	if exists, err := s.blobs.Exists(t.Context(), galleryKey); err != nil || !exists {
		t.Fatalf("gallery blob %q exists=%v err=%v", galleryKey, exists, err)
	}
}

func TestUpdateProduct_BlobDeletionWaitsForTransactionCommit(t *testing.T) {
	s := newTestStore(t)
	productID := mustCreateProduct(t, s, 1000, 5)
	primary := mustAddProductImage(t, s, productID, productGalleryImage(t, 0))
	primaryKey := productImageBlobKey(t, s, primary.ID)

	product, err := s.GetProductByID(t.Context(), productID)
	if err != nil || product == nil {
		t.Fatalf("get product: %v", err)
	}
	product.Images = append([]ProductImage{{
		AltText: "Invalid replacement", ContentType: "image/gif", Data: []byte("not allowed"),
	}}, product.Images...)
	if err := s.UpdateProduct(t.Context(), *product); !errors.Is(err, ErrInvalidProductImage) {
		t.Fatalf("update error = %v, want ErrInvalidProductImage", err)
	}
	if exists, err := s.blobs.Exists(t.Context(), primaryKey); err != nil || !exists {
		t.Fatalf("rolled-back primary blob %q exists=%v err=%v", primaryKey, exists, err)
	}
	images, err := s.ListProductImages(t.Context(), productID)
	if err != nil {
		t.Fatalf("list images: %v", err)
	}
	if len(images) != 1 || images[0].ID != primary.ID || images[0].DisplayOrder != 0 {
		t.Fatalf("rolled-back gallery = %+v, want primary %d at position 0", images, primary.ID)
	}
}
