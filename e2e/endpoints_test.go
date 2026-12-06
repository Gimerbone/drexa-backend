//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pquerna/otp/totp"
)

// TestEndpoints calls every route in cmd/server/routes.go at least once against a
// running deployment, with throwaway users: alice (funded with a $50 Stripe test
// deposit; trader and P2P seller), bob (P2P buyer, transfer recipient) and carol
// (password, 2FA and session checks). Same E2E_* variables as TestE2E.
//
// Admin routes are exercised only when E2E_ADMIN_EMAIL and E2E_ADMIN_PASSWORD name an
// account with role=admin; otherwise they are only checked to refuse a normal user.
// POST /auth/otp/phone/send is only checked for auth: it sends a real SMS.
func TestEndpoints(t *testing.T) {
	c := loadCfg()
	const zeroID = "00000000-0000-0000-0000-000000000000"
	alice, _ := signUp(t, c, "alice")
	bob, _ := signUp(t, c, "bob")
	aliceID := meField(t, alice, "user_id")
	bobID := meField(t, bob, "user_id")

	var admin *client
	if e, p := os.Getenv("E2E_ADMIN_EMAIL"), os.Getenv("E2E_ADMIN_PASSWORD"); e != "" && p != "" {
		admin = newClient(c)
		expect(t, admin.do(t, "POST", "/api/v1/auth/login", map[string]string{"email": e, "password": p}), 200, "admin login")
		if meField(t, admin, "role") != "admin" {
			t.Fatal("E2E_ADMIN_EMAIL is not an admin account")
		}
	}
	needAdmin := func(t *testing.T) {
		if admin == nil {
			t.Skip("set E2E_ADMIN_EMAIL / E2E_ADMIN_PASSWORD to exercise admin routes")
		}
	}
	funded := false

	protected := []string{
		"GET /api/v1/auth/me", "POST /api/v1/auth/logout/all", "POST /api/v1/auth/password/change",
		"POST /api/v1/auth/otp/phone/send", "POST /api/v1/auth/otp/phone/verify",
		"POST /api/v1/auth/pin/set", "POST /api/v1/auth/pin/verify",
		"POST /api/v1/auth/2fa/setup", "POST /api/v1/auth/2fa/enable", "POST /api/v1/auth/2fa/disable",
		"POST /api/v1/kyc/submit", "GET /api/v1/kyc/status",
		"POST /api/v1/orders", "GET /api/v1/orders", "DELETE /api/v1/orders/" + zeroID, "GET /api/v1/trades",
		"POST /api/v1/payments/deposit/intent", "POST /api/v1/payments/deposit/verify",
		"GET /api/v1/wallet/balances", "GET /api/v1/wallet/balances/USDT", "GET /api/v1/wallet/balance/USDT",
		"POST /api/v1/wallet/deposit", "POST /api/v1/wallet/withdraw", "GET /api/v1/wallet/transactions",
		"POST /api/v1/wallet/transfer",
		"GET /api/v1/wallet/crypto/address/ETH", "GET /api/v1/wallet/crypto/assets", "POST /api/v1/wallet/crypto/withdraw",
		"GET /api/v1/p2p/ads", "GET /api/v1/p2p/ads/" + zeroID, "POST /api/v1/p2p/ads", "GET /api/v1/p2p/ads/mine",
		"POST /api/v1/p2p/ads/" + zeroID + "/status",
		"POST /api/v1/p2p/orders", "GET /api/v1/p2p/orders/mine", "GET /api/v1/p2p/orders/" + zeroID,
		"GET /api/v1/p2p/orders/" + zeroID + "/escrow", "POST /api/v1/p2p/orders/" + zeroID + "/paid",
		"POST /api/v1/p2p/orders/" + zeroID + "/release", "POST /api/v1/p2p/orders/" + zeroID + "/cancel",
		"POST /api/v1/p2p/orders/" + zeroID + "/dispute",
	}
	adminOnly := []string{
		"GET /api/v1/admin/kyc", "GET /api/v1/admin/kyc/" + zeroID,
		"POST /api/v1/admin/kyc/" + zeroID + "/approve", "POST /api/v1/admin/kyc/" + zeroID + "/reject",
		"GET /api/v1/admin/wallet/withdrawals",
		"POST /api/v1/admin/wallet/withdrawals/" + zeroID + "/approve", "POST /api/v1/admin/wallet/withdrawals/" + zeroID + "/reject",
		"GET /api/v1/admin/p2p/disputes", "POST /api/v1/admin/p2p/disputes/" + zeroID + "/resolve",
	}

	t.Run("signed-in routes refuse anonymous callers", func(t *testing.T) {
		anon := newClient(c)
		for _, route := range append(append([]string{}, protected...), adminOnly...) {
			m, p, _ := strings.Cut(route, " ")
			if r := anon.do(t, m, p, nil); r.code != 401 {
				t.Errorf("%s: status %d, want 401", route, r.code)
			}
		}
	})

	t.Run("admin routes refuse a normal user", func(t *testing.T) {
		for _, route := range adminOnly {
			m, p, _ := strings.Cut(route, " ")
			if r := bob.do(t, m, p, map[string]any{}); r.code != 403 {
				t.Errorf("%s: status %d, want 403", route, r.code)
			}
		}
	})

	t.Run("public auth", func(t *testing.T) {
		email := fmt.Sprintf("e2e-dup-%d%04d@example.com", time.Now().Unix(), rand.IntN(10000))
		body := map[string]string{"email": email, "phone": fmt.Sprintf("+62899%08d", rand.IntN(100_000_000)), "password": "E2e!dup12345Aa"}
		anon := newClient(c)
		expect(t, anon.do(t, "POST", "/api/v1/auth/register", body), 201, "register")
		expect4xx(t, anon.do(t, "POST", "/api/v1/auth/register", body), "duplicate register")
		expect4xx(t, anon.do(t, "POST", "/api/v1/auth/register", map[string]string{"email": "not-an-email", "password": "x"}), "invalid register")
		expect(t, anon.do(t, "POST", "/api/v1/auth/login", map[string]string{"email": email, "password": "wrong-password"}), 401, "wrong password")
		expect(t, anon.do(t, "POST", "/api/v1/auth/google", map[string]string{"id_token": "not-a-google-token"}), 401, "bogus Google token")
		expect(t, anon.do(t, "POST", "/api/v1/auth/refresh", nil), 401, "refresh without a cookie")
		expect(t, anon.do(t, "POST", "/api/v1/auth/login", map[string]string{"email": email, "password": body["password"]}), 200, "login")
		expect(t, anon.do(t, "POST", "/api/v1/auth/refresh", nil), 200, "refresh")
		expect(t, anon.do(t, "POST", "/api/v1/auth/logout", nil), 200, "logout")
	})

	t.Run("password change", func(t *testing.T) {
		carol, creds := signUp(t, c, "carol")
		expect4xx(t, carol.do(t, "POST", "/api/v1/auth/password/change", map[string]string{"old_password": "wrong", "new_password": "New!pass12345Aa"}), "change with wrong old password")
		newPw := creds.password + "N3w!"
		expect(t, carol.do(t, "POST", "/api/v1/auth/password/change", map[string]string{"old_password": creds.password, "new_password": newPw}), 200, "change password")
		fresh := newClient(c)
		expect(t, fresh.do(t, "POST", "/api/v1/auth/login", map[string]string{"email": creds.email, "password": creds.password}), 401, "login with old password")
		expect(t, fresh.do(t, "POST", "/api/v1/auth/login", map[string]string{"email": creds.email, "password": newPw}), 200, "login with new password")
	})

	t.Run("2FA login", func(t *testing.T) {
		carol, creds := signUp(t, c, "carol")
		r := carol.do(t, "POST", "/api/v1/auth/2fa/setup", nil)
		expect(t, r, 200, "2fa setup")
		var setup struct {
			Secret    string `json:"secret"`
			QRCodeURL string `json:"qr_code_url"`
		}
		r.json(t, &setup)
		if setup.Secret == "" || !strings.HasPrefix(setup.QRCodeURL, "otpauth://") {
			t.Fatalf("2fa setup returned %s", truncate(r.body))
		}
		expect4xx(t, carol.do(t, "POST", "/api/v1/auth/2fa/enable", map[string]string{"code": "000000"}), "enable with a wrong code")
		expect(t, carol.do(t, "POST", "/api/v1/auth/2fa/enable", map[string]string{"code": code(t, setup.Secret)}), 200, "enable 2fa")

		fresh := newClient(c)
		r = fresh.do(t, "POST", "/api/v1/auth/login", map[string]string{"email": creds.email, "password": creds.password})
		expect(t, r, 200, "login (2fa)")
		var ch struct {
			Requires2FA    bool   `json:"requires_2fa"`
			ChallengeToken string `json:"challenge_token"`
		}
		r.json(t, &ch)
		if !ch.Requires2FA || ch.ChallengeToken == "" || fresh.cookie("access_token") != nil {
			t.Fatalf("login with 2FA on must return only a challenge: %s", truncate(r.body))
		}
		if code := bearer(t, c, "GET", "/api/v1/auth/me", ch.ChallengeToken); code != 401 {
			t.Errorf("challenge token accepted by /auth/me: status %d", code)
		}
		expect4xx(t, fresh.do(t, "POST", "/api/v1/auth/login/2fa", map[string]string{"challenge_token": ch.ChallengeToken, "code": "000000"}), "2fa login with a wrong code")
		expect(t, fresh.do(t, "POST", "/api/v1/auth/login/2fa", map[string]string{"challenge_token": ch.ChallengeToken, "code": code(t, setup.Secret)}), 200, "2fa login")
		if meField(t, fresh, "two_fa_enabled") != "true" {
			t.Error("/auth/me does not report two_fa_enabled")
		}
		expect(t, fresh.do(t, "POST", "/api/v1/auth/2fa/disable", map[string]string{"code": code(t, setup.Secret)}), 200, "disable 2fa")
		r = newClient(c).do(t, "POST", "/api/v1/auth/login", map[string]string{"email": creds.email, "password": creds.password})
		expect(t, r, 200, "login after disabling 2fa")
		if bytes.Contains(r.body, []byte(`"requires_2fa":true`)) {
			t.Error("2FA still required after disable")
		}
	})

	t.Run("logout everywhere", func(t *testing.T) {
		carol, creds := signUp(t, c, "carol")
		other := newClient(c)
		expect(t, other.do(t, "POST", "/api/v1/auth/login", map[string]string{"email": creds.email, "password": creds.password}), 200, "second session")
		expect(t, carol.do(t, "POST", "/api/v1/auth/logout/all", nil), 200, "logout all")
		expect(t, other.do(t, "POST", "/api/v1/auth/refresh", nil), 401, "refresh of the other session after logout/all")
	})

	t.Run("phone OTP and trading PIN", func(t *testing.T) {
		// /otp/phone/send is not called: it would text the random test number.
		expect4xx(t, alice.do(t, "POST", "/api/v1/auth/otp/phone/verify", map[string]string{"otp": "000000"}), "verify an OTP that was never sent")
		expect4xx(t, alice.do(t, "POST", "/api/v1/auth/pin/set", map[string]string{"pin": "12"}), "too-short PIN")
		expect(t, alice.do(t, "POST", "/api/v1/auth/pin/set", map[string]string{"pin": "482915"}), 200, "set PIN")
		expect(t, alice.do(t, "POST", "/api/v1/auth/pin/verify", map[string]string{"pin": "482915"}), 200, "verify PIN")
		expect4xx(t, alice.do(t, "POST", "/api/v1/auth/pin/verify", map[string]string{"pin": "000000"}), "wrong PIN")
	})

	t.Run("KYC submit and status", func(t *testing.T) {
		sub := map[string]string{"full_name": "E2E Alice", "id_number": "3171000000000001", "id_type": "ktp",
			"file_url": "https://example.com/e2e-id.jpg", "selfie_url": "https://example.com/e2e-selfie.jpg"}
		expect4xx(t, alice.do(t, "POST", "/api/v1/kyc/submit", map[string]string{"full_name": "x"}), "incomplete KYC")
		expect(t, alice.do(t, "POST", "/api/v1/kyc/submit", sub), 201, "submit KYC")
		expect(t, alice.do(t, "POST", "/api/v1/kyc/submit", sub), 409, "second KYC while one is pending")
		sub["full_name"] = "E2E Bob"
		expect(t, bob.do(t, "POST", "/api/v1/kyc/submit", sub), 201, "submit KYC (bob)")
		r := alice.do(t, "GET", "/api/v1/kyc/status", nil)
		expect(t, r, 200, "KYC status")
		if !bytes.Contains(bytes.ToLower(r.body), []byte("pending")) {
			t.Errorf("KYC status after submit: %s", truncate(r.body))
		}
	})

	pairs := []string{"BTC_USDT", "ETH_USDT", "SOL_USDT", "BNB_USDT", "XRP_USDT", "ADA_USDT", "DOGE_USDT", "AVAX_USDT", "LINK_USDT"}
	t.Run("market data for every pair", func(t *testing.T) {
		for _, p := range pairs {
			// Books are empty for one market-maker cycle (5s) after a restart.
			var ob struct{ Bids, Asks []struct{ Price float64 } }
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Second) {
				r := alice.do(t, "GET", "/api/v1/market/orderbook/"+p+"?depth=5", nil)
				expect(t, r, 200, "order book "+p)
				r.json(t, &ob)
				if len(ob.Bids) > 0 && len(ob.Asks) > 0 || time.Now().After(deadline) {
					break
				}
			}
			if len(ob.Bids) == 0 || len(ob.Asks) == 0 {
				t.Errorf("%s: empty book (bids %d, asks %d)", p, len(ob.Bids), len(ob.Asks))
			}
			r := alice.do(t, "GET", "/api/v1/market/klines/"+p+"?interval=1h&limit=3", nil)
			expect(t, r, 200, "klines "+p)
			var kl struct{ Candles []json.RawMessage }
			if json.Unmarshal(r.body, &kl) != nil || len(kl.Candles) == 0 {
				t.Errorf("%s klines: %s", p, truncate(r.body))
			}
		}
		expect(t, alice.do(t, "GET", "/api/v1/market/orderbook/NOPE_USDT", nil), 404, "unknown pair")

		u, _ := url.Parse(c.api + "/api/v1/market/ws")
		u.Scheme = map[string]string{"http": "ws", "https": "wss"}[u.Scheme]
		conn, _, err := (&websocket.Dialer{HandshakeTimeout: 15 * time.Second}).Dial(u.String(), http.Header{"Origin": {c.origin}})
		if err != nil {
			t.Fatalf("market ws: %v", err)
		}
		defer conn.Close()
		books := map[string]bool{}
		deadline := time.Now().Add(30 * time.Second)
		for len(books) < len(pairs) && time.Now().Before(deadline) {
			_ = conn.SetReadDeadline(deadline)
			_, msg, err := conn.ReadMessage()
			if err != nil {
				break
			}
			var m struct{ Type, Pair string }
			if json.Unmarshal(msg, &m) == nil && m.Type == "orderbook" {
				books[m.Pair] = true
			}
		}
		if len(books) < len(pairs) {
			t.Errorf("order-book updates over WS for %d of %d pairs: %v", len(books), len(pairs), books)
		}
	})

	t.Run("payment webhooks need a Stripe signature", func(t *testing.T) {
		for _, p := range []string{"/api/v1/payments/webhook", "/api/v1/wallet/deposit/webhook"} {
			expect(t, newClient(c).do(t, "POST", p, map[string]any{"type": "payment_intent.succeeded", "data": map[string]any{"object": map[string]string{"id": "pi_fake"}}}), 400, "unsigned webhook "+p)
		}
		if c.demo {
			expect(t, newClient(c).do(t, "POST", "/api/v1/wallet/crypto/webhook", map[string]string{"address": "demo-ETH-00000001", "amount": "5"}), 404, "crypto webhook in demo mode")
		}
	})

	t.Run("fund alice with a Stripe test deposit", func(t *testing.T) {
		if !strings.HasPrefix(c.stripePK, "pk_test_") {
			t.Skip("needs E2E_STRIPE_PK=pk_test_…")
		}
		stripeDeposit(t, c, alice, 5000)
		if got := getBalance(t, alice, "USDT").Available; got != 50*usdtUnit {
			t.Fatalf("USDT after $50 deposit: %d", got)
		}
		funded = true
	})
	needFunds := func(t *testing.T) {
		if !funded {
			t.Skip("alice has no demo funds (needs E2E_STRIPE_PK)")
		}
	}

	t.Run("wallet reads and Stripe checkout deposit", func(t *testing.T) {
		r := alice.do(t, "GET", "/api/v1/wallet/balances", nil)
		expect(t, r, 200, "balances")
		plural := alice.do(t, "GET", "/api/v1/wallet/balances/USDT", nil)
		expect(t, plural, 200, "balances/USDT")
		singular := alice.do(t, "GET", "/api/v1/wallet/balance/USDT", nil)
		expect(t, singular, 200, "balance/USDT")
		if !bytes.Equal(plural.body, singular.body) {
			t.Errorf("balances/USDT %s != balance/USDT %s", truncate(plural.body), truncate(singular.body))
		}
		r = alice.do(t, "GET", "/api/v1/wallet/transactions", nil)
		expect(t, r, 200, "transactions")
		if funded && !bytes.Contains(r.body, []byte("deposit")) {
			t.Errorf("no deposit in transactions: %s", truncate(r.body))
		}
		r = alice.do(t, "POST", "/api/v1/wallet/deposit", map[string]any{"amount": 1000, "currency": "USD"})
		expect(t, r, 201, "checkout deposit session")
		if !bytes.Contains(r.body, []byte(`"provider_ref":"`)) || bytes.Contains(r.body, []byte(`"provider_ref":""`)) {
			t.Errorf("checkout deposit without provider_ref: %s", truncate(r.body))
		}
		expect4xx(t, alice.do(t, "POST", "/api/v1/wallet/deposit", map[string]any{"amount": -5, "currency": "USD"}), "negative deposit")
	})

	t.Run("spot orders and trades", func(t *testing.T) {
		needFunds(t)
		r := alice.do(t, "GET", "/api/v1/market/orderbook/BTC_USDT?depth=1", nil)
		var ob struct{ Bids []struct{ Price float64 } }
		r.json(t, &ob)
		px := math.Round(ob.Bids[0].Price*0.5*100) / 100
		r = alice.do(t, "POST", "/api/v1/orders", map[string]any{"pair_id": "BTC_USDT", "side": "buy", "type": "limit", "quantity": 0.0001, "price": px})
		expect(t, r, 201, "limit buy")
		var o order
		r.json(t, &o)
		r = alice.do(t, "GET", "/api/v1/orders?pair_id=BTC_USDT", nil)
		expect(t, r, 200, "list orders")
		if !bytes.Contains(r.body, []byte(o.OrderID)) {
			t.Error("open order missing from GET /orders")
		}
		expect(t, alice.do(t, "DELETE", "/api/v1/orders/"+o.OrderID, nil), 200, "cancel order")
		expect4xx(t, bob.do(t, "DELETE", "/api/v1/orders/"+o.OrderID, nil), "cancel someone else's order")
		expect4xx(t, alice.do(t, "POST", "/api/v1/orders", map[string]any{"pair_id": "NOPE_USDT", "side": "buy", "type": "market", "quantity": 1}), "unknown pair")
		marketBuy(t, alice, "SOL_USDT", 0.2) // SOL_USDT minimum is 0.1; the P2P test sells 0.1 of this
		r = alice.do(t, "GET", "/api/v1/trades", nil)
		expect(t, r, 200, "trades")
		if !bytes.Contains(r.body, []byte("SOL_USDT")) {
			t.Errorf("SOL trade missing from GET /trades: %s", truncate(r.body))
		}
	})

	var bobETH string
	t.Run("crypto addresses, assets and withdrawal", func(t *testing.T) {
		for _, cur := range []string{"BTC", "ETH"} {
			r := alice.do(t, "GET", "/api/v1/wallet/crypto/address/"+cur, nil)
			expect(t, r, 200, cur+" address")
			if c.demo && !bytes.Contains(r.body, []byte(`"demo-`)) {
				t.Errorf("%s address is not a demo address: %s", cur, truncate(r.body))
			}
		}
		r := bob.do(t, "GET", "/api/v1/wallet/crypto/address/ETH", nil)
		expect(t, r, 200, "bob ETH address")
		var a struct{ Address string }
		r.json(t, &a)
		bobETH = a.Address
		expect(t, alice.do(t, "GET", "/api/v1/wallet/crypto/assets", nil), 200, "crypto assets")
		expect4xx(t, alice.do(t, "POST", "/api/v1/wallet/crypto/withdraw", map[string]any{"amount": 1, "currency": "USDT", "to_address": "x"}), "withdraw an unsupported coin")
		needFunds(t)
		marketBuy(t, alice, "ETH_USDT", 0.002)
		eth := getBalance(t, alice, "ETH")
		expect(t, alice.do(t, "POST", "/api/v1/wallet/crypto/withdraw", map[string]any{"amount": eth.Available / 2, "currency": "ETH", "to_address": "demo-external-address"}), 200, "ETH withdrawal")
	})

	t.Run("internal transfer by deposit address", func(t *testing.T) {
		needFunds(t)
		if bobETH == "" {
			t.Skip("no address for bob")
		}
		before := getBalance(t, bob, "USDT").Balance
		expect(t, alice.do(t, "POST", "/api/v1/wallet/transfer", map[string]any{"to_address": bobETH, "currency": "USDT", "amount": 3 * usdtUnit}), 200, "transfer to bob")
		if got := getBalance(t, bob, "USDT").Balance; got != before+3*usdtUnit {
			t.Errorf("bob USDT %d, want %d", got, before+3*usdtUnit)
		}
		expectNot2xx(t, alice.do(t, "POST", "/api/v1/wallet/transfer", map[string]any{"to_address": "demo-ETH-99999999", "currency": "USDT", "amount": 1}), "transfer to an unknown address")
		expectNot2xx(t, bob.do(t, "POST", "/api/v1/wallet/transfer", map[string]any{"to_address": bobETH, "currency": "USDT", "amount": 1}), "transfer to self")
		expectNot2xx(t, bob.do(t, "POST", "/api/v1/wallet/transfer", map[string]any{"to_address": bobETH, "currency": "USDT", "amount": 1_000 * usdtUnit, "from_user_id": aliceID}), "transfer from someone else's wallet")
	})

	var withdrawals []string
	t.Run("fiat withdrawal requests", func(t *testing.T) {
		needFunds(t)
		expect4xx(t, alice.do(t, "POST", "/api/v1/wallet/withdraw", map[string]any{"amount": 500, "currency": "USD", "paypal_email": "e2e@example.com"}), "below the $10 minimum")
		expect4xx(t, alice.do(t, "POST", "/api/v1/wallet/withdraw", map[string]any{"amount": 1000, "currency": "USD"}), "no recipient")
		before := getBalance(t, alice, "USDT")
		for i := 0; i < 2; i++ {
			r := alice.do(t, "POST", "/api/v1/wallet/withdraw", map[string]any{"amount": 1000, "currency": "USD", "paypal_email": "e2e@example.com"})
			expect(t, r, 201, "withdrawal request")
			var w struct {
				WithdrawalID string `json:"withdrawal_id"`
			}
			r.json(t, &w)
			withdrawals = append(withdrawals, w.WithdrawalID)
		}
		// Pending (locked) or paid out at once by the null disburser: either way $20 is no longer available.
		if got := before.Available - getBalance(t, alice, "USDT").Available; got != 20*usdtUnit {
			t.Errorf("two $10 withdrawals took %d micro-USDT, want %d", got, 20*usdtUnit)
		}
	})

	t.Run("P2P sell ad, instant order, cancel", func(t *testing.T) {
		needFunds(t)
		const lamports = 1_000_000_000 // SOL ledger units
		solBefore := getBalance(t, alice, "SOL").Available
		if solBefore < lamports/10 {
			t.Skipf("alice holds %d lamports, needs 0.1 SOL", solBefore)
		}
		r := alice.do(t, "POST", "/api/v1/p2p/ads", map[string]any{"type": "sell", "pair_id": "SOL_USDT", "price": 60, "amount": 0.1, "payment_method": "Drexa Internal Wallet", "payment_window": 15})
		expect(t, r, 201, "create sell ad")
		var ad struct {
			AdvertisementID string `json:"advertisement_id"`
		}
		r.json(t, &ad)
		adID := ad.AdvertisementID
		if got := solBefore - getBalance(t, alice, "SOL").Available; got != lamports/10 {
			t.Errorf("sell ad of 0.1 SOL took %d lamports", got)
		}
		expect4xx(t, alice.do(t, "POST", "/api/v1/p2p/ads", map[string]any{"type": "sell", "pair_id": "SOL_USDT", "price": 60, "amount": 1_000_000, "payment_method": "x", "payment_window": 15}), "ad larger than balance")
		r = bob.do(t, "GET", "/api/v1/p2p/ads?pair_id=SOL_USDT", nil)
		expect(t, r, 200, "list ads")
		if !bytes.Contains(r.body, []byte(adID)) {
			t.Error("new ad missing from GET /p2p/ads")
		}
		expect(t, bob.do(t, "GET", "/api/v1/p2p/ads/"+adID, nil), 200, "get ad")
		r = alice.do(t, "GET", "/api/v1/p2p/ads/mine", nil)
		expect(t, r, 200, "my ads")
		if !bytes.Contains(r.body, []byte(adID)) {
			t.Error("new ad missing from /p2p/ads/mine")
		}
		expect(t, alice.do(t, "POST", "/api/v1/p2p/ads/"+adID+"/status", map[string]string{"status": "paused"}), 200, "pause ad")
		expect4xx(t, bob.do(t, "POST", "/api/v1/p2p/ads/"+adID+"/status", map[string]string{"status": "active"}), "someone else changes the ad")
		expect4xx(t, alice.do(t, "POST", "/api/v1/p2p/ads/"+adID+"/status", map[string]string{"status": "completed"}), "mark your own ad completed")
		expect(t, alice.do(t, "POST", "/api/v1/p2p/ads/"+adID+"/status", map[string]string{"status": "active"}), 200, "resume ad")
		expect4xx(t, alice.do(t, "POST", "/api/v1/p2p/orders", map[string]any{"advertisement_id": adID, "amount": 0.01}), "order on your own ad")
		expect4xx(t, bob.do(t, "POST", "/api/v1/p2p/orders", map[string]any{"advertisement_id": adID, "amount": 1}), "order larger than the ad")

		// Orders settle on the ledger at once: 0.04 SOL × 60 = 2.4 USDT, at the spot ledger's scale.
		bobUSDT, aliceUSDT := getBalance(t, bob, "USDT").Available, getBalance(t, alice, "USDT").Available
		r = bob.do(t, "POST", "/api/v1/p2p/orders", map[string]any{"advertisement_id": adID, "amount": 0.04})
		expect(t, r, 201, "create P2P order")
		var o struct {
			ID     string `json:"p2p_order_id"`
			Status string `json:"status"`
		}
		r.json(t, &o)
		if o.Status != "released" {
			t.Errorf("P2P order status %q, want released", o.Status)
		}
		if got := bobUSDT - getBalance(t, bob, "USDT").Available; got != 2_400_000 {
			t.Errorf("buyer paid %d micro-USDT for 0.04 SOL at 60, want 2400000", got)
		}
		if got := getBalance(t, alice, "USDT").Available - aliceUSDT; got != 2_400_000 {
			t.Errorf("seller received %d micro-USDT, want 2400000", got)
		}
		if got := getBalance(t, bob, "SOL").Available; got != lamports/25 {
			t.Errorf("buyer holds %d lamports, want %d", got, lamports/25)
		}
		for _, who := range []*client{alice, bob} {
			r = who.do(t, "GET", "/api/v1/p2p/orders/mine", nil)
			expect(t, r, 200, "my P2P orders")
			if !bytes.Contains(r.body, []byte(o.ID)) {
				t.Error("order missing from /p2p/orders/mine")
			}
		}
		expect(t, bob.do(t, "GET", "/api/v1/p2p/orders/"+o.ID, nil), 200, "get P2P order")
		expect(t, bob.do(t, "GET", "/api/v1/p2p/orders/"+o.ID+"/escrow", nil), 200, "escrow info")
		for _, step := range []string{"paid", "release", "cancel"} {
			expect(t, bob.do(t, "POST", "/api/v1/p2p/orders/"+o.ID+"/"+step, map[string]any{}), 409, step+" on a settled order")
		}
		expect(t, bob.do(t, "POST", "/api/v1/p2p/orders/"+o.ID+"/dispute", map[string]string{"reason": "e2e"}), 409, "dispute on a settled order")

		// Cancelling returns what the ad still holds (0.06 SOL), once.
		solMid := getBalance(t, alice, "SOL").Available
		expect(t, alice.do(t, "POST", "/api/v1/p2p/ads/"+adID+"/status", map[string]string{"status": "cancelled"}), 200, "cancel ad")
		if got := getBalance(t, alice, "SOL").Available - solMid; got != 60_000_000 {
			t.Errorf("cancel refunded %d lamports, want 60000000", got)
		}
		expect(t, alice.do(t, "POST", "/api/v1/p2p/ads/"+adID+"/status", map[string]string{"status": "cancelled"}), 409, "cancel twice")
		expect(t, alice.do(t, "POST", "/api/v1/p2p/ads/"+adID+"/status", map[string]string{"status": "active"}), 409, "reactivate a cancelled ad")
		if got := getBalance(t, alice, "SOL").Available - solMid; got != 60_000_000 {
			t.Errorf("after a second cancel alice got %d lamports back in total, want 60000000", got)
		}
	})

	t.Run("admin: KYC review", func(t *testing.T) {
		needAdmin(t)
		r := admin.do(t, "GET", "/api/v1/admin/kyc", nil)
		expect(t, r, 200, "admin KYC list")
		var subs []struct{ SubmissionID, UserID, Status string }
		r.json(t, &subs)
		ids := map[string]string{}
		for _, s := range subs {
			if s.UserID == aliceID || s.UserID == bobID {
				ids[s.UserID] = s.SubmissionID
			}
		}
		if ids[aliceID] == "" || ids[bobID] == "" {
			t.Fatalf("test submissions missing from the admin list (%d entries)", len(subs))
		}
		expect(t, admin.do(t, "GET", "/api/v1/admin/kyc/"+ids[aliceID], nil), 200, "admin KYC get")
		expect(t, admin.do(t, "POST", "/api/v1/admin/kyc/"+ids[aliceID]+"/approve", nil), 200, "approve KYC")
		expect(t, admin.do(t, "POST", "/api/v1/admin/kyc/"+ids[bobID]+"/reject", map[string]string{"reason": "e2e: blurry document"}), 200, "reject KYC")
		if lvl := meField(t, alice, "kyc_level"); lvl == "0" {
			t.Error("alice's KYC level did not rise after approval")
		}
		if r := bob.do(t, "GET", "/api/v1/kyc/status", nil); !bytes.Contains(bytes.ToLower(r.body), []byte("reject")) {
			t.Errorf("bob's KYC status after rejection: %s", truncate(r.body))
		}
	})

	t.Run("admin: withdrawal review", func(t *testing.T) {
		needAdmin(t)
		if len(withdrawals) != 2 {
			t.Skip("no withdrawal requests")
		}
		r := admin.do(t, "GET", "/api/v1/admin/wallet/withdrawals", nil)
		expect(t, r, 200, "admin withdrawals list")
		if !bytes.Contains(r.body, []byte(withdrawals[0])) {
			t.Error("withdrawal missing from the admin list")
		}
		expect4xx(t, admin.do(t, "POST", "/api/v1/admin/wallet/withdrawals/00000000-0000-0000-0000-000000000000/approve", nil), "approve an unknown withdrawal")
	})

	t.Run("admin: P2P disputes", func(t *testing.T) {
		needAdmin(t)
		expect(t, admin.do(t, "GET", "/api/v1/admin/p2p/disputes", nil), 200, "admin disputes list")
		expect(t, admin.do(t, "POST", "/api/v1/admin/p2p/disputes/00000000-0000-0000-0000-000000000000/resolve", map[string]any{"release_to_buyer": false, "resolution": "e2e"}), 409, "resolve (P2P settles instantly)")
	})

	t.Run("cleanup", func(t *testing.T) {
		for _, cl := range []*client{alice, bob} {
			expect(t, cl.do(t, "POST", "/api/v1/auth/logout", nil), 200, "logout")
		}
	})
}

