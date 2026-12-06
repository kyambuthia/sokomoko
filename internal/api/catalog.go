package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kyambuthia/sokomoko/internal/money"
	catalogsvc "github.com/kyambuthia/sokomoko/internal/service/catalog"
	directorysvc "github.com/kyambuthia/sokomoko/internal/service/directory"
)

type catalogListDTO struct {
	Items   []productDTO `json:"items"`
	Page    int          `json:"page"`
	Limit   int          `json:"limit"`
	Total   int          `json:"total"`
	HasMore bool         `json:"has_more"`
}

func (h *Handler) catalogProducts(w http.ResponseWriter, r *http.Request) {
	w, ok := requireGetOrHead(w, r)
	if !ok {
		return
	}

	page, limit, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	products, total, err := h.app.Catalog.Page(r.Context(), page, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "catalog_unavailable", "Unable to load products")
		return
	}
	items := make([]productDTO, 0, len(products))
	for _, product := range products {
		items = append(items, mapProduct(product))
	}

	w.Header().Set("Cache-Control", "public, max-age=30")
	writeData(w, http.StatusOK, catalogListDTO{Items: items, Page: page, Limit: limit, Total: total, HasMore: page*limit < total})
}

func (h *Handler) catalogSearch(w http.ResponseWriter, r *http.Request) {
	w, ok := requireGetOrHead(w, r)
	if !ok {
		return
	}

	params := r.URL.Query()
	rawQuery := params.Get("q")
	rawCategory := params.Get("category")
	if !isValidSearchText(rawQuery) || !isValidSearchText(rawCategory) {
		writeError(w, http.StatusBadRequest, "invalid_query", "Search query must be valid UTF-8 without NUL bytes")
		return
	}
	query := strings.TrimSpace(rawQuery)
	category := strings.TrimSpace(rawCategory)

	rawSort := params.Get("sort")
	rawSortValue := strings.ToLower(strings.TrimSpace(rawSort))
	if rawSortValue != "" && !isSupportedSearchSort(rawSortValue) {
		writeError(w, http.StatusBadRequest, "invalid_sort", "Sort must be one of relevance, price_asc, price_desc, newest, name")
		return
	}
	sort := catalogsvc.NormalizeSort(rawSort)

	minPrice, ok := parsePriceFilter(w, params.Get("min_price"), "min_price", "Minimum")
	if !ok {
		return
	}
	maxPrice, ok := parsePriceFilter(w, params.Get("max_price"), "max_price", "Maximum")
	if !ok {
		return
	}
	if minPrice != nil && maxPrice != nil && *minPrice > *maxPrice {
		writeError(w, http.StatusBadRequest, "invalid_price", "Minimum price cannot exceed maximum price")
		return
	}

	rawInStock := params.Get("in_stock")
	inStock, ok := parseInStockFilter(rawInStock)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_filter", "in_stock must be one of 1, true, 0, false")
		return
	}

	if query == "" && category == "" && minPrice == nil && maxPrice == nil && rawInStock == "" && rawSortValue == "" {
		writeData(w, http.StatusOK, catalogListDTO{Items: []productDTO{}, Page: 1, Limit: defaultPageSize, Total: 0})
		return
	}
	page, limit, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	products, total, err := h.app.Catalog.SearchFilteredPage(r.Context(), catalogsvc.Filter{
		Query: query, Category: category,
		MinPrice: minPrice, MaxPrice: maxPrice,
		InStockOnly: inStock, Sort: sort,
	}, page, limit)
	if errors.Is(err, catalogsvc.ErrInvalidPriceRange) {
		writeError(w, http.StatusBadRequest, "invalid_price", "Minimum price cannot exceed maximum price")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "search_unavailable", "Unable to search products")
		return
	}
	items := make([]productDTO, 0, len(products))
	for _, product := range products {
		items = append(items, mapProduct(product))
	}

	w.Header().Set("Cache-Control", "public, max-age=15")
	writeData(w, http.StatusOK, catalogListDTO{Items: items, Page: page, Limit: limit, Total: total, HasMore: page*limit < total})
}

func isSupportedSearchSort(raw string) bool {
	switch raw {
	case "relevance", catalogsvc.SortPriceAsc, catalogsvc.SortPriceDesc, catalogsvc.SortNewest, catalogsvc.SortName:
		return true
	default:
		return false
	}
}

func parsePriceFilter(w http.ResponseWriter, raw, param, label string) (*money.Cents, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, true
	}
	amount, err := money.Parse(raw)
	if err != nil || amount < 0 {
		writeError(w, http.StatusBadRequest, "invalid_price", label+" price must be a non-negative decimal amount")
		return nil, false
	}
	return &amount, true
}

func parseInStockFilter(raw string) (bool, bool) {
	switch strings.TrimSpace(raw) {
	case "":
		return false, true
	case "1", "true":
		return true, true
	case "0", "false":
		return false, true
	default:
		return false, false
	}
}

