package routes

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	bookingsvc "github.com/kyambuthia/sokomoko/internal/service/booking"
	directorysvc "github.com/kyambuthia/sokomoko/internal/service/directory"
)

type serviceWeekday struct {
	Number   int
	Name     string
	OpensAt  string
	ClosesAt string
}

// serviceCategoryLink is one quick-filter chip on the public directory. Href
// keeps the visitor's other filters and resets pagination.
type serviceCategoryLink struct {
	Name    string
	Href    string
	Current bool
}

type servicePage struct {
	ConflictListing               *directorysvc.ServiceListing
	State                         string
	Preview                       bool
	Total                         int
	CategoryLinks                 []serviceCategoryLink
	Week                          []serviceWeekday
	Today                         int
	FieldErrors                   map[string]string
	ValidationFields              []directorysvc.FieldError
	Duration                      string
	PublicLat, PublicLng          string
	MapLat, MapLng                string
	Title, Role, CSRFToken, Error string
	Notice                        string
	BookingKey                    string
	LocalDate                     string
	Flash                         Flash
	Viewer                        Viewer
	Listings                      []directorysvc.ServiceListing
	Listing                       *directorysvc.ServiceListing
	Filter                        directorysvc.ServiceFilter
	Pager                         Pager
	Form                          directorysvc.Input
	EditID                        int
	HasImage                      bool
	Resources                     []bookingsvc.ServiceResource
	Categories                    []string
	Weekdays                      []serviceWeekday
	Schedule                      []serviceWeekday
	ConflictSchedule              []serviceWeekday
}

var serviceCategories = []string{"hair", "beauty", "dental", "wellness", "home", "other"}
var serviceWeekdayNames = [...]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

func serviceWeekdayForms(hours []directorysvc.ServiceWeeklyHour) []serviceWeekday {
	byDay := make(map[int]directorysvc.ServiceWeeklyHour, len(hours))
	for _, hour := range hours {
		if hour.Weekday >= 0 && hour.Weekday < len(serviceWeekdayNames) {
			byDay[hour.Weekday] = hour
		}
	}
	days := make([]serviceWeekday, 0, len(serviceWeekdayNames))
	for number, name := range serviceWeekdayNames {
		hour := byDay[number]
		days = append(days, serviceWeekday{Number: number, Name: name, OpensAt: hour.OpensAt, ClosesAt: hour.ClosesAt})
	}
	return days
}

func serviceSchedule(hours []directorysvc.ServiceWeeklyHour) []serviceWeekday {
	days := serviceWeekdayForms(hours)
	schedule := make([]serviceWeekday, 0, len(hours))
	for _, day := range days {
		if day.OpensAt != "" && day.ClosesAt != "" {
			schedule = append(schedule, day)
		}
	}
	return schedule
}

