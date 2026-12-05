package partner

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strconv"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
)

type galleryUnitStoreFake struct {
	store
	products      map[int]db.Product
	partnerIDs    map[int]int
	partnerErr    error
	listImages    map[int][]db.ProductImage
	listErr       error
	addErr        error
	deleteErr     error
	reorderErr    error
	listCalls     int
	addCalls      int
	deleteCalls   int
	reorderCalls  int
	lastAdd       db.ProductImage
	lastDelete    [2]int
	lastReorder   []int
	lastProductID int
}

func (s *galleryUnitStoreFake) GetProductByID(_ context.Context, id int) (*db.Product, error) {
	product, ok := s.products[id]
	if !ok {
		return nil, nil
	}
	return &product, nil
}

func (s *galleryUnitStoreFake) PartnerIDForUser(_ context.Context, userID int) (int, error) {
	return s.partnerIDs[userID], s.partnerErr
}

func (s *galleryUnitStoreFake) ListProductImages(_ context.Context, productID int) ([]db.ProductImage, error) {
	s.listCalls++
	s.lastProductID = productID
	return s.listImages[productID], s.listErr
}

func (s *galleryUnitStoreFake) AddProductImage(_ context.Context, productID int, image db.ProductImage) (db.ProductImage, error) {
	s.addCalls++
	s.lastProductID = productID
	s.lastAdd = image
	if s.addErr != nil {
		return db.ProductImage{}, s.addErr
	}
	image.ID = 100 + s.addCalls
	image.ProductID = productID
	image.URL = "/media/product-images/" + strconv.Itoa(image.ID)
	return image, nil
}

func (s *galleryUnitStoreFake) DeleteProductImage(_ context.Context, productID, imageID int) error {
	s.deleteCalls++
	s.lastProductID = productID
	s.lastDelete = [2]int{productID, imageID}
	return s.deleteErr
}

func (s *galleryUnitStoreFake) ReorderProductImages(_ context.Context, productID int, imageIDs []int) error {
	s.reorderCalls++
	s.lastProductID = productID
	s.lastReorder = append([]int(nil), imageIDs...)
	return s.reorderErr
}

func galleryUnitProduct(id, partnerID int) db.Product {
	return db.Product{ID: id, Name: "Gallery Product", PartnerID: sql.NullInt64{Int64: int64(partnerID), Valid: partnerID > 0}}
}

func galleryUnitStore(t *testing.T, product db.Product, actorID, partnerID int) *galleryUnitStoreFake {
	t.Helper()
	fake := &galleryUnitStoreFake{
		products:   map[int]db.Product{product.ID: product},
		partnerIDs: map[int]int{actorID: partnerID},
		listImages: map[int][]db.ProductImage{
			product.ID: {{ID: 7, ProductID: product.ID, URL: "/media/product-images/7", DisplayOrder: 0}},
		},
	}
	return fake
}

