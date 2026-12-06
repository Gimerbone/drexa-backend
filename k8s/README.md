# Deploying Drexa to Azure (AKS)

```
 Browser ──► Cloudflare DNS (A records, DNS only) ──► static IP "drexa-ip" (Azure Standard LB)
                                                          │
 ┌──────── AKS "drexa" (australiaeast, Free tier, 1× ARM64 Standard_B2pls_v2) ───────────┐
 │  traefik     Traefik ingress, HTTP→HTTPS, WebSockets (no read timeout)               │
 │  cert-manager  Let's Encrypt certificates (HTTP-01), one per host                     │
 │  drexa       drexa-backend  (1 pod, Recreate)  api-drexa.tokodoni.com ──────────┐     │
 │              drexa-frontend (Next.js :3000)    drexa.tokodoni.com               │     │
 └─────────────────────────────────────────────────────────────────────────────────┼─────┘
       ▲ images                                     TLS (verify-full), firewall:    ▼
 ACR "drexaacr3grtx" (Basic)                        AKS outbound IP only      PostgreSQL Flexible
       ▲                                                                      "drexa-pg-3grtx"
 GitHub Actions (ARM runners) ── OIDC → managed identity "drexa-github" (no keys)     B1ms, PG 16
```

**Demo exchange.** The backend runs with `DEMO_MODE=true` and Stripe uses test keys, so every
balance is demo money: crypto deposits get fake `demo-…` addresses, withdrawals only move demo
balances, and nothing talks to Tatum or a blockchain. No wallet private key is in the cluster.
Real crypto is an optional kustomize component that is off (see [Real crypto](#real-crypto-off)).

Layout:
- `k8s/` — the backend app (CI applies it on every push to `main`).
- `k8s/components/real-crypto/` — optional real-crypto overlay (off).
- `k8s/edge/` — Traefik Helm values, the Let's Encrypt issuer and the Ingress for **both** apps
  (applied once by hand).
- `drexa-frontend/k8s/` — the frontend app (its CI applies it on every push to `master`).

## Subscription constraints (Azure for Students)

Found by trial; none of this is shown in the portal:

- A hidden policy allows only **indonesiacentral, malaysiawest, centralindia, australiaeast**
  (`RequestDisallowedByAzure` elsewhere). Only australiaeast offers a cheap VM size with quota:
  ARM64 `Standard_B2pls_v2`. So **every image must be `linux/arm64`**.
- ACR Tasks (`az acr build`) are blocked (`TasksOperationsNotAllowed`). Build locally with
  `docker buildx --platform linux/arm64`, or in CI on GitHub's ARM runners.
- Right after a create, Azure often answers `ResourceNotFound` for a minute. Retry.
- PostgreSQL B1ms with 32 GB storage is free for 12 months under the student offer.

## Cost (approximate, australiaeast, before credits)

| Item | ~USD / month |
|---|---|
| AKS control plane (Free tier) | 0 |
| Node `Standard_B2pls_v2` (2 vCPU ARM, 4 GB) | 31 |
| Node OS disk (30 GB premium) | 5 |
| Standard load balancer | 18 |
| 2 public IPs (`drexa-ip` + outbound) | 7 |
| ACR Basic | 5 |
| PostgreSQL B1ms + 32 GB | 0 (student offer, else ~20) |
| **Total** | **≈ 67** (≈ $2.20 a day) |

To stop all charges, delete the resource group (see [Teardown](#teardown)).

## 0. Variables

```bash
RG=rg-drexa
LOC=australiaeast
SUFFIX=3grtx                 # makes global names unique; any short string
ACR=drexaacr$SUFFIX
PG=drexa-pg-$SUFFIX
az account show --query "{name:name, state:state}"
```

## 1. Resource group + registry

```bash
az group create -n $RG -l $LOC
az acr create -g $RG -n $ACR -l $LOC --sku Basic --admin-enabled false
```

## 2. AKS cluster (~5 min)

```bash
az aks create -g $RG -n drexa -l $LOC --tier free \
  --node-count 1 --node-vm-size Standard_B2pls_v2 --nodepool-name sys4g \
  --node-osdisk-type Managed --node-osdisk-size 30 --max-pods 60 \
  --network-plugin azure --network-plugin-mode overlay \
  --attach-acr $ACR --ssh-access disabled --no-ssh-key \
  --auto-upgrade-channel none --node-os-upgrade-channel None \
  --disable-file-driver --disable-snapshot-controller
az aks get-credentials -g $RG -n drexa --file ~/.kube/drexa && export KUBECONFIG=~/.kube/drexa
```

Upgrades are manual (`--auto-upgrade-channel none`) because every backend restart cancels all
open orders.

## 3. PostgreSQL (~5 min)

```bash
DB_PASSWORD=$(openssl rand -base64 30 | tr -d '/+=')
az postgres flexible-server create -g $RG -n $PG -l $LOC \
  --tier Burstable --sku-name Standard_B1ms --storage-size 32 --version 16 \
  --admin-user drexa --admin-password "$DB_PASSWORD" --public-access None \
  --zonal-resiliency Disabled --backup-retention 7 --storage-auto-grow Disabled --yes
az postgres flexible-server db create -g $RG --server-name $PG --name drexa
# "None" above leaves public access disabled; open it to the cluster's outbound IP only:
OUT_IP=$(az network public-ip show --ids $(az aks show -g $RG -n drexa \
  --query "networkProfile.loadBalancerProfile.effectiveOutboundIPs[0].id" -o tsv) --query ipAddress -o tsv)
az postgres flexible-server update -g $RG -n $PG --public-access Enabled
az postgres flexible-server firewall-rule create -g $RG -s $PG -n aks-outbound \
  --start-ip-address $OUT_IP --end-ip-address $OUT_IP
```

The server requires TLS. The backend connects with `sslmode=verify-full` and checks the
certificate against the image's CA bundle. Migrations run when the backend starts.

## 4. Static IP

```bash
NODE_RG=$(az aks show -g $RG -n drexa --query nodeResourceGroup -o tsv)
az network public-ip create -g $NODE_RG -n drexa-ip -l $LOC --sku Standard --allocation-method Static
```

It lives in the node resource group so the cluster can attach it to its load balancer.

## 5. Traefik + cert-manager

```bash
helm repo add traefik https://traefik.github.io/charts && helm repo update
helm upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager --version v1.21.3 \
  -n cert-manager --create-namespace --set crds.enabled=true --wait
helm upgrade --install traefik traefik/traefik --version 43.1.0 \
  -n traefik --create-namespace -f k8s/edge/traefik-values.yaml --wait
kubectl -n traefik get svc traefik   # EXTERNAL-IP must be the drexa-ip address
```

## 6. Kubernetes secret

```bash
kubectl apply -f k8s/namespace.yaml
cp k8s/secret.env.example k8s/secret.env   # git-ignored; fill in (DB_DSN uses $DB_PASSWORD)
kubectl -n drexa create secret generic drexa-backend-secrets --from-env-file=k8s/secret.env
```

## 7. First deploy (before CI)

```bash
az acr login -n $ACR
# backend (from drexa-backend/)
docker buildx build --platform linux/arm64 --target final -t $ACR.azurecr.io/backend:v1 --push .
# frontend (from drexa-frontend/); NEXT_PUBLIC_* are compiled in, see its workflow
docker buildx build --platform linux/arm64 -t $ACR.azurecr.io/frontend:v1 \
  --build-arg NEXT_PUBLIC_API_URL=https://api-drexa.tokodoni.com/api/v1 \
  --build-arg NEXT_PUBLIC_API_BASE_URL=https://api-drexa.tokodoni.com \
  --build-arg NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY=pk_test_... \
  --build-arg NEXT_PUBLIC_GOOGLE_CLIENT_ID=<client id> --push .
# set newTag: v1 in both k8s/kustomization.yaml files, then
kubectl apply -k k8s                       # in each repo
```

`next/font` downloads the Geist fonts during the build; if that fails, retry.

## 8. DNS cut-over and certificates

1. In Cloudflare, point `api-drexa` and `drexa` at the `drexa-ip` address: **A records, DNS only
   (grey cloud)**. Let's Encrypt HTTP-01 needs to reach Traefik directly.
2. Once public resolvers return the new IP (`nslookup drexa.tokodoni.com 1.1.1.1`), apply the
   edge. Don't apply it earlier: a failed challenge makes cert-manager wait about an hour.

   ```bash
   kubectl apply -k k8s/edge
   kubectl -n drexa get certificate     # both READY=True within a minute
   ```
3. End-to-end test (creates a throwaway `e2e-*@example.com` user; the card deposit runs only
   with a Stripe **test** key):

   ```bash
   E2E_API_URL=https://api-drexa.tokodoni.com E2E_ORIGIN=https://drexa.tokodoni.com \
   E2E_WEB_URL=https://drexa.tokodoni.com \
   E2E_GOOGLE_CLIENT_ID=219265171012-511rc41emt2vofu3kev8o7q62rerblot.apps.googleusercontent.com \
   E2E_STRIPE_PK=pk_test_... E2E_DEMO=1 go test -tags e2e -count=1 -v ./e2e
   ```

   `TestE2E` covers health, CORS, register/login/refresh/logout, Google token rejection, PIN, order
   book + WebSocket, order validation, Stripe test deposit → market buy → limit order + cancel,
   demo crypto deposit/withdrawal, and the frontend pages and bundle.

   `TestEndpoints` (`-run TestEndpoints`) walks every route: auth enforcement (401/403 on
   each protected and admin route), password change, 2FA login, logout everywhere, PIN,
   KYC, market data for all pairs, webhooks, wallet, spot orders, crypto, transfer, fiat
   withdrawals, P2P (amounts checked to the ledger unit), and admin routes. Admin routes run
   only with `E2E_ADMIN_EMAIL` / `E2E_ADMIN_PASSWORD` for an account whose `role` is `admin`;
   otherwise they are skipped. It leaves throwaway `e2e-*@example.com` users and demo balances.

## 9. CI/CD (GitHub Actions, no keys)

A user-assigned managed identity trusts GitHub's OIDC tokens for the `production` environment
of each repo:

```bash
az identity create -g $RG -n drexa-github -l $LOC
for repo in drexa-backend drexa-frontend; do
  az identity federated-credential create -g $RG --identity-name drexa-github -n $repo-production \
    --issuer https://token.actions.githubusercontent.com \
    --subject "repo:Gimerbone/$repo:environment:production" --audiences api://AzureADTokenExchange
done
PRINCIPAL=$(az identity show -g $RG -n drexa-github --query principalId -o tsv)
az role assignment create --assignee-object-id $PRINCIPAL --assignee-principal-type ServicePrincipal \
  --role AcrPush --scope $(az acr show -n $ACR --query id -o tsv)
az role assignment create --assignee-object-id $PRINCIPAL --assignee-principal-type ServicePrincipal \
  --role "Azure Kubernetes Service Cluster User Role" --scope $(az aks show -g $RG -n drexa --query id -o tsv)
```

Then set the repository variables listed at the top of each `.github/workflows/deploy-aks.yml`
(`gh variable set NAME --body VALUE --repo Gimerbone/<repo>`). The workflows build on
`ubuntu-24.04-arm` runners (native ARM64), push to ACR, and `kubectl apply -k k8s` with the
commit SHA as the image tag.

## After cut-over

- **Stripe:** the webhook endpoint stays `https://api-drexa.tokodoni.com/api/v1/payments/webhook`
  (old bare paths like `/payments/webhook` also work). Check recent deliveries succeed.
- **Google OAuth:** `https://drexa.tokodoni.com` must be an authorized JavaScript origin.
- **Old stack:** the docker-compose deployment is replaced. **Delete both Cloudflare Tunnels**:
  the backend tunnel token is in this public repo's git history (`compose.yaml`), and the
  frontend's local `docker-compose.yml` holds another.

## Real crypto (off)

The `components/real-crypto` overlay turns `DEMO_MODE` off, sets Tatum to mainnet and mounts
the BTC/ETH master private keys from Azure Key Vault. **Do not enable it until:**

1. Crypto withdrawals wait for admin approval and have limits (today they are broadcast at once).
2. `POST /api/v1/wallet/crypto/webhook` verifies Tatum's signature (today anyone can post a
   fake deposit and get credited).
3. Stripe uses live keys. With test keys, a test-card deposit could be traded for real crypto.

Then:

```bash
az aks enable-addons -g $RG -n drexa --addons azure-keyvault-secrets-provider
az aks update -g $RG -n drexa --enable-oidc-issuer --enable-workload-identity
az keyvault create -g $RG -n drexa-kv-$SUFFIX -l $LOC --enable-rbac-authorization true
for s in btc eth; do   # paste the key on stdin; it is never echoed
  read -rs KEY && az keyvault secret set --vault-name drexa-kv-$SUFFIX \
    -n drexa-$s-master-private-key --value "$KEY" -o none; unset KEY
done
az identity create -g $RG -n drexa-backend
az identity federated-credential create -g $RG --identity-name drexa-backend -n aks \
  --issuer $(az aks show -g $RG -n drexa --query oidcIssuerProfile.issuerUrl -o tsv) \
  --subject system:serviceaccount:drexa:drexa-backend --audiences api://AzureADTokenExchange
az role assignment create --assignee-object-id $(az identity show -g $RG -n drexa-backend --query principalId -o tsv) \
  --assignee-principal-type ServicePrincipal --role "Key Vault Secrets User" \
  --scope $(az keyvault show -n drexa-kv-$SUFFIX --query id -o tsv)
```

Fill the placeholders in `components/real-crypto/secretproviderclass.yaml` (identity client
ID, vault name, tenant), and add `azure.workload.identity/client-id: <client id>` to the `drexa-backend`
ServiceAccount. Fill the Tatum API
keys and xpubs in `k8s/secret.env` and update the cluster Secret. Then uncomment `components:`
in `k8s/kustomization.yaml` and deploy.

## Operations

```bash
kubectl -n drexa get pods
kubectl -n drexa logs deploy/drexa-backend -f              # app (JSON logs)
kubectl -n traefik logs deploy/traefik                     # ingress
kubectl -n drexa rollout restart deploy/drexa-backend      # ⚠️ cancels open orders
az aks stop -g $RG -n drexa    # pause: stops the node bill (LB, IPs, disk, ACR still bill)
az aks start -g $RG -n drexa
```

- **Backend is single-instance by design** (in-memory order book, market maker, WebSocket hub).
  Never scale it or add an HPA.
- **Every backend restart cancels all open orders** and releases their locked balances
  (deploys, upgrades, evictions). The pod is annotated `safe-to-evict: "false"`, but deploys
  are still on you: ship at quiet times.
- If the cluster is recreated, its outbound IP changes: update the PostgreSQL firewall rule.

## Teardown

```bash
az group delete -n $RG --yes    # cluster, node resource group, PostgreSQL, ACR, IPs, identity
```

Then delete the two Cloudflare DNS records, or point them elsewhere.