func directoryActor(r *http.Request) *directorysvc.Actor {
	u := auth.GetUserFromContext(r.Context())
	if u == nil {
		return nil
	}
	return &directorysvc.Actor{ID: u.ID, Role: u.Role}
}
func servicePageError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, directorysvc.ErrServiceNotFound):
		NotFound(w, r)
	case errors.Is(err, directorysvc.ErrForbidden):
		http.Error(w, "Seller account required", http.StatusForbidden)
	case errors.Is(err, directorysvc.ErrInvalid):
		http.Error(w, "Invalid service filters or fields", http.StatusBadRequest)
	default:
		serverError(w, r)
	}
}
func Services(a *app.App, own bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		page := pageParamBounded(r, 1000)
		data := servicePage{Title: "Services", Viewer: viewerFromRequest(r), CSRFToken: a.Auth.CSRFToken(r), Categories: serviceCategories}
		data.Filter = directorysvc.ServiceFilter{
			Query:        sanitizeSearchInput(r.URL.Query().Get("q")),
			Category:     sanitizeSearchInput(r.URL.Query().Get("category")),
			Area:         sanitizeSearchInput(r.URL.Query().Get("area")),
			DeliveryMode: sanitizeSearchInput(r.URL.Query().Get("delivery_mode")),
			Limit:        24,
		}
		var total int
		var err error
		if own {
			data.Role = domain.RolePartner
			data.State = r.URL.Query().Get("state")
			data.Listings, total, err = a.Directory.OwnByState(r.Context(), directoryActor(r), data.State, page, 24)
		} else {
			explicitRadius := false
			if raw := r.URL.Query().Get("has_hours"); raw != "" {
				data.Filter.HasHours, err = strconv.ParseBool(raw)
				if err != nil {
					servicePageError(w, r, directorysvc.ErrInvalid)
					return
				}
			}
			if raw := r.URL.Query().Get("lat"); raw != "" {
				v, parseErr := strconv.ParseFloat(raw, 64)
				if parseErr != nil {
					servicePageError(w, r, directorysvc.ErrInvalid)
					return
				}
				data.Filter.Lat = &v
			}
			if raw := r.URL.Query().Get("lng"); raw != "" {
				v, parseErr := strconv.ParseFloat(raw, 64)
				if parseErr != nil {
					servicePageError(w, r, directorysvc.ErrInvalid)
					return
				}
				data.Filter.Lng = &v
			}
			if raw := r.URL.Query().Get("radius_km"); raw != "" {
				data.Filter.RadiusKM, err = strconv.ParseFloat(raw, 64)
				if err != nil {
					servicePageError(w, r, directorysvc.ErrInvalid)
					return
				}
				explicitRadius = true
			}
			if raw := r.URL.Query().Get("partner_id"); raw != "" {
				data.Filter.PartnerID, err = strconv.Atoi(raw)
				if err != nil || data.Filter.PartnerID <= 0 {
					servicePageError(w, r, directorysvc.ErrInvalid)
					return
				}
			}
			// Distance filtering only applies to at-business services. Ignore a
			// radius/coordinates with mobile or remote results instead of returning nothing or 400.
			if (data.Filter.RadiusKM > 0 || data.Filter.Lat != nil || data.Filter.Lng != nil) &&
				(data.Filter.DeliveryMode == "mobile" || data.Filter.DeliveryMode == "remote") {
				if data.Filter.Lat != nil && data.Filter.Lng != nil {
					data.MapLat = strconv.FormatFloat(*data.Filter.Lat, 'f', 6, 64)
					data.MapLng = strconv.FormatFloat(*data.Filter.Lng, 'f', 6, 64)
				}
				data.Filter.Lat = nil
				data.Filter.Lng = nil
				data.Filter.RadiusKM = 0
				data.Notice = "Distance filtering applies to services at the business; showing mobile and remote matches instead."
			}
			// Resolve a named area for the map even when the visitor has not
			// supplied coordinates. Unknown areas fall back to text matching
			// rather than a bare 400 when a radius was also requested.
			if data.Filter.Area != "" && (data.Filter.Lat == nil || data.Filter.Lng == nil) {
				if lat, lng, ok, geocodeErr := (directorysvc.LocalityGeocoder{}).GeocodeLocality(r.Context(), data.Filter.Area); geocodeErr == nil && ok {
					data.MapLat = strconv.FormatFloat(lat, 'f', 6, 64)
					data.MapLng = strconv.FormatFloat(lng, 'f', 6, 64)
				} else if data.Filter.RadiusKM > 0 {
					data.Filter.RadiusKM = 0
					data.Notice = "We could not match that area to map coordinates; showing text matches instead."
				}
			}
			// A map-picked centre without an explicit radius searches within a
			// practical default instead of failing validation.
			if !explicitRadius && data.Filter.Lat != nil && data.Filter.Lng != nil &&
				data.Filter.DeliveryMode != "mobile" && data.Filter.DeliveryMode != "remote" {
				data.Filter.RadiusKM = 10
			}
			data.Listings, total, err = a.Directory.Browse(r.Context(), data.Filter, page)
		}
		if err != nil {
			servicePageError(w, r, err)
			return
		}
		if redirectPastLastPage(w, r, page, 24, total) {
			return
		}
		data.Pager = newPager(r, page, 24, total)
		data.Total = total
		if !own {
			data.CategoryLinks = serviceCategoryLinks(r.URL.Query(), data.Filter.Category)
		}
		if own {
			a.Render(w, a.Templates.PartnerServices, data)
		} else {
			a.Render(w, a.Templates.Services, data)
		}
	}
}
func ServiceDetail(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		listing, err := a.Directory.Public(r.Context(), r.PathValue("slug"))
		if err != nil {
			servicePageError(w, r, err)
			return
		}
		data := servicePage{
			Title: listing.Title, Listing: listing, Schedule: serviceSchedule(listing.WeeklyHours),
			Week: serviceWeekdayForms(listing.WeeklyHours), Today: serviceLocalWeekday(listing.Timezone),
			Viewer: viewerFromRequest(r), CSRFToken: a.Auth.CSRFToken(r), Flash: popFlash(w, r),
			LocalDate: serviceLocalDate(listing.Timezone),
		}
		if a.Bookings != nil {
			resources, resourceErr := a.Bookings.ListResources(r.Context(), listing.ID, false)
			if resourceErr != nil {
				slog.ErrorContext(r.Context(), "load service resources", "listing_id", listing.ID, "error", resourceErr)
			} else {
				data.Resources = resources
			}
		}
		if user := requestUserFromContext(r); user != nil && user.Role == domain.RoleUser {
			data.BookingKey, err = newBookingIdempotencyKey()
			if err != nil {
				http.Error(w, "Could not prepare appointment form", http.StatusInternalServerError)
				return
			}
		}
		a.Render(w, a.Templates.ServiceDetail, data)
	}
}

