// Package catalog serves the public product catalog.
package catalog

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/money"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

var (
	ErrInvalidProductSlug = errors.New("invalid product slug")
	ErrInvalidPriceRange  = errors.New("minimum price cannot exceed maximum price")
)

const (
	maxQueryLength     = 100
	defaultSearchLimit = 60
	maxCatalogPage     = 1_000_000
	// AllCategories is the header's "no filter" category label.
	AllCategories = "All Departments"

	SortRelevance = db.ProductSortRelevance
	SortPriceAsc  = db.ProductSortPriceAsc
	SortPriceDesc = db.ProductSortPriceDesc
	SortNewest    = db.ProductSortNewest
	SortName      = db.ProductSortName
)

type Product struct {
	ID               int
	Name             string
	Slug             string
	Description      string
	Price            money.Cents
	Currency         string
	StockQuantity    int
	Category         string
	PartnerID        int
	PartnerName      string
	PartnerSlug      string
	CanMessageSeller bool
	ImageURL         string
	ImageAlt         string
	Images           []db.ProductImage
	VideoURL         string
}

// InStock reports whether at least one unit can be bought.
func (p Product) InStock() bool { return p.StockQuantity > 0 }

type Category struct {
	Name string
	Slug string
}

// Filter narrows catalog listings.
type Filter struct {
	Query       string
	Category    string
	PartnerID   int
	MinPrice    *money.Cents
	MaxPrice    *money.Cents
	InStockOnly bool
	Sort        string
	Limit       int
	Offset      int
}

// partnerSlugPattern matches the partners.slug check, which allows dashes and underscores.
var partnerSlugPattern = regexp.MustCompile(`^[a-z0-9]+([_-][a-z0-9]+)*$`)

type Service struct {
	store store
}

func New(store store) *Service {
	return &Service{store: store}
}

func (s *Service) AllProducts(ctx context.Context) ([]Product, error) {
	return s.Browse(ctx, Filter{})
}

// Page returns one page of the catalog in name order and the total number of
// active products. page starts at 1.
func (s *Service) Page(ctx context.Context, page, limit int) ([]Product, int, error) {
	if page < 1 {
		page = 1
	} else if page > maxCatalogPage {
		page = maxCatalogPage
	}
	if limit < 1 {
		limit = 1
	} else if limit > 50 {
		limit = 50
	}
	products, total, err := s.store.ListProductsPage(ctx, db.ProductFilter{
		PublicOnly: true,
		Limit:      limit,
		Offset:     (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}
	return mapProducts(products), total, nil
}

// Browse lists products, optionally filtered by a search query and category.
func (s *Service) Browse(ctx context.Context, filter Filter) ([]Product, error) {
	query := normalizeQuery(filter.Query)
	category := strings.TrimSpace(filter.Category)
	if strings.EqualFold(category, AllCategories) || strings.EqualFold(category, "all") {
		category = ""
	}
	products, err := s.store.ListProducts(ctx, db.ProductFilter{
		Query:      query,
		Category:   category,
		PartnerID:  filter.PartnerID,
		Limit:      filter.Limit,
		Offset:     filter.Offset,
		PublicOnly: true,
	})
	if err != nil {
		return nil, err
	}
	return mapProducts(products), nil
}

// ProductCount counts public products matching filter.
func (s *Service) ProductCount(ctx context.Context, filter Filter) (int, error) {
	query := normalizeQuery(filter.Query)
	category := strings.TrimSpace(filter.Category)
	if strings.EqualFold(category, AllCategories) || strings.EqualFold(category, "all") {
		category = ""
	}
	if filter.PartnerID < 0 {
		return 0, nil
	}
	return s.store.CountFilteredProducts(ctx, db.ProductFilter{
		Query:      query,
		Category:   category,
		PartnerID:  filter.PartnerID,
		PublicOnly: true,
	})
}

// ActiveStore returns an active shop by its public slug. A missing, inactive,
// or malformed slug returns nil without an error.
func (s *Service) ActiveStore(ctx context.Context, slug string) (*db.Partner, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if slug == "" || len(slug) > 80 || !partnerSlugPattern.MatchString(slug) {
		return nil, nil
	}
	partner, err := s.store.GetPartnerBySlug(ctx, slug)
	if err != nil || partner == nil || partner.Status != "active" {
		if err != nil {
			return nil, err
		}
		return nil, nil
	}
	return partner, nil
}

// ActiveStores returns all active public stores.
func (s *Service) ActiveStores(ctx context.Context) ([]db.Partner, error) {
	partners, err := s.store.ListPartners(ctx)
	if err != nil {
		return nil, err
	}
	active := make([]db.Partner, 0, len(partners))
	for _, p := range partners {
		if p.Status == "active" {
			active = append(active, p)
		}
	}
	return active, nil
}

// PartnerCanMessage reports whether a store has an active login that can
// receive buyer messages.
func (s *Service) PartnerCanMessage(ctx context.Context, partnerID int) (bool, error) {
	return s.store.PartnerHasActiveUser(ctx, partnerID)
}

// Search returns products matching query; a blank query matches nothing.
func (s *Service) Search(ctx context.Context, query string) ([]Product, error) {
	return s.SearchInCategory(ctx, query, "")
}

func (s *Service) SearchInCategory(ctx context.Context, query, category string) ([]Product, error) {
	if normalizeQuery(query) == "" {
		return []Product{}, nil
	}
	return s.Browse(ctx, Filter{Query: query, Category: category, Limit: defaultSearchLimit})
}

// NormalizeSort maps a raw sort parameter to a supported catalog sort order.
// Unknown values and "relevance" fall back to SortRelevance.
func NormalizeSort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SortPriceAsc:
		return SortPriceAsc
	case SortPriceDesc:
		return SortPriceDesc
	case SortNewest:
		return SortNewest
	case SortName:
		return SortName
	default:
		return SortRelevance
	}
}

