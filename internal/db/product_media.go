package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/kyambuthia/sokomoko/internal/blob"
)

const MaxProductImages = 6

var ErrTooManyProductImages = errors.New("product image limit reached")

func hasUploadedProductImage(images []ProductImage) bool {
	for _, image := range images {
		if len(image.Data) > 0 {
			return true
		}
	}
	return false
}

func validateProductVideo(video *ProductVideo) error {
	if video == nil {
		return nil
	}
	if len(video.Data) == 0 || len(video.Data) > MaxProductVideoBytes ||
		(video.ContentType != "video/mp4" && video.ContentType != "video/webm") {
		return ErrInvalidProductVideo
	}
	return nil
}

// deleteProductMediaBlobs removes physical blobs after a media transaction has
// committed successfully. Blob failures never roll back committed catalog data.
func (s *Store) deleteProductMediaBlobs(ctx context.Context, keys []string) {
	if s.blobs == nil {
		return
	}
	for _, key := range keys {
		if key != "" {
			_ = s.blobs.Delete(ctx, key)
		}
	}
}

func (s *Store) saveProductVideoTx(ctx context.Context, q querier, productID int, video *ProductVideo) error {
	if err := validateProductVideo(video); err != nil {
		return err
	}
	blobKey := fmt.Sprintf("products/%d/video", productID)
	if s.blobs != nil {
		if err := s.blobs.Put(ctx, blobKey, video.ContentType, video.Data); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx,
			`INSERT INTO product_video_blobs (product_id, content_type, blob_key, data)
			 VALUES ($1, $2, $3, NULL)
			 ON CONFLICT (product_id) DO UPDATE SET
			     content_type = EXCLUDED.content_type,
			     blob_key = EXCLUDED.blob_key,
			     data = NULL,
			     created_at = now()`,
			productID, video.ContentType, blobKey,
		)
		return err
	}
	_, err := q.ExecContext(ctx,
		`INSERT INTO product_video_blobs (product_id, content_type, data)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (product_id) DO UPDATE SET
		     content_type = EXCLUDED.content_type,
		     blob_key = NULL,
		     data = EXCLUDED.data,
		     created_at = now()`,
		productID, video.ContentType, video.Data,
	)
	return err
}

// deleteProductVideoTx removes the stored video row and returns blob keys that
// the caller must delete only after the surrounding transaction commits.
func (s *Store) deleteProductVideoTx(ctx context.Context, q querier, productID int) ([]string, error) {
	var blobKey string
	err := q.QueryRowContext(ctx,
		`SELECT COALESCE(blob_key, '') FROM product_video_blobs WHERE product_id = $1`,
		productID,
	).Scan(&blobKey)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if _, err := q.ExecContext(ctx,
		`DELETE FROM product_video_blobs WHERE product_id = $1`,
		productID,
	); err != nil {
		return nil, err
	}
	if blobKey == "" {
		return nil, nil
	}
	return []string{blobKey}, nil
}