func (h *Handler) catalogProduct(w http.ResponseWriter, r *http.Request) {
	w, ok := requireGetOrHead(w, r)
	if !ok {
		return
	}
	slug := pathTail(r.URL.Path, apiPrefix+"/catalog/products/")
	if slug == "" {
		writeError(w, http.StatusNotFound, "product_not_found", "Product not found")
		return
	}
	product, err := h.app.Catalog.ProductBySlug(r.Context(), slug)
	if errors.Is(err, catalogsvc.ErrInvalidProductSlug) {
		writeError(w, http.StatusBadRequest, "invalid_product_slug", "Invalid product slug")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "catalog_unavailable", "Unable to load product")
		return
	}
	if product == nil {
		writeError(w, http.StatusNotFound, "product_not_found", "Product not found")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=30")
	writeData(w, http.StatusOK, mapProduct(*product))
}

func isValidSearchText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, '\x00')
}

func parsePageParams(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	page, ok := parseQueryInt(r, "page", 1)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_pagination", "page must be an integer")
		return 0, 0, false
	}
	limit, ok := parseQueryInt(r, "limit", defaultPageSize)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_pagination", "limit must be an integer")
		return 0, 0, false
	}
	if page < 1 {
		page = 1
	}
	if page > 1_000_000 {
		page = 1_000_000
	}
	if limit < 1 {
		limit = defaultPageSize
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}
	return page, limit, true
}

func parseQueryInt(r *http.Request, key string, fallback int) (int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return value, true
}

func (h *Handler) catalogCategories(w http.ResponseWriter, r *http.Request) {
	w, ok := requireGetOrHead(w, r)
	if !ok {
		return
	}
	categories, err := h.app.Catalog.Categories(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "catalog_unavailable", "Unable to load categories")
		return
	}
	type categoryDTO struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	items := make([]categoryDTO, 0, len(categories))
	for _, c := range categories {
		items = append(items, categoryDTO{Name: c.Name, Slug: c.Slug})
	}
	w.Header().Set("Cache-Control", "public, max-age=60")
	writeData(w, http.StatusOK, items)
}

func (h *Handler) catalogStores(w http.ResponseWriter, r *http.Request) {
	w, ok := requireGetOrHead(w, r)
	if !ok {
		return
	}
	stores, err := h.app.Catalog.ActiveStores(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "catalog_unavailable", "Unable to load stores")
		return
	}
	type storeSummaryDTO struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	items := make([]storeSummaryDTO, 0, len(stores))
	for _, s := range stores {
		items = append(items, storeSummaryDTO{ID: s.ID, Name: s.Name, Slug: s.Slug})
	}
	w.Header().Set("Cache-Control", "public, max-age=60")
	writeData(w, http.StatusOK, items)
}

func (h *Handler) catalogStore(w http.ResponseWriter, r *http.Request) {
	w, ok := requireGetOrHead(w, r)
	if !ok {
		return
	}
	slug := strings.TrimSpace(r.PathValue("slug"))
	if slug == "" {
		writeError(w, http.StatusNotFound, "store_not_found", "Store not found")
		return
	}
	partner, err := h.app.Catalog.ActiveStore(r.Context(), slug)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "catalog_unavailable", "Unable to load store")
		return
	}
	if partner == nil {
		writeError(w, http.StatusNotFound, "store_not_found", "Store not found")
		return
	}
	products, err := h.app.Catalog.Browse(r.Context(), catalogsvc.Filter{PartnerID: partner.ID, Limit: 48})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "catalog_unavailable", "Unable to load store products")
		return
	}
	productTotal, err := h.app.Catalog.ProductCount(r.Context(), catalogsvc.Filter{PartnerID: partner.ID})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "catalog_unavailable", "Unable to load store products")
		return
	}
	productDTOs := make([]productDTO, 0, len(products))
	for _, p := range products {
		productDTOs = append(productDTOs, mapProduct(p))
	}
	serviceDTOs := []directorysvc.ServiceListing{}
	var serviceTotal int
	if h.app.Directory != nil {
		services, total, err := h.app.Directory.Browse(r.Context(), directorysvc.ServiceFilter{PartnerID: partner.ID, Limit: 24}, 1)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "catalog_unavailable", "Unable to load store services")
			return
		}
		serviceTotal = total
		serviceDTOs = services
	}
	w.Header().Set("Cache-Control", "public, max-age=30")
	writeData(w, http.StatusOK, struct {
		ID           int                           `json:"id"`
		Name         string                        `json:"name"`
		Slug         string                        `json:"slug"`
		ProductTotal int                           `json:"product_total"`
		ServiceTotal int                           `json:"service_total"`
		Products     []productDTO                  `json:"products"`
		Services     []directorysvc.ServiceListing `json:"services"`
	}{
		ID: partner.ID, Name: partner.Name, Slug: partner.Slug,
		ProductTotal: productTotal, ServiceTotal: serviceTotal,
		Products: productDTOs, Services: serviceDTOs,
	})
}
