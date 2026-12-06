# Data model

PostgreSQL 17 is the only data store. All SQL lives in `internal/db`, and the
schema is defined by the embedded migrations in `internal/db/migrations/`.

## Schema conventions

From the header of `0001_initial_schema.sql`:

- Keys are `BIGINT GENERATED ALWAYS AS IDENTITY`.
- Timestamps are `TIMESTAMPTZ DEFAULT now()`. The `set_updated_at()` trigger
  maintains `updated_at`.
- Money is `BIGINT` hundredths in `*_cents` columns, with `CHECK (>= 0)`.
- Users, products, and categories are soft-deleted with `deleted_at`. Unique
  indexes on slugs and names apply to active rows only.
- Rows with financial or audit history are not cascade-deleted from their user
  (`orders.user_id` and `payments.user_id` are `ON DELETE RESTRICT`).

## Service listings

Migration `0010_service_listings.sql` adds seller-owned `service_listings` beside
products. Listings have a stable public slug, category, duration, price mode,
minor-unit price, currency, broad public area and delivery mode. Migration
`0026_service_weekly_availability.sql` adds each listing's IANA timezone and an
optional `service_weekly_hours` row for each weekday. Migration
`0027_service_booking_core.sql` adds a default capacity-one resource per listing,
appointment requests and status-event history. Requests check the listing's
weekly hours and save immutable service, price and time snapshots. A GiST
exclusion constraint blocks overlapping requested, confirmed and in-progress
appointments on the same resource. A version counter protects listing edits; an
audit entry and the successful change commit together. Only published entries
from active shops are public. Draft and archived entries remain available to
their owning shop. Migration `0042_service_listing_images.sql` adds one optional
normalized JPEG or PNG image (up to 256 KiB) per listing. It is served publicly
only while the listing is published and its shop is active. Migration
`0036_service_discovery_coordinates.sql` adds optional public latitude and
longitude for at-premises listings only; mobile and remote listings cannot
store coordinates. Clinical data is not stored. See
[services](services-and-local-discovery.md).

## Tables

