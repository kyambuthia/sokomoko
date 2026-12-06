package directory

import (
	"context"
	"math"
	"strings"
)

const MaxSearchRadiusKM = 100.0

// Geocoder resolves a named public locality or neighbourhood to approximate
// coordinates without exposing private addresses or wiring keystroke queries.
type Geocoder interface {
	GeocodeLocality(ctx context.Context, area string) (lat, lng float64, ok bool, err error)
}

// LocalityGeocoder maps known public service areas to coarse locality centroids.
type LocalityGeocoder struct{}

type localityCentroid struct {
	name string
	lat  float64
	lng  float64
}

// Specific neighbourhoods must be checked before broader city names so
// "Westlands, Nairobi" resolves to Westlands rather than Nairobi.
var localityCentroids = []localityCentroid{
	{name: "westlands", lat: -1.264700, lng: 36.801900},
	{name: "kilimani", lat: -1.289600, lng: 36.783100},
	{name: "kileleshwa", lat: -1.281400, lng: 36.776400},
	{name: "lavington", lat: -1.279700, lng: 36.766700},
	{name: "karen", lat: -1.319200, lng: 36.706900},
	{name: "langata", lat: -1.366700, lng: 36.733300},
	{name: "parklands", lat: -1.263600, lng: 36.818600},
	{name: "upper hill", lat: -1.298100, lng: 36.816900},
	{name: "kasarani", lat: -1.221900, lng: 36.896900},
	{name: "cbd", lat: -1.283333, lng: 36.816667},
	{name: "nairobi", lat: -1.286389, lng: 36.817223},
	{name: "mombasa", lat: -4.043477, lng: 39.668206},
	{name: "kisumu", lat: -0.091702, lng: 34.767956},
	{name: "nakuru", lat: -0.303099, lng: 36.080026},
	{name: "eldoret", lat: 0.514277, lng: 35.269780},
}

func (LocalityGeocoder) GeocodeLocality(_ context.Context, area string) (float64, float64, bool, error) {
	normalized := strings.ToLower(strings.TrimSpace(area))
	if normalized == "" {
		return 0, 0, false, nil
	}
	for _, locality := range localityCentroids {
		if normalized == locality.name {
			return locality.lat, locality.lng, true, nil
		}
	}
	for _, locality := range localityCentroids {
		if strings.Contains(normalized, locality.name) {
			return locality.lat, locality.lng, true, nil
		}
	}
	return 0, 0, false, nil
}

func validLatLng(lat, lng float64) bool {
	return !math.IsNaN(lat) && !math.IsInf(lat, 0) &&
		!math.IsNaN(lng) && !math.IsInf(lng, 0) &&
		lat >= -90 && lat <= 90 &&
		lng >= -180 && lng <= 180
}

// ValidatePublicCoordinates enforces that only premises-based services may
// store or publish coordinates, and validates latitude/longitude bounds.
func ValidatePublicCoordinates(deliveryMode string, lat, lng *float64) (*float64, *float64, error) {
	if deliveryMode != "premises" {
		return nil, nil, nil
	}
	if lat == nil && lng == nil {
		return nil, nil, nil
	}
	if lat == nil || lng == nil || !validLatLng(*lat, *lng) {
		return nil, nil, ErrInvalid
	}
	latCopy, lngCopy := *lat, *lng
	return &latCopy, &lngCopy, nil
}

// ValidateSearchRadius validates optional coordinate + radius discovery filters.
func ValidateSearchRadius(lat, lng *float64, radiusKM float64) error {
	if lat == nil && lng == nil && radiusKM == 0 {
		return nil
	}
	if lat == nil || lng == nil || !validLatLng(*lat, *lng) {
		return ErrInvalid
	}
	if math.IsNaN(radiusKM) || math.IsInf(radiusKM, 0) || radiusKM <= 0 || radiusKM > MaxSearchRadiusKM {
		return ErrInvalid
	}
	return nil
}