// deleteUploadedProductImagesTx removes images that have stored blobs.
// Rows with only a URL, such as bundled gallery images, are left in place.
// Deleting the image row cascades to product_image_blobs.
// It returns the blob keys to delete only after the transaction commits.
func (s *Store) deleteUploadedProductImagesTx(ctx context.Context, q querier, productID int) ([]string, error) {
	var keys []string
	rows, err := q.QueryContext(ctx,
		`SELECT COALESCE(blob.blob_key, '')
		 FROM product_images AS image
		 JOIN product_image_blobs AS blob ON blob.product_image_id = image.id
		 WHERE image.product_id = $1`,
		productID,
	)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if key != "" {
			keys = append(keys, key)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	if _, err := q.ExecContext(ctx,
		`DELETE FROM product_images AS image
		 USING product_image_blobs AS blob
		 WHERE image.id = blob.product_image_id AND image.product_id = $1`,
		productID,
	); err != nil {
		return nil, err
	}
	return keys, nil
}

// deletePrimaryUploadedProductImageTx removes only the image at position 0
// when it is stored in a blob. Gallery images at later positions stay put.
// It returns the blob keys to delete only after the transaction commits.
func (s *Store) deletePrimaryUploadedProductImageTx(ctx context.Context, q querier, productID int) ([]string, error) {
	var imageID int64
	var blobKey string
	err := q.QueryRowContext(ctx,
		`SELECT image.id, COALESCE(blob.blob_key, '')
		 FROM product_images AS image
		 JOIN product_image_blobs AS blob ON blob.product_image_id = image.id
		 WHERE image.product_id = $1 AND image.position = 0
		 ORDER BY image.id
		 LIMIT 1`,
		productID,
	).Scan(&imageID, &blobKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := q.ExecContext(ctx,
		`DELETE FROM product_images WHERE id = $1`,
		imageID,
	); err != nil {
		return nil, err
	}
	if blobKey == "" {
		return nil, nil
	}
	return []string{blobKey}, nil
}

func (s *Store) insertProductImageTx(ctx context.Context, q querier, productID int64, image ProductImage, position int) error {
	_, err := s.insertProductImageReturningIDTx(ctx, q, productID, image, position)
	return err
}

func (s *Store) insertProductImageReturningIDTx(ctx context.Context, q querier, productID int64, image ProductImage, position int) (int64, error) {
	if len(image.Data) == 0 {
		var imageID int64
		err := q.QueryRowContext(ctx,
			"INSERT INTO product_images (product_id, url, alt_text, position) VALUES ($1, $2, $3, $4) RETURNING id",
			productID, strings.TrimSpace(image.URL), strings.TrimSpace(image.AltText), position,
		).Scan(&imageID)
		return imageID, err
	}

	if len(image.Data) > MaxProductImageBytes || (image.ContentType != "image/jpeg" && image.ContentType != "image/png") {
		return 0, ErrInvalidProductImage
	}
	var imageID int64
	if err := q.QueryRowContext(ctx,
		`INSERT INTO product_images (product_id, url, alt_text, position)
		 VALUES ($1, '/media/product-images/pending', $2, $3) RETURNING id`,
		productID, strings.TrimSpace(image.AltText), position,
	).Scan(&imageID); err != nil {
		return 0, err
	}
	if s.blobs != nil {
		blobKey := fmt.Sprintf("products/%d/images/%d", productID, imageID)
		if err := s.blobs.Put(ctx, blobKey, image.ContentType, image.Data); err != nil {
			return 0, err
		}
		if _, err := q.ExecContext(ctx,
			"INSERT INTO product_image_blobs (product_image_id, content_type, blob_key, data) VALUES ($1, $2, $3, NULL)",
			imageID, image.ContentType, blobKey,
		); err != nil {
			_ = s.blobs.Delete(ctx, blobKey)
			return 0, err
		}
	} else {
		if _, err := q.ExecContext(ctx,
			"INSERT INTO product_image_blobs (product_image_id, content_type, data) VALUES ($1, $2, $3)",
			imageID, image.ContentType, image.Data,
		); err != nil {
			return 0, err
		}
	}
	_, err := q.ExecContext(ctx,
		"UPDATE product_images SET url = $1 WHERE id = $2",
		fmt.Sprintf("/media/product-images/%d", imageID), imageID,
	)
	if err != nil {
		return 0, err
	}
	return imageID, nil
}

// lockProductGalleryTx serializes gallery mutations for one live product.
func lockProductGalleryTx(ctx context.Context, tx *sql.Tx, productID int) error {
	var id int
	err := tx.QueryRowContext(ctx,
		"SELECT id FROM products WHERE id = $1 AND deleted_at IS NULL FOR UPDATE",
		productID,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrProductNotFound
	}
	return err
}

// ListProductImages returns a product's gallery in display order.
func (s *Store) ListProductImages(ctx context.Context, productID int) ([]ProductImage, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, product_id, url, alt_text, position, created_at
		 FROM product_images
		 WHERE product_id = $1
		 ORDER BY position ASC, id ASC`,
		productID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	images := []ProductImage{}
	for rows.Next() {
		image := ProductImage{}
		if err := rows.Scan(&image.ID, &image.ProductID, &image.URL, &image.AltText, &image.DisplayOrder, &image.CreatedAt); err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, rows.Err()
}

// AddProductImage appends an image to a product gallery, enforcing the six
// image limit and assigning the next display position atomically.
func (s *Store) AddProductImage(ctx context.Context, productID int, image ProductImage) (ProductImage, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var added ProductImage
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := lockProductGalleryTx(ctx, tx, productID); err != nil {
			return err
		}

		var count, position int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*), COALESCE(MAX(position) + 1, 0)
			 FROM product_images
			 WHERE product_id = $1`,
			productID,
		).Scan(&count, &position); err != nil {
			return err
		}
		if count >= MaxProductImages {
			return ErrTooManyProductImages
		}

		imageID, err := s.insertProductImageReturningIDTx(ctx, tx, int64(productID), image, position)
		if err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx,
			`SELECT id, product_id, url, alt_text, position, created_at
			 FROM product_images
			 WHERE id = $1`,
			imageID,
		).Scan(&added.ID, &added.ProductID, &added.URL, &added.AltText, &added.DisplayOrder, &added.CreatedAt); err != nil {
			return err
		}
		added.ContentType = image.ContentType
		added.Data = image.Data
		return nil
	})
	if err != nil {
		return ProductImage{}, err
	}
	return added, nil
}

