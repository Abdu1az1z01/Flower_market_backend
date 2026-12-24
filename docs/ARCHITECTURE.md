# Architecture & requirement traceability

## Layers (SAD §3.1, §4.1)

```
Angular Web / Flutter Mobile
        │  HTTPS REST/JSON (/api/v1)
        ▼
internal/httpapi    routing · strict DTO decoding · JWT authentication · coarse access gates
                    (public / user / shopper / florist / admin / super) · rate limiting ·
                    request id · logging · panic recovery · CORS · security headers
        ▼
internal/service    business modules — every rule, ownership check and permission check
        ▼
internal/repository typed repositories, collection names, index definitions
        ▼
internal/datastore  MongoDB driver  (+ in-memory implementation for tests/demo)
        ▼
MongoDB · object storage                internal/adapters → payment · delivery · maps ·
                                                            push · email · storage · FX
```

The access gate in the HTTP layer is only a first filter. The service layer always re-checks
roles, ownership and admin permissions against the database (SAD §1.3: no trust in client
checks). Roles are read from the user record on every request, so switching the UI between
Marketplace and Seller Dashboard can never grant rights (NFR-2.2).

## Modules (SAD §4.2 → files)

| SAD module | Code |
|---|---|
| Authentication & account | `service/auth.go` |
| Administration & permissions | `service/admin.go` (admins, permissions, audit, stats) |
| User & profile | `service/account.go` |
| Seller verification / onboarding | `service/onboarding.go` |
| Shop management, catalog & categories | `service/catalog.go` |
| Search & recommendations | `service/search.go` |
| Cart & favorites | `service/cart.go` |
| Order management, pickup, aggregation | `service/checkout.go`, `service/orders.go` |
| Delivery management | `service/payments.go` (partner events), `adapters` |
| Payments & refunds | `service/payments.go` |
| Reviews, reports, appeals | `service/social.go` |
| Custom bouquet | `service/custom.go` |
| Chat & notifications | `service/chat.go` |
| Seller dashboard (stats, reviews, payouts) | `service/seller.go` |
| Audit & security logging | `service/service.go` (`audit`, `securityEvent`) |

## Collections (SRS §6, SAD §5.1)

All collections from the documents: `users`, `adminPermissions`, `floristVerifications`,
`shops`, `categories`, `products`, `carts`, `favorites`, `orders`, `suborders`, `deliveries`,
`payments`, `sellerPayouts`, `reviews`, `reports`, `appeals`, `customBouquetRequests`,
`customBouquetOrders`, `conversations`, `messages`, `notifications`, `auditLogs`.

The security and storage design needs a few more:

* `sessions` — refresh tokens (hashed)
* `passwordResets` — single-use tokens (hashed)
* `files` — object storage metadata and ownership
* `deviceTokens` — push tokens
* `securityEvents` — sign-in and security log

Unique indexes enforce the document constraints:

* `shops.ownerId` — one shop per user
* `reviews (customerId, productId, suborderId)` — one review per purchase
* `deliveries.masterOrderId` — at most one combined delivery per order
* `carts.customerId` — one active cart
* `users.email` and `users.phone`
* `orders (customerId, idempotencyKey)` — retry-safe checkout

## Status model (SRS §3.6)

Master Order: `pending → confirmed → preparing → ready_for_pickup → out_for_delivery → delivered`,
or `cancelled`.
Suborder: `pending → accepted → preparing → ready → picked_up → completed`, or `cancelled`.

The Master Order status is **derived** (`domain.AggregateOrderStatus`) from its suborders and
the delivery:

* `pending` — online payment not confirmed yet.
* `confirmed` — paid, or placed with COD.
* `preparing` — any shop has started.
* `ready_for_pickup` — every active suborder is Ready. For delivery, this is the moment the
  courier is dispatched (FR-4.8).
* `out_for_delivery` — the courier is collecting or on the way.
* `delivered` — the partner confirmed delivery; for pickup, every shop's part was collected.

The transition matrix (TBD-07) is in `domain/status.go`, and anything not listed is rejected:

