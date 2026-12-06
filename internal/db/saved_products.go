package db

import (
	"context"
	"database/sql"
	"errors"
)

// SaveProduct adds a public product to the user's saved products. Saving an
// already-saved product is a no-op.
func (s *Store) SaveProduct(ctx context.Context, userID, productID int) error {
	if userID <= 0 || productID <= 0 {
		return ErrProductNotFound
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var exists int
	err := s.DB.QueryRowContext(ctx,
		`SELECT 1 FROM products p
		 WHERE p.id = $1 AND p.deleted_at IS NULL AND `+activePartnerSQL,
		productID,
	).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrProductNotFound
	}
	if err != nil {
		return err
	}

	_, err = s.DB.ExecContext(ctx,
		`INSERT INTO saved_products (user_id, product_id)
		 VALUES ($1, $2)
		 ON CONFLICT (user_id, product_id) DO NOTHING`,
		userID, productID,
	)
	return wrapDBError(err)
}

// UnsaveProduct removes a product from the user's saved products. Removing a
// product that is not saved is a no-op.
func (s *Store) UnsaveProduct(ctx context.Context, userID, productID int) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	_, err := s.DB.ExecContext(ctx,
		`DELETE FROM saved_products WHERE user_id = $1 AND product_id = $2`,
		userID, productID,
	)
	return err
}

// IsProductSaved reports whether the user has saved a live product from an
// active partner.
func (s *Store) IsProductSaved(ctx context.Context, userID, productID int) (bool, error) {
	if userID <= 0 || productID <= 0 {
		return false, nil
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var saved bool
	err := s.DB.QueryRowContext(ctx,
		`SELECT EXISTS (
		     SELECT 1
		     FROM saved_products sp
		     JOIN products p ON p.id = sp.product_id
		     WHERE sp.user_id = $1 AND sp.product_id = $2
		       AND p.deleted_at IS NULL AND `+activePartnerSQL+`
		 )`,
		userID, productID,
	).Scan(&saved)
	return saved, err
}

// SavedProductIDs returns the live product ids the user has saved.
func (s *Store) SavedProductIDs(ctx context.Context, userID int) (map[int]bool, error) {
	saved := map[int]bool{}
	if userID <= 0 {
		return saved, nil
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	rows, err := s.DB.QueryContext(ctx,
		`SELECT sp.product_id
		 FROM saved_products sp
		 JOIN products p ON p.id = sp.product_id
		 WHERE sp.user_id = $1 AND p.deleted_at IS NULL AND `+activePartnerSQL,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var productID int
		if err := rows.Scan(&productID); err != nil {
			return nil, err
		}
		saved[productID] = true
	}
	return saved, rows.Err()
}

// ListSavedProducts returns the user's saved live products, most recently
// saved first, with their gallery images.
func (s *Store) ListSavedProducts(ctx context.Context, userID int) ([]Product, error) {
	products := []Product{}
	if userID <= 0 {
		return products, nil
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	rows, err := s.DB.QueryContext(ctx,
		productSelect+`
		 JOIN saved_products sp ON sp.product_id = p.id
		 WHERE sp.user_id = $1 AND p.deleted_at IS NULL AND `+activePartnerSQL+`
		 ORDER BY sp.created_at DESC, p.id DESC`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	productIDs := []int{}
	for rows.Next() {
		product, err := scanProduct(rows)
		if err != nil {
			return nil, err
		}
		products = append(products, *product)
		productIDs = append(productIDs, product.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	images, err := getProductImagesByProductIDs(ctx, s.DB, productIDs)
	if err != nil {
		return nil, err
	}
	for i := range products {
		products[i].Images = images[products[i].ID]
	}
	return products, nil
}
