package api

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"

	"github.com/kyambuthia/sokomoko/internal/auth"
	directorysvc "github.com/kyambuthia/sokomoko/internal/service/directory"
)

type serviceResourceDTO struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type serviceDetailDTO struct {
	directorysvc.ServiceListing
	Resources *[]serviceResourceDTO `json:"resources,omitempty"`
}

func serviceActor(r *http.Request) *directorysvc.Actor {
	u := auth.GetUserFromContext(r.Context())
	if u == nil {
		return nil
	}
	return &directorysvc.Actor{ID: u.ID, Role: u.Role}
}
func (h *Handler) serviceList(w http.ResponseWriter, r *http.Request) {
	w, ok := requireGetOrHead(w, r)
	if !ok {
		return
	}
	page, limit, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	partnerID := 0
	if raw := r.URL.Query().Get("partner_id"); raw != "" {
		var err error
		partnerID, err = strconv.Atoi(raw)
		if err != nil || partnerID <= 0 {
			writeServiceError(w, directorysvc.ErrInvalid)
			return
		}
	}
	hasHours := false
	if raw := r.URL.Query().Get("has_hours"); raw != "" {
		var err error
		hasHours, err = strconv.ParseBool(raw)
		if err != nil {
			writeServiceError(w, directorysvc.ErrInvalid)
			return
		}
	}
	var lat, lng *float64
	if raw := r.URL.Query().Get("lat"); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			writeServiceError(w, directorysvc.ErrInvalid)
			return
		}
		lat = &v
	}
	if raw := r.URL.Query().Get("lng"); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			writeServiceError(w, directorysvc.ErrInvalid)
			return
		}
		lng = &v
	}
	var radiusKM float64
	if raw := r.URL.Query().Get("radius_km"); raw != "" {
		var err error
		radiusKM, err = strconv.ParseFloat(raw, 64)
		if err != nil {
			writeServiceError(w, directorysvc.ErrInvalid)
			return
		}
	}
	q := r.URL.Query().Get("q")
	category := r.URL.Query().Get("category")
	area := r.URL.Query().Get("area")
	deliveryMode := r.URL.Query().Get("delivery_mode")
	if !isValidSearchText(q) || !isValidSearchText(category) || !isValidSearchText(area) || !isValidSearchText(deliveryMode) {
		writeError(w, http.StatusBadRequest, "invalid_query", "Search query must be valid UTF-8 without NUL bytes")
		return
	}
	items, total, err := h.app.Directory.Browse(r.Context(), directorysvc.ServiceFilter{PartnerID: partnerID, Query: q, Category: category, Area: area, DeliveryMode: deliveryMode, HasHours: hasHours, Lat: lat, Lng: lng, RadiusKM: radiusKM, Limit: limit}, page)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeServicePage(w, items, total, page, limit)
}
func (h *Handler) serviceDetail(w http.ResponseWriter, r *http.Request) {
	w, ok := requireGetOrHead(w, r)
	if !ok {
		return
	}
	v, err := h.app.Directory.Public(r.Context(), r.PathValue("slug"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	dto := serviceDetailDTO{ServiceListing: *v}
	if h.app.Bookings != nil {
		resources, err := h.app.Bookings.ListResources(r.Context(), v.ID, false)
		if err != nil {
			writeServiceBookingError(w, err)
			return
		}
		items := make([]serviceResourceDTO, 0, len(resources))
		for _, resource := range resources {
			items = append(items, serviceResourceDTO{ID: resource.ID, Name: resource.Name})
		}
		dto.Resources = &items
	}
	writeData(w, http.StatusOK, dto)
}
func (h *Handler) serviceImage(w http.ResponseWriter, r *http.Request) {
	w, ok := requireGetOrHead(w, r)
	if !ok {
		return
	}
	contentType, data, updatedAt, err := h.app.Directory.PublicImage(r.Context(), r.PathValue("slug"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=60, must-revalidate")
	http.ServeContent(w, r, "service-image-"+r.PathValue("slug"), updatedAt, bytes.NewReader(data))
}
func (h *Handler) ownServices(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		page, limit, ok := parsePageParams(w, r)
		if !ok {
			return
		}
		items, total, err := h.app.Directory.OwnByState(r.Context(), serviceActor(r), r.URL.Query().Get("state"), page, limit)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeServicePage(w, items, total, page, limit)
	case http.MethodPost:
		var in directorysvc.Input
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must contain supported service fields")
			return
		}
		v, err := h.app.Directory.Save(r.Context(), serviceActor(r), 0, in)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeData(w, http.StatusCreated, v)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}
func (h *Handler) ownService(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_service", "Service id must be a positive integer")
		return
	}
	switch r.Method {
	case http.MethodGet:
		v, err := h.app.Directory.Edit(r.Context(), serviceActor(r), id)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeData(w, http.StatusOK, v)
	case http.MethodPatch:
		var in directorysvc.Input
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must contain supported service fields")
			return
		}
		v, err := h.app.Directory.Save(r.Context(), serviceActor(r), id, in)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeData(w, http.StatusOK, v)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPatch)
	}
}
func writeServicePage(w http.ResponseWriter, items []directorysvc.ServiceListing, total, page, limit int) {
	writeData(w, http.StatusOK, struct {
		Items []directorysvc.ServiceListing `json:"items"`
		Total int                           `json:"total"`
		Page  int                           `json:"page"`
		Limit int                           `json:"limit"`
	}{items, total, page, limit})
}
func writeServiceError(w http.ResponseWriter, err error) {
	var validation *directorysvc.ValidationError
	if errors.As(err, &validation) {
		fields := make(map[string]string, len(validation.Fields))
		for _, field := range validation.Fields {
			fields[field.Field] = field.Message
		}
		writeJSON(w, http.StatusBadRequest, errorEnvelope{Error: errorBody{Code: "invalid_service", Message: "Check the highlighted service fields", Fields: fields}})
		return
	}
	switch {
	case errors.Is(err, directorysvc.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "A seller account is required")
	case errors.Is(err, directorysvc.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_service", "Check service fields, pricing, duration, category, public area and version")
	case errors.Is(err, directorysvc.ErrServiceNotFound):
		writeError(w, http.StatusNotFound, "service_not_found", "Service listing not found")
	case errors.Is(err, directorysvc.ErrServiceConflict):
		writeError(w, http.StatusConflict, "service_changed", "This listing changed. Reload and review the latest version before saving")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to process service listing")
	}
}
