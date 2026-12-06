# Security

Most of this lives in `internal/auth`. HTTP hardening is in
`internal/app/middleware.go`, and the host allowlist is in
`cmd/sokomoko/server.go`.

## Accounts and passwords

- Usernames: 3 to 32 characters, starting with a letter or digit, then
  letters, digits, `.`, `_`, `-`. Unique case-insensitively.
- Emails are stored lower-cased and are unique.
- Passwords: 10 to 72 bytes, hashed with bcrypt at the default cost. Inputs
  longer than 72 bytes are rejected instead of being silently truncated.
- When a login names an unknown user, the password is still compared against
  a dummy hash, so response time does not reveal which usernames exist.
- Deactivating a user sets `users.deleted_at` and deletes their sessions.
  Every user lookup filters out deactivated users.

## Email verification and TOTP MFA

- `GET /api/v1/me` reports `email_verified`, `pending_email` when an address
  change is awaiting confirmation, and `totp_enabled`.
- `POST /api/v1/me/email/verify` optionally takes `{email}` (defaulting to the
  signed-in address). It generates a 32-byte random token valid for 24 hours,
  stores only its SHA-256 digest (`email_verification_tokens.token_hash`), and
  records a different address as `pending_email`. When SMTP is configured, it
  emails a confirmation link containing the token to the requested address and
  returns `{pending_email, expires_at}`; the endpoint never returns the raw
  token. SMTP delivery failures return `502 email_delivery_failed`. Without SMTP,
  development shows the link on the account page, while production reports that
  delivery is not configured.
- Changing the address through `PATCH /api/v1/me` clears `email_verified_at`
  and any pending verification state, so a verified account does not stay
  verified after moving to a new address (`db.Store.UpdateUser`).
- The emailed confirmation link opens `GET /account/email/confirm?token=...`,
  which renders a prefilled form without consuming the token. Submitting that
  CSRF-protected form with `POST /account/email/confirm` consumes it only for
  the signed-in account. JSON clients can consume `{token}` directly with
  `POST /api/v1/me/email/confirm`. Consuming an unexpired token atomically
  applies its address, clears `pending_email`, and sets `email_verified_at`.
  Unknown, expired, already-consumed, or other users' tokens return
  `400 invalid_token`.
- `POST /api/v1/me/mfa/totp/setup` generates a random 20-byte base32 TOTP
  secret, stores it in a pending state, and returns `{secret, otpauth_uri}`.
  The provisioning URI uses the `Sokomoko` issuer. `BeginTOTPSetup` refuses to
  start a second setup while TOTP is already enabled, returning
  `409 totp_already_enabled`; disable TOTP before reconfiguring it.
- `POST /api/v1/me/mfa/totp/confirm` verifies a six-digit TOTP code (accepting
  one 30-second step of clock skew), enables TOTP, and generates eight
  single-use recovery codes. Only the recovery-code hashes are stored, and the
  plain codes are returned once.
- `POST /api/v1/me/mfa/totp/disable` requires the current password and then
  removes the TOTP secret, replay state, and outstanding recovery codes. A
  missing password returns `400 invalid_password` and a wrong password returns
  `401 invalid_password`. Repeated password failures are auth-abuse throttled
  and return `429 rate_limited`.
- `POST /api/v1/me/mfa/totp/recovery-codes` requires the current password and
  replaces the recovery codes with a fresh set, returning the plain codes once.
  It returns `401 invalid_password` for a wrong password and
  `409 totp_not_enabled` when TOTP is not enabled. Repeated password failures
  are auth-abuse throttled and return `429 rate_limited`.
- The HTML forms `POST /account/mfa/disable` and
  `POST /account/mfa/recovery-codes` verify the current password and share the
  same auth-abuse throttling, returning `429` with `Retry-After` when locked.
- TOTP is challenged during HTML sign-in and JSON API sign-in
  (`POST /api/v1/auth/login`); a one-time recovery code can replace the TOTP
  code at either challenge. Email verification is advisory: verified state is
  reported but is not required for sign-in or profile changes.

