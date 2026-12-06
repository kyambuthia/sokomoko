package account

import (
	"context"
	"strings"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/money"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

// ErrProductNotFound reports that a product is missing or no longer public.
var ErrProductNotFound = db.ErrProductNotFound

// SavedProduct is a customer's wishlist entry projected for display.
type SavedProduct struct {
	ID            int
	Name          string
	Slug          string
	Price         money.Cents
	Currency      string
	StockQuantity int
	InStock       bool
	Category      string
	PartnerName   string
	ImageURL      string
	ImageAlt      string
}

// SavedProducts returns the user's saved products, most recently saved first.
func (s *Service) SavedProducts(ctx context.Context, userID int) ([]SavedProduct, error) {
	if userID <= 0 {
		return []SavedProduct{}, nil
	}
	products, err := s.store.ListSavedProducts(ctx, userID)
	if err != nil {
		return nil, err
	}
	saved := make([]SavedProduct, 0, len(products))
	for _, product := range products {
		saved = append(saved, mapSavedProduct(product))
	}
	return saved, nil
}

// SaveProduct saves a public product to the user's wishlist.
func (s *Service) SaveProduct(ctx context.Context, userID, productID int) error {
	if userID <= 0 || productID <= 0 {
		return ErrProductNotFound
	}
	return s.store.SaveProduct(ctx, userID, productID)
}

// UnsaveProduct removes a product from the user's wishlist.
func (s *Service) UnsaveProduct(ctx context.Context, userID, productID int) error {
	if userID <= 0 || productID <= 0 {
		return ErrProductNotFound
	}
	return s.store.UnsaveProduct(ctx, userID, productID)
}

// IsProductSaved reports whether the product is in the user's wishlist.
func (s *Service) IsProductSaved(ctx context.Context, userID, productID int) (bool, error) {
	if userID <= 0 || productID <= 0 {
		return false, nil
	}
	return s.store.IsProductSaved(ctx, userID, productID)
}

func mapSavedProduct(product db.Product) SavedProduct {
	alt := product.Name
	if len(product.Images) > 0 && strings.TrimSpace(product.Images[0].AltText) != "" {
		alt = product.Images[0].AltText
	}
	return SavedProduct{
		ID:            product.ID,
		Name:          product.Name,
		Slug:          product.Slug,
		Price:         product.Price,
		Currency:      product.Currency,
		StockQuantity: product.StockQuantity,
		InStock:       product.StockQuantity > 0,
		Category:      product.Category,
		PartnerName:   product.PartnerName,
		ImageURL:      ui.ProductImageURL(product.PrimaryImage(), product.Slug, product.Name, ""),
		ImageAlt:      alt,
	}
}