| Area | Table | Purpose |
| --- | --- | --- |
| Identity | `users` | Accounts. `role` is `user`, `staff`, `admin`, `partner` or `courier`. Case-insensitive unique usernames are the public handles. Email verification and TOTP state use `email_verified_at`, `pending_email`, `totp_secret`, `totp_enabled_at`, and `totp_last_step` (migration 40). |
| | `sessions` | SHA-256 of the session token, user, CSRF token, expiry |
| | `api_tokens` | SHA-256 of `smk_` bearer token, user, name, prefix, `client_type`, expiry, `revoked_at`, `last_used_at` (migration 38) |
| | `password_reset_tokens` | SHA-256 of the token, expiry, `used_at` |
| | `password_reset_email_outbox` | AES-GCM sealed recipient and reset URL, expiry, retry schedule and lease |
| | `email_verification_tokens` | SHA-256 of the verification token, target email, expiry, `consumed_at` (migration 40) |
| | `user_recovery_codes` | Hashed single-use TOTP recovery codes with `used_at` (migration 40) |
| | `partner_users` | Links a `partner` user to one partner (migration 2) |
| Marketplace | `store_settings` | Single row (`id = 1`): store name, slug, description, contact email |
| | `partners` | Vendors: name, slug, contact email, `active` or `suspended` |
| Catalog | `categories` | Name, slug, optional parent |
| | `products` | Partner, category, name, slug, description, `price_cents`, currency, generated `search_vector` |
| | `product_images` | URL, alt text, position |
| | `product_image_blobs` | Normalized JPEG/PNG bytes (up to 256 KiB), keyed to an uploaded product image |
| | `product_video_blobs` | One MP4/WebM video (up to 10 MiB) per product |
| Services | `service_listings` | Seller-owned service offers with public listing snapshots |
| | `service_weekly_hours` | Optional local opening interval for each weekday |
| | `service_listing_images` | One normalized JPEG/PNG image (up to 256 KiB) per listing |
| | `service_resources` | Named capacity-one resources belonging to a listing |
| | `service_bookings` | Appointment state, time range, resource, idempotency key and immutable offer snapshot |
| | `service_booking_events` | Appointment status transition history |
| Inventory | `warehouses` | One default warehouse is created by the migration |
| | `inventory_stocks` | Per product and warehouse: `on_hand`, `reserved`, `allocated` |
| | `stock_reservations` | Checkout holds with status and expiry |
| | `stock_movements` | Append-only ledger of every stock change |
| Cart | `carts`, `cart_items` | One cart per user; line quantity 1 to 999 |
| Wishlist | `saved_products` | Customer-product pairs with `created_at`; primary key `(user_id, product_id)` and index `(user_id, created_at DESC)` for newest-first reads (migration 44) |
| Checkout | `checkouts`, `checkout_lines` | Priced snapshot of the cart with a unique token, plus optional `discount_code` and `discount_cents` |
| Orders | `orders`, `order_items` | Placed orders with three status fields, an inventory state, and optional `discount_code` and `discount_cents` |
| Discounts | `discount_codes` | Admin-managed percent or fixed promotion codes with optional minimum subtotal, usage cap, expiry, and active flag (migration 43) |
| Logistics | `courier_deliveries`, `courier_delivery_events` | Current assignment and append-only assignment/status history (migration 7) |
| Messaging | `chat_conversations`, `chat_messages` | Context and participant identities, request state, legacy plaintext messages and unique send nonces (migration 8) |
| | `chat_reads`, `chat_blocks` | Per-user read cursors and blocks across conversations |
| Encryption | `chat_devices`, `chat_device_packages`, `chat_encrypted_sessions` | Public device directory, one-time key packages and approved recipient rosters (migration 9) |
| | `chat_encrypted_events`, `chat_encrypted_requests`, `chat_encrypted_reads`, `chat_encrypted_reports` | Ciphertext events, signed-request idempotency, read markers and explicit report disclosures |
| | `chat_reports`, `chat_rate_limits` | Selected-message reports and persistent abuse budgets |
| Payments | `payments`, `payment_attempts` | Payment record per order; one attempt per provider request, kept after retries (migrations 3 and 4) |
| | `commerce_settings` | Single row: store currency, flat shipping, free-shipping threshold, tax rate (migration 3) |
| | `payment_providers` | Enabled flag, mode, and encrypted credentials per provider (migration 3) |
| | `payment_exceptions` | Confirmed charges that need a refund: late captures, duplicate charges, M-Pesa amount mismatches or unverified amounts, and captured online charges on cancelled orders (`cancelled_order`), with refund status (migrations 6, 33 and 45) |
| | `idempotency_keys` | Unique `(user_id, operation, key)` that makes order placement idempotent |
| Throttling | `http_post_rate_limits` | Unlogged PostgreSQL-shared fixed-window POST counters keyed by an HMAC digest (migration 23) |
| | `auth_abuse_limits` | Logged PostgreSQL-shared authentication failure counts and lockout expiry keyed by an HMAC digest (migration 24) |
| Audit | `audit_logs` | Actor, action, target, details |
| Telemetry | `traffic_rollups` | Hourly request, 4xx, 5xx, and rate-limit counts keyed by `(bucket_hour, client_kind, surface)` (migration 39) |
| Migrations | `schema_migrations` | Applied versions (created by the migration runner) |

Constraints that encode business rules:

- `inventory_stocks_not_oversold`: `reserved + allocated <= on_hand`.
- `orders_total_matches` and `checkouts_total_matches`:
  `total = subtotal - discount + shipping + tax`.
- `discount_codes` stores `code` (case-insensitive unique), `kind`
  (`percent` or `fixed`), `amount_value` (whole percent or cents),
  `min_subtotal_cents`, nullable `max_uses`, `uses_count`, `active`, nullable
  `expires_at`, and timestamps. Percent codes are capped at 100.
