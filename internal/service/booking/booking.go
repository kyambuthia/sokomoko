// Package booking validates and creates appointment requests.
package booking

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	"github.com/kyambuthia/sokomoko/internal/slug"
)

var (
	ErrForbidden               = errors.New("customer role required")
	ErrInvalid                 = errors.New("invalid booking request")
	ErrListingChanged          = errors.New("service listing changed; reload before requesting")
	ErrUnavailable             = errors.New("that time is no longer available")
	ErrTimeConflict            = errors.New("that time has already been requested")
	ErrIdempotencyConflict     = errors.New("request key was already used for another appointment")
	ErrNotFound                = errors.New("appointment request not found")
	ErrInvalidState            = errors.New("appointment request cannot move to that state")
	ErrVersionConflict         = errors.New("appointment request changed; reload before updating")
	ErrResponseExpired         = errors.New("provider response deadline has passed")
	ErrAvailabilityUnavailable = errors.New("service availability is unavailable")
	ErrLastActiveResource      = errors.New("listing must keep at least one active resource")
	ErrDuplicateResource       = errors.New("resource name already exists")

	errResourceStoreUnavailable = errors.New("service resource store is unavailable")
)

type Actor struct {
	ID        int
	Role      string
	PartnerID int
}

type store interface {
	PublicService(context.Context, string) (*db.ServiceListing, error)
	RequestServiceBooking(context.Context, int, int, int, time.Time, string, []byte) (*db.ServiceBooking, error)
	ServiceBookingByIdempotency(context.Context, int, string, []byte) (*db.ServiceBooking, error)
	ServiceBookingsForCustomer(context.Context, int, int, int) ([]db.ServiceBooking, int, error)
	ServiceBookingsForPartner(context.Context, int, int, int) ([]db.ServiceBooking, int, error)
	TransitionServiceBooking(context.Context, int, int, string, string, int64) error
}

type resourceLister interface {
	ListServiceResources(context.Context, int, bool) ([]db.ServiceResource, error)
}

type partnerResourceLister interface {
	ListServiceResourcesForPartner(context.Context, int, int, bool) ([]db.ServiceResource, error)
}

type resourceCreator interface {
	CreateServiceResource(context.Context, int, int, string) (db.ServiceResource, error)
}

type resourceUpdater interface {
	UpdateServiceResource(context.Context, int, int, int64, string, bool) (db.ServiceResource, error)
}

type partnerIDResolver interface {
	PartnerIDForUser(context.Context, int) (int, error)
}

type Service struct{ store store }

func New(s store) *Service { return &Service{store: s} }

type AvailabilitySlot struct {
	LocalStart string
	StartsAt   time.Time
	EndsAt     time.Time
}

type Availability struct {
	ServiceSlug     string
	ListingVersion  int
	Date            string
	Timezone        string
	DurationMinutes int
	Slots           []AvailabilitySlot
}

type availabilityStore interface {
	ServiceBookingIntervals(context.Context, int, time.Time, time.Time) ([]db.ServiceBookingInterval, error)
}

type resourceAvailabilityStore interface {
	ServiceBookingIntervalsForResource(context.Context, int, int64, time.Time, time.Time) ([]db.ServiceBookingInterval, error)
}

type resourceRequestStore interface {
	RequestServiceBookingForResource(context.Context, int, int64, int, int, time.Time, string, []byte) (*db.ServiceBooking, error)
}

const localMinuteLayout = "2006-01-02T15:04"

func parseLocalStart(value string, loc *time.Location) (time.Time, bool) {
	if len(value) != len(localMinuteLayout) {
		return time.Time{}, false
	}
	local, err := time.ParseInLocation(localMinuteLayout, value, loc)
	if err != nil || local.Format(localMinuteLayout) != value {
		return time.Time{}, false
	}
	wall, err := time.Parse(localMinuteLayout, value)
	if err != nil {
		return time.Time{}, false
	}

	// A local minute may map to zero instants during a spring-forward gap or
	// two instants during a fall-back fold. Accept only an unambiguous instant.
	offsets := map[int]struct{}{}
	for delta := -48 * time.Hour; delta <= 48*time.Hour; delta += 6 * time.Hour {
		_, offset := local.Add(delta).In(loc).Zone()
		offsets[offset] = struct{}{}
	}
	matches := 0
	var instant time.Time
	for offset := range offsets {
		candidate := wall.Add(-time.Duration(offset) * time.Second)
		if candidate.In(loc).Format(localMinuteLayout) == value {
			matches++
			instant = candidate
		}
	}
	return instant.UTC(), matches == 1
}

