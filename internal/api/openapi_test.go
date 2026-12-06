package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
)

func TestOpenAPIEndpoint(t *testing.T) {
	mux := http.NewServeMux()
	Register(app.New(app.Dependencies{Auth: &stubAuthService{}}), mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/openapi.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d, want 200", rec.Code)
	}
	var doc struct {
		OpenAPI    string                    `json:"openapi"`
		Servers    []map[string]any          `json:"servers"`
		Paths      map[string]map[string]any `json:"paths"`
		Components struct {
			SecuritySchemes map[string]any `json:"securitySchemes"`
			Schemas         map[string]any `json:"schemas"`
			Parameters      map[string]any `json:"parameters"`
			Responses       map[string]any `json:"responses"`
		} `json:"components"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if doc.OpenAPI != "3.1.0" || doc.Paths["/api/v1/auth/login"] == nil || doc.Paths["/api/v1/catalog/categories"] == nil || doc.Paths["/api/v1/catalog/stores"] == nil {
		t.Fatalf("unexpected openapi doc: %+v", doc.OpenAPI)
	}
	if len(doc.Servers) == 0 {
		t.Fatal("expected servers in openapi.json")
	}
	if doc.Components.SecuritySchemes["sessionCookie"] == nil || doc.Components.SecuritySchemes["csrfToken"] == nil {
		t.Fatalf("expected sessionCookie and csrfToken securitySchemes, got %+v", doc.Components.SecuritySchemes)
	}
	for _, key := range []string{"Error", "SignUpRequest", "LoginRequest", "APITokenCreateRequest", "EmailVerificationRequest", "EmailVerificationConfirmRequest", "TOTPConfirmRequest", "TOTPDisableRequest", "TOTPRecoveryCodesRequest", "CartItemAddRequest", "CartItemUpdateRequest", "PlaceOrderRequest", "ServiceListing", "ServiceBookingRequest", "ServiceResourceInput", "ServiceResourcePatch", "PartnerProductCreateRequest", "PartnerProductPatchRequest", "PartnerProductImage", "PartnerProductImageOrderRequest", "ChatTarget", "ChatContact", "ChatConversation", "ChatStartRequest"} {
		if doc.Components.Schemas[key] == nil {
			t.Fatalf("expected components.schemas.%s", key)
		}
	}
	serviceListing, ok := doc.Components.Schemas["ServiceListing"].(map[string]any)
	if !ok {
		t.Fatalf("ServiceListing schema = %T; want object", doc.Components.Schemas["ServiceListing"])
	}
	properties, ok := serviceListing["properties"].(map[string]any)
	if !ok || properties["has_image"] == nil || properties["image_url"] == nil {
		t.Fatalf("ServiceListing properties = %+v; want has_image and image_url", serviceListing["properties"])
	}
	for _, key := range []string{"PartnerProductCreateRequest", "PartnerProductPatchRequest"} {
		schema, ok := doc.Components.Schemas[key].(map[string]any)
		if !ok {
			t.Fatalf("%s schema = %T; want object", key, doc.Components.Schemas[key])
		}
		properties, ok := schema["properties"].(map[string]any)
		if !ok || properties["partner_id"] == nil {
			t.Fatalf("%s properties = %+v; want partner_id", key, schema["properties"])
		}
	}
	if doc.Paths["/api/v1/services"] == nil || doc.Paths["/api/v1/services/{slug}/image"] == nil {
		t.Fatalf("expected GET /api/v1/services and GET /api/v1/services/{slug}/image paths")
	}
	imageOp, ok := doc.Paths["/api/v1/services/{slug}/image"]["get"].(map[string]any)
	if !ok {
		t.Fatal("expected GET /api/v1/services/{slug}/image operation")
	}
	imageResponses, ok := imageOp["responses"].(map[string]any)
	if !ok || imageResponses["200"] == nil || imageResponses["404"] == nil {
		t.Fatalf("service image responses = %+v; want 200 and 404", imageOp["responses"])
	}
	for _, tc := range []struct {
		path   string
		method string
	}{
		{"/api/v1/auth/signup", "post"},
		{"/api/v1/auth/login", "post"},
		{"/api/v1/me/tokens", "post"},
		{"/api/v1/me/email/verify", "post"},
		{"/api/v1/me/email/confirm", "post"},
		{"/api/v1/me/mfa/totp/confirm", "post"},
		{"/api/v1/me/mfa/totp/disable", "post"},
		{"/api/v1/me/mfa/totp/recovery-codes", "post"},
		{"/api/v1/cart/items", "post"},
		{"/api/v1/cart/items/{id}", "patch"},
		{"/api/v1/checkout/{token}/place-order", "post"},
		{"/api/v1/services/{slug}/bookings", "post"},
		{"/api/v1/partner/services/{id}/resources", "post"},
		{"/api/v1/partner/services/{id}/resources/{resourceID}", "patch"},
		{"/api/v1/partner/products", "post"},
		{"/api/v1/partner/products/{id}", "patch"},
		{"/api/v1/partner/products/{id}/images/order", "put"},
	} {
		op := doc.Paths[tc.path][tc.method].(map[string]any)
		if op["requestBody"] == nil {
			t.Fatalf("%s %s missing requestBody", tc.method, tc.path)
		}
	}
	for _, path := range []string{"/api/v1/me/mfa/totp/disable", "/api/v1/me/mfa/totp/recovery-codes"} {
		op := doc.Paths[path]["post"].(map[string]any)
		responses := op["responses"].(map[string]any)
		if responses["401"] == nil {
			t.Fatalf("POST %s missing 401 invalid_password response", path)
		}
	}
	recoveryResponses := doc.Paths["/api/v1/me/mfa/totp/recovery-codes"]["post"].(map[string]any)["responses"].(map[string]any)
	if recoveryResponses["409"] == nil {
		t.Fatal("POST /api/v1/me/mfa/totp/recovery-codes missing 409 response")
	}
	for _, key := range []string{"SlugParam", "IdParam", "ResourceIDParam", "ImageIDParam", "ResourceIDQueryParam", "ServiceBookingIDQueryParam", "TokenParam", "PageParam", "LimitParam"} {
		if doc.Components.Parameters[key] == nil {
			t.Fatalf("missing parameter %s", key)
		}
	}
	for _, tc := range []struct {
		path   string
		method string
	}{
		{"/api/v1/partner/products/{id}/images", "get"},
		{"/api/v1/partner/products/{id}/images/order", "put"},
		{"/api/v1/partner/products/{id}/images/{imageID}", "delete"},
	} {
		op, ok := doc.Paths[tc.path][tc.method].(map[string]any)
		if !ok {
			t.Fatalf("missing %s %s operation", tc.method, tc.path)
		}
		responses, ok := op["responses"].(map[string]any)
		if !ok || responses["200"] == nil || responses["404"] == nil {
			t.Fatalf("%s %s responses = %+v; want 200 and 404", tc.method, tc.path, op["responses"])
		}
	}
	for _, key := range []string{"BadRequest", "Unauthorized", "Forbidden", "NotFound", "MethodNotAllowed", "UnsupportedMediaType"} {
		if doc.Components.Responses[key] == nil {
			t.Fatalf("missing response %s", key)
		}
	}
	for path, methods := range doc.Paths {
		for method, rawOp := range methods {
			op, ok := rawOp.(map[string]any)
			if !ok {
				t.Fatalf("%s %s is not an object", method, path)
			}
			resps, ok := op["responses"].(map[string]any)
			if !ok || (resps["200"] == nil && resps["201"] == nil) || resps["400"] == nil || resps["405"] == nil {
				t.Fatalf("%s %s missing standard 200/201, 400, 405 responses: %+v", method, path, op["responses"])
			}
		}
	}
}
