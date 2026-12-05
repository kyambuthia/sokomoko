// Package directory manages public service discovery and seller-owned offerings.
// It does not reserve appointments, accept payments or store clinical records.
package directory

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	"github.com/kyambuthia/sokomoko/internal/money"
	"github.com/kyambuthia/sokomoko/internal/slug"
)

var (
	ErrForbidden = errors.New("partner role required")
	ErrInvalid   = errors.New("invalid service listing")
)

type Actor struct {
	ID   int
	Role string
}
type Input struct {
	Title           string                 `json:"title"`
	Description     string                 `json:"description"`
	Category        string                 `json:"category"`
	DurationMinutes int                    `json:"duration_minutes"`
	PriceMode       string                 `json:"price_mode"`
	Price           string                 `json:"price"`
	Currency        string                 `json:"currency"`
	PublicArea      string                 `json:"public_area"`
	DeliveryMode    string                 `json:"delivery_mode"`
	State           string                 `json:"state"`
	Version         int                    `json:"version"`
	Timezone        string                 `json:"timezone"`
	PublicLat       *float64               `json:"public_lat,omitempty"`
	PublicLng       *float64               `json:"public_lng,omitempty"`
	WeeklyHours     []db.ServiceWeeklyHour `json:"weekly_hours"`
}
type store interface {
	BrowseServices(context.Context, db.ServiceFilter) ([]db.ServiceListing, int, error)
	PublicService(context.Context, string) (*db.ServiceListing, error)
	OwnService(context.Context, int, int) (*db.ServiceListing, error)
	OwnServicesByState(context.Context, int, string, int, int) ([]db.ServiceListing, int, error)
	SaveService(context.Context, int, db.ServiceListing) (*db.ServiceListing, error)
	SaveServiceImage(context.Context, int, int, string, []byte) error
	DeleteServiceImage(context.Context, int, int) error
	GetServiceImageBySlug(context.Context, string) (string, []byte, time.Time, error)
	GetServiceImageForOwner(context.Context, int, int) (string, []byte, time.Time, error)
}

type partnerIDResolver interface {
	PartnerIDForUser(context.Context, int) (int, error)
}
type Service struct {
	store    store
	geocoder Geocoder
}

func New(s store) *Service     { return &Service{store: s, geocoder: LocalityGeocoder{}} }
func validActor(a *Actor) bool { return a != nil && a.ID > 0 && a.Role == domain.RolePartner }
func text(s string, min, max int, multiline bool) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) < min || utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t')) {
			return false
		}
	}
	return true
}
func oneOf(s string, values ...string) bool {
	for _, v := range values {
		if s == v {
			return true
		}
	}
	return false
}
func pageBounds(page, limit int) bool { return page >= 1 && page <= 1000 && limit >= 1 && limit <= 50 }
func (s *Service) Browse(ctx context.Context, f db.ServiceFilter, page int) ([]db.ServiceListing, int, error) {
	f.Query = strings.TrimSpace(f.Query)
	f.Area = strings.TrimSpace(f.Area)
	f.Category = strings.TrimSpace(f.Category)
	f.DeliveryMode = strings.TrimSpace(f.DeliveryMode)
	if f.PartnerID < 0 || f.PartnerID > 2147483647 || (f.DeliveryMode != "" && !oneOf(f.DeliveryMode, "premises", "mobile", "remote")) || !pageBounds(page, f.Limit) || !text(f.Query, 0, 120, false) || !text(f.Area, 0, 120, false) || (f.Category != "" && !oneOf(f.Category, "hair", "beauty", "dental", "wellness", "home", "other")) {
		return nil, 0, ErrInvalid
	}
	if f.Lat == nil && f.Lng == nil && f.RadiusKM > 0 && f.Area != "" && s.geocoder != nil {
		if lat, lng, ok, err := s.geocoder.GeocodeLocality(ctx, f.Area); err == nil && ok {
			f.Lat, f.Lng = &lat, &lng
		}
	}
	if err := ValidateSearchRadius(f.Lat, f.Lng, f.RadiusKM); err != nil {
		return nil, 0, err
	}
	f.Offset = (page - 1) * f.Limit
	return s.store.BrowseServices(ctx, f)
}

const maxServiceSlugLength = 160

func (s *Service) Public(ctx context.Context, key string) (*db.ServiceListing, error) {
	if !slug.ValidWithMaxLength(key, maxServiceSlugLength) {
		return nil, db.ErrServiceNotFound
	}
	return s.store.PublicService(ctx, key)
}
func (s *Service) Own(ctx context.Context, a *Actor, page, limit int) ([]db.ServiceListing, int, error) {
	return s.OwnByState(ctx, a, "", page, limit)
}

func (s *Service) OwnByState(ctx context.Context, a *Actor, state string, page, limit int) ([]db.ServiceListing, int, error) {
	if !validActor(a) {
		return nil, 0, ErrForbidden
	}
	if !pageBounds(page, limit) || (state != "" && !oneOf(state, "draft", "published", "archived")) {
		return nil, 0, ErrInvalid
	}
	return s.store.OwnServicesByState(ctx, a.ID, state, limit, (page-1)*limit)
}
func (s *Service) Edit(ctx context.Context, a *Actor, id int) (*db.ServiceListing, error) {
	if !validActor(a) {
		return nil, ErrForbidden
	}
	if id <= 0 {
		return nil, db.ErrServiceNotFound
	}
	return s.store.OwnService(ctx, a.ID, id)
}