// Availability suggests starts on a 15-minute cadence from the listing's
// opening time. It is advisory; Request rechecks schedule and capacity in SQL.
func (s *Service) Availability(ctx context.Context, listingSlug, localDate string) (Availability, error) {
	return s.AvailabilityForResource(ctx, listingSlug, localDate, 0)
}

// AvailabilityForResource suggests starts for one resource. A non-positive
// resource ID follows the listing's first active resource.
func (s *Service) AvailabilityForResource(ctx context.Context, listingSlug, localDate string, resourceID int64) (Availability, error) {
	if !slug.ValidWithMaxLength(listingSlug, 160) {
		return Availability{}, ErrInvalid
	}
	if resourceID < 0 {
		return Availability{}, ErrInvalid
	}
	date, err := time.Parse("2006-01-02", localDate)
	if err != nil || date.Format("2006-01-02") != localDate {
		return Availability{}, ErrInvalid
	}

	listing, err := s.store.PublicService(ctx, listingSlug)
	if err != nil {
		return Availability{}, err
	}
	loc, err := time.LoadLocation(listing.Timezone)
	if err != nil {
		return Availability{}, ErrAvailabilityUnavailable
	}
	dayStart := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
	if dayStart.Format("2006-01-02") != localDate {
		return Availability{}, ErrInvalid
	}
	dayEnd := dayStart.AddDate(0, 0, 1)
	availability := Availability{
		ServiceSlug: listing.Slug, ListingVersion: listing.Version, Date: localDate,
		Timezone: listing.Timezone, DurationMinutes: listing.DurationMinutes,
		Slots: make([]AvailabilitySlot, 0),
	}
	weekday := int(time.Date(date.Year(), date.Month(), date.Day(), 12, 0, 0, 0, loc).Weekday())
	var opensAt, closesAt string
	for _, hours := range listing.WeeklyHours {
		if hours.Weekday == weekday {
			opensAt, closesAt = hours.OpensAt, hours.ClosesAt
			break
		}
	}
	if opensAt == "" || closesAt == "" {
		return availability, nil
	}

	opens, err := time.Parse("15:04", opensAt)
	if err != nil {
		return Availability{}, ErrAvailabilityUnavailable
	}
	closes, err := time.Parse("15:04", closesAt)
	if err != nil {
		return Availability{}, ErrAvailabilityUnavailable
	}
	openMinute := opens.Hour()*60 + opens.Minute()
	closeMinute := closes.Hour()*60 + closes.Minute()
	wallDay := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	wallStart := wallDay.Add(time.Duration(openMinute) * time.Minute)
	wallEnd := wallDay.Add(time.Duration(closeMinute) * time.Minute)

	var busy []db.ServiceBookingInterval
	switch store := s.store.(type) {
	case resourceAvailabilityStore:
		busy, err = store.ServiceBookingIntervalsForResource(ctx, listing.ID, resourceID, dayStart, dayEnd)
	default:
		if resourceID > 0 {
			return Availability{}, ErrAvailabilityUnavailable
		}
		legacy, ok := s.store.(availabilityStore)
		if !ok {
			return Availability{}, ErrAvailabilityUnavailable
		}
		busy, err = legacy.ServiceBookingIntervals(ctx, listing.ID, dayStart, dayEnd)
	}
	if err != nil {
		switch {
		case errors.Is(err, db.ErrServiceNotFound):
			return Availability{}, db.ErrServiceNotFound
		case errors.Is(err, db.ErrServiceResourceInvalid):
			return Availability{}, ErrInvalid
		default:
			return Availability{}, err
		}
	}
	now := time.Now().UTC()
	for wall := wallStart; wall.Before(wallEnd); wall = wall.Add(15 * time.Minute) {
		localStart := wall.Format(localMinuteLayout)
		startsAt, unambiguous := parseLocalStart(localStart, loc)
		if !unambiguous || !startsAt.After(now) {
			continue
		}
		endsAt := startsAt.Add(time.Duration(listing.DurationMinutes) * time.Minute)
		startLocal, endLocal := startsAt.In(loc), endsAt.In(loc)
		if startLocal.Format("2006-01-02") != localDate || endLocal.Format("2006-01-02") != localDate {
			continue
		}
		endMinute := endLocal.Hour()*60 + endLocal.Minute()
		if endMinute > closeMinute {
			continue
		}
		_, startOffset := startLocal.Zone()
		_, endOffset := endLocal.Zone()
		if startOffset != endOffset {
			continue
		}
		available := true
		for _, interval := range busy {
			if interval.StartsAt.Before(endsAt) && interval.EndsAt.After(startsAt) {
				available = false
				break
			}
		}
		if available {
			availability.Slots = append(availability.Slots, AvailabilitySlot{
				LocalStart: localStart, StartsAt: startsAt.UTC(), EndsAt: endsAt.UTC(),
			})
		}
	}
	return availability, nil
}