- `order_items.line_total_cents` and `checkout_lines.line_total_cents` are
  generated columns (`unit_price * quantity`).
- `warehouses_single_default_key`: at most one default warehouse.
- `saved_products` references `users` and `products` with `ON DELETE CASCADE`, so
  deleting either side clears the wishlist entry. Both columns form the primary
  key, making repeated saves idempotent.
- A GiST exclusion constraint on service_bookings(resource_id, time_range)
  prevents active appointments from overlapping on the same resource.

## Migrations

`internal/db/migrate.go`:

- Files are named `<version>_<name>.sql` and embedded with `go:embed`.
  Duplicate or non-numeric versions fail at load time.
- `Migrate` takes a PostgreSQL advisory lock, creates `schema_migrations` if
  needed, and applies each pending file in its own transaction together with
  its history row.
- `CheckSchema` (used by production `serve`) runs no DDL. It fails when any
  embedded version is missing from the database, or when the database records a
  version the binary does not have.
- `LatestSchemaVersion` reports the newest embedded version (logged at startup).

To change the schema, add a new numbered file. Never edit an applied migration.
Keep changes additive so the previous binary keeps working during a release.

## Money

`internal/money.Cents` is an `int64` count of hundredths of the major unit.
This fixed storage scale is retained for every currency. New UGX and RWF
amounts accept only whole units and display without `.00`; existing fractional
records remain visible and can be saved unchanged while being edited. Checkout
stays blocked until cart line prices and shipping settings use whole units.

- `Parse` reads decimal input as fixed hundredths; `ParseCurrency` also
  enforces the selected ISO currency precision. Negative values, more than two
  fraction digits, and non-numeric input are rejected.
- `String()` formats as `12.50`; `Float64()` is used only at the JSON edge.
- `MulBasisPoints(800)` computes 8%, rounding half away from zero. Checkout
  uses currency-aware rounding so zero-digit currencies round tax to whole units.

No floating-point arithmetic is used for prices or totals.

## Inventory model

Available stock for a product is `on_hand - reserved - allocated` in the
default warehouse. Every change writes a `stock_movements` row.

```text
                reserve (checkout)            place order
 available ───────────────────────▶ reserved ─────────────▶ allocated
     ▲            release / expire     │                       │
     └─────────────────────────────────┘                       │
     ▲                       cancel before shipping            │ dispatch / deliver
     └─────────────────────────────────────────────────────────┤
                                                               ▼
                                                    shipped (on_hand drops)
```

- **Reserve.** `ReserveCartForCheckout` locks each stock row, checks
  availability, raises `reserved`, and records a reservation that expires in
  15 minutes. A user's earlier holds are released first, so each user holds
  stock for at most one checkout.
- **Release.** Any cart change calls `invalidateCheckoutsTx`, which releases
  the user's holds and cancels open checkouts. `Maintain` expires lapsed holds
  every minute.
- **Allocate.** Placing an order converts each reservation (`status =
  'converted'`) and moves its quantity from `reserved` to `allocated`.
- **Ship or release.** Order status changes call
  `applyOrderInventoryTransition`. Moving to shipped lowers both `on_hand` and
  `allocated`; cancelling lowers `allocated`. Both are terminal, and the
  transition is idempotent.

Stock rows are always locked in product ID order to avoid deadlocks.

## Checkout and order placement

```text
GET /checkout          PreparedCheckout
                         ├─ resume latest open checkout, or
                         └─ Prepare: reserve stock, price cart, UpsertCheckout (token)
POST /checkout         CheckoutWithPayment(token)
                         ├─ token already completed? return that order
                         ├─ ensureOpen: re-prepare if the checkout lapsed
                         ├─ payment.BuildRecord (cash on delivery, pending)
                         └─ PlaceOrderFromCheckoutWithPayment (one transaction)
                              1. insert idempotency key (concurrent duplicates serialize here)
                              2. return the existing placement if the key is complete
                              3. lock the checkout; reject expired or non-open
                              4. createOrderTx: order, items, reservation -> allocation
                              5. insert the payment
                              6. complete the checkout and the idempotency key
                              7. clear the cart
```

