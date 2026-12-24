# Florist Marketplace — Backend (Go + MongoDB)

One shared REST/JSON API for the **Angular web apps** (Customer · Florist · Admin) and the
**Flutter mobile app**, built from the SRS, SAD, User Stories and UI/UX specification.

| | |
|---|---|
| Language | Go 1.24 (standard library HTTP router) |
| Database | MongoDB 7 (replica set for transactions) |
| Architecture | Modular monolith · Handler → Service → Repository · provider adapters (SAD §3–4) |
| API | `/api/v1`, JWT bearer auth, OpenAPI 3 at `/api/v1/openapi.json`, Swagger UI at `/docs` |
| Languages | Error codes are stable strings; clients show EN / RU texts |

## Run it

**Quick demo — no database needed**

```bash
STORE=memory SEED_DEMO=true go run ./cmd/api
# → http://localhost:8080/docs
```

**Full stack with MongoDB (Docker)**

```bash
docker compose -f deploy/docker-compose.yml up --build
```

**Against your own MongoDB**

```bash
cp .env.example .env          # edit secrets
export $(grep -v '^#' .env | xargs)
go run ./cmd/seed-superadmin  # one-time: SUPERADMIN_EMAIL=… SUPERADMIN_PASSWORD=…
go run ./cmd/api
```

### Demo accounts (`SEED_DEMO=true` or `go run ./cmd/seed-demo`)

| Role | Email | Password |
|---|---|---|
| Customer | anna@example.com | Flowers123 |
| Customer + Florist (Bloom Studio) | irina@bloom.example | Flowers123 |
| Other florists | max@petal.example, olga@verde.example, dina@rosehill.example | Flowers123 |
| Super Admin | admin@flowershop.example | Admin12345 |
| Admin (reports, products, verifications, appeals) | moderator@flowershop.example | Admin12345 |

Admins need a 2FA code. Add the demo secret **`FLORISTDEMOADMINTWOFACTORKEY2345`** to any
authenticator app (Google Authenticator, Authy, 1Password…). A new admin gets a QR code
(`otpauthUrl`) at first sign-in instead.

### Trying payments and delivery without real providers

The payment, delivery, maps, push, email, storage and FX providers are **TBD** in the SRS, so
mock adapters are built in. With `ENABLE_DEV_ROUTES=true` (default outside production):

| Simulator | Endpoint |
|---|---|
| Hosted checkout page (Pay / Decline) | `GET /dev/mock/checkout/{paymentId}` — the `checkoutUrl` returned with an order |
| Refund confirmed by the provider | `POST /dev/mock/payments/{paymentId}/refund-succeeded` |
| Courier: assign · collect · out · deliver · cod | `POST /dev/mock/orders/{orderId}/delivery/{step}` |
| Sent emails (password reset links) | `GET /dev/mock/outbox` |

They call the same signed-webhook code path a real provider would.

## How the main rules are enforced

* **One account for everyone.** Registration creates a Customer only. *Become a Seller*
  (`POST /me/become-seller`) adds the `florist` role and exactly one active shop to the **same
  user id**, atomically and idempotently. It returns fresh tokens, so the Seller Dashboard opens
  without signing in again.
* **No buying from your own shop.** Checked on every cart change, on guest-cart merge, at
  checkout, and on custom bouquet requests and acceptance — never trusted from the UI.
* **Master Order + Suborders.** One checkout creates one Master Order and one Suborder per shop.
  Prices are snapshotted, and an `Idempotency-Key` header makes retries safe.
* **One courier.** The courier is dispatched only when **every** suborder is Ready. Partner
  callbacks are signature-checked and processed once. COD is confirmed by the partner's event.
* **Pickup.** A separate time slot per shop, validated against that shop's opening hours and
  time zone.
* **Payments.** One payment per Master Order. Provider callbacks are idempotent. A full
  cancellation of a paid order requests a full refund automatically. No card data is stored.
* **Private chat.** Participation is checked on every read and write. There is no admin
  endpoint for message content.
* **Admins.** Single sign-in → mandatory TOTP 2FA. Five failed attempts lock the account for
  15 minutes. Permissions are reloaded on every request, so revoking one takes effect at once.
  Every admin action goes to the append-only audit log.
* **Security.** bcrypt passwords, short-lived JWT with refresh-token rotation, token versions
  (blocking revokes every session), strict JSON decoding, rate limits, file types detected from
  content, signed URLs for private files, security headers, structured JSON logs.

More detail: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — modules, requirement traceability
and the defaults chosen for every TBD.

## Project layout

```
cmd/api               API server
cmd/seed-superadmin   one-time Super Admin creation (FR-1.4)
cmd/seed-demo         demo data
cmd/openapi           writes api/openapi.json
internal/httpapi      edge layer: routes, middleware, auth gates, OpenAPI, dev simulators
internal/service      business modules (auth, onboarding, catalog, search, cart, checkout,
                      orders, payments, delivery, reviews, appeals, custom bouquet, chat,
                      notifications, seller dashboard, administration, audit)
internal/repository   collections, indexes, typed repositories
internal/datastore    MongoDB driver + in-memory implementation (same query language)
internal/domain       entities, statuses, transition rules, error codes
internal/adapters     provider ports + mocks (payment, delivery, maps, push, email, storage, FX)
internal/security     JWT, bcrypt, TOTP, AES-GCM, signed URLs, rate limiter
api/openapi.json      generated API reference
deploy/               docker-compose (MongoDB replica set + API)
```

## Tests

```bash
make test         # in-memory store: business rules + HTTP flow
make test-mongo   # the same service tests against a real MongoDB replica set
```

CI (GitHub Actions) runs vet, the race-enabled test suite, the suite again on MongoDB 7 with
transactions, an OpenAPI freshness check and a Docker build.

The tests cover the list in SAD §9: seller-role onboarding and session refresh, repeated
requests, resource ownership and the own-shop purchase ban, shop isolation, order aggregation,
cancellation and refunds, pickup slots, courier readiness and private chat. They also cover
admin 2FA and lockout, permission revocation, blocking and appeals, verified-only reviews,
password reset, custom bouquet orders, moderation, search filters and account deletion.

## Money and currency

Amounts are integers in minor units (cents) of `BASE_CURRENCY`, and displayed prices include
tax (FR-5.11). `/fx/rates` lets clients show a display currency. The charge currency is the
base currency until a payment provider is chosen (FR-2.8, TBD-02).