func validActor(actor *Actor) bool {
	return actor != nil && actor.ID > 0 && actor.Role == domain.RoleUser
}

// Request creates an idempotent request using the listing version the customer
// saw. The database rechecks opening hours, capacity and current price.
func (s *Service) Request(ctx context.Context, actor *Actor, listingSlug, startsAtLocal string, expectedListingVersion int, idempotencyKey string) (*db.ServiceBooking, error) {
	return s.requestForResource(ctx, actor, listingSlug, expectedListingVersion, 0, startsAtLocal, idempotencyKey)
}

// RequestForResource creates an idempotent request for a selected resource. A
// non-positive resource ID follows the listing's first active resource.
func (s *Service) RequestForResource(ctx context.Context, actor *Actor, listingSlug string, expectedListingVersion int, resourceID int64, localStart, idempotencyKey string) (ServiceBooking, error) {
	booking, err := s.requestForResource(ctx, actor, listingSlug, expectedListingVersion, resourceID, localStart, idempotencyKey)
	if err != nil {
		return ServiceBooking{}, err
	}
	if booking == nil {
		return ServiceBooking{}, nil
	}
	return *booking, nil
}

func (s *Service) requestForResource(ctx context.Context, actor *Actor, listingSlug string, expectedListingVersion int, resourceID int64, startsAtLocal, idempotencyKey string) (*db.ServiceBooking, error) {
	if !validActor(actor) {
		return nil, ErrForbidden
	}
	key := strings.TrimSpace(idempotencyKey)
	keyLength := utf8.RuneCountInString(key)
	if !slug.ValidWithMaxLength(listingSlug, 160) || expectedListingVersion <= 0 ||
		resourceID < 0 || key != idempotencyKey || keyLength < 16 || keyLength > 128 {
		return nil, ErrInvalid
	}

	payload := fmt.Sprintf("service-booking-v1\x00%s\x00%d\x00%s", listingSlug, expectedListingVersion, startsAtLocal)
	if resourceID > 0 {
		payload = fmt.Sprintf("service-booking-v1\x00%s\x00%d\x00%d\x00%s",
			listingSlug, expectedListingVersion, resourceID, startsAtLocal)
	}
	hash := sha256.Sum256([]byte(payload))
	existing, err := s.store.ServiceBookingByIdempotency(ctx, actor.ID, key, hash[:])
	if errors.Is(err, db.ErrServiceBookingIdempotencyConflict) {
		return nil, ErrIdempotencyConflict
	}
	if errors.Is(err, db.ErrServiceBookingForbidden) {
		return nil, ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}

	listing, err := s.store.PublicService(ctx, listingSlug)
	if err != nil {
		return nil, err
	}
	if listing.Version != expectedListingVersion {
		return nil, ErrListingChanged
	}
	loc, err := time.LoadLocation(listing.Timezone)
	if err != nil {
		return nil, ErrUnavailable
	}
	startsAtUTC, valid := parseLocalStart(startsAtLocal, loc)
	if !valid || !startsAtUTC.After(time.Now().UTC()) {
		return nil, ErrInvalid
	}

	var booking *db.ServiceBooking
	if resourceStore, ok := s.store.(resourceRequestStore); ok {
		booking, err = resourceStore.RequestServiceBookingForResource(
			ctx, listing.ID, resourceID, actor.ID, listing.Version, startsAtUTC, key, hash[:],
		)
	} else if resourceID > 0 {
		return nil, ErrUnavailable
	} else {
		booking, err = s.store.RequestServiceBooking(
			ctx, actor.ID, listing.ID, listing.Version, startsAtUTC, key, hash[:],
		)
	}
	switch {
	case errors.Is(err, db.ErrServiceBookingConflict):
		return nil, ErrTimeConflict
	case errors.Is(err, db.ErrServiceBookingUnavailable):
		return nil, ErrUnavailable
	case errors.Is(err, db.ErrServiceBookingIdempotencyConflict):
		return nil, ErrIdempotencyConflict
	case errors.Is(err, db.ErrServiceBookingForbidden):
		return nil, ErrForbidden
	case errors.Is(err, db.ErrServiceBookingInvalidRequest):
		return nil, ErrInvalid
	case errors.Is(err, db.ErrServiceConflict):
		return nil, ErrListingChanged
	}
	return booking, err
}

