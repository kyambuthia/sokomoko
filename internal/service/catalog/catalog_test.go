package catalog

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/money"
)

type mockCatalogStore struct {
	getAllCategoriesFn                 func(ctx context.Context) ([]db.Category, error)
	getPublicProductBySlugFn           func(ctx context.Context, slug string) (*db.Product, error)
	getPublicProductImageByIDFn        func(ctx context.Context, id int) (*db.ProductImage, error)
	getPublicProductVideoByProductIDFn func(ctx context.Context, productID int) (*db.ProductVideo, error)
	listProductsFn                     func(ctx context.Context, filter db.ProductFilter) ([]db.Product, error)
	listProductsPageFn                 func(ctx context.Context, filter db.ProductFilter) ([]db.Product, int, error)
	countFilteredProductsFn            func(ctx context.Context, filter db.ProductFilter) (int, error)
	getPartnerBySlugFn                 func(ctx context.Context, slug string) (*db.Partner, error)
	listPartnersFn                     func(ctx context.Context) ([]db.Partner, error)
	partnerHasActiveUserFn             func(ctx context.Context, partnerID int) (bool, error)
}

func (m *mockCatalogStore) GetAllCategories(ctx context.Context) ([]db.Category, error) {
	if m.getAllCategoriesFn != nil {
		return m.getAllCategoriesFn(ctx)
	}
	return nil, nil
}

func (m *mockCatalogStore) GetPublicProductBySlug(ctx context.Context, slug string) (*db.Product, error) {
	if m.getPublicProductBySlugFn != nil {
		return m.getPublicProductBySlugFn(ctx, slug)
	}
	return nil, nil
}

func (m *mockCatalogStore) GetPublicProductImageByID(ctx context.Context, id int) (*db.ProductImage, error) {
	if m.getPublicProductImageByIDFn != nil {
		return m.getPublicProductImageByIDFn(ctx, id)
	}
	return nil, nil
}

func (m *mockCatalogStore) GetPublicProductVideoByProductID(ctx context.Context, productID int) (*db.ProductVideo, error) {
	if m.getPublicProductVideoByProductIDFn != nil {
		return m.getPublicProductVideoByProductIDFn(ctx, productID)
	}
	return nil, nil
}

func (m *mockCatalogStore) ListProducts(ctx context.Context, filter db.ProductFilter) ([]db.Product, error) {
	if m.listProductsFn != nil {
		return m.listProductsFn(ctx, filter)
	}
	return nil, nil
}

func (m *mockCatalogStore) ListProductsPage(ctx context.Context, filter db.ProductFilter) ([]db.Product, int, error) {
	if m.listProductsPageFn != nil {
		return m.listProductsPageFn(ctx, filter)
	}
	return nil, 0, nil
}

func (m *mockCatalogStore) CountFilteredProducts(ctx context.Context, filter db.ProductFilter) (int, error) {
	if m.countFilteredProductsFn != nil {
		return m.countFilteredProductsFn(ctx, filter)
	}
	return 0, nil
}

func (m *mockCatalogStore) GetPartnerBySlug(ctx context.Context, slug string) (*db.Partner, error) {
	if m.getPartnerBySlugFn != nil {
		return m.getPartnerBySlugFn(ctx, slug)
	}
	return nil, nil
}

func (m *mockCatalogStore) ListPartners(ctx context.Context) ([]db.Partner, error) {
	if m.listPartnersFn != nil {
		return m.listPartnersFn(ctx)
	}
	return nil, nil
}

func (m *mockCatalogStore) PartnerHasActiveUser(ctx context.Context, partnerID int) (bool, error) {
	if m.partnerHasActiveUserFn != nil {
		return m.partnerHasActiveUserFn(ctx, partnerID)
	}
	return false, nil
}