// compactProductImagePositionsTx rewrites a product gallery to positions
// 0..N-1 while preserving the current display order.
func compactProductImagePositionsTx(ctx context.Context, tx *sql.Tx, productID int) error {
	_, err := tx.ExecContext(ctx,
		`WITH ordered AS (
		     SELECT id, (row_number() OVER (ORDER BY position, id) - 1)::INTEGER AS new_position
		     FROM product_images
		     WHERE product_id = $1
		 )
		 UPDATE product_images AS image
		 SET position = ordered.new_position
		 FROM ordered
		 WHERE image.id = ordered.id AND image.position <> ordered.new_position`,
		productID,
	)
	return err
}

// DeleteProductImage removes an image owned by the product, deletes its stored
// blob when present, and closes any gaps in the remaining display positions.
func (s *Store) DeleteProductImage(ctx context.Context, productID, imageID int) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var blobKey string
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		blobKey = ""
		if err := lockProductGalleryTx(ctx, tx, productID); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(blob.blob_key, '')
			 FROM product_images AS image
			 LEFT JOIN product_image_blobs AS blob ON blob.product_image_id = image.id
			 WHERE image.id = $1 AND image.product_id = $2`,
			imageID, productID,
		).Scan(&blobKey)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrProductNotFound
		}
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx,
			"DELETE FROM product_images WHERE id = $1 AND product_id = $2",
			imageID, productID,
		)
		if err != nil {
			return err
		}
		deleted, err := rowsAffected(result)
		if err != nil {
			return err
		}
		if deleted == 0 {
			return ErrProductNotFound
		}
		return compactProductImagePositionsTx(ctx, tx, productID)
	})
	if err != nil {
		return err
	}
	s.deleteProductMediaBlobs(ctx, []string{blobKey})
	return nil
}

// ReorderProductImages sets display positions from imageIDs. The ids must be
// exactly the product's current images with no duplicates or omissions.
func (s *Store) ReorderProductImages(ctx context.Context, productID int, imageIDs []int) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	return s.withTx(ctx, func(tx *sql.Tx) error {
		if err := lockProductGalleryTx(ctx, tx, productID); err != nil {
			return err
		}

		rows, err := tx.QueryContext(ctx,
			`SELECT id FROM product_images WHERE product_id = $1 ORDER BY position, id`,
			productID,
		)
		if err != nil {
			return err
		}
		current := []int{}
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
			current = append(current, id)
		}
		err = rows.Err()
		if closeErr := rows.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}

		if len(imageIDs) != len(current) {
			return ErrProductNotFound
		}
		wanted := make(map[int]struct{}, len(imageIDs))
		for _, id := range imageIDs {
			if id <= 0 {
				return ErrProductNotFound
			}
			if _, duplicate := wanted[id]; duplicate {
				return ErrProductNotFound
			}
			wanted[id] = struct{}{}
		}
		for _, id := range current {
			if _, ok := wanted[id]; !ok {
				return ErrProductNotFound
			}
		}

		for position, id := range imageIDs {
			result, err := tx.ExecContext(ctx,
				"UPDATE product_images SET position = $1 WHERE id = $2 AND product_id = $3",
				position, id, productID,
			)
			if err != nil {
				return err
			}
			updated, err := rowsAffected(result)
			if err != nil {
				return err
			}
			if updated != 1 {
				return ErrProductNotFound
			}
		}
		return nil
	})
}

// GetPublicProductImageByID returns image bytes only for an active public product.
func (s *Store) GetPublicProductImageByID(ctx context.Context, id int) (*ProductImage, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	image := &ProductImage{}
	var blobKey string
	err := s.DB.QueryRowContext(ctx,
		`SELECT i.id, i.product_id, b.content_type, COALESCE(b.blob_key, ''), b.data, i.created_at
		 FROM product_images i
		 JOIN product_image_blobs b ON b.product_image_id = i.id
		 JOIN products p ON p.id = i.product_id
		 WHERE i.id = $1 AND p.deleted_at IS NULL AND `+activePartnerSQL,
		id,
	).Scan(&image.ID, &image.ProductID, &image.ContentType, &blobKey, &image.Data, &image.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProductNotFound
	}
	if err != nil {
		return nil, err
	}
	if blobKey != "" {
		if s.blobs == nil {
			return nil, ErrProductNotFound
		}
		data, contentType, err := s.blobs.Get(ctx, blobKey)
		if errors.Is(err, blob.ErrNotFound) {
			return nil, ErrProductNotFound
		}
		if err != nil {
			return nil, err
		}
		image.Data = data
		if contentType != "" && contentType != "application/octet-stream" {
			image.ContentType = contentType
		}
	}
	if len(image.Data) == 0 {
		return nil, ErrProductNotFound
	}
	return image, nil
}

// GetPublicProductVideoByProductID returns a video only while its product and
// partner are public.
func (s *Store) GetPublicProductVideoByProductID(ctx context.Context, productID int) (*ProductVideo, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	video := &ProductVideo{}
	var blobKey string
	err := s.DB.QueryRowContext(ctx,
		`SELECT v.product_id, v.content_type, COALESCE(v.blob_key, ''), v.data, v.created_at
		 FROM product_video_blobs v
		 JOIN products p ON p.id = v.product_id
		 WHERE v.product_id = $1 AND p.deleted_at IS NULL AND `+activePartnerSQL,
		productID,
	).Scan(&video.ProductID, &video.ContentType, &blobKey, &video.Data, &video.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProductNotFound
	}
	if err != nil {
		return nil, err
	}
	if blobKey != "" {
		if s.blobs == nil {
			return nil, ErrProductNotFound
		}
		data, contentType, err := s.blobs.Get(ctx, blobKey)
		if errors.Is(err, blob.ErrNotFound) {
			return nil, ErrProductNotFound
		}
		if err != nil {
			return nil, err
		}
		video.Data = data
		if contentType != "" && contentType != "application/octet-stream" {
			video.ContentType = contentType
		}
	}
	if len(video.Data) == 0 {
		return nil, ErrProductNotFound
	}
	return video, nil
}

func getProductImagesByProductIDs(ctx context.Context, q querier, productIDs []int) (map[int][]ProductImage, error) {
	imagesByProduct := map[int][]ProductImage{}
	if len(productIDs) == 0 {
		return imagesByProduct, nil
	}

	rows, err := q.QueryContext(ctx,
		`SELECT id, product_id, url, alt_text, position, created_at
		 FROM product_images
		 WHERE product_id = ANY($1)
		 ORDER BY product_id, position, id`,
		int64Slice(productIDs),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		img := ProductImage{}
		if err := rows.Scan(&img.ID, &img.ProductID, &img.URL, &img.AltText, &img.DisplayOrder, &img.CreatedAt); err != nil {
			return nil, err
		}
		imagesByProduct[img.ProductID] = append(imagesByProduct[img.ProductID], img)
	}
	return imagesByProduct, rows.Err()
}
