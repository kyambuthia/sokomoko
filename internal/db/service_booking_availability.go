package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type ServiceBookingInterval struct {
	StartsAt time.Time
	EndsAt   time.Time
}

// ServiceBookingIntervals returns occupied intervals for a service within one
// local-day window. Overdue requests do not hide otherwise open times.
func (s *Store) ServiceBookingIntervals(ctx context.Context, listingID int, from, to time.Time) ([]ServiceBookingInterval, error) {
	return s.ServiceBookingIntervalsForResource(ctx, listingID, 0, from, to)
}

// ServiceBookingIntervalsForResource returns occupied intervals for one
// resource, or for the listing's first active resource when resourceID is
// non-positive. Listings without an active resource retain the old all-resource
// view so existing bookings remain visible.
func (s *Store) ServiceBookingIntervalsForResource(ctx context.Context, listingID int, resourceID int64, from, to time.Time) ([]ServiceBookingInterval, error) {
	if listingID <= 0 || !to.After(from) {
		return nil, ErrServiceBookingInvalidRequest
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	if resourceID > 0 {
		var active bool
		err := s.DB.QueryRowContext(ctx,
			`SELECT active FROM service_resources
			 WHERE id=$1 AND service_listing_id=$2`,
			resourceID, listingID,
		).Scan(&active)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrServiceNotFound
		}
		if err != nil {
			return nil, err
		}
		if !active {
			return nil, ErrServiceResourceInvalid
		}
	}

	query := "SELECT starts_at,ends_at FROM service_bookings " +
		"WHERE service_listing_id=$1 AND starts_at < $3 AND ends_at > $2 " +
		"AND (status IN ('confirmed','in_progress') OR " +
		"(status='requested' AND response_deadline > statement_timestamp()))"
	args := []any{listingID, from.UTC(), to.UTC()}
	if resourceID > 0 {
		query += " AND resource_id=$4"
		args = append(args, resourceID)
	} else {
		query += ` AND (
			resource_id = (
				SELECT id FROM service_resources
				WHERE service_listing_id=$1 AND active
				ORDER BY id LIMIT 1
			)
			OR NOT EXISTS (
				SELECT 1 FROM service_resources
				WHERE service_listing_id=$1 AND active
			)
		)`
	}
	query += " ORDER BY starts_at,id"

	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	intervals := make([]ServiceBookingInterval, 0)
	for rows.Next() {
		var interval ServiceBookingInterval
		if err := rows.Scan(&interval.StartsAt, &interval.EndsAt); err != nil {
			return nil, err
		}
		intervals = append(intervals, interval)
	}
	return intervals, rows.Err()
}