// ListResources returns a listing's bookable resources.
func (s *Service) ListResources(ctx context.Context, listingID int, includeInactive bool) ([]ServiceResource, error) {
	resources, ok := s.store.(resourceLister)
	if !ok {
		return nil, errResourceStoreUnavailable
	}
	items, err := resources.ListServiceResources(ctx, listingID, includeInactive)
	if errors.Is(err, db.ErrServiceResourceInvalid) {
		return nil, ErrInvalid
	}
	return items, err
}

// ListResourcesForActor returns resources only for the caller's listing. A
// partner must own the listing and still have an active partner account;
// missing and foreign listings are indistinguishable.
func (s *Service) ListResourcesForActor(ctx context.Context, actor *Actor, listingID int, includeInactive bool) ([]ServiceResource, error) {
	if !validResourceActor(actor) || listingID <= 0 {
		if !validResourceActor(actor) {
			return nil, ErrForbidden
		}
		return nil, db.ErrServiceNotFound
	}
	if actor.Role != domain.RolePartner {
		return s.ListResources(ctx, listingID, includeInactive)
	}

	partnerID := actor.PartnerID
	if partnerID <= 0 {
		var err error
		partnerID, err = s.resourcePartnerID(ctx, actor)
		if err != nil {
			return nil, err
		}
	}
	if partnerID <= 0 {
		return nil, db.ErrServiceNotFound
	}
	resources, ok := s.store.(partnerResourceLister)
	if !ok {
		return nil, errResourceStoreUnavailable
	}
	items, err := resources.ListServiceResourcesForPartner(ctx, partnerID, listingID, includeInactive)
	if errors.Is(err, db.ErrServiceResourceInvalid) {
		return nil, ErrInvalid
	}
	return items, err
}

// CreateResource adds a bookable resource to a partner-owned listing. Admins
// and staff are trusted internal callers and are not scoped to one partner.
func (s *Service) CreateResource(ctx context.Context, actor *Actor, listingID int, name string) (ServiceResource, error) {
	if !validResourceActor(actor) {
		return ServiceResource{}, ErrForbidden
	}
	if listingID <= 0 {
		return ServiceResource{}, ErrInvalid
	}
	resources, ok := s.store.(resourceCreator)
	if !ok {
		return ServiceResource{}, errResourceStoreUnavailable
	}
	partnerID, err := s.resourcePartnerID(ctx, actor)
	if err != nil {
		return ServiceResource{}, err
	}
	resource, err := resources.CreateServiceResource(ctx, partnerID, listingID, name)
	return resource, mapResourceWriteError(err)
}

// UpdateResource renames or toggles a resource for a partner-owned listing.
func (s *Service) UpdateResource(ctx context.Context, actor *Actor, listingID int, resourceID int64, name string, active bool) (ServiceResource, error) {
	if !validResourceActor(actor) {
		return ServiceResource{}, ErrForbidden
	}
	if listingID <= 0 || resourceID <= 0 {
		return ServiceResource{}, ErrInvalid
	}
	resources, ok := s.store.(resourceUpdater)
	if !ok {
		return ServiceResource{}, errResourceStoreUnavailable
	}
	partnerID, err := s.resourcePartnerID(ctx, actor)
	if err != nil {
		return ServiceResource{}, err
	}
	resource, err := resources.UpdateServiceResource(ctx, partnerID, listingID, resourceID, name, active)
	return resource, mapResourceWriteError(err)
}

func validResourceActor(actor *Actor) bool {
	return actor != nil && actor.ID > 0 &&
		(actor.Role == domain.RolePartner || actor.Role == domain.RoleAdmin || actor.Role == domain.RoleStaff)
}

