package routes

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/db"
	partnersvc "github.com/kyambuthia/sokomoko/internal/service/partner"
)

const productGalleryLimitMessage = "This product can have up to 6 gallery images. Remove one before adding another."
const productPrimaryImageAnchoredMessage = "The primary product image stays first."

// PartnerProductImageUpload appends one normalized image to a product gallery.
func PartnerProductImageUpload(a *app.App) http.HandlerFunc {
	svc := a.Partner

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		id, ok := partnerProductPathID(r)
		if !ok {
			NotFound(w, r)
			return
		}
		upload, altText, err := parseProductGalleryUpload(w, r)
		if err != nil {
			redirectWithFlash(w, r, partnerProductEditPath(id), "danger", invalidProductImageMessage)
			return
		}
		upload.AltText = altText
		_, err = svc.AddProductImage(r.Context(), partnerActorFromContext(r), id, *upload)
		switch {
		case err == nil:
			redirectWithFlash(w, r, partnerProductEditPath(id), "success", "Gallery image added.")
		case errors.Is(err, db.ErrTooManyProductImages):
			redirectWithFlash(w, r, partnerProductEditPath(id), "danger", productGalleryLimitMessage)
		case errors.Is(err, partnersvc.ErrInvalidProductImage):
			redirectWithFlash(w, r, partnerProductEditPath(id), "danger", invalidProductImageMessage)
		case errors.Is(err, partnersvc.ErrProductNotFound):
			NotFound(w, r)
		default:
			slog.ErrorContext(r.Context(), "partner add product gallery image", "product_id", id, "error", err)
			redirectWithFlash(w, r, partnerProductEditPath(id), "danger", "Unable to add gallery image.")
		}
	}
}

// PartnerProductImageDelete removes one image from a product gallery.
func PartnerProductImageDelete(a *app.App) http.HandlerFunc {
	svc := a.Partner

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		id, ok := partnerProductPathID(r)
		if !ok {
			NotFound(w, r)
			return
		}
		imageID, ok := partnerProductImagePathID(r)
		if !ok {
			NotFound(w, r)
			return
		}
		err := svc.DeleteProductImage(r.Context(), partnerActorFromContext(r), id, imageID)
		switch {
		case err == nil:
			redirectWithFlash(w, r, partnerProductEditPath(id), "success", "Gallery image removed.")
		case errors.Is(err, partnersvc.ErrProductNotFound):
			NotFound(w, r)
		default:
			slog.ErrorContext(r.Context(), "partner delete product gallery image", "product_id", id, "image_id", imageID, "error", err)
			redirectWithFlash(w, r, partnerProductEditPath(id), "danger", "Unable to remove gallery image.")
		}
	}
}

