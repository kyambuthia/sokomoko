package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	bookingsvc "github.com/kyambuthia/sokomoko/internal/service/booking"
	partnersvc "github.com/kyambuthia/sokomoko/internal/service/partner"
)

type partnerOrderInput struct {
	PartnerStatus  string `json:"partner_status"`
	DeliveryStatus string `json:"delivery_status"`
	DeliveryNotice string `json:"delivery_notice"`
}

type partnerProductInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Price       string `json:"price"`
	Stock       string `json:"stock"`
	CategoryID  string `json:"category_id"`
	PartnerID   string `json:"partner_id,omitempty"`
}

// partnerProductPatch changes only the fields present in the request.
type partnerProductPatch struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Price       *string `json:"price"`
	Stock       *string `json:"stock"`
	CategoryID  *string `json:"category_id"`
	PartnerID   *string `json:"partner_id,omitempty"`
}

type partnerProductImageDTO struct {
	ID       int    `json:"id"`
	URL      string `json:"url"`
	AltText  string `json:"alt_text"`
	Position int    `json:"position"`
}

type partnerProductImageOrderInput struct {
	ImageIDs *[]int `json:"image_ids"`
}

type partnerSettingsInput struct {
	StoreName    string `json:"store_name"`
	StoreSlug    string `json:"store_slug"`
	Description  string `json:"description"`
	ContactEmail string `json:"contact_email"`
}

type partnerSettingsDTO struct {
	StoreName    string `json:"store_name"`
	StoreSlug    string `json:"store_slug"`
	Description  string `json:"description"`
	ContactEmail string `json:"contact_email"`
}

type categoryDTO struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type partnerServiceResourceDTO struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type partnerServiceResourceInput struct {
	Name string `json:"name"`
}

type partnerServiceResourcePatch struct {
	Name   *string `json:"name"`
	Active *bool   `json:"active"`
}

type partnerSummaryDTO struct {
	NewCount        int `json:"new_count"`
	InProgressCount int `json:"in_progress_count"`
	DispatchedCount int `json:"dispatched_count"`
	CompletedCount  int `json:"completed_count"`
	OverdueCount    int `json:"overdue_count"`
}

type partnerDashboardDTO struct {
	StoreName    string            `json:"store_name"`
	StoreSlug    string            `json:"store_slug"`
	Description  string            `json:"description"`
	ContactEmail string            `json:"contact_email"`
	ProductCount int               `json:"product_count"`
	OrderSummary partnerSummaryDTO `json:"order_summary"`
}

func (h *Handler) registerPartnerRoutes(mux *http.ServeMux) {
	partnerOps := []string{domain.RoleAdmin, domain.RoleStaff, domain.RolePartner}

	mux.Handle(apiPrefix+"/partner/{$}", h.role(partnerOps, http.HandlerFunc(h.partnerDashboard)))
	mux.Handle(apiPrefix+"/partner/dashboard", h.role(partnerOps, http.HandlerFunc(h.partnerDashboard)))
	mux.Handle(apiPrefix+"/partner/products", h.role(partnerOps, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.partnerProducts)))))
	mux.Handle(apiPrefix+"/partner/products/{id}", h.role(partnerOps, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.partnerProductPatch)))))
	mux.Handle(apiPrefix+"/partner/products/{id}/images", h.role(partnerOps, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.partnerProductImages)))))
	mux.Handle(apiPrefix+"/partner/products/{id}/images/order", h.role(partnerOps, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.partnerProductImageOrder)))))
	mux.Handle(apiPrefix+"/partner/products/{id}/images/{imageID}", h.role(partnerOps, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.partnerProductImage)))))
	mux.Handle(apiPrefix+"/partner/orders", h.role(partnerOps, http.HandlerFunc(h.partnerOrdersList)))
	mux.Handle(apiPrefix+"/partner/orders/{id}", h.role(partnerOps, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.partnerOrderUpdate)))))
	mux.Handle(apiPrefix+"/partner/settings", h.role(partnerOps, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.partnerSettings)))))
	mux.Handle(apiPrefix+"/partner/services/{id}/resources", h.role(partnerOps, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.partnerServiceResources)))))
	mux.Handle(apiPrefix+"/partner/services/{id}/resources/{resourceID}", h.role(partnerOps, h.demoWriteDisabled(h.requireJSON(http.HandlerFunc(h.partnerServiceResource)))))
}