Verification-email delivery uses the same SMTP settings and STARTTLS policy as
password-reset email. See [Known limitations](10-known-limitations.md#identity).

## Sessions

- Login creates a 32-byte random token, sent in an `HttpOnly`,
  `SameSite=Lax`, `Path=/` cookie with a 24-hour lifetime.
  Secure host-only requests use `__Host-session_token`, which browsers
  reject if a sibling subdomain tries to set it for the parent domain. Secure
  shared-domain requests use `__Secure-session_token` to reject cookies
  injected over plain HTTP; it does not protect against HTTPS sibling hosts.
  Secure deployments replace existing `session_token` cookies with these
  names, so users sign in again after upgrading to this version.
- The cookie is `Secure` when the request is TLS, when a trusted proxy reports
  `X-Forwarded-Proto: https`, or whenever `ENV=production`.
- The database stores only the SHA-256 digest of the token (`sessions.id`), so
  a database leak does not reveal usable cookies. Password-reset tokens are
  stored the same way.
- Any session the browser already had is revoked at login, which prevents
  session fixation.
- Cookies are host-only by default. Setting `SESSION_COOKIE_DOMAIN` shares one
  session across the storefront, admin, and partner hosts; config validation
  requires every allowed host to sit under that domain. Shared-domain mode
  trusts every sibling subdomain that can set cookies for that domain, including
  hosts outside `ALLOWED_HOSTS`. Use it only when all such subdomains are
  controlled by the same security boundary.
- Logout is `POST` only. It deletes the session row and clears the cookie.
  `POST /api/v1/auth/logout` also revokes the Bearer token used for that
  request.

## API tokens

- Signed-in users can create and revoke `smk_`-prefixed Bearer tokens from
  `/account/tokens` (HTML) or `/api/v1/me/tokens` (JSON).
- Each token is generated from 32 random bytes; the database stores only its
  SHA-256 digest (`api_tokens.token_hash`) along with a short `token_prefix`,
  `client_type` (default `agent`), optional `expires_at` (1–3650 days),
  `revoked_at`, and `last_used_at`. Raw tokens are shown once at creation.
- `/api/v1` routes accept `Authorization: Bearer smk_...` in
  `APIAuthMiddleware`, rejecting invalid, expired, or revoked tokens with
  `401 invalid_token`. HTML routes continue to require a session cookie.
- A password change or password reset revokes every outstanding API token and
  session for the account. Admin deactivation does the same. Revoked tokens
  are rejected immediately, even if their printed expiry is later.

## Roles and authorization

Roles are `user`, `staff`, `admin`, `partner` (see
[Overview](01-overview.md#roles)). Authorization happens in two layers:

1. **Route wrappers** in `routes/register.go` and `api/handler.go`:
   `AuthMiddleware`, `RequireRole`, `RequireAnyRole`, `APIAuthMiddleware`.
2. **Service checks** for actions that need more than a role:
   - `admin.UpdateOrder` and `admin.DeactivateUser` require `admin`. Admins
     cannot deactivate themselves or other admins.
   - `partner.UpdateOrder` requires admin, staff, or partner. A partner may
     only update orders where every line belongs to their partner. Ownership is
     checked in SQL (`Store.PartnerOwnsOrder`, `Store.ListOrdersForPartner`).
   - Partner product listing and creation are restricted to the caller's
     partner.
   - `partner.SaveStoreSettings` requires admin or staff, because the store
     settings are marketplace-wide. Partner users see them read-only.

A `partner` user is linked to a vendor through the `partner_users` table.
`PartnerIDForUser` returns a partner only when the link exists, the partner is
`active`, and the user still has the `partner` role and is not deactivated.
With no valid link, a partner user sees empty lists.

## CSRF

`CSRFMiddleware` runs on every request:

- Safe methods (GET, HEAD, OPTIONS, TRACE) pass.
- Unsafe `/api/v1` requests authenticated with a valid
  `Authorization: Bearer smk_...` API token are exempt from CSRF checks.
- Anonymous requests, including those with an expired or revoked session
  cookie, do not need a session token. Browser Origin or Referer metadata
  must match the request origin, and Sec-Fetch-Site must not indicate a
  cross-origin request. This protects login, signup, and password-reset forms.
  Clients that omit browser origin metadata remain supported.
- With a valid session cookie, the request must carry the session's CSRF token in the
  `csrf_token` form field or the `X-CSRF-Token` header. The comparison is
  constant-time. A missing token gets `403 CSRF token missing`, a wrong one
  `403 CSRF token invalid` (JSON error codes on `/api/v1`).
- A cookie for an expired or revoked session is cleared and the request
  continues as anonymous, so a stale cookie cannot lock a browser out of
  `/login`. On the API it returns `403 invalid_session` instead.

Each session gets its own 32-byte CSRF token. Templates receive it through the
page data, and the base layout exposes it in `<meta name="csrf-token">` for
scripts.

## First-run admin setup

`/setup` on the admin host creates the first admin. It is available only while
no admin exists, and only when one of these holds:

- `ADMIN_SETUP_TOKEN` is set and the request supplies it in the
  `X-Admin-Setup-Token` header or the `setup_token` form field (constant-time
  compare; production requires at least 32 bytes); or
- no token is configured and the request comes straight from a loopback
  address. A request carrying any forwarding header (`X-Forwarded-For`,
  `X-Real-Ip`, `Forwarded`, `Via`, ...) never counts as loopback, because a
  reverse proxy on the same host relays internet traffic from loopback too.
  Behind a proxy, set `ADMIN_SETUP_TOKEN`.

The form can also create up to 20 staff accounts (`staff01`, `staff02`, ...)
with random temporary passwords that are shown once. The admin and staff are
inserted in one transaction that fails with `ErrAdminExists` if another request
won the race. Remove the setup token after setup.

For development there is an alternative: `seed` creates an admin from
`ADMIN_USERNAME`, `ADMIN_EMAIL`, and `ADMIN_PASSWORD` when no admin exists.

## Password reset

1. `/password-reset/request` accepts a username or email. The response is the
   same whether or not the account exists.
2. If the account exists and its role is allowed on that host, a 32-byte token
   valid for 45 minutes is stored (as a hash) and any older token for the user
   is deleted.
3. The link is built from `PASSWORD_RESET_BASE_URL` when set, otherwise from
   the request host. Production requires the base URL, so reset links never
   trust the `Host` header.
4. The email request and reset token are committed atomically. The outbox stores
   only an AES-GCM encrypted recipient and reset link, using `SECRETS_KEY`; a
   background worker claims messages across replicas, retries transient SMTP
   failures until expiry, and deletes delivered or expired messages. Production
   requires STARTTLS. Send failures are logged, not shown to the user.
5. Outside production the link is also shown on the page, so local
   development works without SMTP.
6. `/password-reset/confirm` checks the token and role again. Using it sets the
   new hash, marks the token used, and revokes every session of that user, all
   in one transaction.

## Throttling

Authentication lockouts, POST limits, and password-reset cooldowns use PostgreSQL:

| Mechanism | Scope | Config | Behaviour |
| --- | --- | --- | --- |
| Auth abuse limiter | Login (per area), MFA disable/recovery-code password checks, reset request, reset confirm | `AUTH_ABUSE_MAX_FAILURES`, `..._BACKOFF_BASE_SECONDS`, `..._BACKOFF_MAX_SECONDS` | PostgreSQL-shared exponential backoff keyed by an HMAC of scope, client IP (exact IPv4 or IPv6 /64), and identifier. `RATE_LIMIT_HMAC_KEY` supplies shared key material; when unset, `DATABASE_URL` remains the compatibility fallback. Failed login, MFA password, and reset-confirm attempts count; reset requests count every non-empty identifier equally. Successful login/confirmation clears the key. DB errors fall back to the bounded process-local limiter. Locked requests get `429` with `Retry-After`. Off when max failures is 0. |
| POST rate limit | Every POST | `POST_RATE_LIMIT_MAX`, `POST_RATE_LIMIT_WINDOW_SECONDS` | PostgreSQL-shared fixed window per IPv4 address or IPv6 /64 using an HMAC digest keyed by `RATE_LIMIT_HMAC_KEY`, with `DATABASE_URL` as the compatibility fallback. `429` with `Retry-After`; process-local fallback during database errors. Off when max is 0. |
| Reset email cooldown | Per user across instances | None | PostgreSQL allows one reset email every five minutes. Requests during the cooldown preserve the current link and send no additional email. |

Set `RATE_LIMIT_HMAC_KEY` to a random value shared by every app
replica. This keeps pseudonymization independent from database credentials.
Rotating it changes the digest for existing entries, so active rate limits and
lockouts will not carry over until their windows expire.

Client IP is `RemoteAddr`, or the right-most `X-Forwarded-For` entry when
`TRUST_PROXY_HEADERS=true`. The right-most entry is the one the proxy wrote, so
values a client puts in the header cannot change its rate-limit key. This
assumes exactly one trusted proxy in front of the app.

Authentication lockouts and POST counters are shared across instances. If a database
call fails, both limiters use their bounded process-local fallback. Auth lockout rows
use a logged table and follow the database replication durability settings; POST
counters use an unlogged table and can reset after a database crash or failover.

Messaging also has persistent PostgreSQL budgets for contact lookups,
conversation creation, sends and reports. These are shared across processes.
Every messaging operation checks user, shop or delivery membership, including
polling. A courier reassignment revokes the former courier's chat access.
Admins can review only messages submitted through the report flow, with no
implicit access to private threads. New message content uses browser-side MLS
end-to-end encryption; the server stores ciphertext and routing metadata.
Earlier plaintext history remains separately labelled. Later devices require
approval by an existing device and receive future sessions only. Shared demo
accounts are public identities and must never carry private information.
See [Encrypted messaging](encrypted-messaging.md) for the trust model,
verification, recovery limitations and recipient-disclosed reports.

## HTTP hardening

- **Host allowlist.** Unknown `Host` headers get `400`.
- **Headers on every response:** `Content-Security-Policy` (`default-src 'self'`,
  scripts from self only, inline styles allowed, `frame-ancestors 'none'`),
  `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`,
  `Referrer-Policy: strict-origin-when-cross-origin`, `Cache-Control: no-store`.
  HSTS (one year, subdomains) is added for HTTPS requests.
- **Splat viewer CSP.** `/static/splat-viewer.html` replaces the global policy
  with `splatViewerCSP` from `internal/routes/static.go`. It allows inline
  styles and scripts plus `wasm-unsafe-eval`, blob image and worker sources
  needed by the WebGL viewer, and `frame-ancestors 'self'` so the product page
  can frame it. Every other response keeps `frame-ancestors 'none'`.
- **Body limit and Content-Type enforcement.** Unsafe methods have a 1 MiB body
  limit. Unsafe `/api/v1` requests (`POST`, `PUT`, `PATCH`, `DELETE`) carrying a
  body or `Content-Type` header must send `application/json` (optional
  `charset=utf-8`), otherwise returning `415 unsupported_media_type`.
- **Open-redirect guard.** The login `next` parameter must be a same-site
  relative path (no `//`, backslashes, or line breaks; at most 512 bytes).
- **Flash messages** travel in a 60-second `HttpOnly` cookie (base64 JSON, at
  most 500 characters, kind limited to success, danger, or info) rather than in
  query strings, so a crafted link cannot make the site display arbitrary text.
  The cookie is not signed; it is only ever set by the server.
- **Static files** reject `..` segments and resolve only inside
  `internal/ui/static`.
- **Product images** with remote URLs are never hot-linked; they fall back to a
  bundled image, which keeps `img-src 'self'` intact.
- **Request IDs** from clients are accepted only when short and alphanumeric, so
  they cannot forge log lines.
- **Logs** contain no query strings, cookies, passwords, tokens, or addresses.
- **Telemetry.** Request logs, Prometheus HTTP metrics, and hourly
  `traffic_rollups` classify traffic with a bounded `client_kind`
  (`agent_token`, `browser`, `api_client`, `crawler`) and `surface`, without
  recording raw tokens or PII.

## Workspace service boundaries

Partner dashboard, catalogue, order queries and product creation require a
positive actor ID with an explicit admin, staff or partner role inside the
service, in addition to HTTP route guards. Missing actors, buyers, couriers,
unknown roles and nonpositive IDs cannot fall through into platform-wide
scope. Product edits keep the not-found response for unauthorized actors.
Marketplace-wide settings changes also require a positive admin/staff ID.
Actor records are trusted application inputs built from authenticated users;
these checks do not replace authentication or database membership checks.

Courier dispatch operations and rider operations have separate role checks.
Courier history retains completed jobs but the shared delivery query returns an
empty address after completion, for both HTML and JSON responses. Active jobs
and failed attempts retain the address for delivery work. This is a read
projection; the original address remains in the order record. Administrative
completion through either the order status or delivery status also hides the
address, removes the job from workload counts and closes courier messaging and
handoff actions. Existing conversation history remains available to authorized
participants. The courier event history is not rewritten to imply a rider
confirmed an administrative completion. Courier deactivation is blocked while
a nonterminal order has an assigned, picked-up or out-for-delivery handoff.
Cancelled and completed orders do not block deactivation; successful
deactivation still revokes every session.
A status retry is a no-op only for the current owning courier, for the same
current action state (pickup, out for delivery, delivery or failure), and with
the same stored failure category. Ownership and cancellation are checked
before retry handling. Retries neither append an audit event nor change
stored timestamps. A request for an earlier state after the job has advanced
still fails; this is not a general request-idempotency-key system.

References: [OWASP authorization guidance](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html)
and [PostgreSQL 17 row locks](https://www.postgresql.org/docs/17/explicit-locking.html).

Courier job views (`all`, `active`, `completed`) use the same ownership scope
and completion checks. Filtering occurs before the 200-job limit. Completed
history is ordered by newest assignment first; active work keeps oldest
assignments first. Unknown views return 400. The default remains all jobs.
Status forms retain only an allowlisted view value on their local redirect.
