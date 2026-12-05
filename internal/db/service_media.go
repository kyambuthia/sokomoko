package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/kyambuthia/sokomoko/internal/blob"
)

var ErrInvalidServiceImage = errors.New("invalid service image")

func validServiceImage(contentType string, data []byte) bool {
	return len(data) > 0 && (contentType == "image/jpeg" || contentType == "image/png")
}

func newServiceImageBlobKey(listingID int) (string, error) {
	var suffix [12]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("services/%d/image/%s", listingID, hex.EncodeToString(suffix[:])), nil
}

func (s *Store) serviceImageData(ctx context.Context, contentType, blobKey string, data []byte, updatedAt time.Time) (string, []byte, time.Time, error) {
	if blobKey != "" {
		if s.blobs == nil {
			return "", nil, time.Time{}, ErrServiceNotFound
		}
		stored, storedContentType, err := s.blobs.Get(ctx, blobKey)
		if errors.Is(err, blob.ErrNotFound) {
			return "", nil, time.Time{}, ErrServiceNotFound
		}
		if err != nil {
			return "", nil, time.Time{}, err
		}
		data = stored
		if storedContentType != "" && storedContentType != "application/octet-stream" {
			contentType = storedContentType
		}
	}
	if len(data) == 0 {
		return "", nil, time.Time{}, ErrServiceNotFound
	}
	return contentType, data, updatedAt, nil
}

// SaveServiceImage stores one image per listing, replacing any previous image.
// The listing ownership lock mirrors service resource writes, and the previous
// blob is removed only after the new row commits.
func (s *Store) SaveServiceImage(ctx context.Context, partnerID, listingID int, contentType string, data []byte) error {
	if !validServiceImage(contentType, data) {
		return ErrInvalidServiceImage
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var blobKey string
	if s.blobs != nil {
		var err error
		blobKey, err = newServiceImageBlobKey(listingID)
		if err != nil {
			return err
		}
	}

	var previousBlobKey string
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		previousBlobKey = ""
		if err := lockServiceListingForResourceTx(ctx, tx, partnerID, listingID); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(blob_key, '') FROM service_listing_images
			 WHERE service_listing_id=$1 FOR UPDATE`,
			listingID,
		).Scan(&previousBlobKey)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		if blobKey != "" {
			if err := s.blobs.Put(ctx, blobKey, contentType, data); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx,
				`INSERT INTO service_listing_images(service_listing_id, content_type, blob_key, data, updated_at)
				 VALUES($1, $2, $3, NULL, now())
				 ON CONFLICT (service_listing_id) DO UPDATE SET
				     content_type = EXCLUDED.content_type,
				     blob_key = EXCLUDED.blob_key,
				     data = NULL,
				     updated_at = now()`,
				listingID, contentType, blobKey,
			)
			return wrapDBError(err)
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO service_listing_images(service_listing_id, content_type, blob_key, data, updated_at)
			 VALUES($1, $2, NULL, $3, now())
			 ON CONFLICT (service_listing_id) DO UPDATE SET
			     content_type = EXCLUDED.content_type,
			     blob_key = NULL,
			     data = EXCLUDED.data,
			     updated_at = now()`,
			listingID, contentType, data,
		)
		return wrapDBError(err)
	})
	if err != nil {
		if blobKey != "" && blobKey != previousBlobKey && s.blobs != nil {
			_ = s.blobs.Delete(ctx, blobKey)
		}
		return err
	}
	if previousBlobKey != "" && previousBlobKey != blobKey && s.blobs != nil {
		_ = s.blobs.Delete(ctx, previousBlobKey)
	}
	return nil
}

// DeleteServiceImage removes a partner-owned listing image and its stored blob.
func (s *Store) DeleteServiceImage(ctx context.Context, partnerID, listingID int) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var blobKey string
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		blobKey = ""
		if err := lockServiceListingForResourceTx(ctx, tx, partnerID, listingID); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(blob_key, '') FROM service_listing_images
			 WHERE service_listing_id=$1 FOR UPDATE`,
			listingID,
		).Scan(&blobKey)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`DELETE FROM service_listing_images WHERE service_listing_id=$1`,
			listingID,
		)
		return err
	})
	if err != nil {
		return err
	}
	if blobKey != "" && s.blobs != nil {
		_ = s.blobs.Delete(ctx, blobKey)
	}
	return nil
}

// GetServiceImageBySlug returns an image only for a published listing of an
// active partner.
func (s *Store) GetServiceImageBySlug(ctx context.Context, slug string) (string, []byte, time.Time, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var contentType, blobKey string
	var data []byte
	var updatedAt time.Time
	err := s.DB.QueryRowContext(ctx,
		`SELECT image.content_type, COALESCE(image.blob_key, ''), image.data, image.updated_at
		 FROM service_listing_images image
		 JOIN service_listings s ON s.id=image.service_listing_id
		 JOIN partners p ON p.id=s.partner_id
		 WHERE s.slug=$1 AND s.state='published' AND p.status='active'`,
		slug,
	).Scan(&contentType, &blobKey, &data, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, time.Time{}, ErrServiceNotFound
	}
	if err != nil {
		return "", nil, time.Time{}, err
	}
	return s.serviceImageData(ctx, contentType, blobKey, data, updatedAt)
}

// GetServiceImageForOwner returns an image for partner preview, including
// listings that are still drafts.
func (s *Store) GetServiceImageForOwner(ctx context.Context, partnerID, listingID int) (string, []byte, time.Time, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var contentType, blobKey string
	var data []byte
	var updatedAt time.Time
	err := s.DB.QueryRowContext(ctx,
		`SELECT image.content_type, COALESCE(image.blob_key, ''), image.data, image.updated_at
		 FROM service_listing_images image
		 JOIN service_listings s ON s.id=image.service_listing_id
		 JOIN partners p ON p.id=s.partner_id
		 WHERE image.service_listing_id=$1 AND s.partner_id=$2 AND p.status='active'`,
		listingID, partnerID,
	).Scan(&contentType, &blobKey, &data, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, time.Time{}, ErrServiceNotFound
	}
	if err != nil {
		return "", nil, time.Time{}, err
	}
	return s.serviceImageData(ctx, contentType, blobKey, data, updatedAt)
}