// SearchPage returns one bounded page and the total number of catalog matches.
// The query and image fetches stop when the HTTP request is cancelled.
func (s *Service) SearchPage(ctx context.Context, query, category string, page, limit int) ([]Product, int, error) {
	return s.SearchFilteredPage(ctx, Filter{Query: query, Category: category}, page, limit)
}

// SearchFilteredPage returns one bounded page and the total number of catalog
// matches after applying price, stock, and sort filters.
func (s *Service) SearchFilteredPage(ctx context.Context, filter Filter, page, limit int) ([]Product, int, error) {
	if page < 1 {
		page = 1
	} else if page > maxCatalogPage {
		page = maxCatalogPage
	}
	if limit < 1 {
		limit = 1
	} else if limit > 50 {
		limit = 50
	}

	if filter.MinPrice != nil && *filter.MinPrice < 0 {
		return nil, 0, ErrInvalidPriceRange
	}
	if filter.MaxPrice != nil && *filter.MaxPrice < 0 {
		return nil, 0, ErrInvalidPriceRange
	}
	if filter.MinPrice != nil && filter.MaxPrice != nil && *filter.MinPrice > *filter.MaxPrice {
		return nil, 0, ErrInvalidPriceRange
	}

	query := normalizeQuery(filter.Query)
	category := strings.TrimSpace(filter.Category)
	if strings.EqualFold(category, AllCategories) || strings.EqualFold(category, "all") {
		category = ""
	}
	sort := NormalizeSort(filter.Sort)
	if query == "" && category == "" && filter.PartnerID <= 0 && filter.MinPrice == nil && filter.MaxPrice == nil && !filter.InStockOnly && sort == SortRelevance {
		return []Product{}, 0, nil
	}

	dbFilter := db.ProductFilter{
		Query: query, Category: category, PartnerID: filter.PartnerID,
		MinPrice: filter.MinPrice, MaxPrice: filter.MaxPrice,
		InStockOnly: filter.InStockOnly, PublicOnly: true,
		Sort:  sort,
		Limit: limit, Offset: (page - 1) * limit,
	}
	products, total, err := s.store.ListProductsPage(ctx, dbFilter)
	if err != nil {
		return nil, 0, err
	}
	return mapProducts(products), total, nil
}

// ProductImage returns the bytes for an image attached to a public product.
func (s *Service) ProductImage(ctx context.Context, id int) (*db.ProductImage, error) {
	if id <= 0 {
		return nil, db.ErrProductNotFound
	}
	return s.store.GetPublicProductImageByID(ctx, id)
}

// ProductVideo returns the uploaded video for an active public product.
func (s *Service) ProductVideo(ctx context.Context, productID int) (*db.ProductVideo, error) {
	if productID <= 0 {
		return nil, db.ErrProductNotFound
	}
	return s.store.GetPublicProductVideoByProductID(ctx, productID)
}

func (s *Service) ProductBySlug(ctx context.Context, slug string) (*Product, error) {
	cleanSlug := strings.TrimSpace(slug)
	if cleanSlug == "" || strings.Contains(cleanSlug, "/") || len(cleanSlug) > 200 {
		return nil, ErrInvalidProductSlug
	}
	product, err := s.store.GetPublicProductBySlug(ctx, cleanSlug)
	if err != nil || product == nil {
		return nil, err
	}
	mapped := mapProduct(*product)
	if product.PartnerID.Valid {
		mapped.CanMessageSeller, err = s.store.PartnerHasActiveUser(ctx, int(product.PartnerID.Int64))
		if err != nil {
			return nil, err
		}
	}
	return &mapped, nil
}

func (s *Service) Categories(ctx context.Context) ([]Category, error) {
	categories, err := s.store.GetAllCategories(ctx)
	if err != nil {
		return nil, err
	}
	mapped := make([]Category, 0, len(categories))
	for _, c := range categories {
		mapped = append(mapped, Category{Name: c.Name, Slug: c.Slug})
	}
	return mapped, nil
}

func normalizeQuery(query string) string {
	clean := strings.Join(strings.Fields(query), " ")
	if runes := []rune(clean); len(runes) > maxQueryLength {
		clean = string(runes[:maxQueryLength])
	}
	return clean
}

func mapProducts(products []db.Product) []Product {
	mapped := make([]Product, 0, len(products))
	for _, product := range products {
		mapped = append(mapped, mapProduct(product))
	}
	return mapped
}

func mapProduct(product db.Product) Product {
	alt := product.Name
	if len(product.Images) > 0 && strings.TrimSpace(product.Images[0].AltText) != "" {
		alt = product.Images[0].AltText
	}
	images := make([]db.ProductImage, 0, len(product.Images))
	for _, image := range product.Images {
		if strings.TrimSpace(image.URL) == "" {
			continue
		}
		image.URL = ui.ProductImageURL(image.URL, product.Slug, product.Name, product.Category)
		if strings.TrimSpace(image.AltText) == "" {
			image.AltText = product.Name
		}
		images = append(images, image)
	}
	return Product{
		ID:            product.ID,
		Name:          product.Name,
		Slug:          product.Slug,
		Description:   product.Description,
		Price:         product.Price,
		Currency:      product.Currency,
		StockQuantity: product.StockQuantity,
		Category:      product.Category,
		PartnerID:     int(product.PartnerID.Int64),
		PartnerName:   product.PartnerName,
		PartnerSlug:   product.PartnerSlug,
		ImageURL:      ui.ProductImageURL(product.PrimaryImage(), product.Slug, product.Name, product.Category),
		ImageAlt:      alt,
		Images:        images,
		VideoURL:      product.VideoURL,
	}
}
