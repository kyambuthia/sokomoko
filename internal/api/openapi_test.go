package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
)

type openAPIDocument struct {
	OpenAPI    string                    `json:"openapi"`
	Info       map[string]any            `json:"info"`
	Servers    []map[string]any          `json:"servers"`
	Paths      map[string]map[string]any `json:"paths"`
	Components struct {
		SecuritySchemes map[string]any            `json:"securitySchemes"`
		Schemas         map[string]map[string]any `json:"schemas"`
		Parameters      map[string]map[string]any `json:"parameters"`
		Responses       map[string]map[string]any `json:"responses"`
	} `json:"components"`
}

func loadOpenAPIDocument(t *testing.T) (openAPIDocument, map[string]any) {
	t.Helper()

	mux := http.NewServeMux()
	Register(app.New(app.Dependencies{Auth: &stubAuthService{}}), mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, apiPrefix+"/openapi.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s/openapi.json status = %d, want 200", apiPrefix, rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}

	var doc openAPIDocument
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid OpenAPI JSON: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("invalid raw OpenAPI JSON: %v", err)
	}
	return doc, raw
}

func openAPIOperation(t *testing.T, doc openAPIDocument, path, method string) map[string]any {
	t.Helper()

	methods, ok := doc.Paths[path]
	if !ok {
		t.Fatalf("missing path %s", path)
	}
	op, ok := methods[method].(map[string]any)
	if !ok {
		t.Fatalf("missing %s %s operation", strings.ToUpper(method), path)
	}
	return op
}

func openAPIResponse(t *testing.T, op map[string]any, status string) map[string]any {
	t.Helper()

	responses, ok := op["responses"].(map[string]any)
	if !ok {
		t.Fatalf("responses = %T, want object", op["responses"])
	}
	resp, ok := responses[status].(map[string]any)
	if !ok {
		t.Fatalf("missing %s response in %+v", status, responses)
	}
	return resp
}

func openAPIJSONSchema(t *testing.T, op map[string]any, status string) map[string]any {
	t.Helper()

	resp := openAPIResponse(t, op, status)
	content, ok := resp["content"].(map[string]any)
	if !ok {
		t.Fatalf("%s response has no content object: %+v", status, resp)
	}
	media, ok := content["application/json"].(map[string]any)
	if !ok {
		t.Fatalf("%s response has no application/json content: %+v", status, content)
	}
	schema, ok := media["schema"].(map[string]any)
	if !ok {
		t.Fatalf("%s response has no schema: %+v", status, media)
	}
	return schema
}

func openAPIDataSchema(t *testing.T, op map[string]any, status string) map[string]any {
	t.Helper()

	schema := openAPIJSONSchema(t, op, status)
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema has no properties: %+v", schema)
	}
	data, ok := properties["data"].(map[string]any)
	if !ok {
		t.Fatalf("schema has no data envelope: %+v", schema)
	}
	return data
}

func openAPIParameters(t *testing.T, doc openAPIDocument, op map[string]any) map[string]map[string]any {
	t.Helper()

	params := make(map[string]map[string]any)
	raw, ok := op["parameters"].([]any)
	if !ok {
		return params
	}
	for _, item := range raw {
		param, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("parameter = %T, want object", item)
		}
		if ref, ok := param["$ref"].(string); ok {
			resolved, ok := doc.Components.Parameters[refName(ref)]
			if !ok {
				t.Fatalf("unresolved parameter ref %s", ref)
			}
			param = resolved
		}
		name, ok := param["name"].(string)
		if !ok || name == "" {
			t.Fatalf("parameter has no name: %+v", param)
		}
		params[name] = param
	}
	return params
}

func requireParameter(t *testing.T, params map[string]map[string]any, name, in string, required bool) {
	t.Helper()

	param, ok := params[name]
	if !ok {
		t.Fatalf("missing parameter %q; got %v", name, parameterNames(params))
	}
	if param["in"] != in {
		t.Fatalf("parameter %q in = %v, want %s", name, param["in"], in)
	}
	if param["required"] != required {
		t.Fatalf("parameter %q required = %v, want %v", name, param["required"], required)
	}
}

func parameterNames(params map[string]map[string]any) []string {
	names := make([]string, 0, len(params))
	for name := range params {
		names = append(names, name)
	}
	return names
}