func TestActiveStores(t *testing.T) {
	svc := New(&mockCatalogStore{
		listPartnersFn: func(context.Context) ([]db.Partner, error) {
			return []db.Partner{
				{ID: 1, Name: "Active Shop", Slug: "active-shop", Status: "active"},
				{ID: 2, Name: "Paused Shop", Slug: "paused-shop", Status: "suspended"},
			}, nil
		},
	})
	stores, err := svc.ActiveStores(context.Background())
	if err != nil {
		t.Fatalf("ActiveStores() error = %v", err)
	}
	if len(stores) != 1 || stores[0].Slug != "active-shop" {
		t.Fatalf("ActiveStores() = %+v, want only active-shop", stores)
	}
}

func TestProductBySlug(t *testing.T) {
	ctx := context.Background()

	t.Run("invalid slug formats rejected early", func(t *testing.T) {
		svc := New(&mockCatalogStore{
			getPublicProductBySlugFn: func(ctx context.Context, slug string) (*db.Product, error) {
				t.Fatal("store must not be called for invalid slug")
				return nil, nil
			},
		})

		invalidSlugs := []string{
			"",
			"   ",
			"has/slash",
			strings.Repeat("a", 201),
		}
		for _, s := range invalidSlugs {
			_, err := svc.ProductBySlug(ctx, s)
			if !errors.Is(err, ErrInvalidProductSlug) {
				t.Fatalf("ProductBySlug(%q) expected ErrInvalidProductSlug, got %v", s, err)
			}
		}
	})

	t.Run("valid slug mapped", func(t *testing.T) {
		svc := New(&mockCatalogStore{
			getPublicProductBySlugFn: func(ctx context.Context, slug string) (*db.Product, error) {
				if slug != "blue-shirt" {
					return nil, db.ErrProductNotFound
				}
				return &db.Product{
					ID:            42,
					Name:          "Blue Shirt",
					Slug:          "blue-shirt",
					Description:   "Cotton shirt",
					Price:         money.Cents(2500),
					Currency:      "KES",
					StockQuantity: 10,
					Category:      "Clothing",
					PartnerName:   "Acme Store",
					PartnerSlug:   "acme",
					Images: []db.ProductImage{
						{ID: 1, ProductID: 42, AltText: "Shirt front"},
					},
				}, nil
			},
		})

		p, err := svc.ProductBySlug(ctx, "blue-shirt")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if p == nil || p.ID != 42 || p.Name != "Blue Shirt" || p.ImageAlt != "Shirt front" {
			t.Fatalf("product mapped incorrectly: %+v", p)
		}
		if !p.InStock() {
			t.Fatal("stock quantity 10 should be in stock")
		}
	})
}

func TestActiveStore(t *testing.T) {
	ctx := context.Background()

	t.Run("invalid slugs return nil without touching store", func(t *testing.T) {
		svc := New(&mockCatalogStore{
			getPartnerBySlugFn: func(ctx context.Context, slug string) (*db.Partner, error) {
				t.Fatal("store must not be called")
				return nil, nil
			},
		})

		for _, s := range []string{"", "   ", "Store With Spaces", "has/slash", strings.Repeat("x", 85)} {
			partner, err := svc.ActiveStore(ctx, s)
			if err != nil || partner != nil {
				t.Fatalf("ActiveStore(%q) expected nil, nil; got %v, %v", s, partner, err)
			}
		}
	})

	t.Run("suspended partner returns nil", func(t *testing.T) {
		svc := New(&mockCatalogStore{
			getPartnerBySlugFn: func(ctx context.Context, slug string) (*db.Partner, error) {
				return &db.Partner{Slug: slug, Status: "suspended"}, nil
			},
		})
		partner, err := svc.ActiveStore(ctx, "my-shop")
		if err != nil || partner != nil {
			t.Fatalf("expected nil, nil for suspended partner; got %v, %v", partner, err)
		}
	})

	t.Run("active partner returned", func(t *testing.T) {
		svc := New(&mockCatalogStore{
			getPartnerBySlugFn: func(ctx context.Context, slug string) (*db.Partner, error) {
				return &db.Partner{Slug: slug, Status: "active"}, nil
			},
		})
		partner, err := svc.ActiveStore(ctx, "my-shop")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if partner == nil || partner.Slug != "my-shop" {
			t.Fatalf("expected active partner, got %+v", partner)
		}
	})
}

