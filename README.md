# Drexa Backend

Go API for the Drexa crypto exchange: auth & KYC, custodial wallets (Stripe for USD,
Tatum for crypto), an in-memory spot matching engine with a house market maker,
a real-time market WebSocket, and a P2P marketplace.

- Architecture, integrations and known gaps: [`CLAUDE.md`](CLAUDE.md)
- API reference: [`docs/API.md`](docs/API.md)
- APIs, services and tech stack (both apps + Azure): [`docs/STACK.md`](docs/STACK.md)
- Azure (AKS) deployment: [`k8s/README.md`](k8s/README.md)

## Quick start

Requirements: Go 1.26+, Docker.

```bash
cp .example-env .env           # fill in the values you need
docker compose up postgres -d  # PostgreSQL 16 on :5432
go run ./cmd/server            # API on http://localhost:8080, migrations run automatically
```

Check it: `curl localhost:8080/healthz`.

Most integrations are optional for local work. Stripe falls back to a no-op when
`STRIPE_SECRET_KEY` is empty; email/SMS need Resend (or SendGrid) and Twilio keys.

## Docker

```bash
docker compose up --build      # postgres + server + nginx (add --profile tunnel for the Cloudflare tunnel)
docker build --target final -t drexa-backend .
```

The image is a static Go binary on Alpine, running as a non-root user on port 8080.
Build with `--platform=linux/amd64` when building on ARM for an amd64 cluster.

## Tests

```bash
go test ./internal/matching/...
```

`internal/p2p/chain/escrow_integration_test.go` needs a local EVM node and belongs to the
on-chain escrow, which the server doesn't currently use.

## Webhooks in local dev

Stripe and Tatum must reach your machine. Either use the Cloudflare tunnel in `compose.yaml`,
or `stripe listen --forward-to localhost:8080/api/v1/payments/webhook` for Stripe.