// PartnerProductImageReorder reorders a product gallery from an explicit order
// or by moving one image one position earlier or later.
func PartnerProductImageReorder(a *app.App) http.HandlerFunc {
	svc := a.Partner

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		id, ok := partnerProductPathID(r)
		if !ok {
			NotFound(w, r)
			return
		}
		actor := partnerActorFromContext(r)
		order, hasOrder, ok := parseProductGalleryOrder(r.FormValue("order"))
		if hasOrder && !ok {
			redirectWithFlash(w, r, partnerProductEditPath(id), "danger", "Choose a valid gallery order.")
			return
		}
		moveImageID, moveDirection := 0, ""
		if !hasOrder {
			var err error
			moveImageID, err = strconv.Atoi(strings.TrimSpace(r.FormValue("image_id")))
			if err != nil || moveImageID <= 0 {
				redirectWithFlash(w, r, partnerProductEditPath(id), "danger", "Choose a gallery image to move.")
				return
			}
			moveDirection = strings.ToLower(strings.TrimSpace(r.FormValue("direction")))
			if moveDirection != "up" && moveDirection != "down" {
				redirectWithFlash(w, r, partnerProductEditPath(id), "danger", "Choose whether to move the image earlier or later.")
				return
			}
		}
		images, err := svc.ListProductImages(r.Context(), actor, id)
		switch {
		case errors.Is(err, partnersvc.ErrProductNotFound):
			NotFound(w, r)
			return
		case err != nil:
			slog.ErrorContext(r.Context(), "partner load product gallery", "product_id", id, "error", err)
			redirectWithFlash(w, r, partnerProductEditPath(id), "danger", "Unable to load the product gallery.")
			return
		}
		primaryID := 0
		if len(images) > 0 {
			primaryID = images[0].ID
		}
		if !hasOrder {
			order = make([]int, len(images))
			current := -1
			for i := range images {
				order[i] = images[i].ID
				if images[i].ID == moveImageID {
					current = i
				}
			}
			if current < 0 {
				redirectWithFlash(w, r, partnerProductEditPath(id), "danger", "Gallery image not found.")
				return
			}
			if primaryID != 0 && current == 0 {
				if moveDirection == "up" {
					redirectWithFlash(w, r, partnerProductEditPath(id), "success", "That image is already first.")
				} else {
					redirectWithFlash(w, r, partnerProductEditPath(id), "danger", productPrimaryImageAnchoredMessage)
				}
				return
			}
			neighbor := current - 1
			if moveDirection == "down" {
				neighbor = current + 1
			}
			if neighbor < 0 {
				redirectWithFlash(w, r, partnerProductEditPath(id), "success", "That image is already first.")
				return
			}
			if neighbor >= len(order) {
				redirectWithFlash(w, r, partnerProductEditPath(id), "success", "That image is already last.")
				return
			}
			if primaryID != 0 && neighbor == 0 {
				redirectWithFlash(w, r, partnerProductEditPath(id), "danger", productPrimaryImageAnchoredMessage)
				return
			}
			order[current], order[neighbor] = order[neighbor], order[current]
		} else {
			if primaryID == 0 || len(order) == 0 {
				redirectWithFlash(w, r, partnerProductEditPath(id), "danger", "Choose a valid gallery order.")
				return
			}
			switch {
			case order[0] == primaryID:
				// A full order already names the primary image first.
			case containsProductImageID(order, primaryID):
				redirectWithFlash(w, r, partnerProductEditPath(id), "danger", productPrimaryImageAnchoredMessage)
				return
			default:
				// The HTML gallery lists only non-primary images, so anchor the
				// submitted gallery order behind the primary image.
				order = append([]int{primaryID}, order...)
			}
		}

		if primaryID != 0 && len(order) > 0 && order[0] != primaryID {
			redirectWithFlash(w, r, partnerProductEditPath(id), "danger", productPrimaryImageAnchoredMessage)
			return
		}
		err = svc.ReorderProductImages(r.Context(), actor, id, order)
		switch {
		case err == nil:
			redirectWithFlash(w, r, partnerProductEditPath(id), "success", "Gallery order updated.")
		case errors.Is(err, partnersvc.ErrProductNotFound):
			NotFound(w, r)
		default:
			slog.ErrorContext(r.Context(), "partner reorder product gallery", "product_id", id, "error", err)
			redirectWithFlash(w, r, partnerProductEditPath(id), "danger", "Unable to update the gallery order.")
		}
	}
}

func parseProductGalleryUpload(w http.ResponseWriter, r *http.Request) (*partnersvc.ProductImageUpload, string, error) {
	upload, err := parseServiceImageUpload(w, r)
	if err != nil {
		return nil, "", err
	}
	altText := strings.TrimSpace(r.FormValue("alt_text"))
	return upload, altText, nil
}

func parseProductGalleryOrder(raw string) ([]int, bool, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false, false
	}
	parts := strings.Split(raw, ",")
	order := make([]int, 0, len(parts))
	seen := make(map[int]struct{}, len(parts))
	for _, part := range parts {
		id, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || id <= 0 {
			return nil, true, false
		}
		if _, duplicate := seen[id]; duplicate {
			return nil, true, false
		}
		seen[id] = struct{}{}
		order = append(order, id)
	}
	return order, true, true
}

func containsProductImageID(imageIDs []int, imageID int) bool {
	for _, id := range imageIDs {
		if id == imageID {
			return true
		}
	}
	return false
}

func partnerProductPathID(r *http.Request) (int, bool) {
	id, err := strconv.Atoi(strings.TrimSpace(r.PathValue("id")))
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func partnerProductImagePathID(r *http.Request) (int, bool) {
	id, err := strconv.Atoi(strings.TrimSpace(r.PathValue("imageID")))
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func partnerProductEditPath(id int) string {
	return "/products/" + strconv.Itoa(id) + "/edit"
}