type serviceAvailabilitySlot struct {
	LocalStart string    `json:"local_start"`
	StartsAt   time.Time `json:"starts_at"`
	EndsAt     time.Time `json:"ends_at"`
}

// ServiceAvailability returns suggested appointment starts for the public
// service page. The optional resource_id scopes the suggestion to a resource.
func ServiceAvailability(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		var resourceID int64
		if raw := strings.TrimSpace(r.URL.Query().Get("resource_id")); raw != "" {
			parsed, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || parsed < 0 {
				http.Error(w, "Invalid resource", http.StatusBadRequest)
				return
			}
			resourceID = parsed
		}
		if a.Bookings == nil {
			serverError(w, r)
			return
		}
		availability, err := a.Bookings.AvailabilityForResource(
			r.Context(), r.PathValue("slug"), r.URL.Query().Get("date"), resourceID,
		)
		switch {
		case errors.Is(err, bookingsvc.ErrInvalid):
			http.Error(w, "Invalid date", http.StatusBadRequest)
			return
		case errors.Is(err, directorysvc.ErrServiceNotFound):
			NotFound(w, r)
			return
		case err != nil:
			slog.ErrorContext(r.Context(), "service availability", "error", err)
			serverError(w, r)
			return
		}
		slots := make([]serviceAvailabilitySlot, 0, len(availability.Slots))
		for _, slot := range availability.Slots {
			slots = append(slots, serviceAvailabilitySlot{
				LocalStart: slot.LocalStart, StartsAt: slot.StartsAt.UTC(), EndsAt: slot.EndsAt.UTC(),
			})
		}
		app.JSON(w, http.StatusOK, map[string]any{
			"service_slug":     availability.ServiceSlug,
			"listing_version":  availability.ListingVersion,
			"date":             availability.Date,
			"timezone":         availability.Timezone,
			"duration_minutes": availability.DurationMinutes,
			"slots":            slots,
		})
	}
}

func serviceLocalDate(timezone string) string {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	return time.Now().In(loc).Format("2006-01-02")
}

