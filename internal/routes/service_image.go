package routes

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	directorysvc "github.com/kyambuthia/sokomoko/internal/service/directory"
	partnersvc "github.com/kyambuthia/sokomoko/internal/service/partner"
)

// ServiceImage serves the public image for a published service listing.
func ServiceImage(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		slug := r.PathValue("slug")
		contentType, data, updatedAt, err := a.Directory.PublicImage(r.Context(), slug)
		switch {
		case errors.Is(err, directorysvc.ErrServiceNotFound):
			NotFound(w, r)
			return
		case err != nil:
			slog.ErrorContext(r.Context(), "public service image failed", "slug", slug, "error", err)
			serverError(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=60, must-revalidate")
		serveServiceImage(w, r, contentType, data, updatedAt, "service-image-"+slug)
	}
}

// PartnerServiceImage serves a listing image preview to the owning partner.
func PartnerServiceImage(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		id, ok := serviceImageListingID(r)
		if !ok {
			NotFound(w, r)
			return
		}
		contentType, data, updatedAt, err := a.Directory.OwnerImage(r.Context(), directoryActor(r), id)
		switch {
		case errors.Is(err, directorysvc.ErrServiceNotFound):
			NotFound(w, r)
			return
		case errors.Is(err, directorysvc.ErrForbidden):
			http.Error(w, "Partner account required", http.StatusForbidden)
			return
		case err != nil:
			slog.ErrorContext(r.Context(), "partner service image failed", "listing_id", id, "error", err)
			serverError(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		serveServiceImage(w, r, contentType, data, updatedAt, "service-image-"+strconv.Itoa(id))
	}
}

// PartnerServiceImageUpload replaces the image for a partner-owned listing.
func PartnerServiceImageUpload(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		id, ok := serviceImageListingID(r)
		if !ok {
			NotFound(w, r)
			return
		}
		upload, err := parseServiceImageUpload(w, r)
		if err != nil || upload == nil {
			redirectWithFlash(w, r, serviceEditPath(id), "danger", invalidProductImageMessage)
			return
		}
		err = a.Directory.SaveImage(r.Context(), directoryActor(r), id, upload.ContentType, upload.Data)
		switch {
		case err == nil:
			redirectWithFlash(w, r, serviceEditPath(id), "success", "Listing image saved.")
		case errors.Is(err, directorysvc.ErrInvalid):
			redirectWithFlash(w, r, serviceEditPath(id), "danger", invalidProductImageMessage)
		case errors.Is(err, directorysvc.ErrServiceNotFound):
			NotFound(w, r)
		case errors.Is(err, directorysvc.ErrForbidden):
			http.Error(w, "Partner account required", http.StatusForbidden)
		default:
			slog.ErrorContext(r.Context(), "save service image", "listing_id", id, "error", err)
			serverError(w, r)
		}
	}
}

// PartnerServiceImageDelete removes the image for a partner-owned listing.
func PartnerServiceImageDelete(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		id, ok := serviceImageListingID(r)
		if !ok {
			NotFound(w, r)
			return
		}
		err := a.Directory.DeleteImage(r.Context(), directoryActor(r), id)
		switch {
		case err == nil:
			redirectWithFlash(w, r, serviceEditPath(id), "success", "Listing image removed.")
		case errors.Is(err, directorysvc.ErrServiceNotFound):
			NotFound(w, r)
		case errors.Is(err, directorysvc.ErrForbidden):
			http.Error(w, "Partner account required", http.StatusForbidden)
		default:
			slog.ErrorContext(r.Context(), "delete service image", "listing_id", id, "error", err)
			serverError(w, r)
		}
	}
}

func serviceImageListingID(r *http.Request) (int, bool) {
	id, err := strconv.Atoi(strings.TrimSpace(r.PathValue("id")))
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func parseServiceImageUpload(w http.ResponseWriter, r *http.Request) (*partnersvc.ProductImageUpload, error) {
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxProductMediaRequestBytes)
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") {
		return nil, partnersvc.ErrInvalidProductImage
	}
	if err := r.ParseMultipartForm(maxProductMediaRequestBytes); err != nil {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
		return nil, partnersvc.ErrInvalidProductImage
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
		for name, files := range r.MultipartForm.File {
			if name != "image" || len(files) != 1 {
				return nil, partnersvc.ErrInvalidProductImage
			}
		}
	}
	upload, err := parseProductImagePart(r)
	if err != nil {
		return nil, err
	}
	if upload == nil {
		return nil, partnersvc.ErrInvalidProductImage
	}
	return upload, nil
}

func serveServiceImage(w http.ResponseWriter, r *http.Request, contentType string, data []byte, updatedAt time.Time, name string) {
	sum := sha256.Sum256(data)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
	http.ServeContent(w, r, name, updatedAt, bytes.NewReader(data))
}