func (s *Service) resourcePartnerID(ctx context.Context, actor *Actor) (int, error) {
	if actor.Role != domain.RolePartner {
		return 0, nil
	}
	// The database scopes partner writes by partner ID rather than user ID.
	resolver, ok := s.store.(partnerIDResolver)
	if !ok {
		return actor.ID, nil
	}
	partnerID, err := resolver.PartnerIDForUser(ctx, actor.ID)
	if err != nil {
		return 0, err
	}
	if partnerID <= 0 {
		return 0, ErrForbidden
	}
	return partnerID, nil
}

func mapResourceWriteError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, db.ErrLastActiveResource):
		return ErrLastActiveResource
	case errors.Is(err, db.ErrServiceResourceInvalid):
		return ErrInvalid
	case errors.Is(err, db.ErrUniqueConstraint):
		return ErrDuplicateResource
	default:
		return err
	}
}

// ForCustomer returns a customer's own appointment requests.
func (s *Service) ForCustomer(ctx context.Context, actor *Actor, page, limit int) ([]db.ServiceBooking, int, error) {
	if actor == nil || actor.ID <= 0 || actor.Role != domain.RoleUser {
		return nil, 0, ErrForbidden
	}
	if page < 1 || page > 1000 || limit < 1 || limit > 50 {
		return nil, 0, ErrInvalid
	}
	items, total, err := s.store.ServiceBookingsForCustomer(ctx, actor.ID, limit, (page-1)*limit)
	if errors.Is(err, db.ErrServiceBookingForbidden) {
		return nil, 0, ErrForbidden
	}
	return items, total, err
}

// ForPartner returns appointment requests for the partner's active shop membership.
func (s *Service) ForPartner(ctx context.Context, actor *Actor, page, limit int) ([]db.ServiceBooking, int, error) {
	if actor == nil || actor.ID <= 0 || actor.Role != domain.RolePartner {
		return nil, 0, ErrForbidden
	}
	if page < 1 || page > 1000 || limit < 1 || limit > 50 {
		return nil, 0, ErrInvalid
	}
	items, total, err := s.store.ServiceBookingsForPartner(ctx, actor.ID, limit, (page-1)*limit)
	if errors.Is(err, db.ErrServiceBookingForbidden) {
		return nil, 0, ErrForbidden
	}
	return items, total, err
}

// Cancel lets a customer withdraw their own future request or confirmed booking.
func (s *Service) Cancel(ctx context.Context, actor *Actor, bookingID int, expectedVersion int64) error {
	if actor == nil || actor.ID <= 0 || actor.Role != domain.RoleUser {
		return ErrForbidden
	}
	if bookingID <= 0 || expectedVersion <= 0 {
		return ErrInvalid
	}
	return mapTransitionError(s.store.TransitionServiceBooking(ctx, actor.ID, bookingID, actor.Role, "cancelled", expectedVersion))
}

// Respond lets a partner confirm or reject a still-open request.
func (s *Service) Respond(ctx context.Context, actor *Actor, bookingID int, expectedVersion int64, action string) error {
	if actor == nil || actor.ID <= 0 || actor.Role != domain.RolePartner {
		return ErrForbidden
	}
	if bookingID <= 0 || expectedVersion <= 0 {
		return ErrInvalid
	}
	status := ""
	switch action {
	case "confirm":
		status = "confirmed"
	case "reject":
		status = "rejected"
	case "cancel":
		status = "cancelled"
	case "start":
		status = "in_progress"
	case "complete":
		status = "completed"
	case "no_show":
		status = "no_show"
	default:
		return ErrInvalid
	}
	return mapTransitionError(s.store.TransitionServiceBooking(ctx, actor.ID, bookingID, actor.Role, status, expectedVersion))
}

func mapTransitionError(err error) error {
	switch {
	case errors.Is(err, db.ErrServiceBookingNotFound):
		return ErrNotFound
	case errors.Is(err, db.ErrServiceBookingInvalidState):
		return ErrInvalidState
	case errors.Is(err, db.ErrServiceBookingVersionConflict):
		return ErrVersionConflict
	case errors.Is(err, db.ErrServiceBookingResponseExpired):
		return ErrResponseExpired
	case errors.Is(err, db.ErrServiceBookingForbidden):
		return ErrForbidden
	case errors.Is(err, db.ErrServiceBookingInvalidRequest):
		return ErrInvalid
	default:
		return err
	}
}
