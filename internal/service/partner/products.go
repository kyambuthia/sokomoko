package partner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/money"
	"github.com/kyambuthia/sokomoko/internal/slug"
)

const maxProductPrice money.Cents = 10_000_000 // 100,000 major units

const (
	MaxProductImageBytes  = db.MaxProductImageBytes
	MaxProductVideoBytes  = db.MaxProductVideoBytes
	maxProductStock       = 1_000_000
	maxProductName        = 200
	maxDescriptionLn      = 5000
	maxPartnerProductPage = 1_000_000
)

type Product struct {
	ID            int
	Name          string
	Slug          string
	Description   string
	Category      string
	PartnerName   string
	Price         money.Cents
	Currency      string
	StockQuantity int
	PartnerID     int
}

type Category struct {
	ID   int
	Name string
}

type PartnerOption struct {
	ID     int
	Name   string
	Status string
}

type ProductsData struct {
	Settings   StoreSettings
	Products   []Product
	Categories []Category
	Partners   []PartnerOption
}

type ProductImageUpload struct {
	ContentType string
	Data        []byte
	AltText     string
}

type ProductVideoUpload struct {
	ContentType string
	Data        []byte
}

type CreateProductInput struct {
	Name        string
	Description string
	Price       string
	Stock       string
	CategoryID  string
	PartnerID   string
	ImageURL    string
	Image       *ProductImageUpload
	VideoURL    string
	Video       *ProductVideoUpload
	RemoveVideo bool
}

// ProductInput holds the editable fields of a product as typed in a form.
type ProductInput struct {
	Name        string
	Description string
	Price       string
	Stock       string
	CategoryID  string
	PartnerID   string
	ImageURL    string
	Image       *ProductImageUpload
	VideoURL    string
	Video       *ProductVideoUpload
	// RemoveImage deletes blob-backed uploads when Image is nil. A new upload
	// replaces those uploads instead, and URL-only images stay either way.
	RemoveImage bool
	RemoveVideo bool
	// PartnerName describes the product's current owner so the edit form can
	// keep a suspended partner selected.
	PartnerName string
}

func (s *Service) ProductsForActor(ctx context.Context, actor *Actor) (ProductsData, error) {
	data, _, err := s.productsForActor(ctx, actor, 0, 0)
	return data, err
}

// ProductOptionsForActor loads the shared form options without reading the catalog.
func (s *Service) ProductOptionsForActor(ctx context.Context, actor *Actor) (ProductsData, error) {
	if !canUseWorkspace(actor) {
		return ProductsData{}, ErrForbiddenWorkspace
	}
	settings, err := s.requireStoreSettings(ctx)
	if err != nil {
		return ProductsData{}, err
	}
	data := ProductsData{Settings: *settings}
	partnerID := 0
	if actorIsPartner(actor) {
		partnerID, err = s.partnerIDForActor(ctx, actor)
		if err != nil {
			return ProductsData{}, err
		}
		if partnerID == 0 {
			return data, nil
		}
	}
	categories, err := s.store.GetAllCategories(ctx)
	if err != nil {
		return ProductsData{}, err
	}
	partners, err := s.store.ListPartners(ctx)
	if err != nil {
		return ProductsData{}, err
	}
	for _, category := range categories {
		data.Categories = append(data.Categories, Category{ID: category.ID, Name: category.Name})
	}
	for _, partner := range partners {
		if partner.Status == "active" && (!actorIsPartner(actor) || partner.ID == partnerID) {
			data.Partners = append(data.Partners, PartnerOption{ID: partner.ID, Name: partner.Name, Status: partner.Status})
		}
	}
	return data, nil
}

func (s *Service) ProductsPageForActor(ctx context.Context, actor *Actor, page, limit int) (ProductsData, int, error) {
	if page < 1 {
		page = 1
	} else if page > maxPartnerProductPage {
		page = maxPartnerProductPage
	}
	if limit < 1 {
		limit = 50
	} else if limit > 50 {
		limit = 50
	}
	return s.productsForActor(ctx, actor, limit, (page-1)*limit)
}

