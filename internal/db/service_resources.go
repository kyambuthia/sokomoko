package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrServiceResourceInvalid = errors.New("invalid service resource")
	ErrLastActiveResource     = fmt.Errorf("%w: cannot deactivate the last active service resource", ErrServiceBookingUnavailable)
)

type ServiceResource struct {
	ID               int64     `json:"id"`
	ServiceListingID int       `json:"service_listing_id"`
	Name             string    `json:"name"`
	Active           bool      `json:"active"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func scanServiceResource(row interface{ Scan(...any) error }) (ServiceResource, error) {
	var resource ServiceResource
	err := row.Scan(
		&resource.ID,
		&resource.ServiceListingID,
		&resource.Name,
		&resource.Active,
		&resource.CreatedAt,
		&resource.UpdatedAt,
	)
	return resource, err
}

func validServiceResourceName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	length := utf8.RuneCountInString(name)
	return name, length >= 1 && length <= 80
}

// lockServiceListingForResourceTx serializes resource changes for one listing.
// A non-positive partnerID is reserved for trusted internal callers.
func lockServiceListingForResourceTx(ctx context.Context, tx *sql.Tx, partnerID, listingID int) error {
	if listingID <= 0 {
		return ErrServiceNotFound
	}
	query := `SELECT s.id FROM service_listings s
		JOIN partners p ON p.id=s.partner_id
		WHERE s.id=$1 AND p.status='active'`
	args := []any{listingID}
	if partnerID > 0 {
		query += ` AND s.partner_id=$2`
		args = append(args, partnerID)
	}
	query += ` FOR UPDATE OF s,p`
	var id int
	err := tx.QueryRowContext(ctx, query, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrServiceNotFound
	}
	return err
}

// ListServiceResources returns a listing's resources in stable display order.
func (s *Store) ListServiceResources(ctx context.Context, listingID int, includeInactive bool) ([]ServiceResource, error) {
	return s.listServiceResources(ctx, listingID, includeInactive)
}

// ListServiceResourcesForPartner returns resources only when the listing
// belongs to the active partner. Missing, foreign and suspended listings all
// return ErrServiceNotFound so callers cannot distinguish another tenant.
func (s *Store) ListServiceResourcesForPartner(ctx context.Context, partnerID, listingID int, includeInactive bool) ([]ServiceResource, error) {
	if partnerID <= 0 || listingID <= 0 {
		return nil, ErrServiceNotFound
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var id int
	err := s.DB.QueryRowContext(ctx,
		`SELECT s.id FROM service_listings s
		 JOIN partners p ON p.id=s.partner_id
		 WHERE s.id=$1 AND s.partner_id=$2 AND p.status='active'`,
		listingID, partnerID,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrServiceNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.listServiceResources(ctx, listingID, includeInactive)
}

func (s *Store) listServiceResources(ctx context.Context, listingID int, includeInactive bool) ([]ServiceResource, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	query := `SELECT id,service_listing_id,name,active,created_at,updated_at
		FROM service_resources WHERE service_listing_id=$1`
	if !includeInactive {
		query += ` AND active`
	}
	query += ` ORDER BY id`
	rows, err := s.DB.QueryContext(ctx, query, listingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	resources := make([]ServiceResource, 0)
	for rows.Next() {
		resource, err := scanServiceResource(rows)
		if err != nil {
			return nil, err
		}
		resources = append(resources, resource)
	}
	return resources, rows.Err()
}

// CreateServiceResource adds a bookable resource to a partner-owned listing.
func (s *Store) CreateServiceResource(ctx context.Context, partnerID, listingID int, name string) (ServiceResource, error) {
	name, valid := validServiceResourceName(name)
	if !valid {
		return ServiceResource{}, ErrServiceResourceInvalid
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var resource ServiceResource
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := lockServiceListingForResourceTx(ctx, tx, partnerID, listingID); err != nil {
			return err
		}
		var err error
		resource, err = scanServiceResource(tx.QueryRowContext(ctx,
			`INSERT INTO service_resources(service_listing_id,name)
			 VALUES($1,$2)
			 RETURNING id,service_listing_id,name,active,created_at,updated_at`,
			listingID, name,
		))
		return wrapDBError(err)
	})
	return resource, err
}

// UpdateServiceResource renames or toggles a resource while keeping at least
// one active option for the listing.
func (s *Store) UpdateServiceResource(ctx context.Context, partnerID, listingID int, resourceID int64, name string, active bool) (ServiceResource, error) {
	name, valid := validServiceResourceName(name)
	if !valid || resourceID <= 0 {
		return ServiceResource{}, ErrServiceResourceInvalid
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var resource ServiceResource
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := lockServiceListingForResourceTx(ctx, tx, partnerID, listingID); err != nil {
			return err
		}

		var currentlyActive bool
		err := tx.QueryRowContext(ctx,
			`SELECT active FROM service_resources
			 WHERE id=$1 AND service_listing_id=$2
			 FOR UPDATE`,
			resourceID, listingID,
		).Scan(&currentlyActive)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrServiceNotFound
		}
		if err != nil {
			return err
		}
		if currentlyActive && !active {
			var activeCount int
			if err := tx.QueryRowContext(ctx,
				`SELECT count(*) FROM service_resources
				 WHERE service_listing_id=$1 AND active`,
				listingID,
			).Scan(&activeCount); err != nil {
				return err
			}
			if activeCount <= 1 {
				return ErrLastActiveResource
			}
		}

		resource, err = scanServiceResource(tx.QueryRowContext(ctx,
			`UPDATE service_resources
			 SET name=$1,active=$2
			 WHERE id=$3 AND service_listing_id=$4
			 RETURNING id,service_listing_id,name,active,created_at,updated_at`,
			name, active, resourceID, listingID,
		))
		return wrapDBError(err)
	})
	return resource, err
}