func (h *Handler) partnerDashboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	data, err := h.app.Partner.DashboardForActor(r.Context(), partnerActor(r))
	if err != nil {
		writePartnerError(w, err)
		return
	}
	writeData(w, http.StatusOK, partnerDashboardDTO{
		StoreName: data.Settings.StoreName, StoreSlug: data.Settings.StoreSlug,
		Description: data.Settings.Description, ContactEmail: data.Settings.ContactEmail,
		ProductCount: data.ProductCount, OrderSummary: mapPartnerSummary(data.OrderSummary),
	})
}

func (h *Handler) partnerProducts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		page, limit, ok := parsePageParams(w, r)
		if !ok {
			return
		}
		data, total, err := h.app.Partner.ProductsPageForActor(r.Context(), partnerActor(r), page, limit)
		if err != nil {
			writePartnerError(w, err)
			return
		}
		items := make([]productDTO, 0, len(data.Products))
		for _, product := range data.Products {
			items = append(items, mapPartnerProduct(product))
		}
		writeData(w, http.StatusOK, struct {
			Items      []productDTO  `json:"items"`
			Categories []categoryDTO `json:"categories"`
			Page       int           `json:"page"`
			Limit      int           `json:"limit"`
			Total      int           `json:"total"`
		}{Items: items, Categories: mapCategories(data.Categories), Page: page, Limit: limit, Total: total})
	case http.MethodPost:
		var input partnerProductInput
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
			return
		}
		if err := h.app.Partner.CreateProductForActor(r.Context(), partnerActor(r), partnersvc.CreateProductInput{
			Name: input.Name, Description: input.Description, Price: input.Price, Stock: input.Stock,
			CategoryID: input.CategoryID, PartnerID: input.PartnerID,
		}); err != nil {
			writePartnerError(w, err)
			return
		}
		writeData(w, http.StatusCreated, map[string]string{"message": "Product created"})
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (h *Handler) partnerProductPatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		methodNotAllowed(w, http.MethodPatch)
		return
	}
	var patch partnerProductPatch
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
		return
	}
	id := r.PathValue("id")
	actor := partnerActor(r)
	_, input, err := h.app.Partner.ProductForEdit(r.Context(), actor, id)
	if err != nil {
		writePartnerError(w, err)
		return
	}
	for field, value := range map[*string]*string{
		&input.Name: patch.Name, &input.Description: patch.Description, &input.Price: patch.Price,
		&input.Stock: patch.Stock, &input.CategoryID: patch.CategoryID, &input.PartnerID: patch.PartnerID,
	} {
		if value != nil {
			*field = *value
		}
	}
	if err := h.app.Partner.UpdateProductForActor(r.Context(), actor, id, input); err != nil {
		writePartnerError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]string{"message": "Product updated"})
}

func (h *Handler) partnerProductImages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	productID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_product", "Product id must be a positive integer")
		return
	}
	images, err := h.app.Partner.ListProductImages(r.Context(), partnerActor(r), productID)
	if err != nil {
		writePartnerError(w, err)
		return
	}
	writePartnerProductImages(w, http.StatusOK, mapPartnerProductImages(images))
}

