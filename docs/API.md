# Drexa Backend — API Reference

Base URL: `https://api-drexa.tokodoni.com/api/v1` (local: `http://localhost:8080/api/v1`).
Source of truth: [`cmd/server/routes.go`](../cmd/server/routes.go). Request/response shapes
live in each domain's `handler.go`.

## Conventions

- JSON in and out. Errors: `{ "error": "..." }`. Simple successes: `{ "message": "..." }`.
- **Auth** — 🔒 routes need an access token, read from (in order):
  1. `Authorization: Bearer <token>` header
  2. `access_token` cookie
- Login, Google login and refresh set two cookies, all `HttpOnly; Secure; SameSite=None`:
  - `access_token`: 15 minutes, `Path=/`.
  - `refresh_token`: 7 days, `Path=/api/v1/auth` (sent only to refresh and logout; logout revokes it).

  Browsers must send requests with `credentials: 'include'`, and the origin must be in `CORS_ALLOWED_ORIGINS`.
- **Admin** — 👑 routes also require `role = admin`.
- **Money** — fiat amounts are integer **cents** (`5000` = $50.00).
- **2FA** — when enabled, `POST /auth/login` returns `{ "requires_2fa": true, "challenge_token": "..." }`
  instead of cookies. Finish with `POST /auth/login/2fa`. Challenge tokens are rejected
  by every other protected route.

## Health (outside `/api/v1`)

| Method | Path | Purpose |
|---|---|---|
| GET | `/healthz` | Process is up (liveness) |
| GET | `/readyz` | Database reachable (readiness); `503` if not |

## Auth

| Method | Path | Auth | Notes |
|---|---|---|---|
| POST | `/auth/register` | — | `{ email, phone, password }` → `201 { user_id, message }` |
| POST | `/auth/login` | — | `{ email, password }` → cookies, or 2FA challenge |
| POST | `/auth/login/2fa` | — | challenge token + TOTP code → cookies |
| POST | `/auth/google` | — | Google OAuth access token → cookies. The token must be issued to `GOOGLE_CLIENT_ID` and carry a verified email |
| POST | `/auth/refresh` | cookie | Rotates refresh token, sets new cookies |
| POST | `/auth/logout` | cookie | Revokes current refresh token, clears cookies |
| GET | `/auth/me` | 🔒 | Current user |
| POST | `/auth/logout/all` | 🔒 | Revoke all sessions |
| POST | `/auth/password/change` | 🔒 | |
| POST | `/auth/otp/phone/send` | 🔒 | SMS OTP via Twilio |
| POST | `/auth/otp/phone/verify` | 🔒 | |
| POST | `/auth/pin/set` | 🔒 | Trading PIN |
| POST | `/auth/pin/verify` | 🔒 | |
| POST | `/auth/2fa/setup` | 🔒 | → `{ secret, qr_code_url }` |
| POST | `/auth/2fa/enable` | 🔒 | Confirm with a TOTP code |
| POST | `/auth/2fa/disable` | 🔒 | |

## KYC

| Method | Path | Auth | Notes |
|---|---|---|---|
| POST | `/kyc/submit` | 🔒 | Submit KYC data |
| GET | `/kyc/status` | 🔒 | |
| GET | `/admin/kyc` | 👑 | List submissions |
| GET | `/admin/kyc/{id}` | 👑 | |
| POST | `/admin/kyc/{id}/approve` | 👑 | Raises user's KYC level |
| POST | `/admin/kyc/{id}/reject` | 👑 | |

## Orders & trades (spot)

| Method | Path | Auth | Notes |
|---|---|---|---|
| POST | `/orders` | 🔒 | `{ pair_id, side: buy\|sell, type: market\|limit, quantity, price? }` |
| GET | `/orders` | 🔒 | User's orders (optional pair filter) |
| DELETE | `/orders/{orderID}` | 🔒 | Cancel; releases locked balance |
| GET | `/trades` | 🔒 | User's trades |

## Payments (Stripe) & wallet