// partnerID resolves the active partner workspace for an actor. The database
// scopes image writes by partner ID rather than user ID, matching SaveService.
func (s *Service) partnerID(ctx context.Context, a *Actor) (int, error) {
	if !validActor(a) {
		return 0, ErrForbidden
	}
	resolver, ok := s.store.(partnerIDResolver)
	if !ok {
		return a.ID, nil
	}
	partnerID, err := resolver.PartnerIDForUser(ctx, a.ID)
	if err != nil {
		return 0, err
	}
	if partnerID <= 0 {
		return 0, ErrForbidden
	}
	return partnerID, nil
}

func validImage(contentType string, data []byte) bool {
	return len(data) > 0 && oneOf(contentType, "image/jpeg", "image/png")
}

func (s *Service) SaveImage(ctx context.Context, a *Actor, listingID int, contentType string, data []byte) error {
	if !validActor(a) {
		return ErrForbidden
	}
	if listingID <= 0 {
		return db.ErrServiceNotFound
	}
	if !validImage(contentType, data) {
		return ErrInvalid
	}
	partnerID, err := s.partnerID(ctx, a)
	if err != nil {
		return err
	}
	return s.store.SaveServiceImage(ctx, partnerID, listingID, contentType, data)
}

func (s *Service) DeleteImage(ctx context.Context, a *Actor, listingID int) error {
	if !validActor(a) {
		return ErrForbidden
	}
	if listingID <= 0 {
		return db.ErrServiceNotFound
	}
	partnerID, err := s.partnerID(ctx, a)
	if err != nil {
		return err
	}
	return s.store.DeleteServiceImage(ctx, partnerID, listingID)
}

func (s *Service) PublicImage(ctx context.Context, listingSlug string) (string, []byte, time.Time, error) {
	if !slug.ValidWithMaxLength(listingSlug, maxServiceSlugLength) {
		return "", nil, time.Time{}, db.ErrServiceNotFound
	}
	return s.store.GetServiceImageBySlug(ctx, listingSlug)
}

func (s *Service) OwnerImage(ctx context.Context, a *Actor, listingID int) (string, []byte, time.Time, error) {
	if !validActor(a) {
		return "", nil, time.Time{}, ErrForbidden
	}
	if listingID <= 0 {
		return "", nil, time.Time{}, db.ErrServiceNotFound
	}
	partnerID, err := s.partnerID(ctx, a)
	if err != nil {
		return "", nil, time.Time{}, err
	}
	return s.store.GetServiceImageForOwner(ctx, partnerID, listingID)
}

func (s *Service) Save(ctx context.Context, a *Actor, id int, in Input) (*db.ServiceListing, error) {
	if !validActor(a) {
		return nil, ErrForbidden
	}
	// Older API clients may not send the newly added schedule fields on update.
	// Preserve those values when omitted; an explicit empty array clears hours.
	if id > 0 && (in.Timezone == "" || in.WeeklyHours == nil) {
		current, err := s.store.OwnService(ctx, a.ID, id)
		if err != nil {
			return nil, err
		}
		if in.Timezone == "" {
			in.Timezone = current.Timezone
		}
		if in.WeeklyHours == nil {
			in.WeeklyHours = current.WeeklyHours
		}
	}
	if in.WeeklyHours == nil {
		in.WeeklyHours = []db.ServiceWeeklyHour{}
	}
	in.Title = strings.TrimSpace(in.Title)
	// URL-encoded browser forms submit textarea line breaks as CRLF.
	// Store canonical LF before checking length and control characters.
	in.Description = strings.TrimSpace(strings.ReplaceAll(in.Description, "\r\n", "\n"))
	in.PublicArea = strings.TrimSpace(in.PublicArea)
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	in.Timezone = strings.TrimSpace(in.Timezone)
	if in.Timezone == "" {
		in.Timezone = "Africa/Nairobi"
	}
	for i := range in.WeeklyHours {
		in.WeeklyHours[i].OpensAt = strings.TrimSpace(in.WeeklyHours[i].OpensAt)
		in.WeeklyHours[i].ClosesAt = strings.TrimSpace(in.WeeklyHours[i].ClosesAt)
	}
	sort.Slice(in.WeeklyHours, func(i, j int) bool { return in.WeeklyHours[i].Weekday < in.WeeklyHours[j].Weekday })
	price, err := money.ParseCurrency(strings.TrimSpace(in.Price), in.Currency)
	if in.PriceMode == "quote" && strings.TrimSpace(in.Price) == "" {
		price = 0
		err = nil
	}
	if validationErr := validateInput(id, in, price, err); validationErr != nil {
		return nil, validationErr
	}
	pubLat, pubLng, coordErr := ValidatePublicCoordinates(in.DeliveryMode, in.PublicLat, in.PublicLng)
	if coordErr != nil {
		return nil, coordErr
	}
	if pubLat == nil && pubLng == nil && in.DeliveryMode == "premises" && s.geocoder != nil {
		if lat, lng, ok, err := s.geocoder.GeocodeLocality(ctx, in.PublicArea); err == nil && ok {
			pubLat, pubLng = &lat, &lng
		}
	}
	v := db.ServiceListing{ID: id, Title: in.Title, Description: in.Description, Category: in.Category, DurationMinutes: in.DurationMinutes, PriceMode: in.PriceMode, PriceCents: price, Currency: in.Currency, PublicArea: in.PublicArea, DeliveryMode: in.DeliveryMode, State: in.State, Version: in.Version, Timezone: in.Timezone, PublicLat: pubLat, PublicLng: pubLng, WeeklyHours: in.WeeklyHours}
	if id == 0 {
		var suffix [8]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return nil, err
		}
		base := slug.Make(in.Title)
		if len(base) > 120 {
			base = strings.TrimRight(base[:120], "-")
		}
		if base == "" {
			base = "service"
		}
		v.Slug = base + "-" + hex.EncodeToString(suffix[:])
	}
	return s.store.SaveService(ctx, a.ID, v)
}