// serviceLocalWeekday is today's weekday (Sunday=0) in the listing's
// timezone, so the weekly hours table can mark the current day.
func serviceLocalWeekday(timezone string) int {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	return int(time.Now().In(loc).Weekday())
}

// serviceCategoryLinks builds the directory's category chips: "All" first,
// then each category. Every link keeps the other active filters and drops
// the page number, because the result set changes.
func serviceCategoryLinks(query url.Values, current string) []serviceCategoryLink {
	link := func(category string) string {
		q := url.Values{}
		for key, values := range query {
			if key != "page" && key != "category" {
				q[key] = values
			}
		}
		if category != "" {
			q.Set("category", category)
		}
		if encoded := q.Encode(); encoded != "" {
			return "/services?" + encoded
		}
		return "/services"
	}
	links := make([]serviceCategoryLink, 0, len(serviceCategories)+1)
	links = append(links, serviceCategoryLink{Name: "all", Href: link(""), Current: current == ""})
	for _, category := range serviceCategories {
		links = append(links, serviceCategoryLink{Name: category, Href: link(category), Current: category == current})
	}
	return links
}

func newBookingIdempotencyKey() (string, error) {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(key[:]), nil
}

// ServiceBookingRequest creates a pending request for a service appointment.
func ServiceBookingRequest(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if a.DemoMode {
			redirectWithFlash(w, r, "/services", "danger", "Appointment requests are disabled in demo mode.")
			return
		}
		listingSlug := r.PathValue("slug")
		if strings.TrimSpace(listingSlug) == "" {
			NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form", http.StatusBadRequest)
			return
		}
		version, err := strconv.Atoi(strings.TrimSpace(r.FormValue("listing_version")))
		if err != nil || version < 1 {
			redirectWithFlash(w, r, "/services/"+url.PathEscape(listingSlug), "danger", "Reload this service page before requesting an appointment.")
			return
		}
		user := requestUserFromContext(r)
		if user == nil || user.Role != domain.RoleUser {
			http.Error(w, "Customer sign-in required", http.StatusForbidden)
			return
		}
		var resourceID int64
		if raw := strings.TrimSpace(r.FormValue("resource_id")); raw != "" {
			resourceID, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || resourceID < 0 {
				redirectWithFlash(w, r, "/services/"+url.PathEscape(listingSlug), "danger", "Choose a valid resource from the list and try again.")
				return
			}
		}
		booking, err := a.Bookings.RequestForResource(
			r.Context(), &bookingsvc.Actor{ID: user.ID, Role: user.Role}, listingSlug,
			version, resourceID, r.FormValue("starts_at_local"), r.FormValue("idempotency_key"),
		)
		if err != nil {
			message := ""
			switch {
			case errors.Is(err, bookingsvc.ErrInvalid):
				message = "Choose a valid future date and time, and submit the form again."
			case errors.Is(err, bookingsvc.ErrListingChanged):
				message = "This service changed. Reload its page before requesting an appointment."
			case errors.Is(err, bookingsvc.ErrTimeConflict):
				message = "That time has already been requested. Choose another time."
			case errors.Is(err, bookingsvc.ErrUnavailable), errors.Is(err, directorysvc.ErrServiceNotFound):
				message = "That service is not available at the selected time."
			case errors.Is(err, bookingsvc.ErrIdempotencyConflict):
				message = "This request has already been used. Reload the service page and try again."
			default:
				servicePageError(w, r, err)
				return
			}
			redirectWithFlash(w, r, "/services/"+url.PathEscape(listingSlug), "danger", message)
			return
		}
		message := "Appointment request sent"
		if booking.ID > 0 {
			message += " (#" + strconv.FormatInt(booking.ID, 10) + ")"
		}
		message += ". The provider has up to 24 hours to respond."
		redirectWithFlash(w, r, "/services/"+url.PathEscape(listingSlug), "success", message)
	}
}