func (h *Handler) partnerProductImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		methodNotAllowed(w, http.MethodDelete)
		return
	}
	productID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_product", "Product id must be a positive integer")
		return
	}
	imageID, ok := parsePositiveID(r.PathValue("imageID"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_image", "Image id must be a positive integer")
		return
	}
	if err := h.app.Partner.DeleteProductImage(r.Context(), partnerActor(r), productID, imageID); err != nil {
		writePartnerError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (h *Handler) partnerProductImageOrder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		methodNotAllowed(w, http.MethodPut)
		return
	}
	productID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_product", "Product id must be a positive integer")
		return
	}
	var input partnerProductImageOrderInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
		return
	}
	if input.ImageIDs == nil {
		writeError(w, http.StatusBadRequest, "invalid_image_order", "image_ids must list every gallery image exactly once")
		return
	}
	images, err := h.app.Partner.ListProductImages(r.Context(), partnerActor(r), productID)
	if err != nil {
		writePartnerError(w, err)
		return
	}
	if !samePartnerImageIDs(images, *input.ImageIDs) {
		writeError(w, http.StatusBadRequest, "invalid_image_order", "image_ids must list every gallery image exactly once")
		return
	}
	if err := h.app.Partner.ReorderProductImages(r.Context(), partnerActor(r), productID, *input.ImageIDs); err != nil {
		writePartnerError(w, err)
		return
	}
	writePartnerProductImages(w, http.StatusOK, orderPartnerProductImages(images, *input.ImageIDs))
}

func (h *Handler) partnerServiceResources(w http.ResponseWriter, r *http.Request) {
	listingID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_service", "Service id must be a positive integer")
		return
	}
	switch r.Method {
	case http.MethodGet:
		resources, err := h.app.Bookings.ListResourcesForActor(r.Context(), bookingActor(r), listingID, true)
		if err != nil {
			writeServiceResourceError(w, err)
			return
		}
		items := make([]partnerServiceResourceDTO, 0, len(resources))
		for _, resource := range resources {
			items = append(items, mapPartnerServiceResource(resource))
		}
		writeData(w, http.StatusOK, struct {
			Items []partnerServiceResourceDTO `json:"items"`
		}{Items: items})
	case http.MethodPost:
		var input partnerServiceResourceInput
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must include a resource name")
			return
		}
		resource, err := h.app.Bookings.CreateResource(r.Context(), bookingActor(r), listingID, input.Name)
		if err != nil {
			writeServiceResourceError(w, err)
			return
		}
		writeData(w, http.StatusCreated, mapPartnerServiceResource(resource))
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (h *Handler) partnerServiceResource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		methodNotAllowed(w, http.MethodPatch)
		return
	}
	listingID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_service", "Service id must be a positive integer")
		return
	}
	resourceID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("resourceID")), 10, 64)
	if err != nil || resourceID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_resource", "Resource id must be a positive integer")
		return
	}
	var patch partnerServiceResourcePatch
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must include resource fields")
		return
	}

	name, active := "", false
	if patch.Name == nil || patch.Active == nil {
		resources, err := h.app.Bookings.ListResourcesForActor(r.Context(), bookingActor(r), listingID, true)
		if err != nil {
			writeServiceResourceError(w, err)
			return
		}
		found := false
		for _, resource := range resources {
			if resource.ID == resourceID {
				name, active, found = resource.Name, resource.Active, true
				break
			}
		}
		if !found {
			writeError(w, http.StatusNotFound, "resource_not_found", "Service resource not found")
			return
		}
	}
	if patch.Name != nil {
		name = *patch.Name
	}
	if patch.Active != nil {
		active = *patch.Active
	}
	resource, err := h.app.Bookings.UpdateResource(r.Context(), bookingActor(r), listingID, resourceID, name, active)
	if err != nil {
		writeServiceResourceError(w, err)
		return
	}
	writeData(w, http.StatusOK, mapPartnerServiceResource(resource))
}

