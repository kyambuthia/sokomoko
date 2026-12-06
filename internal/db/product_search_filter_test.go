package db

import (
	"database/sql"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/money"
)

func TestListProductsPage_PriceStockAndCombinedFilters(t *testing.T) {
	s := newTestStore(t)
	audio, err := s.CreateCategory(t.Context(), Category{Name: "Audio", Slug: "audio"})
	if err != nil {
		t.Fatalf("create audio category: %v", err)
	}
	home, err := s.CreateCategory(t.Context(), Category{Name: "Home", Slug: "home"})
	if err != nil {
		t.Fatalf("create home category: %v", err)
	}

	create := func(name, slug, description string, category int64, price money.Cents, stock int) int {
		t.Helper()
		id, err := s.CreateProduct(t.Context(), Product{
			Name:          name,
			Slug:          slug,
			Description:   description,
			Price:         price,
			StockQuantity: stock,
			CategoryID:    sql.NullInt64{Int64: category, Valid: true},
		})
		if err != nil {
			t.Fatalf("create %s: %v", slug, err)
		}
		return int(id)
	}

	create("Alpha Headphones", "alpha-headphones", "Wireless over-ear audio", audio, 1000, 5)
	betaID := create("Beta Speaker", "beta-speaker", "Portable wireless sound", audio, 2500, 0)
	create("Gamma Kettle", "gamma-kettle", "Stainless kitchen steel", home, 4000, 8)
	create("Delta Lamp", "delta-lamp", "Wireless reading lamp", home, 5000, 2)

	minTwoThousand := money.Cents(2000)
	maxTwoThousandFiveHundred := money.Cents(2500)
	maxFourThousandFiveHundred := money.Cents(4500)
	minFifteenHundred := money.Cents(1500)
	maxThreeThousand := money.Cents(3000)

	cases := []struct {
		name   string
		filter ProductFilter
		want   int
	}{
		{
			name:   "minimum price",
			filter: ProductFilter{MinPrice: &maxTwoThousandFiveHundred},
			want:   3,
		},
		{
			name:   "maximum price",
			filter: ProductFilter{MaxPrice: &maxTwoThousandFiveHundred},
			want:   2,
		},
		{
			name:   "price range",
			filter: ProductFilter{MinPrice: &minTwoThousand, MaxPrice: &maxFourThousandFiveHundred},
			want:   2,
		},
		{
			name:   "in stock only within category",
			filter: ProductFilter{Category: "audio", InStockOnly: true},
			want:   1,
		},
		{
			name: "category price and query combined",
			filter: ProductFilter{
				Query:    "wireless",
				Category: "audio",
				MinPrice: &minFifteenHundred,
				MaxPrice: &maxThreeThousand,
			},
			want: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.filter.Limit = 100
			products, total, err := s.ListProductsPage(t.Context(), tc.filter)
			if err != nil {
				t.Fatalf("ListProductsPage: %v", err)
			}
			if total != tc.want || len(products) != tc.want {
				t.Fatalf("total = %d, rows = %d; want %d", total, len(products), tc.want)
			}
			count, err := s.CountFilteredProducts(t.Context(), tc.filter)
			if err != nil {
				t.Fatalf("CountFilteredProducts: %v", err)
			}
			if count != total {
				t.Fatalf("CountFilteredProducts = %d, ListProductsPage total = %d", count, total)
			}
		})
	}

	products, total, err := s.ListProductsPage(t.Context(), ProductFilter{
		Category: "audio",
		MinPrice: &minFifteenHundred,
		MaxPrice: &maxThreeThousand,
		Limit:    100,
	})
	if err != nil {
		t.Fatalf("combined filter: %v", err)
	}
	if total != 1 || len(products) != 1 || products[0].ID != betaID {
		t.Fatalf("combined filter products = %+v, total = %d; want Beta Speaker only", products, total)
	}
}

func TestListProductsPage_SortModes(t *testing.T) {
	s := newTestStore(t)

	create := func(name, slug string, price money.Cents, createdAt time.Time) int {
		t.Helper()
		id, err := s.CreateProduct(t.Context(), Product{
			Name:          name,
			Slug:          slug,
			Price:         price,
			StockQuantity: 1,
		})
		if err != nil {
			t.Fatalf("create %s: %v", slug, err)
		}
		if _, err := s.DB.ExecContext(t.Context(),
			"UPDATE products SET created_at = $1 WHERE id = $2", createdAt, id,
		); err != nil {
			t.Fatalf("set created_at for %s: %v", slug, err)
		}
		return int(id)
	}

	zuluID := create("Zulu", "zulu", 3000, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC))
	alphaID := create("alpha", "alpha", 1000, time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC))
	mikeID := create("Mike", "mike", 3000, time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC))

	cases := []struct {
		name string
		sort string
		want []int
	}{
		{"price ascending", ProductSortPriceAsc, []int{alphaID, mikeID, zuluID}},
		{"price descending", ProductSortPriceDesc, []int{mikeID, zuluID, alphaID}},
		{"newest", ProductSortNewest, []int{alphaID, mikeID, zuluID}},
		{"name", ProductSortName, []int{alphaID, mikeID, zuluID}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			products, total, err := s.ListProductsPage(t.Context(), ProductFilter{Sort: tc.sort, Limit: 100})
			if err != nil {
				t.Fatalf("ListProductsPage: %v", err)
			}
			if total != len(tc.want) || len(products) != len(tc.want) {
				t.Fatalf("total = %d, rows = %d; want %d", total, len(products), len(tc.want))
			}
			for i, wantID := range tc.want {
				if products[i].ID != wantID {
					t.Fatalf("product %d = %d (%s), want %d", i, products[i].ID, products[i].Name, wantID)
				}
			}
		})
	}
}