// PartnerServicePreview renders saved listings without exposing private states publicly.
func PartnerServicePreview(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id < 1 {
			NotFound(w, r)
			return
		}
		listing, err := a.Directory.Edit(r.Context(), directoryActor(r), id)
		if err != nil {
			servicePageError(w, r, err)
			return
		}
		a.Render(w, a.Templates.ServiceDetail, servicePage{Preview: true, Title: listing.Title, Role: domain.RolePartner, Listing: listing, Schedule: serviceSchedule(listing.WeeklyHours), Viewer: viewerFromRequest(r), CSRFToken: a.Auth.CSRFToken(r)})
	}
}

func PartnerServiceEdit(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodGet, http.MethodPost)
			return
		}
		id := 0
		if key := r.PathValue("id"); key != "" {
			var err error
			id, err = strconv.Atoi(key)
			if err != nil || id < 1 {
				NotFound(w, r)
				return
			}
		}
		data := servicePage{Title: "Services", Role: domain.RolePartner, CSRFToken: a.Auth.CSRFToken(r), EditID: id, Categories: serviceCategories}
		actor := directoryActor(r)
		if r.Method == http.MethodGet {
			data.Flash = popFlash(w, r)
			data.Form = directorysvc.Input{Category: "hair", DurationMinutes: 30, PriceMode: "fixed", Price: "0.00", Currency: "KES", DeliveryMode: "premises", State: "draft", Timezone: "Africa/Nairobi"}
			if id > 0 {
				v, err := a.Directory.Edit(r.Context(), actor, id)
				if err != nil {
					servicePageError(w, r, err)
					return
				}
				data.Form = directorysvc.Input{Title: v.Title, Description: v.Description, Category: v.Category, DurationMinutes: v.DurationMinutes, PriceMode: v.PriceMode, Price: v.PriceCents.String(), Currency: v.Currency, PublicArea: v.PublicArea, DeliveryMode: v.DeliveryMode, State: v.State, Version: v.Version, Timezone: v.Timezone, PublicLat: v.PublicLat, PublicLng: v.PublicLng, WeeklyHours: v.WeeklyHours}
				data.PublicLat = formatOptionalCoord(v.PublicLat)
				data.PublicLng = formatOptionalCoord(v.PublicLng)
				data.HasImage = v.HasImage
			}
			data.Duration = strconv.Itoa(data.Form.DurationMinutes)
			data.Weekdays = serviceWeekdayForms(data.Form.WeeklyHours)
			bookingActor, _ := serviceResourceActor(r)
			resources, err := partnerServiceEditResources(a, r.Context(), bookingActor, data.EditID)
			if err != nil {
				servicePageError(w, r, err)
				return
			}
			data.Resources = resources
			a.Render(w, a.Templates.PartnerServiceEdit, data)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form", http.StatusBadRequest)
			return
		}
		data.Duration = r.PostForm.Get("duration_minutes")
		data.PublicLat = strings.TrimSpace(r.PostForm.Get("public_lat"))
		data.PublicLng = strings.TrimSpace(r.PostForm.Get("public_lng"))
		duration, durationErr := strconv.Atoi(data.Duration)
		if durationErr != nil {
			duration = 0
		}
		version, versionErr := strconv.Atoi(r.PostForm.Get("version"))
		pubLat, latOK := parseOptionalCoord(data.PublicLat)
		pubLng, lngOK := parseOptionalCoord(data.PublicLng)
		if !latOK {
			bad := 999.0
			pubLat = &bad
		}
		if !lngOK {
			bad := 999.0
			pubLng = &bad
		}
		data.Form = directorysvc.Input{Title: r.PostForm.Get("title"), Description: r.PostForm.Get("description"), Category: r.PostForm.Get("category"), DurationMinutes: duration, PriceMode: r.PostForm.Get("price_mode"), Price: r.PostForm.Get("price"), Currency: r.PostForm.Get("currency"), PublicArea: r.PostForm.Get("public_area"), DeliveryMode: r.PostForm.Get("delivery_mode"), State: r.PostForm.Get("state"), Version: version, Timezone: r.PostForm.Get("timezone"), PublicLat: pubLat, PublicLng: pubLng, WeeklyHours: []directorysvc.ServiceWeeklyHour{}}
		for weekday := range serviceWeekdayNames {
			opensAt := strings.TrimSpace(r.PostForm.Get("opens_at_" + strconv.Itoa(weekday)))
			closesAt := strings.TrimSpace(r.PostForm.Get("closes_at_" + strconv.Itoa(weekday)))
			if opensAt == "" && closesAt == "" {
				continue
			}
			data.Form.WeeklyHours = append(data.Form.WeeklyHours, directorysvc.ServiceWeeklyHour{Weekday: weekday, OpensAt: opensAt, ClosesAt: closesAt})
		}
		data.Weekdays = serviceWeekdayForms(data.Form.WeeklyHours)
		if versionErr != nil {
			data.Form.Version = -1
		}
		// A conflict retry requires an explicit acknowledgement of the displayed
		// saved version. The store still rejects a newer intervening revision.
		if reviewed := r.PostForm.Get("reviewed_version"); reviewed != "" {
			reviewedVersion, err := strconv.Atoi(reviewed)
			if err != nil || id == 0 || versionErr != nil || reviewedVersion <= version {
				data.Form.Version = -1
			} else {
				data.Form.Version = reviewedVersion
			}
		}
		_, err := a.Directory.Save(r.Context(), actor, id, data.Form)
		if err == nil {
			http.Redirect(w, r, "/services", http.StatusSeeOther)
			return
		}
		status := http.StatusBadRequest
		data.Error = "Check the highlighted fields and save again."
		var validation *directorysvc.ValidationError
		if errors.As(err, &validation) {
			data.ValidationFields = validation.Fields
			data.FieldErrors = make(map[string]string, len(validation.Fields))
			for _, field := range validation.Fields {
				data.FieldErrors[field.Field] = field.Message
			}
		} else if errors.Is(err, directorysvc.ErrInvalid) && (data.PublicLat != "" || data.PublicLng != "") {
			msg := "Provide both latitude (-90 to 90) and longitude (-180 to 180), or leave both blank."
			data.ValidationFields = []directorysvc.FieldError{{Field: "public_lat", Message: msg}, {Field: "public_lng", Message: msg}}
			data.FieldErrors = map[string]string{"public_lat": msg, "public_lng": msg}
		}
		if errors.Is(err, directorysvc.ErrServiceConflict) {
			status = http.StatusConflict
			data.ConflictListing, err = a.Directory.Edit(r.Context(), actor, id)
			if err != nil {
				servicePageError(w, r, err)
				return
			}
			data.HasImage = data.ConflictListing.HasImage
			data.ConflictSchedule = serviceSchedule(data.ConflictListing.WeeklyHours)
			data.Error = "Someone edited this listing. Your text is kept below. Review the current saved version before applying your changes."
		} else if !errors.Is(err, directorysvc.ErrInvalid) {
			servicePageError(w, r, err)
			return
		}
		bookingActor, _ := serviceResourceActor(r)
		data.Resources, err = partnerServiceEditResources(a, r.Context(), bookingActor, data.EditID)
		if err != nil {
			servicePageError(w, r, err)
			return
		}
		a.RenderStatus(w, a.Templates.PartnerServiceEdit, status, data)
	}
}

func partnerServiceEditResources(a *app.App, ctx context.Context, actor *bookingsvc.Actor, listingID int) ([]bookingsvc.ServiceResource, error) {
	if a.Bookings == nil || listingID <= 0 {
		return nil, nil
	}
	return a.Bookings.ListResourcesForActor(ctx, actor, listingID, true)
}

func formatOptionalCoord(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', 6, 64)
}

func parseOptionalCoord(raw string) (*float64, bool) {
	if raw == "" {
		return nil, true
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v != v || v < -180 || v > 180 {
		return nil, false
	}
	return &v, true
}