type creds struct{ email, password string }

// signUp registers and logs in a throwaway user.
func signUp(t *testing.T, c cfg, name string) (*client, creds) {
	t.Helper()
	sfx := fmt.Sprintf("%d%04d", time.Now().UnixNano()%1e10, rand.IntN(10000))
	cr := creds{email: "e2e-" + name + "-" + sfx + "@example.com", password: "E2e!" + sfx + "Aa"}
	cl := newClient(c)
	expect(t, cl.do(t, "POST", "/api/v1/auth/register", map[string]string{"email": cr.email, "phone": fmt.Sprintf("+62899%08d", rand.IntN(100_000_000)), "password": cr.password}), 201, "register "+name)
	expect(t, cl.do(t, "POST", "/api/v1/auth/login", map[string]string{"email": cr.email, "password": cr.password}), 200, "login "+name)
	return cl, cr
}

// meField returns one field of GET /auth/me as a string.
func meField(t *testing.T, cl *client, key string) string {
	t.Helper()
	r := cl.do(t, "GET", "/api/v1/auth/me", nil)
	expect(t, r, 200, "me")
	var m map[string]any
	r.json(t, &m)
	return fmt.Sprint(m[key])
}

// bearer calls the API with an Authorization header instead of cookies; returns the status.
func bearer(t *testing.T, c cfg, method, path, token string) int {
	t.Helper()
	req, _ := http.NewRequest(method, c.api+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// code returns the current TOTP code for a 2FA secret.
func code(t *testing.T, secret string) string {
	t.Helper()
	s, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func expect4xx(t *testing.T, r resp, what string) {
	t.Helper()
	if r.code < 400 || r.code > 499 {
		t.Errorf("%s: status %d, want 4xx; body: %s", what, r.code, truncate(r.body))
	}
}

// expectNot2xx is for refusals whose status code is not settled (some handlers answer 500).
func expectNot2xx(t *testing.T, r resp, what string) {
	t.Helper()
	if r.code >= 200 && r.code < 300 {
		t.Errorf("%s: accepted (status %d); body: %s", what, r.code, truncate(r.body))
	}
}