func TestPageAndBrowse(t *testing.T) {
	ctx := context.Background()

	t.Run("Page bounds pagination and offset", func(t *testing.T) {
		var capturedFilter db.ProductFilter
		svc := New(&mockCatalogStore{
			listProductsPageFn: func(ctx context.Context, filter db.ProductFilter) ([]db.Product, int, error) {
				capturedFilter = filter
				return []db.Product{{ID: 1, Name: "Item 1", Price: 100}}, 50, nil
			},
		})

		// Test page < 1 and limit > 50 clamping
		products, total, err := svc.Page(ctx, 0, 100)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 50 || len(products) != 1 {
			t.Fatalf("Page result unexpected: total=%d, len=%d", total, len(products))
		}
		if capturedFilter.Limit != 50 || capturedFilter.Offset != 0 {
			t.Fatalf("expected Limit=50 Offset=0, got Limit=%d Offset=%d", capturedFilter.Limit, capturedFilter.Offset)
		}

		// Test page 3, limit 10 -> offset 20
		_, _, _ = svc.Page(ctx, 3, 10)
		if capturedFilter.Limit != 10 || capturedFilter.Offset != 20 {
			t.Fatalf("expected Limit=10 Offset=20, got Limit=%d Offset=%d", capturedFilter.Limit, capturedFilter.Offset)
		}
	})

	t.Run("Browse normalizes query and handles All Categories", func(t *testing.T) {
		var capturedFilter db.ProductFilter
		svc := New(&mockCatalogStore{
			listProductsFn: func(ctx context.Context, filter db.ProductFilter) ([]db.Product, error) {
				capturedFilter = filter
				return nil, nil
			},
		})

		longQuery := "  word1   word2   " + strings.Repeat("a", 150)
		_, err := svc.Browse(ctx, Filter{
			Query:    longQuery,
			Category: "All Departments",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if capturedFilter.Category != "" {
			t.Fatalf("expected empty category for All Departments, got %q", capturedFilter.Category)
		}
		if len([]rune(capturedFilter.Query)) > maxQueryLength {
			t.Fatalf("query length %d exceeds maxQueryLength %d", len([]rune(capturedFilter.Query)), maxQueryLength)
		}
	})

	t.Run("ProductCount skips negative partner IDs", func(t *testing.T) {
		svc := New(&mockCatalogStore{
			countFilteredProductsFn: func(ctx context.Context, filter db.ProductFilter) (int, error) {
				t.Fatal("store must not be called")
				return 0, nil
			},
		})
		count, err := svc.ProductCount(ctx, Filter{PartnerID: -1})
		if err != nil || count != 0 {
			t.Fatalf("expected 0, nil; got %d, %v", count, err)
		}
	})
}

func TestSearch(t *testing.T) {
	ctx := context.Background()

	t.Run("blank query returns empty without touching store", func(t *testing.T) {
		svc := New(&mockCatalogStore{
			listProductsFn: func(ctx context.Context, filter db.ProductFilter) ([]db.Product, error) {
				t.Fatal("store must not be called for blank search")
				return nil, nil
			},
		})

		results, err := svc.Search(ctx, "   \t\n  ")
		if err != nil || len(results) != 0 {
			t.Fatalf("expected empty results, got %v, err=%v", results, err)
		}
	})

	t.Run("SearchPage with blank query and category returns empty", func(t *testing.T) {
		svc := New(&mockCatalogStore{
			listProductsPageFn: func(ctx context.Context, filter db.ProductFilter) ([]db.Product, int, error) {
				t.Fatal("store must not be called")
				return nil, 0, nil
			},
		})

		results, total, err := svc.SearchPage(ctx, "   ", "all", 1, 20)
		if err != nil || len(results) != 0 || total != 0 {
			t.Fatalf("expected empty, got len=%d total=%d err=%v", len(results), total, err)
		}
	})
}

func TestNormalizeSort(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", SortRelevance},
		{"relevance", SortRelevance},
		{"  RELEVANCE  ", SortRelevance},
		{"price_asc", SortPriceAsc},
		{" PRICE_ASC ", SortPriceAsc},
		{"price_desc", SortPriceDesc},
		{"newest", SortNewest},
		{"name", SortName},
		{"unknown", SortRelevance},
	}
	for _, tc := range cases {
		if got := NormalizeSort(tc.raw); got != tc.want {
			t.Errorf("NormalizeSort(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestSearchFilteredPage(t *testing.T) {
	ctx := context.Background()
	minPrice := money.Cents(1000)
	maxPrice := money.Cents(5000)

	t.Run("forwards price stock sort and pagination filters", func(t *testing.T) {
		var captured db.ProductFilter
		svc := New(&mockCatalogStore{
			listProductsPageFn: func(_ context.Context, filter db.ProductFilter) ([]db.Product, int, error) {
				captured = filter
				return []db.Product{{ID: 7, Name: "Desk Lamp", Price: 2500}}, 1, nil
			},
		})

		products, total, err := svc.SearchFilteredPage(ctx, Filter{
			Query:       "  desk   lamp ",
			Category:    " All Departments ",
			PartnerID:   9,
			MinPrice:    &minPrice,
			MaxPrice:    &maxPrice,
			InStockOnly: true,
			Sort:        " PRICE_ASC ",
		}, 0, 100)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 1 || len(products) != 1 || products[0].ID != 7 {
			t.Fatalf("result = total %d, products %+v", total, products)
		}
		if captured.Query != "desk lamp" || captured.Category != "" {
			t.Fatalf("query/category = %q/%q, want %q/\"\"", captured.Query, captured.Category, "desk lamp")
		}
		if captured.PartnerID != 9 || !captured.InStockOnly || !captured.PublicOnly {
			t.Fatalf("partner/stock/public = %d/%v/%v", captured.PartnerID, captured.InStockOnly, captured.PublicOnly)
		}
		if captured.MinPrice == nil || *captured.MinPrice != minPrice {
			t.Fatalf("MinPrice = %v, want %v", captured.MinPrice, minPrice)
		}
		if captured.MaxPrice == nil || *captured.MaxPrice != maxPrice {
			t.Fatalf("MaxPrice = %v, want %v", captured.MaxPrice, maxPrice)
		}
		if captured.Sort != SortPriceAsc {
			t.Fatalf("Sort = %q, want %q", captured.Sort, SortPriceAsc)
		}
		if captured.Limit != 50 || captured.Offset != 0 {
			t.Fatalf("Limit/Offset = %d/%d, want 50/0", captured.Limit, captured.Offset)
		}

		_, _, err = svc.SearchFilteredPage(ctx, Filter{Query: "desk", Sort: "newest"}, 3, 10)
		if err != nil {
			t.Fatalf("unexpected second error: %v", err)
		}
		if captured.Limit != 10 || captured.Offset != 20 || captured.Sort != SortNewest {
			t.Fatalf("Limit/Offset/Sort = %d/%d/%q, want 10/20/%q", captured.Limit, captured.Offset, captured.Sort, SortNewest)
		}
	})

	t.Run("blank query and category skips store", func(t *testing.T) {
		svc := New(&mockCatalogStore{
			listProductsPageFn: func(context.Context, db.ProductFilter) ([]db.Product, int, error) {
				t.Fatal("store must not be called")
				return nil, 0, nil
			},
		})
		products, total, err := svc.SearchFilteredPage(ctx, Filter{Query: "   ", Category: "all"}, 1, 20)
		if err != nil || len(products) != 0 || total != 0 {
			t.Fatalf("result = %+v, %d, %v; want empty", products, total, err)
		}
	})

	t.Run("invalid price ranges are rejected before store", func(t *testing.T) {
		negative := money.Cents(-1)
		low := money.Cents(500)
		high := money.Cents(1000)
		cases := []struct {
			name   string
			filter Filter
		}{
			{"minimum above maximum", Filter{Query: "desk", MinPrice: &high, MaxPrice: &low}},
			{"negative minimum", Filter{Query: "desk", MinPrice: &negative}},
			{"negative maximum", Filter{Query: "desk", MaxPrice: &negative}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				svc := New(&mockCatalogStore{
					listProductsPageFn: func(context.Context, db.ProductFilter) ([]db.Product, int, error) {
						t.Fatal("store must not be called")
						return nil, 0, nil
					},
				})
				_, _, err := svc.SearchFilteredPage(ctx, tc.filter, 1, 20)
				if !errors.Is(err, ErrInvalidPriceRange) {
					t.Fatalf("error = %v, want ErrInvalidPriceRange", err)
				}
			})
		}
	})
}

func TestProductImageAndVideo(t *testing.T) {
	ctx := context.Background()

	t.Run("non-positive IDs rejected before store", func(t *testing.T) {
		svc := New(&mockCatalogStore{
			getPublicProductImageByIDFn: func(ctx context.Context, id int) (*db.ProductImage, error) {
				t.Fatal("store should not be called")
				return nil, nil
			},
			getPublicProductVideoByProductIDFn: func(ctx context.Context, productID int) (*db.ProductVideo, error) {
				t.Fatal("store should not be called")
				return nil, nil
			},
		})

		if _, err := svc.ProductImage(ctx, 0); !errors.Is(err, db.ErrProductNotFound) {
			t.Fatalf("expected ErrProductNotFound, got %v", err)
		}
		if _, err := svc.ProductImage(ctx, -5); !errors.Is(err, db.ErrProductNotFound) {
			t.Fatalf("expected ErrProductNotFound, got %v", err)
		}
		if _, err := svc.ProductVideo(ctx, 0); !errors.Is(err, db.ErrProductNotFound) {
			t.Fatalf("expected ErrProductNotFound, got %v", err)
		}
		if _, err := svc.ProductVideo(ctx, -1); !errors.Is(err, db.ErrProductNotFound) {
			t.Fatalf("expected ErrProductNotFound, got %v", err)
		}
	})
}

func TestSearchFilteredPage_FilterOnlyWithoutQueryOrCategory(t *testing.T) {
	ctx := context.Background()
	minPrice := money.Cents(50000)
	maxPrice := money.Cents(95000)
	var called bool
	var captured db.ProductFilter

	svc := New(&mockCatalogStore{
		listProductsPageFn: func(_ context.Context, filter db.ProductFilter) ([]db.Product, int, error) {
			called = true
			captured = filter
			return []db.Product{{ID: 3, Name: "Next-Gen Game Console", Price: 59900}}, 1, nil
		},
	})

	products, total, err := svc.SearchFilteredPage(ctx, Filter{
		MinPrice:    &minPrice,
		MaxPrice:    &maxPrice,
		InStockOnly: true,
		Sort:        SortPriceAsc,
	}, 1, 20)
	if err != nil || !called || total != 1 || len(products) != 1 || products[0].ID != 3 {
		t.Fatalf("filter-only result = called:%v total:%d products:%+v err:%v", called, total, products, err)
	}
	if captured.Sort != SortPriceAsc || !captured.InStockOnly || captured.MinPrice == nil || captured.MaxPrice == nil {
		t.Fatalf("captured filter mismatch: %+v", captured)
	}

	emptyCalled := false
	emptySvc := New(&mockCatalogStore{
		listProductsPageFn: func(context.Context, db.ProductFilter) ([]db.Product, int, error) {
			emptyCalled = true
			return nil, 0, nil
		},
	})
	products, total, err = emptySvc.SearchFilteredPage(ctx, Filter{}, 1, 20)
	if err != nil || emptyCalled || total != 0 || len(products) != 0 {
		t.Fatalf("empty filter result = called:%v total:%d len:%d err:%v", emptyCalled, total, len(products), err)
	}
}