func (s *Service) productsForActor(ctx context.Context, actor *Actor, limit, offset int) (ProductsData, int, error) {
	if !canUseWorkspace(actor) {
		return ProductsData{}, 0, ErrForbiddenWorkspace
	}
	settings, err := s.requireStoreSettings(ctx)
	if err != nil {
		return ProductsData{}, 0, err
	}
	filter := db.ProductFilter{Limit: limit, Offset: offset}
	if actorIsPartner(actor) {
		partnerID, err := s.partnerIDForActor(ctx, actor)
		if err != nil {
			return ProductsData{}, 0, err
		}
		if partnerID == 0 {
			return ProductsData{Settings: *settings}, 0, nil
		}
		filter.PartnerID = partnerID
	}
	products, total, err := s.store.ListProductsPage(ctx, filter)
	if err != nil {
		return ProductsData{}, 0, err
	}
	categories, err := s.store.GetAllCategories(ctx)
	if err != nil {
		return ProductsData{}, 0, err
	}
	partners, err := s.store.ListPartners(ctx)
	if err != nil {
		return ProductsData{}, 0, err
	}

	data := ProductsData{Settings: *settings}
	for _, p := range products {
		data.Products = append(data.Products, Product{
			ID: p.ID, Name: p.Name, Slug: p.Slug, Description: p.Description,
			Category: p.Category, PartnerName: p.PartnerName,
			Price: p.Price, Currency: p.Currency, StockQuantity: p.StockQuantity, PartnerID: int(p.PartnerID.Int64),
		})
	}
	for _, c := range categories {
		data.Categories = append(data.Categories, Category{ID: c.ID, Name: c.Name})
	}
	for _, p := range partners {
		if p.Status == "active" && (!actorIsPartner(actor) || p.ID == filter.PartnerID) {
			data.Partners = append(data.Partners, PartnerOption{ID: p.ID, Name: p.Name, Status: p.Status})
		}
	}
	return data, total, nil
}

func validateProductImage(image *ProductImageUpload) error {
	if image == nil {
		return nil
	}
	if len(image.Data) == 0 || len(image.Data) > db.MaxProductImageBytes || (image.ContentType != "image/jpeg" && image.ContentType != "image/png") {
		return ErrInvalidProductImage
	}
	return nil
}

func validateProductVideo(video *ProductVideoUpload) error {
	if video == nil {
		return nil
	}
	if len(video.Data) == 0 || len(video.Data) > db.MaxProductVideoBytes ||
		(video.ContentType != "video/mp4" && video.ContentType != "video/webm") {
		return ErrInvalidProductVideo
	}
	return nil
}

func (s *Service) CreateProductForActor(ctx context.Context, actor *Actor, input CreateProductInput) error {
	if !canUseWorkspace(actor) {
		return ErrForbiddenWorkspace
	}
	if err := validateProductImage(input.Image); err != nil {
		return err
	}
	if err := validateProductVideo(input.Video); err != nil {
		return err
	}
	if _, err := s.requireStoreSettings(ctx); err != nil {
		return err
	}
	commerceSettings, err := s.store.GetCommerceSettings(ctx)
	if err != nil {
		return fmt.Errorf("get commerce settings: %w", err)
	}

	name := strings.TrimSpace(input.Name)
	description := strings.TrimSpace(input.Description)
	priceRaw := strings.TrimSpace(input.Price)
	stockRaw := strings.TrimSpace(input.Stock)
	if name == "" || priceRaw == "" || stockRaw == "" {
		return ErrMissingProductFields
	}
	if len([]rune(name)) > maxProductName || len([]rune(description)) > maxDescriptionLn {
		return ErrMissingProductFields
	}

	price, err := money.ParseCurrency(priceRaw, commerceSettings.Currency)
	if err != nil || price > maxProductPrice {
		return ErrInvalidProductPrice
	}
	stock, err := strconv.Atoi(stockRaw)
	if err != nil || stock < 0 || stock > maxProductStock {
		return ErrInvalidProductStock
	}

	product := db.Product{
		Name:          name,
		Description:   description,
		Price:         price,
		Currency:      commerceSettings.Currency,
		StockQuantity: stock,
		CategoryID:    parseOptionalID(input.CategoryID),
	}
	if actorIsPartner(actor) {
		product.PartnerID = parseOptionalID(input.PartnerID)
	} else {
		partnerID, err := s.resolvePartnerID(ctx, input.PartnerID)
		if err != nil {
			return err
		}
		product.PartnerID = partnerID
	}
	if input.Image != nil {
		product.Images = []db.ProductImage{{
			AltText: name, ContentType: input.Image.ContentType, Data: input.Image.Data,
		}}
	}
	if input.Video != nil {
		product.Video = &db.ProductVideo{ContentType: input.Video.ContentType, Data: input.Video.Data}
	}

	slugBase := slug.Make(name)
	if slugBase == "" {
		slugBase = "product"
	}
	for attempt := 0; attempt < 10; attempt++ {
		product.Slug = slugBase
		if attempt > 0 {
			product.Slug = fmt.Sprintf("%s-%d-%d", slugBase, time.Now().Unix(), attempt)
		}
		_, err := s.store.CreateProductForActor(ctx, product, actor.ID, actor.Role)
		if err == nil {
			return nil
		}
		if errors.Is(err, db.ErrProductCurrencyChanged) {
			return ErrInvalidProductPrice
		}
		if !errors.Is(err, db.ErrProductSlugConflict) {
			return fmt.Errorf("%w: %w", ErrUnableToCreateProduct, err)
		}
	}
	return ErrUnableToCreateProductSlug
}