* Florists: accept / start / ready, and for pickup, hand over to the customer.
* Courier events: picked up and completed (delivery).
* Customers: cancel any time before the courier collects (FR-5.8). After collection, the
  cancellation needs the delivery partner and goes to support (TBD-03).

## Requirement traceability

| Requirement | Where | Test |
|---|---|---|
| FR-1.1 Customer-only registration, unique email/phone | `auth.go Register` | `TestRegisterCustomerOnly` |
| FR-1.2, FR-3.11 Become a Seller, one shop, same id | `onboarding.go BecomeSeller` | `TestBecomeSellerIdempotent` |
| FR-1.3 Admins notified on seller activation only | `BecomeSeller → notifyAdmins` | ″ |
| FR-1.4 Super Admin created at setup | `cmd/seed-superadmin`, `EnsureSuperAdmin` | `TestAdminSecurity` |
| FR-1.5, FR-1.6 Admins & permissions by Super Admin | `admin.go CreateAdmin/SetAdminPermissions` | `TestAdminSecurity` |
| FR-1.7 Admin 2FA (TOTP) | `auth.go startAdminChallenge/VerifyTwoFactor` | `TestAdminSecurity`, `TestHTTPFlow` |
| FR-1.8 5 attempts → 15 min lock | `auth.go loginFailed` | `TestAdminSecurity` |
| FR-1.9 Single-use, time-limited reset link | `auth.go ForgotPassword/ResetPassword` | `TestPasswordResetSingleUse` |
| FR-1.10 Block revokes sessions | `admin.go BlockUser`, token version | `TestBlockAndAppeal` |
| FR-2.1–2.3 Catalog, guest cart, combined filters | `search.go`, `cart.go MergeCart` | `TestSearchFiltersAndDistance`, `TestOwnShopPurchaseBlocked` |
| FR-2.4 Favorites synced | `cart.go Favorites` | — |
| FR-2.5 Map, route | `SearchShops(mapOnly)`, `ShopView.routeUrl` | `TestSearchFiltersAndDistance` |
| FR-2.6 Profile, Seller Dashboard switch | `account.go`, `UserView.isSeller` | `TestBecomeSellerIdempotent` |
| FR-2.7, FR-2.8 EN/RU, display currency | `preferences.language/currency`, `/fx/rates` | — |
| FR-2.9 Recommendations | `search.go Recommendations` | `TestSearchFiltersAndDistance` |
| FR-3.1–3.8 Products, variants, 1–10 images, discounts, immediate publish, moderation | `catalog.go`, `admin.go ModerateProduct` | `TestProductRulesAndModeration` |
| FR-3.9, FR-3.10 Shop profile, map point | `catalog.go UpdateMyShop` | — |
| FR-4.1 Own-shop purchases rejected everywhere | `cart.go checkItem`, `checkout.go`, `custom.go` | `TestOwnShopPurchaseBlocked` |
| FR-4.2–4.4 Master Order + Suborders + snapshots | `checkout.go PlaceOrder` | `TestCheckoutAggregatesAndIsIdempotent` |
| FR-4.5, FR-4.6 One method, per-shop pickup slot | `checkout.go validateSlot` | `TestPickupPerShop` |
| FR-4.7–4.10 One courier after all Ready, one fee, zones | `orders.go recompute`, `adapters.MockDelivery` | `TestCombinedDeliveryWaitsForAllReady` |
| FR-4.11 Tracking when supported | `orders.go Tracking` | — |
| FR-5.1–5.4 Card & COD, one payment, no card data | `checkout.go`, `payments.go` | `TestOnlinePaymentAndRefund`, `TestCombinedDelivery…` |
| FR-5.6, FR-5.10 Full refund on full cancellation | `payments.go cancelPayment` | `TestOnlinePaymentAndRefund` |
| FR-5.8, FR-5.9 Cancel before delivery; unfulfillable choice | `orders.go CancelOrder/ReportUnfulfillable/Decide` | `TestUnfulfillableDecision` |
| FR-5.11 Prices include tax | `QuoteView.taxIncluded` | `TestCheckoutAggregates…` |
| FR-7.1, FR-7.2 Verified reviews, one per purchase | `social.go CreateReview` + unique index | `TestReviewsVerifiedOncePerPurchase` |
| FR-7.3 Reports | `social.go CreateReport`, `admin.go ResolveReport` | — |
| FR-7.4 Appeals (also for blocked users) | `social.go BlockedAppeal/ShopAppeal`, `admin.go DecideAppeal` | `TestBlockAndAppeal` |
| FR-8.1–8.3 Custom bouquet, offer, separate order | `custom.go` | `TestCustomBouquetSeparateOrder` |
| FR-8.4–8.7 Private chat, text + photos | `chat.go` | `TestChatPrivacy` |
| FR-9.1, FR-9.2 In-app + push notifications by role | `service.go notify/notifyAdmins` | several |
| FR-9.3 Audit of admin actions | `service.go audit` | `TestAdminSecurity` |
| FR-9.4, FR-9.5 Account deletion / anonymisation | `account.go DeleteAccount` | `TestDeleteAccount` |
| NFR-1.3 Paging, indexes | `repository.Paging`, `repository.Indexes` | — |
| NFR-2.1 bcrypt | `security.HashPassword` | — |
| NFR-2.4 Input validation, NoSQL injection | strict JSON decode, typed filters, `regexp.QuoteMeta` for search | `TestHTTPFlow` |
| NFR-2.5 File type/size | `service/files.go` | `TestChatPrivacy` |
| NFR-3.3 Consistent order writes | `Store.WithTx` (MongoDB transactions) | CI on replica set |
| NFR-3.4 Idempotent callbacks | `claimEvent` on payments and deliveries | `TestOnlinePaymentAndRefund`, `TestCombinedDelivery…` |
| NFR-5.3 Layered, OpenAPI | this layout, `/api/v1/openapi.json` | `TestHTTPFlow` |
| NFR-5.4 Logging | JSON `slog`, `securityEvents` | — |

