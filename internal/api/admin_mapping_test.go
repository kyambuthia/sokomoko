package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/money"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
	commerceSvc "github.com/kyambuthia/sokomoko/internal/service/commerce"
	partnersvc "github.com/kyambuthia/sokomoko/internal/service/partner"
)

func TestMapCartIncludesProductSlugAndImage(t *testing.T) {
	cart := mapCart([]commerceSvc.CartItem{{
		ProductID: 7, ProductName: "Soap", ProductSlug: "soap", ImageURL: "/media/product-images/7",
		UnitPrice: 500, Quantity: 2, StockQuantity: 4, LineTotal: 1000,
	}}, 1000, "USD")

	if len(cart.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(cart.Items))
	}
	item := cart.Items[0]
	if item.ProductSlug != "soap" || item.ProductImage != "/media/product-images/7" {
		t.Fatalf("product slug/image = %q/%q", item.ProductSlug, item.ProductImage)
	}
}

func TestProductMappersPopulateCatalogFields(t *testing.T) {
	admin := mapAdminProduct(adminsvc.Product{
		ID: 11, Name: "Basket", Slug: "basket", Description: "Woven basket",
		Category: "Home", PartnerName: "Urban Goods", Price: 2500, Currency: "USD", StockQuantity: 3,
	})
	if admin.ID != 11 || admin.Slug != "basket" || admin.Description != "Woven basket" || admin.StoreName != "Urban Goods" {
		t.Fatalf("admin product = %+v", admin)
	}

	partner := mapPartnerProduct(partnersvc.Product{
		ID: 12, Name: "Mug", Slug: "mug", Description: "Hand-thrown mug",
		Category: "Home", PartnerName: "Urban Goods", Price: 1500, Currency: "USD", StockQuantity: 8,
	})
	if partner.ID != 12 || partner.Slug != "mug" || partner.Description != "Hand-thrown mug" || partner.StoreName != "Urban Goods" {
		t.Fatalf("partner product = %+v", partner)
	}
}

func TestOrderMappersPopulateCreatedAtAndItemPrices(t *testing.T) {
	created := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	adminOrder := mapAdminOrder(adminsvc.Order{
		ID: 1, CreatedAt: created,
		Items: []adminsvc.OrderItem{{ProductID: 7, ProductName: "Soap", Quantity: 2, UnitPrice: 500, LineTotal: 1000}},
	})
	partnerOrder := mapPartnerOrder(partnersvc.Order{
		ID: 2, CreatedAt: created,
		Items: []partnersvc.OrderItem{{ProductID: 8, ProductName: "Mug", Quantity: 1, UnitPrice: 1500, LineTotal: 1500}},
	})

	if !adminOrder.CreatedAt.Equal(created) || !partnerOrder.CreatedAt.Equal(created) {
		t.Fatalf("created_at admin=%v partner=%v, want %v", adminOrder.CreatedAt, partnerOrder.CreatedAt, created)
	}
	if got := adminOrder.Items[0]; got.ProductID != 7 || got.UnitPrice != 5 || got.UnitPriceMinor != 500 {
		t.Fatalf("admin order item = %+v", got)
	}
	if got := partnerOrder.Items[0]; got.ProductID != 8 || got.UnitPrice != 15 || got.UnitPriceMinor != 1500 {
		t.Fatalf("partner order item = %+v", got)
	}
}

func TestWriteAdminErrorCourierHasActiveDeliveries(t *testing.T) {
	rec := httptest.NewRecorder()
	writeAdminError(rec, adminsvc.ErrCourierHasActiveDeliveries)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
	body := decodeErrEnvelope(t, rec)
	if body.Code != "courier_has_active_deliveries" {
		t.Fatalf("code = %q, want courier_has_active_deliveries", body.Code)
	}
	if body.Message != "Reassign active deliveries before deactivating this courier" {
		t.Fatalf("message = %q", body.Message)
	}
}

func TestMapCartUsesCentsForUnitPrice(t *testing.T) {
	cart := mapCart([]commerceSvc.CartItem{{UnitPrice: money.Cents(1250), LineTotal: money.Cents(2500), Quantity: 2}}, 2500, "USD")
	if cart.Items[0].UnitPriceMinor != 1250 || cart.Items[0].LineTotalMinor != 2500 {
		t.Fatalf("minor units = %+v", cart.Items[0])
	}
}
