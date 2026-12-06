# HTTP surface

All routes are registered in `internal/routes/register.go` (HTML) and
`internal/api/handler.go` (JSON). Every host also serves:

| Path | Purpose |
| --- | --- |
| `GET/HEAD /healthz` | Process liveness. Always `200 ok`. |
| `GET/HEAD /readyz` | Database ping with a 2 s deadline. `503` while draining or when the database is unreachable. |
| `GET/HEAD /metrics` | Prometheus HTTP and Go runtime metrics; Bearer token required when enabled, otherwise `404`. |
| `GET/HEAD /favicon.ico` | Redirects (`302`) to the bundled SVG icon under `/static/`. |
| `/static/...` | Embedded assets. In development, files under `internal/ui/static/` on disk take precedence. |

Workspace pages link to other hosts through the `/storefront`, `/catalog`, and
`/courier` redirect routes listed below. The target is derived from the current
host by removing an existing `admin.`, `partner.`, or `courier.` prefix and
adding the requested prefix (`routes/hosts.go`).

Access column legend: **public** (no session needed), **signed in** (any
session, otherwise redirect to `/login?next=...`), or a list of roles.

## Storefront host

| Path | Methods | Access | Handler | Notes |
| --- | --- | --- | --- | --- |
| `/` | GET | public | `Root` | Home page and catalog |
| `/products/<slug>` | GET | public | `ProductDetail` | 404 for unknown slugs |
| `/sitemap.xml` | GET, HEAD | public | `Sitemap` | XML sitemap of public storefront pages, products, and services; cached 5 min |
| `/robots.txt` | GET, HEAD | public | `RobotsTxt` | Crawler directives and sitemap link; cached 5 min |
| `/llms.txt` | GET, HEAD | public | `LLMsTxt` | Concise machine-readable guide for AI agents and API clients; cached 5 min |
| `/media/product-images/<id>` | GET, HEAD | public | `ProductImage` | Uploaded image bytes; 404 if the product or partner is inactive |
| `/media/product-videos/<id>` | GET, HEAD | public | `ProductVideo` | Uploaded MP4/WebM video with byte-range support; 404 if the product or partner is inactive |
| `/search` | GET | public | `Search` | `q`, `category`, `min_price`/`max_price` (decimal prices), `in_stock` (`1`, `true`, `0`, `false`), `sort` (`relevance`, `price_asc`, `price_desc`, `newest`, `name`), `page`; 24 products per page |
| `/services` | GET, HEAD | public | `Services` | Literal `q`, `category`, `area`, `delivery_mode`, `partner_id`, `has_hours`, `lat`, `lng`, `radius_km`, `page`; 24 per page |
| `/services/<slug>` | GET, HEAD | public | `ServiceDetail` | Published listings of active shops; customer accounts see a request form when weekly hours are published |
| `/services/<slug>/bookings` | POST | user | `ServiceBookingRequest` | CSRF protected; sends `starts_at_local`, `listing_version`, and an idempotency key; creates a pending request, not a payment |
| `/api/categories` | GET | public | `CategoriesAPI` | JSON `{categories}` for the header category nav |
| `/login` | GET, POST | public | `auth.Login` | `user` role only; honours a safe `next` |
| `/signup` | GET, POST | public | `auth.SignUp` | Creates a `user`, then redirects to `/login?registered=1`; the login page shows a confirmation banner. It does not start a session |
| `/logout` | POST | public | `auth.Logout` | Revokes the session |
| `/password-reset/request` | GET, POST | public | `auth.PasswordResetRequest` | `user` accounts only |
| `/password-reset/confirm` | GET, POST | public | `auth.PasswordResetConfirm` | `token` query or form field |
| `/cart` | GET | signed in | `CartPage` | |
| `/cart/add` | POST | signed in | `CartAdd` | `product_id`, `quantity` |
| `/cart/update` | POST | signed in | `CartUpdate` | Quantity 0 removes the line |
| `/cart/remove` | POST | signed in | `CartRemove` | |
| `/checkout` | GET, POST | signed in | `Checkout` | See below |
| `/account` | GET | signed in | `Account` | Recent appointment requests and order history; orders are newest first, 20 per page (`?page=`) |
| `/account/orders/<id>` | GET, HEAD | signed in | `AccountOrderDetail` | One of the customer's own orders with items, totals, delivery details, and a printable receipt |
| `/account/tokens` | POST | signed in | `AccountTokenCreate` | Self-serve creation of `smk_` API tokens (raw token shown once via short-lived `HttpOnly` cookie; disabled in demo mode) |
| `/account/tokens/<id>/revoke` | POST | signed in | `AccountTokenRevoke` | Revokes an own API token (disabled in demo mode) |
| `/account/service-bookings` | GET, HEAD | user | `AccountServiceBookings` | Complete appointment history, 20 per page (`?page=`) |
| `/account/orders/<id>/cancel` | POST | signed in | `AccountOrderCancel` | Own order, while `pending`, partner status `new`, and unpaid |
| `/account/bookings/<id>/cancel` | POST | user | `AccountBookingCancel` | Cancels the user's own future requested or confirmed service appointment |
| `/account/email/verify` | POST | signed in | `AccountEmailVerify` | Creates a 24-hour verification token for the current or requested address; the raw token is emailed or shown only in development |
| `/account/email/confirm` | GET, HEAD | signed in | `AccountEmailConfirm` | Renders a prefilled token form without consuming the token |
| `/account/email/confirm` | POST | signed in | `AccountEmailConfirm` | CSRF protected; consumes `token` for the signed-in account and verifies the address |
| `/account/mfa/setup` | POST | signed in | `AccountMFASetup` | Starts TOTP enrolment and shows the pending secret and provisioning URI |
| `/account/mfa/confirm` | POST | signed in | `AccountMFAConfirm` | Confirms `code`, enables TOTP, and shows recovery codes once |
| `/account/mfa/disable` | POST | signed in | `AccountMFADisable` | Requires `current_password`; auth-abuse throttled and returns `429` after repeated failures |
| `/account/mfa/recovery-codes` | POST | signed in | `AccountMFARecoveryCodes` | Requires `current_password`; auth-abuse throttled and returns `429` after repeated failures |
| `/account/password` | GET, POST | signed in | `auth.PasswordChange` | Needs the current password; revokes every session and issues a new one |
| `/account/saved/<id>` | POST | signed in | `AccountSavedProduct` | Save a public product to the customer's wishlist (CSRF protected; disabled in demo mode) |
| `/account/saved/<id>/remove` | POST | signed in | `AccountSavedProductRemove` | Remove a product from the customer's wishlist (CSRF protected; disabled in demo mode) |
| `/payments/order/<id>` | GET, POST | signed in | `PaymentPage` | Pay or retry an online payment for an own order |
| `/payments/return` | GET | signed in | `PaymentReturn` | Where Paystack sends the customer back |
| `/payments/webhooks/<provider>` | POST | provider (signed) | `PaymentWebhook` | Paystack events, HMAC-SHA512 |
| `/payments/callback/<provider>/<token>` | POST | provider (token) | `PaymentCallback` | M-Pesa STK results |