**CSRF (NFR-2.4).** The API authenticates with an `Authorization: Bearer` header and sets no
cookies, so browsers can't attach credentials to cross-site requests. CORS is limited to the
configured web origins.

## Defaults chosen for TBD items

The documents leave these open. Each is implemented as the safest reasonable default, isolated
so it can change later, and never presented to users as an agreed rule.

| TBD | Default in code | Where to change |
|---|---|---|
| TBD-02 payment provider, charge currency, commission, payouts | Mock hosted checkout; charge in `BASE_CURRENCY`; `sellerPayouts` recorded on completion with `COMMISSION_PERCENT` (0 by default); no real settlement | `adapters.Payments`, config |
| TBD-02 COD for pickup | Off (`ALLOW_COD_FOR_PICKUP=false`) | config |
| TBD-03 partial refunds, cancel after courier pickup | No automatic partial refund; order flagged `refundReviewRequired`; cancellation after collection refused for support handling | `orders.go Decide`, `domain.OrderCancellableByCustomer` |
| TBD-04/05 delivery, maps, push, email, storage, FX | Mock delivery (zones, base + km + extra-shop fee), haversine maps, log push/email with dev outbox, local disk storage, static FX rates | `internal/adapters` |
| TBD-06 2FA channel; customer brute-force limits | TOTP authenticator (as in the hi-fi design); customers 10 failures → 5 min | config |
| TBD-07 transition matrix, timeouts | Strict matrix in `domain/status.go`; no automatic timeouts | `domain/status.go` |
| TBD-07 merge of two carts | Guest lines added to the account cart, quantities summed (max 20) | `cart.go MergeCart` |
| TBD-08 custom bouquet fulfilment/cancellation | Card payment only; pickup or shop delivery; cancel until preparation starts, full refund if paid | `custom.go` |
| TBD-09 retention periods | Nothing is purged automatically; deletion anonymises personal data and keeps financial records | `account.go` |
| TBD-11 deletion with active orders, seller-only suspension | Deletion refused while orders/sales are open; shop suspension is separate from account blocking | `account.go`, `admin.go` |
| FR-1.5 admin deactivation | Not implemented (Super Admin can revoke every permission and reset 2FA) | `admin.go` |
| US-A10 platform statistics | Proposed metrics behind permission `stats` | `admin.go PlatformStats` |
