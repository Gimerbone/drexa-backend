# Drexa Backend — Context

> This repository contains only the Go backend. The Next.js frontend lives in `../drexa-frontend`.
> Last reviewed against the code: 2026-12-06.

## What it is

Crypto spot exchange + P2P marketplace API: auth/KYC, custodial wallets (USD via Stripe,
crypto via Tatum), an in-memory matching engine with a house market maker, and a
real-time market WebSocket.

## Architecture

- **Modular monolith** — one binary (`cmd/server`). Domains live in `internal/<domain>/`
  with `domain.go` (types + interfaces), `handler.go`, `usecase/`, `repository/`, `service/`.
- **Domains never import each other.** `cmd/server/server.go` wires them with small adapters
  (`orderWalletAdapter`, `p2pWalletAdapter`, `kycUserServiceAdapter`, `depthSourceAdapter`, …).
- **Routing:** stdlib `net/http.ServeMux` with method patterns, all in `cmd/server/routes.go`.
  Middleware: CORS → request ID → per-route `JWTMiddleware` / `RequireRole`.
- **State that lives in memory** (and is lost on restart): order books / matching engine
  (`internal/matching`, red-black tree in `pkg/redblacktree`), market WebSocket hub,
  ticker cache, market-maker loop.

### ⚠️ Invariants

1. **Run exactly one instance.** Two processes = two independent order books and two market makers.
   The K8s Deployment is `replicas: 1` + `strategy: Recreate` for this reason.
2. **Startup cancels every open order** (`orderService.CleanupOpenOrders`) and releases locked
   balances, because the in-memory book is empty after a restart. Any restart/deploy does this.
3. **House account** `00000000-0000-0000-0000-000000000001` is created on startup and its balances
   are topped up synthetically (`houseTreasury`). It is not backed by real deposits.

## Tech stack

| Concern | Choice |
|---|---|
| Language | Go 1.26 |
| DB | PostgreSQL 16 via GORM (pgx); no Redis, no MySQL |
| Migrations | golang-migrate, embedded (`migrations/embed.go`), auto-run on startup |
| Config | `pkg/config` — Viper `AutomaticEnv` + optional `.env` (godotenv). Real env vars win. |
| Auth | JWT HS256 access token (15m) + refresh token (7d, hashed in PG), set as `HttpOnly; Secure; SameSite=None` cookies; bcrypt; TOTP 2FA (pquerna/otp); trading PIN |
| Logging | zerolog — console in `development`, JSON otherwise; `X-Request-ID` middleware |
| WebSocket | gorilla/websocket |
| Payments | stripe-go v78 |
| Blockchain | go-ethereum (only used by the currently-unwired escrow code) |

## External services

| Service | Purpose | Status in `server.go` |
|---|---|---|
| Stripe | USD deposits (PaymentIntent + signed webhook) | ✅ when `STRIPE_SECRET_KEY` set, else null service |
| Tatum | Per-user crypto deposit addresses (HD xpub), deposit webhooks, crypto withdrawals | ✅ |
| Binance public data API | 24h tickers (polled → WS), klines proxy (`/market/klines`) | ✅ |
| Resend → SendGrid fallback | Email OTP / notifications | ✅ Resend if `RESEND_API_KEY` set |
| Twilio | SMS OTP | ✅ |
| Google OAuth | `POST /auth/google` — access token checked with Google tokeninfo; its audience must equal `GOOGLE_CLIENT_ID` (unset = Google login refused) | ✅ |
| PayPal Payouts | USD withdrawals | ❌ code in `wallet/service/paypal_disbursement_service.go`, but server wires `NullDisbursementService` |
| Didit | Hosted KYC | ❌ code in `kyc/service/didit_service.go`, not wired (handler gets `nil`, no routes) |
| P2PEscrow.sol (EVM) | On-chain P2P escrow | ❌ removed from wiring; P2P now settles on the internal ledger. Only `ESCROW_CONFIRM_TIMEOUT` is still read (used as the P2P order timeout) |

KYC notifications use a mock service.

## Project structure

```
cmd/
  server/            main.go (config → DB → migrate → server), server.go (wiring), routes.go
  escrow-deploy/     deploys P2PEscrow.sol from Go (escrow currently unused)
  generate-wallets/  helper to generate Tatum wallets / xpubs
internal/
  auth/              register/login/google/refresh/logout, 2FA, PIN, phone OTP, middleware
  kyc/               submit + status, admin list/approve/reject (Didit code present, unwired)
  wallet/            balances, transactions, Stripe deposits, withdrawals, transfer, crypto (Tatum)
  order/             order service, REST handlers, matching adapter, pair repository
  matching/          in-memory order book + engine (has tests)
  marketmaker/       house liquidity bot on *_USDT pairs
  market/            WebSocket hub, order-book feed, Binance ticker feed, klines proxy
  p2p/               ads, orders, disputes (chain/ = unwired on-chain escrow client)
  platform/          postgres, migrate, middleware (CORS, request ID)
  config/, tatum/    ⚠️ dead code — nothing imports them (server uses pkg/config)
pkg/                 config, logger, jwt, password, apperr, redblacktree, utils
migrations/          000001_init, 000002_add_paypal_email, 000013–000017 (gaps are intentional/historical)
contracts/           Hardhat project for P2PEscrow.sol (not used by the running server)
k8s/                 AKS manifests (backend app) + runbook (k8s/README.md)
k8s/edge/            Traefik values, Let's Encrypt issuer, Ingress for backend AND frontend
docs/API.md          HTTP/WebSocket API reference
docs/STACK.md        every API, third-party service and technology used (backend, frontend, Azure)
e2e/                 black-box end-to-end test of a running deployment (`go test -tags e2e ./e2e`)
```