| Method | Path | Auth | Notes |
|---|---|---|---|
| POST | `/payments/deposit/intent` | 🔒 | Creates PaymentIntent → `client_secret` for Stripe.js |
| POST | `/payments/deposit/verify` | 🔒 | Explicitly verify a PaymentIntent after redirect |
| POST | `/payments/webhook` | Stripe signature | Credits wallet. Configure in Stripe dashboard only |
| POST | `/wallet/deposit/webhook` | Stripe signature | Alias of the above |
| GET | `/wallet/balances` | 🔒 | All currencies |
| GET | `/wallet/balances/{currency}` | 🔒 | |
| GET | `/wallet/balance/{currency}` | 🔒 | Singular alias used by the frontend |
| POST | `/wallet/deposit` | 🔒 | |
| POST | `/wallet/withdraw` | 🔒 | Fiat withdrawal request → admin review (payout provider currently a no-op) |
| GET | `/wallet/transactions` | 🔒 | Paginated history |
| POST | `/wallet/transfer` | 🔒 | Internal transfer |
| GET | `/admin/wallet/withdrawals` | 👑 | |
| POST | `/admin/wallet/withdrawals/{withdrawal_id}/approve` | 👑 | |
| POST | `/admin/wallet/withdrawals/{withdrawal_id}/reject` | 👑 | Releases the lock |

## Crypto wallet (Tatum)

With `DEMO_MODE=true` (production today), crypto is simulated. Addresses are fake `demo-…`
strings, withdrawals only move demo balances, and the webhook route is not registered.

| Method | Path | Auth | Notes |
|---|---|---|---|
| GET | `/wallet/crypto/address/{currency}` | 🔒 | Per-user deposit address (derived from master xpub) |
| GET | `/wallet/crypto/assets` | 🔒 | |
| POST | `/wallet/crypto/withdraw` | 🔒 | On-chain withdrawal |
| POST | `/wallet/crypto/webhook` | — | Tatum deposit notifications (`TATUM_WEBHOOK_BASE_URL` + this path) |

## Market data (public)

| Method | Path | Notes |
|---|---|---|
| GET | `/market/orderbook/{pairID}` | Depth snapshot of the internal book |
| GET | `/market/klines/{pairID}` | OHLCV proxied from Binance |
| GET (WS) | `/market/ws` | Streams JSON messages with `type: "orderbook"` (internal depth, full snapshot) and `type: "ticker"` (24h stats from Binance). Server pings every ~54s. |

## P2P marketplace

| Method | Path | Auth | Notes |
|---|---|---|---|
| GET | `/p2p/ads` | 🔒 | List (filters via query) |
| POST | `/p2p/ads` | 🔒 | Create ad |
| GET | `/p2p/ads/mine` | 🔒 | |
| GET | `/p2p/ads/{id}` | 🔒 | |
| POST | `/p2p/ads/{id}/status` | 🔒 | `active` / `paused` / `cancelled` (cancel refunds what the ad still holds; cancelled and completed ads are final → 409) |
| POST | `/p2p/orders` | 🔒 | Create order: settles on the internal ledger at once (status `released`) |
| GET | `/p2p/orders/mine` | 🔒 | |
| GET | `/p2p/orders/{id}` | 🔒 | |
| GET | `/p2p/orders/{id}/escrow` | 🔒 | Always `completed` (no escrow: orders settle instantly) |
| POST | `/p2p/orders/{id}/paid` | 🔒 | 409: left over from the escrow flow |
| POST | `/p2p/orders/{id}/release` | 🔒 | 409: left over from the escrow flow |
| POST | `/p2p/orders/{id}/cancel` | 🔒 | 409: left over from the escrow flow |
| POST | `/p2p/orders/{id}/dispute` | 🔒 | 409: left over from the escrow flow |
| GET | `/admin/p2p/disputes` | 👑 | |
| POST | `/admin/p2p/disputes/{id}/resolve` | 👑 | 409: left over from the escrow flow |

## Not implemented (frontend calls these, backend returns 404)

`POST /auth/verify-email`, `POST /auth/resend-otp`, `POST /auth/forgot-password`,
`POST /auth/reset-password`, `POST /kyc/details`, `POST /kyc/didit/session`.