// productForActor loads a product the actor may edit. A partner user may only
// edit their own partner's products; anything else reads as not found.
func (s *Service) productForActor(ctx context.Context, actor *Actor, idRaw string) (*db.Product, error) {
	if !canUseWorkspace(actor) {
		return nil, ErrProductNotFound
	}
	id, err := strconv.Atoi(strings.TrimSpace(idRaw))
	if err != nil || id <= 0 {
		return nil, ErrProductNotFound
	}
	product, err := s.store.GetProductByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if product == nil {
		return nil, ErrProductNotFound
	}
	if actorIsPartner(actor) {
		partnerID, err := s.store.PartnerIDForUser(ctx, actor.ID)
		if err != nil {
			return nil, err
		}
		if partnerID == 0 || !product.PartnerID.Valid || int(product.PartnerID.Int64) != partnerID {
			return nil, ErrProductNotFound
		}
	}
	return product, nil
}

// ProductForEdit returns the current values of a product for its edit form.
func (s *Service) ProductForEdit(ctx context.Context, actor *Actor, idRaw string) (int, ProductInput, error) {
	product, err := s.productForActor(ctx, actor, idRaw)
	if err != nil {
		return 0, ProductInput{}, err
	}
	input := ProductInput{
		Name:        product.Name,
		Description: product.Description,
		Price:       money.InputString(product.Price, product.Currency),
		Stock:       strconv.Itoa(product.StockQuantity),
		ImageURL:    product.PrimaryImage(),
		VideoURL:    product.VideoURL,
		PartnerName: product.PartnerName,
	}
	if product.CategoryID.Valid {
		input.CategoryID = strconv.FormatInt(product.CategoryID.Int64, 10)
	}
	if product.PartnerID.Valid {
		input.PartnerID = strconv.FormatInt(product.PartnerID.Int64, 10)
	}
	return product.ID, input, nil
}