func (h *Handler) partnerOrdersList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	page, limit, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	data, total, err := h.app.Partner.OrdersPageForActor(r.Context(), partnerActor(r), strings.TrimSpace(r.URL.Query().Get("status")), page, limit)
	if err != nil {
		writePartnerError(w, err)
		return
	}
	items := make([]orderDTO, 0, len(data.Orders))
	for _, order := range data.Orders {
		items = append(items, mapPartnerOrder(order))
	}
	writeData(w, http.StatusOK, struct {
		Items   []orderDTO        `json:"items"`
		Summary partnerSummaryDTO `json:"summary"`
		Page    int               `json:"page"`
		Limit   int               `json:"limit"`
		Total   int               `json:"total"`
	}{Items: items, Summary: mapPartnerSummary(data.Summary), Page: page, Limit: limit, Total: total})
}

func (h *Handler) partnerOrderUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		methodNotAllowed(w, http.MethodPatch)
		return
	}
	var input partnerOrderInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
		return
	}
	err := h.app.Partner.UpdateOrder(r.Context(), partnerActor(r), partnersvc.UpdateOrderInput{
		OrderID: r.PathValue("id"), PartnerStatus: input.PartnerStatus,
		DeliveryStatus: input.DeliveryStatus, DeliveryNotice: input.DeliveryNotice,
	})
	if err != nil {
		writePartnerError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]string{"message": "Fulfillment updated"})
}

func (h *Handler) partnerSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		settings, err := h.app.Partner.StoreSettings(r.Context())
		if err != nil {
			writePartnerError(w, err)
			return
		}
		if settings == nil {
			writeError(w, http.StatusNotFound, "store_not_configured", "Store settings are not configured")
			return
		}
		writeData(w, http.StatusOK, mapPartnerSettings(*settings))
	case http.MethodPatch:
		var input partnerSettingsInput
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON")
			return
		}
		settings, err := h.app.Partner.SaveStoreSettings(r.Context(), partnerActor(r), partnersvc.StoreSettingsInput{
			StoreName: input.StoreName, StoreSlug: input.StoreSlug,
			Description: input.Description, ContactEmail: input.ContactEmail,
		})
		if err != nil {
			writePartnerError(w, err)
			return
		}
		writeData(w, http.StatusOK, mapPartnerSettings(settings))
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPatch)
	}
}

func mapPartnerSummary(summary partnersvc.Summary) partnerSummaryDTO {
	return partnerSummaryDTO{
		NewCount: summary.NewCount, InProgressCount: summary.InProgressCount,
		DispatchedCount: summary.DispatchedCount, CompletedCount: summary.CompletedCount,
		OverdueCount: summary.OverdueCount,
	}
}

func mapPartnerSettings(settings partnersvc.StoreSettings) partnerSettingsDTO {
	return partnerSettingsDTO{
		StoreName: settings.StoreName, StoreSlug: settings.StoreSlug,
		Description: settings.Description, ContactEmail: settings.ContactEmail,
	}
}

func mapPartnerServiceResource(resource bookingsvc.ServiceResource) partnerServiceResourceDTO {
	return partnerServiceResourceDTO{ID: resource.ID, Name: resource.Name, Active: resource.Active}
}

func mapPartnerProductImages(images []domain.ProductImage) []partnerProductImageDTO {
	items := make([]partnerProductImageDTO, 0, len(images))
	for _, image := range images {
		items = append(items, partnerProductImageDTO{
			ID: image.ID, URL: image.URL, AltText: image.AltText, Position: image.DisplayOrder,
		})
	}
	return items
}

func orderPartnerProductImages(images []domain.ProductImage, imageIDs []int) []partnerProductImageDTO {
	byID := make(map[int]domain.ProductImage, len(images))
	for _, image := range images {
		byID[image.ID] = image
	}
	ordered := make([]domain.ProductImage, 0, len(imageIDs))
	for position, id := range imageIDs {
		image := byID[id]
		image.DisplayOrder = position
		ordered = append(ordered, image)
	}
	return mapPartnerProductImages(ordered)
}