Authenticated messaging routes on the storefront, partner and courier hosts,
their JSON counterparts, and the admin report queue are documented in
[Messaging HTTP contracts](messaging.md#http-contracts). New encrypted device
operations use `POST /api/v1/encrypted-chat`; see
[encrypted messaging](encrypted-messaging.md) for its signed envelope and
authorization contract. Appointment-specific conversations use
`service_booking_id`: JSON clients can resolve one with
`GET /api/v1/messages/contacts?service_booking_id=<id>`, include the field in a
`POST /api/v1/messages` target or encrypted `start` payload, and read it back
on conversation responses. Plaintext send endpoints reject new sends.

`/api/categories` is the one unversioned JSON route left. New client code
should use `/api/v1`.

Cart actions redirect back with a flash message. When the request has
`Accept: application/json` they return the updated cart as JSON instead. The
JavaScript storefront serializes cart reads and writes within the current page,
including badge initialization, and announces each successful snapshot before
starting the next request. Failed requests release the queue. Pending line
removal blocks later quantity autosubmits; detached quantity controls cancel
their pending timer. Cart quantity is required: clearing it is an unfinished
edit and does not autosubmit a removal. Only nonempty values satisfying the
input constraints autosubmit; an explicit zero still removes the line. This
does not coordinate separate browser tabs.

Customer order progress refreshes every 30 seconds while the page is visible.
Only one request per widget is in flight; responses from a previous connection
are ignored. Polling stops for cancelled orders and completed fulfillment. An
overall `delivered` order status also marks progress complete, even if partner
or delivery fields still show an earlier stage.

Payment status polling allows one request per widget and stops after five
minutes with a manual-refresh message. Pending responses from detached widgets
or a previous connection are ignored. Only `paid`, `failed`, `cancelled` and
`offline` responses trigger a reload; pending or unknown states keep the page
visible. An expired polling window never treats a late response as permission
to reload.

**Checkout flow.** `GET /checkout?checkout=<token>` resumes or creates an open
checkout: it reserves stock for the whole cart for 15 minutes and snapshots
prices. `POST /checkout` sends `delivery_address`, `payment_method`, and
`idempotency_key` (the checkout token). On success it redirects to
`/account#order-<id>` with a flash message. On failure it saves the typed
address as a draft and re-renders the form with `422`.

## Admin host

| Path | Methods | Access | Handler |
| --- | --- | --- | --- |
| `/setup` | GET, POST | setup token or loopback, only while no admin exists | `auth.AdminSetup` |
| `/login` | GET, POST | public; redirects to `/setup` until an admin exists | `auth.AdminLogin` (admin, staff) |
| `/logout` | POST | public | `auth.Logout` |
| `/password-reset/request`, `/password-reset/confirm` | GET, POST | public | admin and staff accounts |
| `/staff/signup` | GET, POST | admin | `auth.StaffSignUp` |
| `/storefront` | GET | public | Redirect to the storefront host |
| `/catalog`, `/catalog/new` | GET | public | Redirect to the partner host's `/products` and `/products/new` |
| `/` | GET | admin, staff | `AdminDashboard` |
| `/products` | GET | admin, staff | `AdminProducts` (50 per page, `?page=`) |
| `/orders` | GET, POST | admin, staff (POST needs admin) | `AdminOrders` (50 per page, `?page=`; updates keep the current page) |
| `/orders/export.csv` | GET, HEAD | admin, staff | `AdminOrdersExport` (download the current `q`, `status`, `payment`, and `delivery` filter as a formula-safe CSV, up to 5,000 orders) |
| `/reports` | GET | admin, staff | `AdminReports` (sales summary plus Traffic & Agents 24 h / 7 d rollups and active API token count) |
| `/message-reports` | GET, HEAD, POST | admin | `messageReports` (review reported message threads; POST marks one reviewed) |
| `/deliveries` | GET, POST | admin, staff | `AdminDeliveries` (50 pending orders per page; counts include non-cancelled orders; POST assigns couriers) |
| `/discounts` | GET, POST | admin | `Discounts` (list, create, and enable or disable percent and fixed discount codes) |
| `/couriers/new` | GET, POST | admin | `auth.CourierSignUp` (create a courier account with username and initial password; no email) |
| `/courier` | GET | public | Redirect to the courier host's `/login` |
| `/categories` | GET, POST | admin, staff | `AdminCategories` (list, create, rename with `action=update`, delete); `?edit=<id>` opens the edit form |
| `/team` | GET, POST | admin | `AdminTeam` (GET lists 50 accounts per page, `?q=` searches username or email; POST deactivates a user, or reactivates one with `action=reactivate`) |
| `/partners` | GET, POST | admin | `AdminPartners` (create, rename with `action=update`, suspend or reactivate, create partner logins); `?edit=<id>` opens the edit form |
| `/payments` | GET, POST | admin | `AdminPayments` (pricing, providers, refund queue: `refund`, `refund_refresh`, `refund_resolve`) |
| `/password` | GET, POST | admin, staff | `auth.PasswordChange` |
| `/audit` | GET | admin | `AdminAudit` |

## Partner host

| Path | Methods | Access | Handler |
| --- | --- | --- | --- |
| `/login` | GET, POST | public | `auth.WorkspaceLogin` (admin, staff, partner) |
| `/storefront` | GET | public | Redirect to the storefront host |
| `/logout` | POST | public | `auth.Logout` |
| `/password-reset/request`, `/password-reset/confirm` | GET, POST | public | admin, staff, partner accounts |
| `/` | GET | admin, staff, partner | `PartnerRoot`: redirects to `/setup` or `/dashboard` |
| `/setup` | GET, POST | admin, staff, partner (POST needs admin or staff) | `PartnerSetup` (store settings; read-only for partners) |
| `/dashboard` | GET | admin, staff, partner | `PartnerDashboard` |
| `/products` | GET, HEAD | admin, staff, partner | `PartnerProducts` (50 per page, `?page=`) |
| `/products/new` | GET, POST | admin, staff, partner | `PartnerProductNew` (optional JPEG/PNG image and MP4/WebM video upload) |
| `/products/<id>/edit` | GET, POST | admin, staff, partner (own products only; others get 404) | `PartnerProductEdit` (admin and staff can reassign the product's partner or set it to Marketplace; optional image/video replacement or removal of uploaded media) |
| `/media/product-images/<id>` | GET, HEAD | public | `ProductImage` | Uploaded image bytes; 404 if the product or partner is inactive |
| `/media/product-videos/<id>` | GET, HEAD | public | `ProductVideo` | Uploaded MP4/WebM video with byte-range support; 404 if the product or partner is inactive |
| `/products/<id>/delete` | POST | admin, staff, partner (own products only; others get 404) | `PartnerProductDelete` (CSRF protected; removes the product from carts and cancels affected open checkouts) |
| `/password` | GET, POST | admin, staff, partner | `auth.PasswordChange` |
| `/orders` | GET, POST | admin, staff, partner | `PartnerOrders` (20 per page, `status` filter; updates keep the current page) |
| `/service-bookings` | GET | partner | `PartnerServiceBookings` (20 per page; in-progress first, requests by response deadline, confirmed by start time, then recent history; active shop membership scope) |
| `/service-bookings/<id>/status` | POST | partner | `PartnerServiceBookingAction` (confirm, reject, cancel, start, complete or mark no-show with the current version) |

Seller-only service pages on the partner host are `GET /services`,
`GET|POST /services/new`, `GET|POST /services/<id>/edit` and
`GET|HEAD /services/<id>/preview` (private saved listing preview). Admin and staff
accounts cannot manage these offerings. POST requires CSRF, all editable fields
and a version number (`0` for creation). The edit form includes a timezone and
optional weekly hours. Validation errors preserve the entered text; a stale edit
returns 409 without overwriting the current record.

Partners control order preparation through `dispatched`. Dispatching ships the
order and starts the courier handoff. Courier accounts update delivery stages
after that point; partner forms cannot mark a courier delivery complete.

Before any admin exists, the partner login page returns `503` with a message to
finish setup on the admin host.

## Courier host

| Path | Methods | Access | Handler | Notes |
| --- | --- | --- | --- | --- |
| `/login` | GET, POST | public | `auth.CourierLogin` | Courier role only |
| `/logout` | POST | public | `auth.Logout` | Revokes the session |
| `/storefront` | GET | public | Redirect to the storefront host | |
| `/password` | GET, POST | courier | `auth.PasswordChange` | Requires the current password |
| `/` | GET, HEAD | public | Redirect to `/deliveries` | |
| `/deliveries` | GET | courier | `CourierDeliveries` | Own assignments and delivered history; optional `view=all|active|completed`; includes recipient handle and item quantities; address is hidden after completion |
| `/deliveries/<id>` | POST | courier | `CourierDeliveryUpdate` | CSRF protected; accepts `status` and a fixed `note` reason for failed attempts. Marking it delivered sets the order to `delivered` and `partner_status=completed` |

Couriers cannot request password-reset email. An admin provisions their
username and initial password, which should be shared out of band. A courier
cannot reassign an order or view another courier's jobs.

## JSON API (`/api/v1`)

Served under `/api/v1` on the storefront, admin, partner, and courier hosts.
The docs host serves the public guide only. The API accepts either the same
session cookie as the HTML pages or `Authorization: Bearer smk_...` API tokens
(`bearerAuth` in OpenAPI).

`GET /api/v1/openapi.json` returns an OpenAPI 3.1 index of every path and
method, including `requestBody` schemas for core auth, token, cart, checkout,
and booking mutations, plus `bearerAuth` security metadata. It is public and
cached for five minutes (`Cache-Control: public, max-age=300`), and is linked
from HTML pages via `<link rel="describedby" ...>` and `/llms.txt`.

### Conventions

- Success: `{"data": ...}`. Error: `{"error": {"code": "...", "message": "..."}}`.
- Request bodies are JSON, at most 1 MiB, one object, unknown fields rejected.
  Unsafe methods (`POST`, `PUT`, `PATCH`, `DELETE`) carrying a body or
  `Content-Type` header must use `application/json` (optional `charset=utf-8`)
  or receive `415 unsupported_media_type`.
- Unsafe methods need the CSRF token in `X-CSRF-Token` (the pages expose it in
  `<meta name="csrf-token">`), unless authenticated with a valid
  `Authorization: Bearer smk_...` API token.
- Unauthenticated calls get `401 authentication_required` (or `401 invalid_token`
  for an invalid, expired, or revoked Bearer token), never a redirect.
- Responses are `Cache-Control: no-store`, except public catalog reads
  (`public, max-age=30`, search `max-age=15`) and published service images
  (`public, max-age=60, must-revalidate`).
- Lists that paginate take `page` (from 1) and `limit` (default 20, max 50).
  Catalog product lists and search add `has_more` (`page * limit < total`) to
  `{items, page, limit, total}`. Other paginated endpoints return the envelope
  shown in their row.

### Endpoints

| Method and path | Access | Purpose |
| --- | --- | --- |
| `GET /openapi.json` | public | OpenAPI 3.1 index of these paths and methods |
| `GET /catalog/products` | public | Paginated product list: `{items, page, limit, total, has_more}`; items include `store_name` and `store_slug` when attached to a partner store |
| `GET /catalog/products/<slug>` | public | One product (includes `store_name` and `store_slug` when attached to a partner store) |
| `GET /catalog/services?q=&category=&area=&delivery_mode=&partner_id=&has_hours=&lat=&lng=&radius_km=` (alias `GET /services?...`) | public | Published services; optional `has_hours=true` filter; optional `lat`, `lng`, and `radius_km` (greater than 0 and at most 100 km) limit results to at-business listings within that distance and sort them nearest first; `{items, page, limit, total}`; items include `has_image` and `image_url` when an image is stored and `distance_km` when a radius was used; limit 1–50, page 1–1000 |
| `GET /catalog/services/<slug>` (alias `GET /services/<slug>`) | public | Published service details, including active bookable `resources` as `{id, name}` and `has_image`/`image_url` when an image is stored; 404 for private, archived or suspended-shop listings |
| `GET /services/<slug>/image` | public | Published listing image bytes as `image/jpeg` or `image/png`; 404 for private, archived, suspended-shop, missing, or image-less listings |
| `GET /catalog/services/<slug>/availability?date=YYYY-MM-DD&resource_id=` | public | Advisory 15-minute local start suggestions for an optional resource; includes listing version and timezone; booking requests recheck availability |
| `POST /services/<slug>/bookings` | customer | Request {`starts_at_local, listing_version, idempotency_key, resource_id?`}; `201` with a booking snapshot including `resource_id` and `resource_name`; conflicts and unavailability return `409`; disabled in demo mode |
| `GET /account/service-bookings?page=&limit=` | customer | Own appointment requests, paginated |
| `POST /account/service-bookings/<id>/cancel?version=` | customer | Cancel own future requested or confirmed appointment; returns `204` |
| `GET /partner/services` | partner | Own shop listings including drafts; paginated |
| `POST /partner/services` | partner | Create listing, version 0; owner derived from session |
| `GET /partner/services/<id>` | partner | Own editable listing; another shop returns 404 |
| `PATCH /partner/services/<id>` | partner | Full editable field replacement plus current version; stale version returns 409 |
| `GET /partner/services/<id>/resources` | partner | Own listing's active and inactive resources, in stable order |
| `POST /partner/services/<id>/resources` | partner | Create a resource from `{name}`; returns `201` with the resource |
| `PATCH /partner/services/<id>/resources/<resourceID>` | partner | Rename or activate/deactivate a resource with `{name?, active?}`; deactivating the last active resource returns `409 last_active_resource` |
| `GET /partner/service-bookings?page=&limit=` | partner | Own shop appointment queue, paginated |
| `POST /partner/service-bookings/<id>/status` | partner | Update with {action, version}; supports confirm, reject, cancel, start, complete and no_show; returns 204 |
| `GET /catalog/search?q=&category=&min_price=&max_price=&in_stock=&sort=` | public | Paginated product search; category and filters may be used without `q`; prices are decimal strings, `in_stock` accepts `1`, `true`, `0`, `false`, and `sort` is one of `relevance`, `price_asc`, `price_desc`, `newest`, `name`; `{items, page, limit, total, has_more}` |
| `GET /catalog/categories` | public | Active categories as `{name, slug}`; cached 60 s |
| `GET /catalog/stores/<slug>` | public | Active store profile with up to 48 products and 24 services, plus `product_total` and `service_total`; `404 store_not_found` for unknown or inactive stores |
| `POST /auth/login` | public | `{username, password}`; the host picks the role set (`admin.` admin and staff, `partner.` workspace roles, `courier.` courier, storefront customer) and returns the user with a `csrf_token`. For TOTP-enabled accounts it returns a short-lived `mfa_token` challenge; complete it with `{mfa_token, totp_code}` or `{mfa_token, recovery_code}` |
| `POST /auth/signup` | public | Create a customer from `{username, email, password}`, start a session (`session_token` cookie), and return `{id, username, email, role, csrf_token}` (`201`); `403 demo_mode` on the demo instance |
| `POST /auth/logout` | signed in | Revoke the current session; returns `{logged_out: true}` |
| `GET /me` | signed in | Current user, `csrf_token`, plus `email_verified`, `pending_email` when set, and `totp_enabled` |
| `PATCH /me` | signed in | Update `{username, email}`; `409 profile_conflict` when either is taken |
| `PATCH /me/password` | signed in | `{current_password, new_password}`; revokes the other sessions and returns a fresh `csrf_token`; `403 demo_mode` on the demo instance |
| `GET /me/tokens` | signed in | List own API tokens (`id, name, token_prefix, client_type, last_used_at, expires_at, revoked_at, created_at`) |
| `POST /me/tokens` | signed in | Create an API token from `{name, client_type?, expires_in_days?}`; returns `201` with the one-time `smk_...` `token` |
| `DELETE /me/tokens/<id>` | signed in | Revoke an own API token; returns `{id, revoked: true}` |
| `GET /me/saved-products` | signed in | List the customer's saved products, newest first, as `{items}` of `SavedProduct` entries |
| `POST /me/saved-products` | signed in | Save a product from `{product_id}`; returns `201` with `{product_id, saved: true}`. Missing or unavailable products return `404 product_not_found`; invalid ids return `400 invalid_product` |
| `DELETE /me/saved-products/<id>` | signed in | Remove a product from the wishlist; returns `{product_id, saved: false}` |
| `POST /me/email/verify` | signed in | Optional `{email}` (defaults to the current address). Creates a 24-hour verification token and returns `{pending_email, expires_at}`; the raw token is not returned |
| `POST /me/email/confirm` | signed in | Consume `{token}` only when it belongs to the signed-in account, apply the verified address, and return `{verified_email}`; unknown, expired, already-consumed, or another account's tokens return `400 invalid_token` |
| `POST /me/mfa/totp/setup` | signed in | Create a pending TOTP secret and return `{secret, otpauth_uri}` |
| `POST /me/mfa/totp/confirm` | signed in | Confirm `{code}`, enable TOTP, and return `{totp_enabled: true, recovery_codes}` once |
| `POST /me/mfa/totp/disable` | signed in | Require `{current_password}`, remove the TOTP secret and recovery codes, and return `{totp_enabled: false}`; a wrong password returns `401 invalid_password`, and repeated password failures are auth-abuse throttled with `429 rate_limited` |
| `POST /me/mfa/totp/recovery-codes` | signed in | Require `{current_password}` and replace the recovery codes, returning `{recovery_codes}` once; a wrong password returns `401 invalid_password`, disabled TOTP returns `409 totp_not_enabled`, and repeated password failures are auth-abuse throttled with `429 rate_limited` |
| `GET /cart` | signed in | Cart lines and subtotal |
| `POST /cart/items` | signed in | Add `{product_id, quantity}` |
| `PATCH /cart/items/<product_id>` | signed in | Set `{quantity}` |
| `DELETE /cart/items/<product_id>` | signed in | Remove a line |
| `POST /checkout` | signed in | Resume or prepare a checkout and hold stock. Optional body `{token}`. Returns `201` with the checkout and its `token` |
| `GET /checkout?token=` | signed in | Read a checkout (re-prepares it if it is no longer open) |
| `GET /checkout/<token>` | signed in | Read a checkout |
| `PATCH /checkout/<token>` | signed in | Save `{delivery_address, payment_method}` |
| `POST /checkout/<token>/discount` | signed in | Apply `{code}` to the open checkout and return the repriced checkout; an empty code removes the discount. Unknown codes return `404 discount_not_found`, malformed codes `400 invalid_discount_code`, and inactive, expired, exhausted, or below-minimum codes `422 discount_inactive`, `discount_expired`, `discount_usage_limit`, or `discount_min_subtotal` |
| `POST /checkout/<token>/place-order` | signed in | Place the order. Optional `Idempotency-Key` header must equal the token. Replays return the original order. |
| `GET /account/orders` | signed in | Own orders |
| `GET /account/orders/<id>` | signed in | One own order, with `cancellable` |
| `GET /account/orders/<id>/payment` | signed in | Payment state of an own order (`pending`, `paid`, `failed`, `cancelled`, `offline`); polling it also confirms a pending payment with the provider |
| `POST /account/orders/<id>/cancel` | signed in | Cancel an own new, unpaid order. `409 order_not_cancellable` once accepted or paid. Returns the order |
| `GET /admin` or `/admin/metrics` | admin, staff | Dashboard metrics |
| `GET /admin/products` | admin, staff | Product list |
| `GET /admin/orders` | admin, staff | All orders |
| `GET /admin/orders/export.csv` | admin, staff | Download orders as `text/csv` using the same `q`, `status`, `payment`, and `delivery` filters; formula-safe cells; up to 5,000 orders |
| `PATCH /admin/orders/<id>` | admin | Set `{status, partner_status, delivery_status, delivery_notice}` |
| `GET /admin/reports` | admin, staff | Sales report and `traffic` summary (`active_api_tokens`, `last_24h`, `last_7d` by `client_kind` and `surface`) |
| `GET /admin/team` | admin | Team members: `{items, page, limit, total}`, with an `active` boolean on each item; `q` searches username or email and optional `status=active\|deactivated` filters by account state |
| `DELETE /admin/team/<id>` | admin | Deactivate a user |
| `GET /admin/audit` | admin | Audit log |
| `GET /admin/categories` | admin, staff | Categories with product counts |
| `POST /admin/categories` | admin, staff | Create from `{name, slug, description}` |
| `PATCH /admin/categories/<id>` | admin, staff | Update `{name, description}`; the existing `slug` is preserved so category links keep working. Duplicate names return `409 duplicate_category` |
| `DELETE /admin/categories/<id>` | admin, staff | Delete a category |
| `GET /admin/partners` | admin | Partners and their accounts |
| `POST /admin/partners` | admin | Create from `{name, slug, contact_email}` |
| `PATCH /admin/partners/<id>` | admin | Update `{name, contact_email}`; duplicates return `409 duplicate_partner` |
| `POST /admin/partners/accounts` | admin | Create a partner login from `{partner_id, username, email, password}` |
| `POST /admin/team/<id>/reactivate` | admin | Reactivate a deactivated user |
| `GET /admin/message-reports` | admin | Reported message threads |
| `POST /admin/message-reports/<id>/resolve` | admin | Mark a report resolved |
| `GET /admin/payments` | admin | Pricing, providers and payment exceptions |
| `GET /admin/discounts` | admin | Discount codes as `{discounts}` |
| `POST /admin/discounts` | admin | Create a percent or fixed code from `{code, kind, amount_value, min_subtotal_minor or min_subtotal, max_uses, expires_at, active}`; `active` defaults true; duplicates return `409 discount_code_exists` |
| `PATCH /admin/discounts/<id>` | admin | Enable or disable a code with `{active}` |
| `GET /partner/dashboard` | admin, staff, partner | Dashboard data |
| `GET /partner/products` | admin, staff, partner | Products and categories |
| `POST /partner/products` | admin, staff, partner | Create a product; admin and staff may set an optional `partner_id`, otherwise the product belongs to Marketplace or the signed-in partner's store |
| `PATCH /partner/products/<id>` | admin, staff, partner | Change any of `{name, description, price, stock, category_id, partner_id}`; omitted fields keep their values, and an empty `partner_id` moves the product to Marketplace. Only admin and staff can reassign the partner; partner users may keep only their own. `stock` sets available stock |
| `GET /partner/products/<id>/images` | admin, staff, partner | Gallery images as `{items: [{id, url, alt_text, position}]}`; partners can read only their own products |
| `PUT /partner/products/<id>/images/order` | admin, staff, partner | Reorder the full gallery with `{image_ids}` listing every current image id exactly once; returns the reordered `{items}`; invalid sets return `400 invalid_image_order` and missing products return `404` |
| `DELETE /partner/products/<id>/images/<imageID>` | admin, staff, partner | Remove one gallery image and compact the remaining positions; returns `{deleted: true}`; `404` when the product or image is not found |
| `GET /partner/orders?status=` | admin, staff, partner | Orders and summary |
| `PATCH /partner/orders/<id>` | admin, staff, partner | Update `{partner_status, delivery_status, delivery_notice}` |
| `GET /admin/deliveries` | admin, staff | Shipped orders awaiting delivery and active courier accounts with `active_deliveries` and `failed_deliveries` counts; excludes prices and payment data |
| `POST /admin/deliveries/assign` | admin, staff | Assign `{order_id, courier_id}`; only shipped orders can be assigned, and picked-up deliveries cannot be reassigned |
| `GET /courier/deliveries` | courier | Own delivery assignments and delivered history; optional `view=all\|active\|completed`; completed `delivery_address` is empty |
| `PATCH /courier/deliveries/<id>` | courier | Update `{status, note}` through `picked_up`, `out_for_delivery`, `delivered`, or `delivery_failed`. On `delivered`, the order becomes `delivered` and `partner_status` becomes `completed` when it was `new`, `accepted`, `packing`, or `dispatched` |
| `GET /partner/settings` | admin, staff, partner | Store settings (`404 store_not_configured` if unset) |
| `PATCH /partner/settings` | admin, staff | Save store settings |

On the demo instance, admin, staff and partner writes above return
`403 demo_mode`, as do checkout, service booking requests and cancellations,
order cancellation, and password changes. Reads and cart changes stay
available; `PATCH /me` is also blocked by `demoWriteDisabled`.

When `status` is `delivery_failed`, `note` must be one of `Recipient
unavailable`, `Address issue`, `Item damaged`, `Recipient declined`, or
`Other`. Free-form failure notes are not retained. Partner update requests keep
the legacy `delivery_status` field for compatibility, but the service ignores
it; only the courier workflow advances post-dispatch delivery states.

When an order with a captured non-cash payment is cancelled, the store also
opens a `cancelled_order` payment exception so an operator can refund the
charge. The charge is excluded from revenue while the exception is unresolved,
and refunding it marks the payment refunded. Cancelling a cash-on-delivery
order does not create one.

Partner-role callers are scoped exactly as in the partner HTML workspace.
Money responses retain the existing decimal JSON numbers for v1 clients and
also include exact integer amount fields plus a three-letter `currency`.
For example, a product priced at KES 12.50 has `"price": 12.5`,
`"price_minor": 1250`, and `"currency": "KES"`. Existing `*_minor`
integer fields retain a fixed scale of 100 for every currency for v1
compatibility: interpret them as hundredths of the major unit, including for
UGX and RWF, whose ISO minor-unit precision is zero. Clients should use the
integer fields for arithmetic and divide by 100 to recover the major-unit
amount. New UGX and RWF product and pricing inputs accept whole units only.
Checkout rejects legacy fractional cart line prices or shipping settings with
`currency_precision_required` until the store updates it. Cart, checkout,
order, and payment totals follow the same integer-field scale.

Courier update retries for the same current action state and failure category
succeed without duplicate timeline events. An old state submitted after a later
handoff, a changed failure category, a cancelled order, or a request by a former
courier still fails under the normal transition/authorization checks.

Service request examples, validation rules, pricing and limitations are documented
in [Services and local discovery](services-and-local-discovery.md#http-contract).