// UpdateProductForActor changes a product's details and sets its available
// stock. The slug stays the same so product links keep working. With no new
// upload and RemoveImage false, existing images stay. RemoveImage deletes
// only the blob-backed primary image, keeping gallery images. A new upload
// replaces the primary image instead.
// Product videos stay unchanged unless a replacement is uploaded or removed.
func (s *Service) UpdateProductForActor(ctx context.Context, actor *Actor, idRaw string, input ProductInput) error {
	product, err := s.productForActor(ctx, actor, idRaw)
	if err != nil {
		return err
	}
	if err := validateProductImage(input.Image); err != nil {
		return err
	}
	if err := validateProductVideo(input.Video); err != nil {
		return err
	}
	name := strings.TrimSpace(input.Name)
	description := strings.TrimSpace(input.Description)
	priceRaw := strings.TrimSpace(input.Price)
	stockRaw := strings.TrimSpace(input.Stock)
	if name == "" || priceRaw == "" || stockRaw == "" {
		return ErrMissingProductFields
	}
	if len([]rune(name)) > maxProductName || len([]rune(description)) > maxDescriptionLn {
		return ErrMissingProductFields
	}
	price, err := parseEditableProductPrice(priceRaw, product)
	if err != nil || price > maxProductPrice {
		return ErrInvalidProductPrice
	}
	stock, err := strconv.Atoi(stockRaw)
	if err != nil || stock < 0 || stock > maxProductStock {
		return ErrInvalidProductStock
	}
	oldPartnerID := product.PartnerID
	if actorIsPartner(actor) {
		if raw := strings.TrimSpace(input.PartnerID); raw != "" {
			partnerID, parseErr := strconv.Atoi(raw)
			if parseErr != nil || partnerID <= 0 || !product.PartnerID.Valid || int64(partnerID) != product.PartnerID.Int64 {
				return ErrForbiddenProductEdit
			}
		}
	} else {
		partnerID, err := s.resolveProductPartnerID(ctx, input.PartnerID, oldPartnerID)
		if err != nil {
			return err
		}
		product.PartnerID = partnerID
	}
	before := fmt.Sprintf("price=%s stock=%d", product.Price, product.StockQuantity)
	product.Name, product.Description, product.Price, product.StockQuantity = name, description, price, stock
	product.CategoryID = parseOptionalID(input.CategoryID)
	if input.Image != nil {
		product.Images = append([]db.ProductImage{{
			AltText: name, ContentType: input.Image.ContentType, Data: input.Image.Data,
		}}, product.Images...)
		for i := range product.Images {
			product.Images[i].DisplayOrder = i
		}
	} else if input.RemoveImage {
		product.RemoveUploadedImages = true
	}
	if input.Video != nil {
		product.Video = &db.ProductVideo{ContentType: input.Video.ContentType, Data: input.Video.Data}
	} else if input.RemoveVideo {
		product.RemoveUploadedVideo = true
	}
	details := fmt.Sprintf("%s -> price=%s stock=%d", before, price, stock)
	if input.Image != nil {
		details += " image updated"
	} else if input.RemoveImage {
		details += " uploaded image removed"
	}
	if input.Video != nil {
		details += " video updated"
	} else if input.RemoveVideo {
		details += " video removed"
	}
	if !samePartnerID(oldPartnerID, product.PartnerID) {
		details += fmt.Sprintf(" partner=%s -> %s", formatPartnerID(oldPartnerID), formatPartnerID(product.PartnerID))
	}
	ctx = db.WithAudit(ctx, actor.ID, "product.update", "product", product.ID, details)
	if err := s.store.UpdateProductForActor(ctx, *product, actor.ID, actor.Role); err != nil {
		if errors.Is(err, db.ErrProductNotFound) {
			return ErrProductNotFound
		}
		if errors.Is(err, db.ErrProductCurrencyChanged) {
			return ErrInvalidProductPrice
		}
		if errors.Is(err, db.ErrInvalidPartner) {
			return ErrInvalidPartner
		}
		return fmt.Errorf("update product: %w", err)
	}
	return nil
}

func parseEditableProductPrice(raw string, product *db.Product) (money.Cents, error) {
	if _, ok := money.LookupCurrency(product.Currency); !ok {
		return money.Parse(raw)
	}
	price, err := money.ParseCurrency(raw, product.Currency)
	if err == nil {
		return price, nil
	}
	currency, _ := money.LookupCurrency(product.Currency)
	if currency.MinorDigits == 0 {
		legacyPrice, legacyErr := money.Parse(raw)
		if legacyErr == nil && legacyPrice == product.Price {
			return legacyPrice, nil
		}
	}
	return 0, err
}

// DeleteProductForActor soft-deletes a product the actor may manage and clears its public data.
func (s *Service) DeleteProductForActor(ctx context.Context, actor *Actor, idRaw string) error {
	product, err := s.productForActor(ctx, actor, idRaw)
	if err != nil {
		return err
	}
	ctx = db.WithAudit(ctx, actor.ID, "product.delete", "product", product.ID, product.Name)
	if err := s.store.DeleteProductForActor(ctx, product.ID, actor.ID, actor.Role); err != nil {
		if errors.Is(err, db.ErrProductNotFound) {
			return ErrProductNotFound
		}
		return fmt.Errorf("delete product: %w", err)
	}
	return nil
}

func (s *Service) productForActorID(ctx context.Context, actor *Actor, productID int) (*db.Product, error) {
	if productID <= 0 {
		return nil, ErrProductNotFound
	}
	return s.productForActor(ctx, actor, strconv.Itoa(productID))
}

// ListProductImages returns a product's gallery to a workspace actor that owns
// the product. Administrators and staff may read any product.
func (s *Service) ListProductImages(ctx context.Context, actor *Actor, productID int) ([]db.ProductImage, error) {
	product, err := s.productForActorID(ctx, actor, productID)
	if err != nil {
		return nil, err
	}
	images, err := s.store.ListProductImages(ctx, product.ID)
	if err != nil {
		return nil, fmt.Errorf("list product images: %w", err)
	}
	return images, nil
}