func requireSchemaProperty(t *testing.T, doc openAPIDocument, schemaName, property string) map[string]any {
	t.Helper()

	schema, ok := doc.Components.Schemas[schemaName]
	if !ok {
		t.Fatalf("missing components.schemas.%s", schemaName)
	}
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("%s has no properties: %+v", schemaName, schema)
	}
	prop, ok := properties[property].(map[string]any)
	if !ok {
		t.Fatalf("%s has no %s property: %+v", schemaName, property, properties)
	}
	return prop
}

func number(t *testing.T, value any) float64 {
	t.Helper()

	n, ok := value.(float64)
	if !ok {
		t.Fatalf("number = %T, want float64", value)
	}
	return n
}

func refName(raw any) string {
	ref, _ := raw.(string)
	return ref[strings.LastIndex(ref, "/")+1:]
}

func validateOpenAPIRefs(t *testing.T, root map[string]any) {
	t.Helper()

	var walk func(any)
	walk = func(value any) {
		switch node := value.(type) {
		case map[string]any:
			if rawRef, ok := node["$ref"]; ok {
				ref, ok := rawRef.(string)
				if !ok || !strings.HasPrefix(ref, "#/") {
					t.Fatalf("invalid local $ref %v", rawRef)
				}
				var current any = root
				for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
					next, ok := current.(map[string]any)
					if !ok {
						t.Fatalf("$ref %s traverses a non-object at %q", ref, part)
					}
					current, ok = next[part]
					if !ok {
						t.Fatalf("unresolved $ref %s at %q", ref, part)
					}
				}
			}
			for _, child := range node {
				walk(child)
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}
	walk(root)
}

func assertJSONRequestBody(t *testing.T, op map[string]any) {
	t.Helper()

	body, ok := op["requestBody"].(map[string]any)
	if !ok {
		t.Fatalf("missing requestBody")
	}
	content, ok := body["content"].(map[string]any)
	if !ok {
		t.Fatalf("requestBody content = %T, want object", body["content"])
	}
	media, ok := content["application/json"].(map[string]any)
	if !ok {
		t.Fatalf("requestBody has no application/json content: %+v", content)
	}
	if _, ok := media["schema"].(map[string]any); !ok {
		t.Fatalf("requestBody has no schema: %+v", media)
	}
}

func TestOpenAPIEndpoint(t *testing.T) {
	doc, raw := loadOpenAPIDocument(t)

	if matched, _ := regexp.MatchString(`^3\.[0-9]+\.[0-9]+$`, doc.OpenAPI); !matched {
		t.Fatalf("openapi = %q, want an OpenAPI 3.x version", doc.OpenAPI)
	}
	if doc.Info["title"] == "" || doc.Info["version"] == "" {
		t.Fatalf("info = %+v, want title and version", doc.Info)
	}
	if len(doc.Paths) == 0 {
		t.Fatal("expected paths in openapi.json")
	}
	if len(doc.Servers) == 0 {
		t.Fatal("expected servers in openapi.json")
	}
	if doc.Components.SecuritySchemes["sessionCookie"] == nil || doc.Components.SecuritySchemes["csrfToken"] == nil || doc.Components.SecuritySchemes["bearerAuth"] == nil {
		t.Fatalf("expected sessionCookie, csrfToken, and bearerAuth securitySchemes, got %+v", doc.Components.SecuritySchemes)
	}
	validateOpenAPIRefs(t, raw)

	httpStatus := regexp.MustCompile(`^[1-5][0-9][0-9]$`)
	pathVariable := regexp.MustCompile(`\{([^}]+)\}`)
	allowedMethods := map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true, "head": true, "options": true}
	for path, methods := range doc.Paths {
		if !strings.HasPrefix(path, "/") {
			t.Fatalf("path %q must start with /", path)
		}
		for method, rawOp := range methods {
			method = strings.ToLower(method)
			if !allowedMethods[method] {
				t.Fatalf("%s %s uses unsupported HTTP method", method, path)
			}
			op, ok := rawOp.(map[string]any)
			if !ok {
				t.Fatalf("%s %s operation is not an object", method, path)
			}
			responses, ok := op["responses"].(map[string]any)
			if !ok || len(responses) == 0 {
				t.Fatalf("%s %s has no responses", method, path)
			}
			hasSuccess, hasBadRequest, hasMethodNotAllowed := false, false, false
			for status, rawResp := range responses {
				if status != "default" && !httpStatus.MatchString(status) {
					t.Fatalf("%s %s has invalid status key %q", method, path, status)
				}
				if strings.HasPrefix(status, "2") {
					hasSuccess = true
				}
				hasBadRequest = hasBadRequest || status == "400"
				hasMethodNotAllowed = hasMethodNotAllowed || status == "405"
				resp, ok := rawResp.(map[string]any)
				if !ok {
					t.Fatalf("%s %s response %s is not an object", method, path, status)
				}
				if _, hasRef := resp["$ref"]; !hasRef && resp["description"] == nil {
					t.Fatalf("%s %s response %s has neither $ref nor description", method, path, status)
				}
			}
			if !hasSuccess || !hasBadRequest || !hasMethodNotAllowed {
				t.Fatalf("%s %s responses must include a 2xx, 400, and 405: %+v", method, path, responses)
			}
			params := openAPIParameters(t, doc, op)
			for _, match := range pathVariable.FindAllStringSubmatch(path, -1) {
				param, ok := params[match[1]]
				if !ok || param["in"] != "path" || param["required"] != true {
					t.Fatalf("%s %s path variable %q is not documented as a required path parameter", method, path, match[1])
				}
			}
		}
	}
	t.Log("openapi 3.x document and local references are valid")

	for _, key := range []string{
		"Error", "SignUpRequest", "LoginRequest", "APITokenCreateRequest", "EmailVerificationRequest",
		"EmailVerificationConfirmRequest", "TOTPConfirmRequest", "TOTPDisableRequest", "TOTPRecoveryCodesRequest",
		"CartItemAddRequest", "CartItemUpdateRequest", "PlaceOrderRequest", "ServiceListing", "ServiceBookingRequest",
		"ServiceResourceInput", "ServiceResourcePatch", "PartnerProductCreateRequest", "PartnerProductPatchRequest",
		"PartnerProductImage", "PartnerProductImageOrderRequest", "ChatTarget", "ChatContact", "ChatConversation",
		"ChatStartRequest", "MessageSendRequest", "MessageActionRequest", "EncryptedChatRequest",
		"PaymentStatus", "SalesReport", "TrafficBreakdown", "ProfileUpdateRequest",
		"PasswordChangeRequest", "CheckoutUpdateRequest", "PartnerOrderUpdateRequest", "PartnerSettingsRequest",
		"ServiceListingInput", "ServiceBookingActionRequest", "AdminOrderUpdateRequest", "AdminCategoryRequest",
		"AdminPartnerRequest", "AdminPartnerAccountRequest", "CourierAssignmentRequest", "CourierUpdateRequest",
	} {
		if doc.Components.Schemas[key] == nil {
			t.Fatalf("expected components.schemas.%s", key)
		}
	}
	for _, key := range []string{
		"SlugParam", "IdParam", "ResourceIDParam", "ImageIDParam", "ResourceIDQueryParam", "ServiceBookingIDQueryParam",
		"TokenParam", "PageParam", "LimitParam", "ServiceQueryParam", "ServiceCategoryQueryParam",
		"ServiceAreaQueryParam", "ServiceDeliveryModeQueryParam", "ServicePartnerIDQueryParam",
		"ServiceHasHoursQueryParam", "ServiceLatQueryParam", "ServiceLngQueryParam", "ServiceRadiusKMQueryParam",
		"DateQueryParam", "VersionQueryParam", "CheckoutTokenQueryParam", "IdempotencyKeyHeader",
		"MessageBeforeQueryParam", "MessageAfterQueryParam", "PartnerOrderStatusQueryParam",
		"ServiceStateQueryParam", "TeamQueryParam", "TeamStatusQueryParam", "CourierViewQueryParam", "ReportIDParam",
	} {
		if doc.Components.Parameters[key] == nil {
			t.Fatalf("missing parameter %s", key)
		}
	}
	for _, key := range []string{"BadRequest", "Unauthorized", "Forbidden", "NotFound", "MethodNotAllowed", "UnsupportedMediaType"} {
		if doc.Components.Responses[key] == nil {
			t.Fatalf("missing response %s", key)
		}
	}

	t.Run("response envelopes use writeData", func(t *testing.T) {
		me := openAPIDataSchema(t, openAPIOperation(t, doc, "/api/v1/me", "get"), "200")
		if me["type"] != "object" || me["properties"] == nil {
			t.Fatalf("GET /me data schema = %+v, want profile object", me)
		}
		profileUpdate := openAPIDataSchema(t, openAPIOperation(t, doc, "/api/v1/me", "patch"), "200")
		updateProps, ok := profileUpdate["properties"].(map[string]any)
		if !ok || updateProps["id"] == nil || updateProps["username"] == nil || updateProps["email"] == nil || updateProps["role"] == nil {
			t.Fatalf("PATCH /me data schema = %+v, want id, username, email, role", profileUpdate)
		}
		if profileUpdate["$ref"] == "#/components/schemas/ServiceListing" {
			t.Fatal("PATCH /me must not return a ServiceListing")
		}

		team := openAPIDataSchema(t, openAPIOperation(t, doc, "/api/v1/admin/team", "get"), "200")
		teamProps, ok := team["properties"].(map[string]any)
		if !ok {
			t.Fatalf("GET /admin/team data schema = %+v", team)
		}
		teamItems, ok := teamProps["items"].(map[string]any)
		if !ok {
			t.Fatalf("GET /admin/team data.items schema = %+v", teamProps["items"])
		}
		teamMemberSchema, ok := teamItems["items"].(map[string]any)
		if !ok {
			t.Fatalf("GET /admin/team item schema = %+v", teamItems["items"])
		}
		teamMemberProps, ok := teamMemberSchema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("GET /admin/team item properties = %+v", teamMemberSchema["properties"])
		}
		active, ok := teamMemberProps["active"].(map[string]any)
		if !ok || active["type"] != "boolean" {
			t.Fatalf("GET /admin/team item active = %+v, want boolean", teamMemberProps["active"])
		}

		logout := openAPIDataSchema(t, openAPIOperation(t, doc, "/api/v1/auth/logout", "post"), "200")
		logoutProps, ok := logout["properties"].(map[string]any)
		if !ok {
			t.Fatalf("logout data schema = %+v", logout)
		}
		loggedOut, ok := logoutProps["logged_out"].(map[string]any)
		if !ok || loggedOut["type"] != "boolean" || loggedOut["const"] != true {
			t.Fatalf("logout data.logged_out = %+v, want boolean const true", logoutProps["logged_out"])
		}

		discount := openAPIDataSchema(t, openAPIOperation(t, doc, "/api/v1/admin/discounts", "post"), "201")
		if refName(discount["$ref"]) != "DiscountCode" {
			t.Fatalf("POST /admin/discounts data = %+v, want DiscountCode", discount)
		}

		report := openAPIDataSchema(t, openAPIOperation(t, doc, "/api/v1/admin/reports", "get"), "200")
		if refName(report["$ref"]) != "SalesReport" {
			t.Fatalf("GET /admin/reports data = %+v, want SalesReport", report)
		}
		cancelled := requireSchemaProperty(t, doc, "SalesReport", "cancelled_count")
		if cancelled["type"] != "integer" {
			t.Fatalf("SalesReport.cancelled_count = %+v, want integer", cancelled)
		}
	})

	t.Run("payment path", func(t *testing.T) {
		op := openAPIOperation(t, doc, "/api/v1/account/orders/{id}/payment", "get")
		payment := openAPIDataSchema(t, op, "200")
		if refName(payment["$ref"]) != "PaymentStatus" {
			t.Fatalf("GET /account/orders/{id}/payment data = %+v, want PaymentStatus", payment)
		}
		openAPIResponse(t, op, "404")
		params := openAPIParameters(t, doc, op)
		requireParameter(t, params, "id", "path", true)
	})

	t.Run("status codes match handlers", func(t *testing.T) {
		for _, tc := range []struct {
			path   string
			method string
			status string
		}{
			{"/api/v1/checkout", "post", "201"},
			{"/api/v1/checkout/{token}/place-order", "post", "201"},
			{"/api/v1/partner/products", "post", "201"},
			{"/api/v1/partner/services", "post", "201"},
			{"/api/v1/services/{slug}/bookings", "post", "201"},
			{"/api/v1/me/tokens", "post", "201"},
			{"/api/v1/messages/{id}/send", "post", "201"},
			{"/api/v1/admin/categories", "post", "201"},
			{"/api/v1/admin/partners", "post", "201"},
			{"/api/v1/admin/partners/accounts", "post", "201"},
			{"/api/v1/account/service-bookings/{id}/cancel", "post", "204"},
			{"/api/v1/partner/service-bookings/{id}/status", "post", "204"},
		} {
			openAPIResponse(t, openAPIOperation(t, doc, tc.path, tc.method), tc.status)
		}

		for _, tc := range []struct {
			path   string
			method string
		}{
			{"/api/v1/partner/orders/{id}", "patch"},
			{"/api/v1/messages", "post"},
			{"/api/v1/messages/{id}/send", "post"},
			{"/api/v1/partner/services/{id}/resources", "post"},
			{"/api/v1/partner/services/{id}/resources/{resourceID}", "patch"},
			{"/api/v1/admin/team/{id}", "delete"},
		} {
			openAPIResponse(t, openAPIOperation(t, doc, tc.path, tc.method), "409")
		}

		reports := openAPIOperation(t, doc, "/api/v1/admin/message-reports/{id}/resolve", "post")
		openAPIResponse(t, reports, "404")
		params := openAPIParameters(t, doc, reports)
		reportID := params["id"]
		if reportID == nil || reportID["in"] != "path" || reportID["required"] != true {
			t.Fatalf("message report id param = %+v", reportID)
		}
		idSchema, ok := reportID["schema"].(map[string]any)
		if !ok {
			t.Fatalf("message report id schema = %T, want object", reportID["schema"])
		}
		if _, hasMinimum := idSchema["minimum"]; hasMinimum {
			t.Fatalf("message report id schema must allow signed negative integers: %+v", idSchema)
		}
		if desc, _ := reportID["description"].(string); !strings.Contains(strings.ToLower(desc), "negative") {
			t.Fatalf("message report id description = %q, want signed negative integer documentation", desc)
		}
	})

	t.Run("query and header parameters", func(t *testing.T) {
		for _, path := range []string{"/api/v1/services", "/api/v1/catalog/services"} {
			params := openAPIParameters(t, doc, openAPIOperation(t, doc, path, "get"))
			for _, name := range []string{"q", "category", "area", "delivery_mode", "partner_id", "has_hours", "lat", "lng", "radius_km"} {
				requireParameter(t, params, name, "query", false)
			}
		}

		for _, path := range []string{"/api/v1/services/{slug}/availability", "/api/v1/catalog/services/{slug}/availability"} {
			params := openAPIParameters(t, doc, openAPIOperation(t, doc, path, "get"))
			requireParameter(t, params, "date", "query", true)
		}

		params := openAPIParameters(t, doc, openAPIOperation(t, doc, "/api/v1/account/service-bookings/{id}/cancel", "post"))
		requireParameter(t, params, "version", "query", true)

		params = openAPIParameters(t, doc, openAPIOperation(t, doc, "/api/v1/checkout", "get"))
		requireParameter(t, params, "token", "query", true)

		params = openAPIParameters(t, doc, openAPIOperation(t, doc, "/api/v1/checkout/{token}/place-order", "post"))
		requireParameter(t, params, "Idempotency-Key", "header", false)

		params = openAPIParameters(t, doc, openAPIOperation(t, doc, "/api/v1/messages/{id}", "get"))
		requireParameter(t, params, "before", "query", false)
		requireParameter(t, params, "after", "query", false)

		params = openAPIParameters(t, doc, openAPIOperation(t, doc, "/api/v1/partner/orders", "get"))
		requireParameter(t, params, "status", "query", false)

		params = openAPIParameters(t, doc, openAPIOperation(t, doc, "/api/v1/partner/services", "get"))
		requireParameter(t, params, "state", "query", false)

		params = openAPIParameters(t, doc, openAPIOperation(t, doc, "/api/v1/admin/team", "get"))
		requireParameter(t, params, "q", "query", false)
		requireParameter(t, params, "status", "query", false)
		statusSchema, ok := params["status"]["schema"].(map[string]any)
		if !ok {
			t.Fatalf("team status schema = %T, want object", params["status"]["schema"])
		}
		statusEnum, ok := statusSchema["enum"].([]any)
		if !ok || len(statusEnum) != 2 || statusEnum[0] != "active" || statusEnum[1] != "deactivated" {
			t.Fatalf("team status enum = %+v, want [active deactivated]", statusSchema["enum"])
		}

		params = openAPIParameters(t, doc, openAPIOperation(t, doc, "/api/v1/courier/deliveries", "get"))
		requireParameter(t, params, "view", "query", false)
	})

	t.Run("schema constraints", func(t *testing.T) {
		signUpPassword := requireSchemaProperty(t, doc, "SignUpRequest", "password")
		if number(t, signUpPassword["minLength"]) != 10 {
			t.Fatalf("SignUpRequest.password.minLength = %v, want 10", signUpPassword["minLength"])
		}

		clientType := requireSchemaProperty(t, doc, "APITokenCreateRequest", "client_type")
		enum, ok := clientType["enum"].([]any)
		if !ok {
			t.Fatalf("APITokenCreateRequest.client_type.enum = %T", clientType["enum"])
		}
		hasCLI := false
		for _, value := range enum {
			hasCLI = hasCLI || value == "cli"
		}
		if !hasCLI {
			t.Fatalf("APITokenCreateRequest.client_type.enum = %+v, want cli", enum)
		}
		expiry := requireSchemaProperty(t, doc, "APITokenCreateRequest", "expires_in_days")
		if number(t, expiry["maximum"]) != 3650 {
			t.Fatalf("APITokenCreateRequest.expires_in_days.maximum = %v, want 3650", expiry["maximum"])
		}

		listingVersion := requireSchemaProperty(t, doc, "ServiceBookingRequest", "listing_version")
		if number(t, listingVersion["minimum"]) != 1 {
			t.Fatalf("ServiceBookingRequest.listing_version.minimum = %v, want 1", listingVersion["minimum"])
		}
		idempotencyKey := requireSchemaProperty(t, doc, "ServiceBookingRequest", "idempotency_key")
		if number(t, idempotencyKey["minLength"]) != 16 || number(t, idempotencyKey["maxLength"]) != 128 {
			t.Fatalf("ServiceBookingRequest.idempotency_key lengths = %v..%v, want 16..128", idempotencyKey["minLength"], idempotencyKey["maxLength"])
		}
	})

	t.Run("write endpoints document JSON request bodies", func(t *testing.T) {
		for _, tc := range []struct {
			path   string
			method string
		}{
			{"/api/v1/me", "patch"},
			{"/api/v1/me/password", "patch"},
			{"/api/v1/checkout/{token}", "patch"},
			{"/api/v1/partner/orders/{id}", "patch"},
			{"/api/v1/partner/settings", "patch"},
			{"/api/v1/partner/services", "post"},
			{"/api/v1/partner/services/{id}", "patch"},
			{"/api/v1/partner/service-bookings/{id}/status", "post"},
			{"/api/v1/admin/orders/{id}", "patch"},
			{"/api/v1/admin/categories", "post"},
			{"/api/v1/admin/categories/{id}", "patch"},
			{"/api/v1/admin/partners", "post"},
			{"/api/v1/admin/partners/{id}", "patch"},
			{"/api/v1/messages/{id}/send", "post"},
			{"/api/v1/messages/{id}/action", "post"},
			{"/api/v1/encrypted-chat", "post"},
			{"/api/v1/admin/deliveries/assign", "post"},
			{"/api/v1/courier/deliveries/{id}", "patch"},
		} {
			assertJSONRequestBody(t, openAPIOperation(t, doc, tc.path, tc.method))
		}
	})

	t.Run("service image", func(t *testing.T) {
		op := openAPIOperation(t, doc, "/api/v1/services/{slug}/image", "get")
		openAPIResponse(t, op, "200")
		openAPIResponse(t, op, "404")
	})

	for _, tc := range []struct {
		path   string
		method string
	}{
		{"/api/v1/partner/products/{id}/images", "get"},
		{"/api/v1/partner/products/{id}/images/order", "put"},
		{"/api/v1/partner/products/{id}/images/{imageID}", "delete"},
	} {
		op := openAPIOperation(t, doc, tc.path, tc.method)
		openAPIResponse(t, op, "200")
		openAPIResponse(t, op, "404")
	}

	serviceListing := doc.Components.Schemas["ServiceListing"]
	properties, ok := serviceListing["properties"].(map[string]any)
	if !ok || properties["has_image"] == nil || properties["image_url"] == nil {
		t.Fatalf("ServiceListing properties = %+v; want has_image and image_url", serviceListing["properties"])
	}
	for _, key := range []string{"PartnerProductCreateRequest", "PartnerProductPatchRequest"} {
		requireSchemaProperty(t, doc, key, "partner_id")
	}
}

func TestOpenAPIHasUniqueParameterNames(t *testing.T) {
	doc, _ := loadOpenAPIDocument(t)
	for path, methods := range doc.Paths {
		for method, rawOp := range methods {
			op := rawOp.(map[string]any)
			raw, _ := op["parameters"].([]any)
			seen := make(map[string]bool)
			for _, item := range raw {
				param := item.(map[string]any)
				if ref, ok := param["$ref"].(string); ok {
					param = doc.Components.Parameters[refName(ref)]
				}
				key := fmt.Sprint(param["in"], ":", param["name"])
				if seen[key] {
					t.Fatalf("%s %s declares duplicate parameter %s", method, path, key)
				}
				seen[key] = true
			}
		}
	}
}