func samePartnerImageIDs(images []domain.ProductImage, imageIDs []int) bool {
	if len(images) != len(imageIDs) {
		return false
	}
	wanted := make(map[int]struct{}, len(imageIDs))
	for _, id := range imageIDs {
		if id <= 0 {
			return false
		}
		if _, duplicate := wanted[id]; duplicate {
			return false
		}
		wanted[id] = struct{}{}
	}
	for _, image := range images {
		if _, ok := wanted[image.ID]; !ok {
			return false
		}
		delete(wanted, image.ID)
	}
	return len(wanted) == 0
}

func writePartnerProductImages(w http.ResponseWriter, status int, items []partnerProductImageDTO) {
	writeData(w, status, struct {
		Items []partnerProductImageDTO `json:"items"`
	}{Items: items})
}

func mapCategories(categories []partnersvc.Category) []categoryDTO {
	items := make([]categoryDTO, 0, len(categories))
	for _, category := range categories {
		items = append(items, categoryDTO{ID: category.ID, Name: category.Name})
	}
	return items
}

func writePartnerError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, partnersvc.ErrForbiddenWorkspace), errors.Is(err, partnersvc.ErrForbiddenOrderUpdate),
		errors.Is(err, partnersvc.ErrForbiddenSettingsUpdate), errors.Is(err, partnersvc.ErrForbiddenProductEdit):
		writeError(w, http.StatusForbidden, "forbidden", "Action is not allowed")
	case errors.Is(err, partnersvc.ErrInvalidPartner):
		writeError(w, http.StatusBadRequest, "invalid_input", "partner_id must reference an active partner or be empty for Marketplace")
	case errors.Is(err, partnersvc.ErrInvalidOrderID), errors.Is(err, partnersvc.ErrMissingProductFields), errors.Is(err, partnersvc.ErrInvalidProductPrice), errors.Is(err, partnersvc.ErrInvalidProductStock), errors.Is(err, partnersvc.ErrMissingStoreFields),
		errors.Is(err, partnersvc.ErrInvalidStoreSlug), errors.Is(err, partnersvc.ErrInvalidContactEmail):
		writeError(w, http.StatusBadRequest, "invalid_input", "Request data is invalid")
	case errors.Is(err, partnersvc.ErrOrderNotFound), errors.Is(err, partnersvc.ErrStoreNotConfigured), errors.Is(err, partnersvc.ErrProductNotFound):
		writeError(w, http.StatusNotFound, "resource_not_found", "Resource not found")
	case errors.Is(err, partnersvc.ErrInvalidOrderTransition):
		writeError(w, http.StatusConflict, "invalid_order_transition", "Order transition is invalid")
	default:
		writeError(w, http.StatusInternalServerError, "workspace_update_failed", "Unable to update partner workspace")
	}
}

func writeServiceResourceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bookingsvc.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "This account cannot manage that service")
	case errors.Is(err, bookingsvc.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_resource", "Check the service resource details")
	case errors.Is(err, domain.ErrServiceNotFound):
		writeError(w, http.StatusNotFound, "resource_not_found", "Service or resource not found")
	case errors.Is(err, bookingsvc.ErrLastActiveResource):
		writeError(w, http.StatusConflict, "last_active_resource", "A service must keep at least one active resource")
	case errors.Is(err, bookingsvc.ErrDuplicateResource):
		writeError(w, http.StatusConflict, "resource_exists", "A resource with that name already exists")
	default:
		writeError(w, http.StatusInternalServerError, "resource_unavailable", "Unable to process service resources")
	}
}

func partnerActor(r *http.Request) *partnersvc.Actor {
	user := auth.GetUserFromContext(r.Context())
	if user == nil {
		return nil
	}
	return &partnersvc.Actor{ID: user.ID, Role: user.Role}
}

func bookingActor(r *http.Request) *bookingsvc.Actor {
	user := auth.GetUserFromContext(r.Context())
	if user == nil {
		return nil
	}
	return &bookingsvc.Actor{ID: user.ID, Role: user.Role}
}