// AddProductImage appends an uploaded image to a product gallery.
func (s *Service) AddProductImage(ctx context.Context, actor *Actor, productID int, upload ProductImageUpload) (db.ProductImage, error) {
	product, err := s.productForActorID(ctx, actor, productID)
	if err != nil {
		return db.ProductImage{}, err
	}
	if err := validateProductImage(&upload); err != nil {
		return db.ProductImage{}, err
	}
	altText := strings.TrimSpace(upload.AltText)
	if altText == "" {
		altText = product.Name
	}
	image, err := s.store.AddProductImage(ctx, product.ID, db.ProductImage{
		AltText:     altText,
		ContentType: upload.ContentType,
		Data:        upload.Data,
	})
	if err != nil {
		if errors.Is(err, db.ErrProductNotFound) {
			return db.ProductImage{}, ErrProductNotFound
		}
		if errors.Is(err, db.ErrTooManyProductImages) {
			return db.ProductImage{}, err
		}
		return db.ProductImage{}, fmt.Errorf("add product image: %w", err)
	}
	return image, nil
}

// DeleteProductImage removes an image from a product gallery and compacts the
// remaining display positions.
func (s *Service) DeleteProductImage(ctx context.Context, actor *Actor, productID, imageID int) error {
	product, err := s.productForActorID(ctx, actor, productID)
	if err != nil {
		return err
	}
	if imageID <= 0 {
		return ErrProductNotFound
	}
	ctx = db.WithAudit(ctx, actor.ID, "product.image.delete", "product", product.ID, fmt.Sprintf("image %d", imageID))
	if err := s.store.DeleteProductImage(ctx, product.ID, imageID); err != nil {
		if errors.Is(err, db.ErrProductNotFound) {
			return ErrProductNotFound
		}
		return fmt.Errorf("delete product image: %w", err)
	}
	return nil
}

// ReorderProductImages rewrites gallery positions from the supplied image ids.
func (s *Service) ReorderProductImages(ctx context.Context, actor *Actor, productID int, imageIDs []int) error {
	product, err := s.productForActorID(ctx, actor, productID)
	if err != nil {
		return err
	}
	ctx = db.WithAudit(ctx, actor.ID, "product.image.reorder", "product", product.ID, fmt.Sprintf("%v", imageIDs))
	if err := s.store.ReorderProductImages(ctx, product.ID, imageIDs); err != nil {
		if errors.Is(err, db.ErrProductNotFound) {
			return ErrProductNotFound
		}
		return fmt.Errorf("reorder product images: %w", err)
	}
	return nil
}

func parseOptionalID(raw string) sql.NullInt64 {
	id, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || id <= 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(id), Valid: true}
}

// resolvePartnerID turns an admin-supplied partner id into a validated product
// owner. An empty value clears the owner so the product is sold by the
// marketplace itself.
func (s *Service) resolvePartnerID(ctx context.Context, raw string) (sql.NullInt64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return sql.NullInt64{}, nil
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		return sql.NullInt64{}, ErrInvalidPartner
	}
	partners, err := s.store.ListPartners(ctx)
	if err != nil {
		return sql.NullInt64{}, fmt.Errorf("list partners: %w", err)
	}
	for _, partner := range partners {
		if partner.ID == id {
			if partner.Status != "active" {
				return sql.NullInt64{}, ErrInvalidPartner
			}
			return sql.NullInt64{Int64: int64(id), Valid: true}, nil
		}
	}
	return sql.NullInt64{}, ErrInvalidPartner
}

// resolveProductPartnerID allows an admin or staff member to keep a product's
// current suspended partner while still rejecting a move to a different
// suspended or missing partner.
func (s *Service) resolveProductPartnerID(ctx context.Context, raw string, current sql.NullInt64) (sql.NullInt64, error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && current.Valid {
		if id, err := strconv.Atoi(raw); err == nil && id > 0 && int64(id) == current.Int64 {
			return current, nil
		}
	}
	return s.resolvePartnerID(ctx, raw)
}

func samePartnerID(a, b sql.NullInt64) bool {
	return a.Valid == b.Valid && (!a.Valid || a.Int64 == b.Int64)
}

func formatPartnerID(id sql.NullInt64) string {
	if !id.Valid {
		return "marketplace"
	}
	return strconv.FormatInt(id.Int64, 10)
}
