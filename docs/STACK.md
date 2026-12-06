# Drexa — APIs, Services and Tech Stack

> Covers both repos (`drexa-backend`, `drexa-frontend`) and the Azure deployment.
> Checked against the code and the live cluster on 2026-12-07.

```
Browser ── drexa.tokodoni.com (Next.js) ──┐
   │  Stripe.js · Google Identity ·       │ REST /api/v1/* + WebSocket
   │  Binance candles (REST + WS)         ▼
   └──────────────────────────────► api-drexa.tokodoni.com (Go API, 1 pod)
                                         │
             PostgreSQL 16 ◄─────────────┤──► Stripe (test) · Binance · Google tokeninfo
             (Azure Flexible Server)     │    Resend (email) · Twilio (SMS)
                                         └──► Tatum · PayPal · Didit (code only, off)
```

Production is a **demo exchange** (`DEMO_MODE=true`, Stripe test keys): balances are demo money
and nothing touches a blockchain.

---

## 1. Drexa's own API (Go backend)

- **Base URL:** `https://api-drexa.tokodoni.com/api/v1`.
- **Routes:** 62 under `/api/v1`, or 61 in demo mode (the Tatum webhook isn't registered). Two health checks sit outside `/api/v1`.
- **Details:** request and response shapes are in [`API.md`](API.md). The source of truth is
  [`cmd/server/routes.go`](../cmd/server/routes.go).

🔒 needs a JWT (cookie or `Authorization: Bearer`). 👑 also needs `role = admin`.

### Health
| Method | Path | Purpose |
|---|---|---|
| GET | `/healthz` | Liveness |
| GET | `/readyz` | Database reachable (readiness) |

### Auth (16)
| Method | Path | | Purpose |
|---|---|---|---|
| POST | `/auth/register` | | Create account (email + password ≥ 8) |
| POST | `/auth/login` | | Login; sets cookies, or returns a 2FA challenge |
| POST | `/auth/login/2fa` | | Finish login with a TOTP code |
| POST | `/auth/google` | | Login with a Google access token |
| POST | `/auth/refresh` | | Rotate the refresh token |
| POST | `/auth/logout` | | Revoke the refresh token, clear cookies |
| GET | `/auth/me` | 🔒 | Current user |
| POST | `/auth/logout/all` | 🔒 | Revoke all sessions |
| POST | `/auth/password/change` | 🔒 | Change password |
| POST | `/auth/otp/phone/send` | 🔒 | Send an SMS OTP (Twilio) |
| POST | `/auth/otp/phone/verify` | 🔒 | Verify the phone OTP |
| POST | `/auth/pin/set` | 🔒 | Set the trading PIN |
| POST | `/auth/pin/verify` | 🔒 | Check the trading PIN |
| POST | `/auth/2fa/setup` | 🔒 | Create a TOTP secret + QR URL |
| POST | `/auth/2fa/enable` | 🔒 | Turn 2FA on |
| POST | `/auth/2fa/disable` | 🔒 | Turn 2FA off |

### KYC (6)
| Method | Path | | Purpose |
|---|---|---|---|
| POST | `/kyc/submit` | 🔒 | Submit identity details |
| GET | `/kyc/status` | 🔒 | Own KYC status |
| GET | `/admin/kyc` | 👑 | List submissions |
| GET | `/admin/kyc/{id}` | 👑 | One submission |
| POST | `/admin/kyc/{id}/approve` | 👑 | Approve |
| POST | `/admin/kyc/{id}/reject` | 👑 | Reject |

### Spot trading (4)
| Method | Path | | Purpose |
|---|---|---|---|
| POST | `/orders` | 🔒 | Place a limit or market order |
| GET | `/orders` | 🔒 | Own orders |
| DELETE | `/orders/{orderID}` | 🔒 | Cancel an order |
| GET | `/trades` | 🔒 | Own fills |

### Payments and wallet (18)
| Method | Path | | Purpose |
|---|---|---|---|
| POST | `/payments/deposit/intent` | 🔒 | Create a Stripe PaymentIntent (returns `client_secret`) |
| POST | `/payments/deposit/verify` | 🔒 | Confirm a PaymentIntent and credit the wallet |
| POST | `/payments/webhook` | | Stripe webhook (signature-verified) |
| POST | `/wallet/deposit/webhook` | | Same Stripe webhook, older path |
| GET | `/wallet/balances` | 🔒 | All balances (available / locked) |
| GET | `/wallet/balances/{currency}` | 🔒 | One balance |
| GET | `/wallet/balance/{currency}` | 🔒 | Alias the frontend uses |
| POST | `/wallet/deposit` | 🔒 | Start a deposit: creates a payment session, returns the provider URL |
| POST | `/wallet/withdraw` | 🔒 | Fiat withdrawal request |
| GET | `/wallet/transactions` | 🔒 | Ledger history |
| POST | `/wallet/transfer` | 🔒 | Internal transfer to another user |
| GET | `/wallet/crypto/address/{currency}` | 🔒 | Deposit address (demo: fake `demo-…` address) |
| GET | `/wallet/crypto/assets` | 🔒 | Own crypto assets |
| POST | `/wallet/crypto/withdraw` | 🔒 | Crypto withdrawal (demo: simulated) |
| POST | `/wallet/crypto/webhook` | | Tatum deposit webhook. **Real mode only** |
| GET | `/admin/wallet/withdrawals` | 👑 | Withdrawal requests |
| POST | `/admin/wallet/withdrawals/{id}/approve` · `/reject` | 👑 | Approve or reject one (2 routes) |

### Market data (3, public)
| Method | Path | Purpose |
|---|---|---|
| WS | `/market/ws` | Live order-book snapshots + 24h tickers |
| GET | `/market/orderbook/{pairID}` | Order-book depth snapshot |
| GET | `/market/klines/{pairID}` | OHLCV candles (proxied from Binance) |

### P2P marketplace (15)
| Method | Path | | Purpose |
|---|---|---|---|
| GET | `/p2p/ads` | 🔒 | Browse active ads |
| GET | `/p2p/ads/mine` | 🔒 | Own ads |
| GET | `/p2p/ads/{id}` | 🔒 | One ad |
| POST | `/p2p/ads` | 🔒 | Create an ad (funds are reserved) |
| POST | `/p2p/ads/{id}/status` | 🔒 | Pause / resume / cancel (cancel refunds the rest) |
| POST | `/p2p/orders` | 🔒 | Take an ad; settles instantly on the internal ledger |
| GET | `/p2p/orders/mine` | 🔒 | Own orders |
| GET | `/p2p/orders/{id}` | 🔒 | One order |
| GET | `/p2p/orders/{id}/escrow` | 🔒 | Escrow status (always `completed`: no escrow) |
| POST | `/p2p/orders/{id}/paid` · `/release` · `/cancel` · `/dispute` | 🔒 | Legacy escrow steps: **409** (4 routes) |
| GET | `/admin/p2p/disputes` | 👑 | List disputes |
| POST | `/admin/p2p/disputes/{id}/resolve` | 👑 | Legacy: **409** |

### Called by the frontend, missing in the backend (404)
`/auth/verify-email`, `/auth/resend-otp`, `/auth/forgot-password`, `/auth/reset-password`,
`/kyc/details`, `/kyc/didit/session`.

---

## 2. Third-party APIs

### Live in production
| Service | Used by | What for | Endpoints |
|---|---|---|---|
| **Stripe** (test mode) | Backend + frontend | USD card deposits | Backend (`stripe-go`): PaymentIntents create/retrieve, signed webhooks. Frontend: Stripe.js + Elements |
| **Binance public market data** | Backend | 24h tickers pushed to the WebSocket, candle proxy, market-maker reference price | `data-api.binance.vision/api/v3/ticker/24hr`, `/klines`, `/ticker/price` (no key) |
| **Binance public market data** | Frontend | Price charts | REST `data-api.binance.vision/api/v3/klines`, WS `wss://data-stream.binance.vision/ws/<pair>@kline_<interval>` |
| **Google OAuth / Identity Services** | Frontend + backend | "Sign in with Google" | Frontend: `@react-oauth/google`. Backend: checks the token at `oauth2.googleapis.com/tokeninfo` (audience must equal `GOOGLE_CLIENT_ID`) |
| **Resend** | Backend | Transactional email | `api.resend.com/emails` |
| **Twilio** | Backend | SMS OTP for phone verification | `api.twilio.com/2010-04-01/Accounts/{sid}/Messages.json` |
| **Google Fonts** | Frontend | Inter, Roboto Mono (CSS import); Geist and Geist Mono (`next/font`, self-hosted at build) | `fonts.googleapis.com` |

### In the code but off in production
| Service | What it would do | Why it's off |
|---|---|---|
| **Tatum** (`api.tatum.io/v3`) | BTC/ETH HD-wallet deposit addresses, balances, deposit webhooks (`/v3/subscription`), withdrawals (`/v3/bitcoin/transaction`, `/v3/ethereum/transaction`) | Demo mode replaces it with `demo_crypto_provider.go`. Real use needs `DEMO_MODE=false` + `k8s/components/real-crypto` |
| **PayPal Payouts** (`/v1/oauth2/token`, `/v1/payments/payouts`) | Pay out USD withdrawals | Not wired: `NullDisbursementService` is used |
| **Didit** (`verification.didit.me/v3/session/`) | Hosted KYC (ID + liveness) | Not wired: no routes |
| **SendGrid** (`api.sendgrid.com/v3/mail/send`) | Email fallback when Resend isn't configured | No key set |
| **Firebase** | Nothing | Package installed in the frontend, never imported |
| **EVM escrow** (`P2PEscrow.sol`, go-ethereum) | On-chain P2P escrow | Unwired: P2P settles on the internal ledger |

---

## 3. Infrastructure and platform services

| Service | Role |
|---|---|
| **Azure Kubernetes Service** | Cluster `drexa`, australiaeast, Free tier, one ARM64 node `Standard_B2pls_v2`. Runs backend, frontend, Traefik, cert-manager |
| **Azure Container Registry** | `drexaacr3grtx` (Basic); `backend` and `frontend` images, `linux/arm64` |
| **Azure Database for PostgreSQL – Flexible Server** | `drexa-pg-3grtx`, B1ms, PostgreSQL 16, TLS `verify-full`, firewall allows only the cluster's outbound IP |
| **Azure Public IP + Standard Load Balancer** | Static IP `drexa-ip` in front of Traefik |
| **Azure Managed Identity + GitHub OIDC** | `drexa-github`: CI deploys without stored keys |
| **Traefik** (Helm chart 43.1.0) | Ingress for both hosts, HTTP→HTTPS redirect, long-lived WebSockets |
| **cert-manager** (v1.21.3) + **Let's Encrypt** | One TLS certificate per host (HTTP-01) |
| **Cloudflare DNS** | Zone `tokodoni.com`: A records for `drexa` and `api-drexa`, DNS only (no proxy) |
| **GitHub Actions** | Backend: push to `main` → unit tests → ARM build → ACR → `kubectl apply -k k8s`. Frontend: same on `master` |
| **Cloudflare Tunnel** (local only, opt-in) | `docker compose --profile tunnel up` exposes a local stack for webhooks |

Domains: `https://drexa.tokodoni.com` (web), `https://api-drexa.tokodoni.com` (API).

---

## 4. Tech stack

### Backend (`drexa-backend`)
| Concern | Choice |
|---|---|
| Language | Go 1.26 |
| Architecture | Modular monolith, one binary; domains wired by adapters in `cmd/server/server.go` |
| HTTP | Standard library `net/http.ServeMux` (method patterns), custom CORS and request-ID middleware |
| WebSocket | `gorilla/websocket` (market hub) |
| Database | PostgreSQL 16 via GORM + pgx v5 |
| Migrations | `golang-migrate` v4, embedded, run at startup |
| Config | Viper + godotenv; `*_FILE` secret files |
| Auth | JWT HS256 (`golang-jwt/jwt/v5`), bcrypt (`x/crypto`), TOTP 2FA (`pquerna/otp`), HttpOnly cookies |
| Logging | zerolog (JSON in production) |
| Payments | `stripe-go` v78 |
| Matching engine | In-memory, price-time priority, red-black tree order book (`pkg/redblacktree`) |
| Market maker | House bot quoting `*_USDT` pairs around the Binance price every 5 s |
| IDs | `google/uuid` |
| Blockchain (unused) | `go-ethereum` for the unwired escrow client; Hardhat + Solidity in `contracts/` |

### Frontend (`drexa-frontend`)
| Concern | Choice |
|---|---|
| Framework | Next.js 16 (App Router, `output: 'standalone'`), React 19 + React Compiler |
| Language | TypeScript 5 |
| UI | Tailwind CSS v4, shadcn/ui on Radix UI, lucide-react icons, Motion animations |
| Data | `fetch` wrapper in `lib/api.ts` (cookies, auto-refresh on 401) + TanStack Query v5 |
| Forms | react-hook-form + zod |
| Dates | date-fns, react-day-picker |
| Payments | `@stripe/stripe-js` + `@stripe/react-stripe-js` |
| Google login | `@react-oauth/google` |
| Lint | ESLint 9 + `eslint-config-next` |

### Build, deploy and test
| Concern | Choice |
|---|---|
| Containers | Multi-stage Dockerfiles. Backend: `golang:1.26.1` → `alpine:3.21`, non-root, :8080. Frontend: `node:20-alpine`, Next standalone, non-root, :3000 |
| Image builds | `docker buildx --platform linux/arm64` locally, or GitHub's `ubuntu-24.04-arm` runners |
| Kubernetes config | Kustomize (`k8s/` in each repo, `k8s/edge/` shared); Helm for Traefik and cert-manager |
| Local stack | Docker Compose: `postgres:16-alpine`, the API, `nginx:alpine`, optional `cloudflared` |
| Tests | Go unit tests (matching, auth, wallet, middleware, config) in CI; black-box tests against a live deployment (`go test -tags e2e ./e2e`: `TestE2E`, `TestEndpoints`) |
