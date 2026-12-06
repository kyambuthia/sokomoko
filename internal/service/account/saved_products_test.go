package account

import (
	"context"
	"errors"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/money"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

func TestSavedProducts(t *testing.T) {
	ctx := context.Background()
	products := []db.Product{
		{
			ID:            42,
			Name:          "Blue Shirt",
			Slug:          "blue-shirt",
			Price:         1250,
			Currency:      "USD",
			StockQuantity: 3,
			Category:      "Clothing",
			PartnerName:   "Acme",
			Images: []db.ProductImage{
				{URL: "/media/product-images/42"},
			},
		},
		{
			ID:            43,
			Name:          "Red Mug",
			Slug:          "red-mug",
			Price:         500,
			Currency:      "USD",
			StockQuantity: 0,
			PartnerName:   "Acme",
			Images: []db.ProductImage{
				{URL: "/media/product-images/43", AltText: "A red mug"},
			},
		},
	}
	var gotUserID int
	svc := New(&mockAccountStore{
		listSavedProductsFn: func(_ context.Context, userID int) ([]db.Product, error) {
			gotUserID = userID
			return products, nil
		},
	})

	saved, err := svc.SavedProducts(ctx, 7)
	if err != nil {
		t.Fatalf("SavedProducts: %v", err)
	}
	if gotUserID != 7 {
		t.Fatalf("store user id = %d; want 7", gotUserID)
	}
	if len(saved) != 2 {
		t.Fatalf("SavedProducts returned %d products; want 2", len(saved))
	}
	first := saved[0]
	if first.ID != 42 || first.Name != "Blue Shirt" || first.Slug != "blue-shirt" ||
		first.Price != money.Cents(1250) || first.Currency != "USD" ||
		first.StockQuantity != 3 || !first.InStock || first.Category != "Clothing" ||
		first.PartnerName != "Acme" {
		t.Fatalf("unexpected saved product: %+v", first)
	}
	if want := ui.ProductImageURL(products[0].PrimaryImage(), products[0].Slug, products[0].Name, ""); first.ImageURL != want {
		t.Fatalf("ImageURL = %q; want %q", first.ImageURL, want)
	}
	if first.ImageAlt != "Blue Shirt" {
		t.Fatalf("ImageAlt = %q; want product name fallback", first.ImageAlt)
	}
	if saved[1].InStock || saved[1].ImageAlt != "A red mug" {
		t.Fatalf("unexpected second saved product: %+v", saved[1])
	}
}

func TestSavedProducts_ErrorAndInvalidUser(t *testing.T) {
	ctx := context.Background()
	customErr := errors.New("db down")
	svc := New(&mockAccountStore{
		listSavedProductsFn: func(context.Context, int) ([]db.Product, error) {
			return nil, customErr
		},
	})
	if _, err := svc.SavedProducts(ctx, 7); !errors.Is(err, customErr) {
		t.Fatalf("SavedProducts error = %v; want %v", err, customErr)
	}

	svc = New(&mockAccountStore{
		listSavedProductsFn: func(context.Context, int) ([]db.Product, error) {
			t.Fatal("store should not be called for an invalid user")
			return nil, nil
		},
	})
	saved, err := svc.SavedProducts(ctx, 0)
	if err != nil || saved == nil || len(saved) != 0 {
		t.Fatalf("SavedProducts invalid user = %v, %v; want empty non-nil, nil", saved, err)
	}
}

func TestSaveProduct(t *testing.T) {
	ctx := context.Background()

	t.Run("invalid IDs return ErrProductNotFound without touching store", func(t *testing.T) {
		svc := New(&mockAccountStore{
			saveProductFn: func(context.Context, int, int) error {
				t.Fatal("store should not be called for invalid IDs")
				return nil
			},
		})
		for _, ids := range [][2]int{{0, 1}, {1, 0}, {-1, 2}, {2, -1}} {
			if err := svc.SaveProduct(ctx, ids[0], ids[1]); !errors.Is(err, ErrProductNotFound) {
				t.Fatalf("SaveProduct(%d, %d) error = %v; want ErrProductNotFound", ids[0], ids[1], err)
			}
		}
	})

	t.Run("success and store errors", func(t *testing.T) {
		var gotUserID, gotProductID int
		svc := New(&mockAccountStore{
			saveProductFn: func(_ context.Context, userID, productID int) error {
				gotUserID, gotProductID = userID, productID
				return nil
			},
		})
		if err := svc.SaveProduct(ctx, 5, 9); err != nil {
			t.Fatalf("SaveProduct: %v", err)
		}
		if gotUserID != 5 || gotProductID != 9 {
			t.Fatalf("store called with (%d, %d); want (5, 9)", gotUserID, gotProductID)
		}

		svc = New(&mockAccountStore{
			saveProductFn: func(context.Context, int, int) error {
				return db.ErrProductNotFound
			},
		})
		if err := svc.SaveProduct(ctx, 5, 9); !errors.Is(err, ErrProductNotFound) {
			t.Fatalf("SaveProduct error = %v; want ErrProductNotFound", err)
		}

		customErr := errors.New("db down")
		svc = New(&mockAccountStore{
			saveProductFn: func(context.Context, int, int) error {
				return customErr
			},
		})
		if err := svc.SaveProduct(ctx, 5, 9); !errors.Is(err, customErr) {
			t.Fatalf("SaveProduct error = %v; want %v", err, customErr)
		}
	})
}

func TestUnsaveProduct(t *testing.T) {
	ctx := context.Background()

	svc := New(&mockAccountStore{
		unsaveProductFn: func(context.Context, int, int) error {
			t.Fatal("store should not be called for invalid IDs")
			return nil
		},
	})
	for _, ids := range [][2]int{{0, 1}, {1, 0}, {-1, -2}} {
		if err := svc.UnsaveProduct(ctx, ids[0], ids[1]); !errors.Is(err, ErrProductNotFound) {
			t.Fatalf("UnsaveProduct(%d, %d) error = %v; want ErrProductNotFound", ids[0], ids[1], err)
		}
	}

	var gotUserID, gotProductID int
	svc = New(&mockAccountStore{
		unsaveProductFn: func(_ context.Context, userID, productID int) error {
			gotUserID, gotProductID = userID, productID
			return nil
		},
	})
	if err := svc.UnsaveProduct(ctx, 5, 9); err != nil {
		t.Fatalf("UnsaveProduct: %v", err)
	}
	if gotUserID != 5 || gotProductID != 9 {
		t.Fatalf("store called with (%d, %d); want (5, 9)", gotUserID, gotProductID)
	}

	customErr := errors.New("db down")
	svc = New(&mockAccountStore{
		unsaveProductFn: func(context.Context, int, int) error {
			return customErr
		},
	})
	if err := svc.UnsaveProduct(ctx, 5, 9); !errors.Is(err, customErr) {
		t.Fatalf("UnsaveProduct error = %v; want %v", err, customErr)
	}
}

func TestIsProductSaved(t *testing.T) {
	ctx := context.Background()

	svc := New(&mockAccountStore{
		isProductSavedFn: func(context.Context, int, int) (bool, error) {
			t.Fatal("store should not be called for invalid IDs")
			return false, nil
		},
	})
	for _, ids := range [][2]int{{0, 1}, {1, 0}, {-1, -2}} {
		saved, err := svc.IsProductSaved(ctx, ids[0], ids[1])
		if err != nil || saved {
			t.Fatalf("IsProductSaved(%d, %d) = %v, %v; want false, nil", ids[0], ids[1], saved, err)
		}
	}

	var gotUserID, gotProductID int
	svc = New(&mockAccountStore{
		isProductSavedFn: func(_ context.Context, userID, productID int) (bool, error) {
			gotUserID, gotProductID = userID, productID
			return true, nil
		},
	})
	saved, err := svc.IsProductSaved(ctx, 5, 9)
	if err != nil || !saved {
		t.Fatalf("IsProductSaved = %v, %v; want true, nil", saved, err)
	}
	if gotUserID != 5 || gotProductID != 9 {
		t.Fatalf("store called with (%d, %d); want (5, 9)", gotUserID, gotProductID)
	}

	customErr := errors.New("db down")
	svc = New(&mockAccountStore{
		isProductSavedFn: func(context.Context, int, int) (bool, error) {
			return false, customErr
		},
	})
	if _, err := svc.IsProductSaved(ctx, 5, 9); !errors.Is(err, customErr) {
		t.Fatalf("IsProductSaved error = %v; want %v", err, customErr)
	}
}
