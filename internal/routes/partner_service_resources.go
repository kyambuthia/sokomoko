package routes

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/kyambuthia/sokomoko/internal/app"
	bookingsvc "github.com/kyambuthia/sokomoko/internal/service/booking"
	directorysvc "github.com/kyambuthia/sokomoko/internal/service/directory"
)

// PartnerServiceResourceCreate adds a bookable resource to a partner listing.
func PartnerServiceResourceCreate(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		listingID, ok := serviceResourceListingID(r)
		if !ok {
			NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form", http.StatusBadRequest)
			return
		}
		actor, ok := serviceResourceActor(r)
		if !ok {
			http.Error(w, "Authentication required", http.StatusUnauthorized)
			return
		}
		resource, err := a.Bookings.CreateResource(r.Context(), actor, listingID, strings.TrimSpace(r.FormValue("name")))
		switch {
		case err == nil:
			message := "Resource added."
			if resource.Name != "" {
				message = "Resource " + resource.Name + " added."
			}
			redirectWithFlash(w, r, serviceEditPath(listingID), "success", message)
		case errors.Is(err, bookingsvc.ErrInvalid):
			redirectWithFlash(w, r, serviceEditPath(listingID), "danger", "Enter a resource name of 1 to 80 characters.")
		case errors.Is(err, bookingsvc.ErrDuplicateResource):
			redirectWithFlash(w, r, serviceEditPath(listingID), "danger", "A resource with that name already exists.")
		case errors.Is(err, bookingsvc.ErrForbidden):
			http.Error(w, "Forbidden", http.StatusForbidden)
		case errors.Is(err, directorysvc.ErrServiceNotFound):
			NotFound(w, r)
		default:
			slog.ErrorContext(r.Context(), "create service resource", "listing_id", listingID, "error", err)
			serverError(w, r)
		}
	}
}

// PartnerServiceResourceUpdate renames or activates/deactivates a resource.
func PartnerServiceResourceUpdate(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		listingID, ok := serviceResourceListingID(r)
		if !ok {
			NotFound(w, r)
			return
		}
		resourceID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("resourceID")), 10, 64)
		if err != nil || resourceID <= 0 {
			NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form", http.StatusBadRequest)
			return
		}
		actor, ok := serviceResourceActor(r)
		if !ok {
			http.Error(w, "Authentication required", http.StatusUnauthorized)
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		action := strings.TrimSpace(r.FormValue("action"))
		active, activeErr := serviceResourceActive(r.Context(), a, actor, listingID, resourceID, action, r.FormValue("active"))
		if errors.Is(activeErr, directorysvc.ErrServiceNotFound) {
			NotFound(w, r)
			return
		}
		if errors.Is(activeErr, bookingsvc.ErrInvalid) {
			redirectWithFlash(w, r, serviceEditPath(listingID), "danger", "Choose a valid resource state.")
			return
		}
		if activeErr != nil {
			slog.ErrorContext(r.Context(), "read service resource state", "listing_id", listingID, "resource_id", resourceID, "error", activeErr)
			serverError(w, r)
			return
		}
		_, err = a.Bookings.UpdateResource(r.Context(), actor, listingID, resourceID, name, active)
		switch {
		case err == nil:
			message := "Resource updated."
			switch {
			case action == "deactivate" || (!active && action != "activate"):
				message = "Resource deactivated."
			case action == "activate":
				message = "Resource activated."
			}
			redirectWithFlash(w, r, serviceEditPath(listingID), "success", message)
		case errors.Is(err, bookingsvc.ErrLastActiveResource):
			redirectWithFlash(w, r, serviceEditPath(listingID), "danger", "This is the last active resource. Add or activate another resource before deactivating it.")
		case errors.Is(err, bookingsvc.ErrInvalid):
			redirectWithFlash(w, r, serviceEditPath(listingID), "danger", "Enter a resource name of 1 to 80 characters.")
		case errors.Is(err, bookingsvc.ErrDuplicateResource):
			redirectWithFlash(w, r, serviceEditPath(listingID), "danger", "A resource with that name already exists.")
		case errors.Is(err, bookingsvc.ErrForbidden):
			http.Error(w, "Forbidden", http.StatusForbidden)
		case errors.Is(err, directorysvc.ErrServiceNotFound):
			NotFound(w, r)
		default:
			slog.ErrorContext(r.Context(), "update service resource", "listing_id", listingID, "resource_id", resourceID, "error", err)
			serverError(w, r)
		}
	}
}

func serviceResourceListingID(r *http.Request) (int, bool) {
	id, err := strconv.Atoi(strings.TrimSpace(r.PathValue("id")))
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func serviceResourceActor(r *http.Request) (*bookingsvc.Actor, bool) {
	user := requestUserFromContext(r)
	if user == nil || user.ID <= 0 {
		return nil, false
	}
	return &bookingsvc.Actor{ID: user.ID, Role: user.Role}, true
}

func serviceEditPath(listingID int) string {
	return "/services/" + strconv.Itoa(listingID) + "/edit"
}

func serviceResourceActive(ctx context.Context, a *app.App, actor *bookingsvc.Actor, listingID int, resourceID int64, action, rawActive string) (bool, error) {
	switch strings.ToLower(action) {
	case "deactivate", "disable", "off":
		return false, nil
	case "activate", "enable", "on":
		return true, nil
	}
	if rawActive = strings.TrimSpace(rawActive); rawActive != "" {
		switch strings.ToLower(rawActive) {
		case "on", "yes", "1", "true":
			return true, nil
		case "off", "no", "0", "false":
			return false, nil
		default:
			return false, bookingsvc.ErrInvalid
		}
	}
	// A form that only submits a name preserves the current active state.
	resources, err := a.Bookings.ListResourcesForActor(ctx, actor, listingID, true)
	if err != nil {
		return false, err
	}
	for _, resource := range resources {
		if resource.ID == resourceID {
			if strings.EqualFold(action, "toggle") {
				return !resource.Active, nil
			}
			return resource.Active, nil
		}
	}
	return false, directorysvc.ErrServiceNotFound
}
