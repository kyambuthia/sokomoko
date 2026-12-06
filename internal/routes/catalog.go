package routes

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/money"
	catalogsvc "github.com/kyambuthia/sokomoko/internal/service/catalog"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

const (
	homeProductLimit = 48
	searchPageSize   = 24
)

var productVideoReadSemaphore = make(chan struct{}, 4)

type IndexPageData struct {
	Title       string
	HasProducts bool
	Products    []catalogsvc.Product
	Viewer      Viewer
	CSRFToken   string
}

type ProductPageData struct {
	Title       string
	Product     *catalogsvc.Product
	SplatURL    string
	Breadcrumbs []Breadcrumb
	Saved       bool
	Flash       Flash
	Viewer      Viewer
	CSRFToken   string
}

type Breadcrumb struct {
	Label string `json:"label"`
	Href  string `json:"href,omitempty"`
}

type SearchPageData struct {
	Title        string
	Query        string
	Category     string
	Sort         string
	MinPrice     string
	MaxPrice     string
	InStock      bool
	HasFilters   bool
	Error        string
	Products     []catalogsvc.Product
	TotalResults int
	Pager        Pager
	NoResults    bool
	Viewer       Viewer
	CSRFToken    string
}

// Root serves the storefront home page.
func Root(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		products, err := a.Catalog.Browse(r.Context(), catalogsvc.Filter{Limit: homeProductLimit})
		if err != nil {
			slog.ErrorContext(r.Context(), "home: list products", "error", err)
			serverError(w, r)
			return
		}
		a.Render(w, a.Templates.Index, IndexPageData{
			Title:       "Home",
			HasProducts: len(products) > 0,
			Products:    products,
			Viewer:      viewerFromRequest(r),
			CSRFToken:   a.Auth.CSRFToken(r),
		})
	}
}

// ProductImage serves an uploaded image only while its product and partner are public.
func ProductImage(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id <= 0 {
			NotFound(w, r)
			return
		}
		asset, err := a.Catalog.ProductImage(r.Context(), id)
		if errors.Is(err, catalogsvc.ErrProductNotFound) {
			NotFound(w, r)
			return
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "product image failed", "image_id", id, "error", err)
			serverError(w, r)
			return
		}
		sum := sha256.Sum256(asset.Data)
		w.Header().Set("Content-Type", asset.ContentType)
		w.Header().Set("Cache-Control", "public, max-age=60, must-revalidate")
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
		http.ServeContent(w, r, fmt.Sprintf("product-image-%d", id), asset.CreatedAt, bytes.NewReader(asset.Data))
	}
}

// ProductVideo serves an uploaded video only while its product and partner are public.
func ProductVideo(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		productID, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || productID <= 0 {
			NotFound(w, r)
			return
		}
		select {
		case productVideoReadSemaphore <- struct{}{}:
			defer func() { <-productVideoReadSemaphore }()
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "Video is busy. Try again shortly.", http.StatusServiceUnavailable)
			return
		}
		video, err := a.Catalog.ProductVideo(r.Context(), productID)
		if errors.Is(err, catalogsvc.ErrProductNotFound) {
			NotFound(w, r)
			return
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "product video failed", "product_id", productID, "error", err)
			serverError(w, r)
			return
		}
		sum := sha256.Sum256(video.Data)
		w.Header().Set("Content-Type", video.ContentType)
		w.Header().Set("Cache-Control", "public, max-age=60, must-revalidate")
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
		http.ServeContent(w, r, fmt.Sprintf("product-video-%d", productID), video.CreatedAt, bytes.NewReader(video.Data))
	}
}

// ProductDetail serves /products/{slug}.
func ProductDetail(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		slug := strings.TrimPrefix(r.URL.Path, "/products/")
		product, err := a.Catalog.ProductBySlug(r.Context(), slug)
		if errors.Is(err, catalogsvc.ErrInvalidProductSlug) {
			NotFound(w, r)
			return
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "product lookup failed", "request_id", app.RequestIDFromContext(r.Context()), "error", err)
			serverError(w, r)
			return
		}
		if product == nil {
			NotFound(w, r)
			return
		}
		flash := popFlash(w, r)
		saved := false
		if userID, ok := requestUserID(r); ok && a.Account != nil {
			savedStatus, savedErr := a.Account.IsProductSaved(r.Context(), userID, product.ID)
			if savedErr != nil {
				slog.WarnContext(r.Context(), "product saved status lookup failed", "product_id", product.ID, "error", savedErr)
			} else {
				saved = savedStatus
			}
		}
		crumbs := []Breadcrumb{{Label: "Home", Href: "/"}}
		if product.Category != "" {
			crumbs = append(crumbs, Breadcrumb{Label: product.Category, Href: "/search?category=" + urlQueryEscape(product.Category)})
		}
		crumbs = append(crumbs, Breadcrumb{Label: product.Name})

		a.Render(w, a.Templates.Product, ProductPageData{
			Title:       product.Name,
			Product:     product,
			SplatURL:    ui.ProductSplatURL(product.Slug),
			Breadcrumbs: crumbs,
			Saved:       saved,
			Flash:       flash,
			Viewer:      viewerFromRequest(r),
			CSRFToken:   a.Auth.CSRFToken(r),
		})
	}
}