func TestProductGalleryServiceOwnership(t *testing.T) {
	product := galleryUnitProduct(42, 7)
	owner := &Actor{ID: 10, Role: domain.RolePartner}
	fake := galleryUnitStore(t, product, owner.ID, 7)
	svc := newWithStore(fake)

	images, err := svc.ListProductImages(t.Context(), owner, product.ID)
	if err != nil {
		t.Fatalf("owner list: %v", err)
	}
	if len(images) != 1 || images[0].ID != 7 || fake.lastProductID != product.ID {
		t.Fatalf("owner list = %+v product=%d", images, fake.lastProductID)
	}

	data := []byte("\x89PNG\r\n\x1a\nimage")
	added, err := svc.AddProductImage(t.Context(), owner, product.ID, ProductImageUpload{ContentType: "image/png", Data: data})
	if err != nil {
		t.Fatalf("owner add: %v", err)
	}
	if added.ID == 0 || fake.lastProductID != product.ID || fake.lastAdd.AltText != product.Name ||
		fake.lastAdd.ContentType != "image/png" || !bytes.Equal(fake.lastAdd.Data, data) {
		t.Fatalf("owner add = %+v store image = %+v product=%d", added, fake.lastAdd, fake.lastProductID)
	}
	if err := svc.DeleteProductImage(t.Context(), owner, product.ID, added.ID); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
	if fake.lastDelete != [2]int{product.ID, added.ID} {
		t.Fatalf("delete store call = %v", fake.lastDelete)
	}
	if err := svc.ReorderProductImages(t.Context(), owner, product.ID, []int{7, added.ID}); err != nil {
		t.Fatalf("owner reorder: %v", err)
	}
	if len(fake.lastReorder) != 2 || fake.lastReorder[0] != 7 || fake.lastReorder[1] != added.ID {
		t.Fatalf("reorder store call = %v", fake.lastReorder)
	}

	outsider := &Actor{ID: 11, Role: domain.RolePartner}
	fake.partnerIDs[outsider.ID] = 8
	beforeCalls := fake.listCalls + fake.addCalls + fake.deleteCalls + fake.reorderCalls
	if _, err := svc.ListProductImages(t.Context(), outsider, product.ID); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("outsider list error = %v", err)
	}
	if _, err := svc.AddProductImage(t.Context(), outsider, product.ID, ProductImageUpload{ContentType: "image/png", Data: data}); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("outsider add error = %v", err)
	}
	if err := svc.DeleteProductImage(t.Context(), outsider, product.ID, 7); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("outsider delete error = %v", err)
	}
	if err := svc.ReorderProductImages(t.Context(), outsider, product.ID, []int{7}); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("outsider reorder error = %v", err)
	}
	if calls := fake.listCalls + fake.addCalls + fake.deleteCalls + fake.reorderCalls; calls != beforeCalls {
		t.Fatalf("outsider reached gallery store: calls %d -> %d", beforeCalls, calls)
	}

	for _, actor := range []*Actor{{ID: 1, Role: domain.RoleAdmin}, {ID: 2, Role: domain.RoleStaff}} {
		if _, err := svc.ListProductImages(t.Context(), actor, product.ID); err != nil {
			t.Fatalf("%s list: %v", actor.Role, err)
		}
		if _, err := svc.AddProductImage(t.Context(), actor, product.ID, ProductImageUpload{ContentType: "image/png", Data: data}); err != nil {
			t.Fatalf("%s add: %v", actor.Role, err)
		}
		if err := svc.DeleteProductImage(t.Context(), actor, product.ID, 7); err != nil {
			t.Fatalf("%s delete: %v", actor.Role, err)
		}
		if err := svc.ReorderProductImages(t.Context(), actor, product.ID, []int{7}); err != nil {
			t.Fatalf("%s reorder: %v", actor.Role, err)
		}
	}

	for _, actor := range []*Actor{nil, {ID: 3, Role: domain.RoleUser}, {ID: 4, Role: domain.RoleCourier}, {ID: 0, Role: domain.RolePartner}} {
		if _, err := svc.ListProductImages(t.Context(), actor, product.ID); !errors.Is(err, ErrProductNotFound) {
			t.Fatalf("invalid actor %+v list error = %v", actor, err)
		}
		if _, err := svc.AddProductImage(t.Context(), actor, product.ID, ProductImageUpload{ContentType: "image/png", Data: data}); !errors.Is(err, ErrProductNotFound) {
			t.Fatalf("invalid actor %+v add error = %v", actor, err)
		}
		if err := svc.DeleteProductImage(t.Context(), actor, product.ID, 7); !errors.Is(err, ErrProductNotFound) {
			t.Fatalf("invalid actor %+v delete error = %v", actor, err)
		}
		if err := svc.ReorderProductImages(t.Context(), actor, product.ID, []int{7}); !errors.Is(err, ErrProductNotFound) {
			t.Fatalf("invalid actor %+v reorder error = %v", actor, err)
		}
	}
}

func TestProductGalleryServiceLimitAndStoreErrors(t *testing.T) {
	product := galleryUnitProduct(42, 7)
	actor := &Actor{ID: 10, Role: domain.RolePartner}

	fake := galleryUnitStore(t, product, actor.ID, 7)
	fake.addErr = db.ErrTooManyProductImages
	if _, err := newWithStore(fake).AddProductImage(t.Context(), actor, product.ID, ProductImageUpload{ContentType: "image/jpeg", Data: []byte("jpeg")}); !errors.Is(err, db.ErrTooManyProductImages) {
		t.Fatalf("add at limit error = %v, want ErrTooManyProductImages", err)
	}

	fake = galleryUnitStore(t, product, actor.ID, 7)
	if _, err := newWithStore(fake).AddProductImage(t.Context(), actor, product.ID, ProductImageUpload{ContentType: "image/gif", Data: []byte("gif")}); !errors.Is(err, ErrInvalidProductImage) {
		t.Fatalf("invalid image error = %v, want ErrInvalidProductImage", err)
	}
	if fake.addCalls != 0 {
		t.Fatal("invalid image reached store")
	}

	fake.deleteErr = db.ErrProductNotFound
	if err := newWithStore(fake).DeleteProductImage(t.Context(), actor, product.ID, 999); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("delete missing error = %v, want ErrProductNotFound", err)
	}

	fake.reorderErr = db.ErrProductNotFound
	if err := newWithStore(fake).ReorderProductImages(t.Context(), actor, product.ID, []int{7, 999}); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("invalid reorder error = %v, want ErrProductNotFound", err)
	}
}