The checkout token is the idempotency key. Submitting the same form twice, or
calling `place-order` twice, returns the same order. Prices come from the
checkout snapshot, not live product rows, so a price change after the checkout
was prepared does not change what the customer pays.

`SaveDraft` stores the delivery address (trimmed to 500 characters) and payment
method, so a failed submit does not lose what the customer typed.

## Order state machine

An order has three status fields and one inventory state:

| Field | Values |
| --- | --- |
| `status` | `pending`, `processing`, `shipped`, `delivered`, `cancelled` |
| `partner_status` | `new`, `accepted`, `packing`, `dispatched`, `completed`, `cancelled` |
| `delivery_status` | `queued`, `processing`, `shipped`, `delivered` |
| `inventory_state` | `allocated`, `shipped`, `released` |

**Partner updates** (`UpdateOrderFulfillment`) drive the order:

| Partner status | Allowed next | Sets `status` to |
| --- | --- | --- |
| `new` | `accepted`, `cancelled` | `pending` |
| `accepted` | `packing`, `cancelled` | `processing` |
| `packing` | `dispatched`, `cancelled` | `processing` |
| `dispatched` | `completed` | `shipped` |
| `completed` | (terminal) | `delivered` |
| `cancelled` | (terminal) | `cancelled` |

Delivery status may only move forward (`queued` -> `processing` -> `shipped`
-> `delivered`, skipping allowed). Staying in the same state is always allowed.

The courier workflow owns post-dispatch delivery transitions. A courier
`delivered` update sets the order `status` to `delivered`, stores
`delivery_status=delivered`, and promotes `partner_status` from `new`,
`accepted`, `packing`, or `dispatched` to `completed`. An admin completion may
also set `partner_status=completed`.

**Admin updates** (`UpdateOrderByAdmin`) may set any valid combination, with two
guards: an order whose stock was released (cancelled) cannot be reopened, and
an unpaid online order that is not cash on delivery cannot move into a state
that allocates or ships stock. Cash-on-delivery orders can still be fulfilled.
Customer cancellation of an unpaid order still releases stock.

**Customer cancellation** (`CancelOrderByCustomer`) moves an order to
`cancelled` only while `status` is `pending`, `partner_status` is `new`, and no
payment is captured or refunded. It locks the payments before the order (the
same order `CapturePayment` uses), releases stock, and fails open payment
attempts. A charge confirmed afterwards becomes a late capture in
`payment_exceptions` ([Payments](payments.md)).

Cancelling an order that already has a captured non-cash payment (for example,
an admin cancelling a paid order) inserts one open `cancelled_order` row in
`payment_exceptions`, unless that attempt already has an unresolved exception.
The captured charge is excluded from sales revenue while that exception is
unresolved; refunding it also marks the payment `refunded`. The operator refund
queue handles it like a late capture.

Every partner and admin update writes an `audit_logs` row.

## Search

`products.search_vector` is a stored `tsvector` built with the `simple`
configuration: name weighted A, description weighted B. It has a GIN index.
`ListProducts` matches `websearch_to_tsquery` or a case-insensitive substring
on name or description, so partial words still match. Results are ranked with
`ts_rank`. Category filters match a category slug or name.

## Product edits

`UpdateProduct` changes name, description, price, and category, and sets
*available* stock: `on_hand` becomes the new figure plus whatever is reserved
or allocated, so open checkouts and placed orders keep their stock. The change
is written to `stock_movements` as an adjustment. The slug never changes.
Checkouts snapshot prices, so a price edit does not change what a customer
already in checkout pays.

## Seed data

`internal/db/seed.go`, run by `seed` and `serve --seed`:

- `SeedAdmin`: creates an admin from `ADMIN_*` variables only when
  `ADMIN_PASSWORD` is set and no admin exists.
- `SeedPartners`: four demo partners.
- `SeedInitialCatalog`: demo categories and products with images. Existing
  products are left alone.

All three are idempotent.