Entities: users, refresh tokens, OTP codes (auth) · KYC submissions · wallets, transactions,
deposits, withdrawal requests, crypto addresses (wallet) · coins, trading pairs (market) ·
orders, trades · P2P ads, orders, disputes. **Migrations are the source of truth for columns.**

## Local development

```bash
cp .example-env .env              # fill in values
docker compose up postgres -d     # Postgres on :5432
go run ./cmd/server               # API on :8080, migrations auto-run
go test ./internal/matching/...   # matching engine tests
```

`docker compose up` also starts the server and nginx. The Cloudflare tunnel (public URL for webhooks)
is opt-in: `docker compose --profile tunnel up`, with `CLOUDFLARE_TUNNEL_TOKEN` in `.env`.

## Deployment

Target: **Azure (Azure for Students)**, resource group `rg-drexa`, australiaeast — AKS
cluster `drexa` (Free tier, one **ARM64** node `Standard_B2pls_v2`), PostgreSQL Flexible Server
`drexa-pg-3grtx` (B1ms, PG 16, TLS `verify-full`, firewall = cluster outbound IP), ACR
`drexaacr3grtx`, Traefik + cert-manager (Let's Encrypt) on static IP `drexa-ip` for both
apps (`k8s/edge/`). Cloudflare DNS points both hosts at that IP (DNS only).
Full runbook: [`k8s/README.md`](k8s/README.md). CI: `.github/workflows/deploy-aks.yml`
(push to `main` → test, build on an ARM runner, push, `kubectl apply -k k8s`), authenticated
via OIDC to the managed identity `drexa-github` (no stored keys).

The subscription only allows four regions and has no x86 quota there: **images must be
`linux/arm64`**, and `az acr build` is blocked (build with buildx or in CI). See the runbook.

Runtime behaviour that exists for deployment:
- `GET /healthz` (liveness) and `GET /readyz` (DB ping); the server handles SIGTERM.
- `LegacyAPIPrefix` middleware serves `/x` as `/api/v1/x`, replacing the old nginx rewrite,
  so clients configured with the bare host keep working.
- Any secret in `pkg/config/file_secrets.go` can be given as `KEY_FILE=/path`. Secrets come
  from the `drexa-backend-secrets` Kubernetes Secret.
- **`DEMO_MODE` defaults to `true`, and production runs it.** Real money needs `DEMO_MODE=false`
  explicitly, and demo mode refuses to start with a live Stripe key or BTC/ETH master private keys.
  In demo mode `wallet/service/demo_crypto_provider.go` replaces Tatum:
  fake `demo-…` deposit addresses, simulated withdrawals, no keys, no blockchain calls, and the
  crypto webhook route is not registered. With Stripe test keys, every balance is demo money.
  Real crypto = the off-by-default kustomize component `k8s/components/real-crypto`.

## Known gaps

- **Frontend calls routes that don't exist here:** `/auth/verify-email`, `/auth/resend-otp`,
  `/auth/forgot-password`, `/auth/reset-password`, `/kyc/details`, `/kyc/didit/session`.
  Those frontend flows return 404 until implemented (or the frontend is changed).
- **Before real crypto** (`DEMO_MODE=false`): BTC/ETH withdrawals are broadcast immediately
  (no admin approval, no limits), and `POST /wallet/crypto/webhook` is unauthenticated (anyone
  can post a fake deposit). With Stripe test keys and the synthetic house market maker, test-card
  deposits could become real on-chain withdrawals.
- Balances are `int64` smallest units, and ETH/BNB use wei. So one wallet holds at most ~9.2 ETH.
- No rate limiting, no idempotency keys, no audit log.
- Ledger is single-entry (`transactions` rows with balance before/after), not double-entry.
- P2P amounts are float64 (converted with `order.SmallestUnitFactor`, rounded). `CreateOrder` is not
  one transaction: two concurrent orders can both pass the remaining-amount check and overfill an ad.
- **Fiat withdrawals complete instantly:** `NullDisbursementService` reports success, so the balance
  is deducted and nobody is paid; admin approve/reject never sees a pending request. Fine for demo
  money; wire PayPal (or keep requests pending) before real money.
- P2P orders settle at creation, so `/p2p/orders/{id}/paid|release|cancel|dispute` and dispute
  resolution return 409. The frontend still has buttons for that escrow flow.

## Roadmap status

`[x]` done · `[~]` partial · `[ ]` not started

- [x] Foundation — layout, config, Postgres + migrations, logging/request ID
- [x] Auth — email/password, Google, JWT + refresh rotation, 2FA TOTP, trading PIN, phone OTP, RBAC
- [~] KYC — internal submit/approve/reject done; Didit integration not wired
- [x] Wallet — multi-currency balances with available/locked, Stripe deposits, Tatum crypto deposits/withdrawals
- [~] Fiat withdrawal — request + admin approve/reject done; PayPal payout not wired
- [ ] Double-entry ledger
- [x] Market data — Binance ticker polling, klines proxy, WebSocket hub
- [x] Matching engine — price-time priority, balance lock/unlock, atomic settlement, house market maker
- [~] Order-book feed — full snapshots over WS (no diffs / sequence numbers)
- [x] P2P — ads, orders, paid/release/cancel, disputes + admin resolution (internal ledger settlement)
- [ ] Coin/pair admin CRUD
- [ ] Hardening — rate limiting, idempotency, audit log, withdrawal whitelist