// Search renders the search page. A category without a query lists the whole
// category.
func Search(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		query := sanitizeSearchInput(r.URL.Query().Get("q"))
		category := sanitizeSearchInput(r.URL.Query().Get("category"))
		if strings.EqualFold(category, catalogsvc.AllCategories) || strings.EqualFold(category, "all") {
			category = ""
		}
		rawSort := strings.TrimSpace(r.URL.Query().Get("sort"))
		sort := catalogsvc.NormalizeSort(rawSort)
		minPriceRaw := strings.TrimSpace(r.URL.Query().Get("min_price"))
		maxPriceRaw := strings.TrimSpace(r.URL.Query().Get("max_price"))
		inStock := r.URL.Query().Get("in_stock") == "1" || strings.EqualFold(r.URL.Query().Get("in_stock"), "true")
		hasFilters := sort != "" || minPriceRaw != "" || maxPriceRaw != "" || inStock
		hasSearch := query != "" || category != "" || hasFilters

		var minPtr, maxPtr *money.Cents
		var parseError string
		if minPriceRaw != "" {
			if amount, err := money.Parse(minPriceRaw); err != nil {
				parseError = "Enter a valid minimum price"
			} else {
				minPtr = &amount
			}
		}
		if maxPriceRaw != "" {
			if amount, err := money.Parse(maxPriceRaw); err != nil {
				if parseError == "" {
					parseError = "Enter a valid maximum price"
				}
			} else {
				maxPtr = &amount
			}
		}
		if parseError == "" && minPtr != nil && maxPtr != nil && *minPtr > *maxPtr {
			parseError = "Minimum price cannot exceed maximum price"
		}

		page := pageParam(r)
		data := SearchPageData{
			Title:      "Search",
			Query:      query,
			Category:   category,
			Sort:       sort,
			MinPrice:   minPriceRaw,
			MaxPrice:   maxPriceRaw,
			InStock:    inStock,
			HasFilters: hasFilters,
			Error:      parseError,
			Viewer:     viewerFromRequest(r),
			CSRFToken:  a.Auth.CSRFToken(r),
		}
		if data.Error == "" && hasSearch {
			products, total, err := a.Catalog.SearchFilteredPage(r.Context(), catalogsvc.Filter{
				Query:       query,
				Category:    category,
				MinPrice:    minPtr,
				MaxPrice:    maxPtr,
				InStockOnly: inStock,
				Sort:        sort,
			}, page, searchPageSize)
			if err != nil {
				if errors.Is(err, catalogsvc.ErrInvalidPriceRange) {
					data.Error = "Minimum price cannot exceed maximum price"
				} else {
					slog.ErrorContext(r.Context(), "catalog search failed", "request_id", app.RequestIDFromContext(r.Context()), "error", err)
					serverError(w, r)
					return
				}
			} else {
				if redirectPastLastPage(w, r, page, searchPageSize, total) {
					return
				}
				data.Products = products
				data.TotalResults = total
				data.Pager = newPager(r, page, searchPageSize, total)
			}
		}
		data.NoResults = data.Error == "" && len(data.Products) == 0 && hasSearch
		a.Render(w, a.Templates.Search, data)
	}
}

// CategoriesAPI serves GET /api/categories for the header department menus.
func CategoriesAPI(a *app.App) http.HandlerFunc {
	type categoryJSON struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
		URL  string `json:"url"`
		Icon string `json:"icon"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		categories, err := a.Catalog.Categories(r.Context())
		if err != nil {
			slog.ErrorContext(r.Context(), "api categories", "error", err)
			app.JSON(w, http.StatusInternalServerError, map[string]string{"error": "categories unavailable"})
			return
		}
		out := make([]categoryJSON, 0, len(categories))
		for _, c := range categories {
			out = append(out, categoryJSON{
				Name: c.Name,
				Slug: c.Slug,
				URL:  "/search?category=" + urlQueryEscape(c.Slug),
				Icon: ui.CategoryIcon(c.Slug),
			})
		}
		w.Header().Set("Cache-Control", "public, max-age=60")
		app.JSON(w, http.StatusOK, map[string]any{"categories": out})
	}
}

func sanitizeSearchInput(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.ReplaceAll(s, "\x00", "")
	return strings.TrimSpace(s)
}

func serverError(w http.ResponseWriter, r *http.Request) {
	app.RenderErrorPage(w, r, http.StatusInternalServerError, "Internal Server Error", "Something went wrong. Please try again.")
}
