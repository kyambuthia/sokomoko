# Known limitations

Gaps visible in the code as of this writing, grouped by area. Each one names
where to look. Planned work is tracked in [Roadmap](roadmap.md).

## Commerce

- **Single-store pricing.** One store currency, one flat shipping fee with an
  optional free-shipping threshold, and one estimated tax rate (`/payments` on
  the admin host). Admins can manage percent and fixed promotion codes with
  optional minimum subtotals, usage caps, and expiry dates. There are no tax
  rates by region, shipping zones, or automatic promotions.
- **One warehouse.** The schema supports several, but every read and write uses
  the default warehouse.
- **Mixed-vendor orders.** A partner user can see and update only orders whose
  every line is theirs. Orders that mix partners can be fulfilled only by admin
  or staff.
- **Customers cannot cancel paid orders.** Self-service cancellation stops once
  the vendor accepts the order or a payment is captured
  (`db.CancelOrderByCustomer`). After that, admin cancels and refunds.
- **M-Pesa reversals stay manual unless Daraja confirms the amount.** Requesting
  a refund sends the receipt to Daraja. The exception leaves the manual queue
  only when the response amount matches. Otherwise it stays open
  ([Payments](payments.md)).

## Catalog and vendor management

- **Limited product media management.** Products keep up to six JPEG or PNG
  gallery images (each up to 900 KB before normalization to 256 KB) and one
  MP4 or WebM video (up to 10 MiB), stored in PostgreSQL. Sellers can list,
  reorder, and remove gallery images individually through the partner JSON API;
  removing an image compacts the remaining positions. Videos are served as
  uploaded, without transcoding. Products without an image show a bundled
  fallback. Deleting a product removes its image and video bytes; past orders
  retain product records.
- **Partner reassignment is admin/staff only.** Admins and staff can reassign a
  product's partner, or move it back to Marketplace, on the product edit page
  (`/products/<id>/edit`) and through
  `PATCH /api/v1/partner/products/<id>` with `partner_id`. Partner users remain
  scoped to their own store and cannot reassign products to another partner.

## Services and local discovery

- Appointments use a request-to-book flow. Requests are checked against the
  listing's timezone and weekly opening hours, and overlapping requested,
  confirmed or in-progress appointments are blocked for each capacity-one
  resource. Customers can select an active resource when loading availability
  or requesting an appointment; omitting `resource_id` uses the listing's first
  active resource. When more than one resource is active, the booking form
  shows the resource picker. Partners can list, create, rename and deactivate
  resources from the listing edit page and the JSON API, but must keep at least
  one active resource per listing.
  Customers can cancel future requests or confirmed appointments; partners can
  respond and record start, completion or no-show. Service deposits or payments
  are not collected.
- Locality search supports seller-entered neighbourhood/town text, built-in
  locality centroid geocoding, radius filtering (`radius_km`), and optional
  opt-in coordinates for distance sorting/display. Service pages and the
  directory search show OpenStreetMap maps, and the partner editor lets sellers
  type coordinates or pick a point on the map. Customers can also set a search
  area from the directory map. Live background location tracking is not
  implemented.
- Professional qualifications are not verified. The directory does not collect
  clinical details, and a dental category is not an endorsement.
- Service enquiries and appointment-specific encrypted conversations use the
  same shop messaging flow, with appointment targets identified by
  `service_booking_id`.
- Listing images are implemented as one JPEG or PNG per listing, normalized to
  at most 256 KB. Public list and detail responses expose `has_image` and
  `image_url`; `GET /api/v1/services/<slug>/image` serves the image bytes, with
  404 for missing, private, archived, or suspended-shop listings.

## Identity

- Email verification is bookkeeping, not access control. Unverified addresses
  can sign in and use the account. Changing the email through
  `PATCH /api/v1/me` clears `email_verified_at` and pending-verification state,
  so the account must verify the new address.
- Email verification creates and consumes hashed, 24-hour tokens. When SMTP is
  configured, the account page and `POST /api/v1/me/email/verify` send the
  confirmation link to the requested address. The API response and web flash
  never include the raw token. Delivery is synchronous and best effort: an SMTP
  failure returns `502 email_delivery_failed` from the API or a danger flash on
  the account page. Without SMTP, development shows the link on the account
  page, while production reports that delivery is not configured.
- Confirmation is scoped to the signed-in account:
  `POST /api/v1/me/email/confirm` only redeems a token that belongs to that
  user, so a leaked token cannot verify or change another account from a
  different session.
- TOTP protects the HTML sign-in flows and `POST /api/v1/auth/login`, including
  one-time recovery codes. API password sign-in returns a short-lived
  `mfa_token` challenge and does not create a session until a TOTP or recovery
  code is verified.
- TOTP setup requires only an authenticated session or API token, but enabling
  it requires a valid current TOTP code. Disabling TOTP and rotating recovery
  codes both require the account's current password. There is still no endpoint
  to list existing recovery codes; rotate them to get a fresh set.

## Operations

- **Rate-limit fallbacks are per instance.** POST limits and authentication
  lockouts use PostgreSQL when it is available, but use local counters when a
  database call fails, so replicas can each allow additional attempts during an
  outage. Auth lockout state uses a logged table and follows database replication
  durability settings; POST counters are unlogged and can reset after a crash or
  failover. Maintenance jobs use an advisory lock, so one replica performs each
  pass.
- **Password-reset email delivery is at-least-once.** A crash after SMTP
  accepts a message but before the outbox row is deleted can cause a duplicate
  email after the lease expires.
- **No distributed tracing.** The optional bearer-authenticated /metrics
  endpoint exposes bounded-cardinality HTTP metrics and Go runtime gauges.
