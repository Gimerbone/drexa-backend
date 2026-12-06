//go:build e2e

// Package e2e is a black-box end-to-end test of a running Drexa deployment:
// the API, the market-data WebSocket and (optionally) the frontend. It creates
// throwaway users named e2e-*@example.com, so run it only where that is fine.
//
//	E2E_API_URL=https://api-drexa.tokodoni.com \
//	E2E_ORIGIN=https://drexa.tokodoni.com \
//	E2E_WEB_URL=https://drexa.tokodoni.com \
//	E2E_GOOGLE_CLIENT_ID=<client id> \
//	E2E_STRIPE_PK=pk_test_... \
//	go test -tags e2e -count=1 -v ./e2e
//
// Optional settings:
//   - E2E_ORIGIN: the browser origin the API must allow (default https://drexa.tokodoni.com).
//     A foreign origin must be refused unless E2E_ALLOW_ANY_ORIGIN=1.
//   - E2E_WEB_URL: frontend base URL; enables the page and bundle checks.
//   - E2E_GOOGLE_CLIENT_ID: expected OAuth client ID in the frontend bundle.
//   - E2E_STRIPE_PK: a Stripe TEST publishable key; enables deposit → trade. Refused for pk_live_.
//   - E2E_DEMO=1: the server runs with DEMO_MODE (simulated crypto); checks demo addresses
//     and, with E2E_STRIPE_PK, a demo ETH buy + withdrawal.
//   - E2E_CRYPTO=1: real-crypto servers only; derives a deposit address (registers a Tatum webhook).
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const usdtUnit = 1_000_000 // micro-USDT per USDT

type cfg struct {
	api, origin, web, googleClientID, stripePK string
	allowAnyOrigin, crypto, demo               bool
}

func loadCfg() cfg {
	get := func(k, def string) string {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
		return def
	}
	return cfg{
		api:            strings.TrimRight(get("E2E_API_URL", "http://localhost:8080"), "/"),
		origin:         strings.TrimRight(get("E2E_ORIGIN", "https://drexa.tokodoni.com"), "/"),
		web:            strings.TrimRight(get("E2E_WEB_URL", ""), "/"),
		googleClientID: get("E2E_GOOGLE_CLIENT_ID", ""),
		stripePK:       get("E2E_STRIPE_PK", ""),
		allowAnyOrigin: get("E2E_ALLOW_ANY_ORIGIN", "") == "1",
		crypto:         get("E2E_CRYPTO", "") == "1",
		demo:           get("E2E_DEMO", "") == "1",
	}
}

// client behaves like a browser tab on the frontend origin: it sends the Origin
// header and keeps the API's cookies keyed by name and path, sending each one
// only under its Path, most specific path first.
// (net/http/cookiejar would drop the Secure cookies over plain-HTTP local runs.)
type client struct {
	base, origin string
	hc           *http.Client
	cookies      map[string]*http.Cookie // key: name + " " + path
}

// cookie returns the stored cookie with this name (the most specific path wins).
func (c *client) cookie(name string) *http.Cookie {
	var best *http.Cookie
	for _, ck := range c.cookies {
		if ck.Name == name && (best == nil || len(ck.Path) > len(best.Path)) {
			best = ck
		}
	}
	return best
}

func (c *client) setCookie(ck *http.Cookie) {
	if ck.Path == "" {
		ck.Path = "/"
	}
	key := ck.Name + " " + ck.Path
	if ck.MaxAge < 0 || ck.Value == "" {
		delete(c.cookies, key)
		return
	}
	c.cookies[key] = ck
}

func newClient(c cfg) *client {
	return &client{
		base:    c.api,
		origin:  c.origin,
		hc:      &http.Client{Timeout: 30 * time.Second},
		cookies: map[string]*http.Cookie{},
	}
}

type resp struct {
	code   int
	header http.Header
	body   []byte
	sets   []*http.Cookie
}

func (r resp) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("decode %s: %v", truncate(r.body), err)
	}
}

func (c *client) do(t *testing.T, method, path string, body any) resp {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}
	send := make([]*http.Cookie, 0, len(c.cookies))
	for _, ck := range c.cookies {
		if strings.HasPrefix(path, ck.Path) {
			send = append(send, ck)
		}
	}
	sort.Slice(send, func(i, j int) bool { return len(send[i].Path) > len(send[j].Path) })
	for _, ck := range send {
		req.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value})
	}
	res, err := c.hc.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	r := resp{code: res.StatusCode, header: res.Header, body: b, sets: res.Cookies()}
	for _, ck := range r.sets {
		c.setCookie(ck)
	}
	return r
}

func expect(t *testing.T, r resp, code int, what string) {
	t.Helper()
	if r.code != code {
		t.Fatalf("%s: status %d, want %d; body: %s", what, r.code, code, truncate(r.body))
	}
}

func truncate(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

type balance struct {
	Currency  string `json:"currency"`
	Balance   int64  `json:"balance"`
	Locked    int64  `json:"locked"`
	Available int64  `json:"available"`
}

type order struct {
	OrderID        string   `json:"order_id"`
	Status         string   `json:"status"`
	Price          *float64 `json:"price"`
	Quantity       float64  `json:"quantity"`
	FilledQuantity float64  `json:"filled_quantity"`
}

func getBalance(t *testing.T, c *client, cur string) balance {
	t.Helper()
	r := c.do(t, "GET", "/api/v1/wallet/balance/"+cur, nil)
	expect(t, r, 200, "balance "+cur)
	var b balance
	r.json(t, &b)
	return b
}

func TestE2E(t *testing.T) {
	c := loadCfg()
	t.Logf("API %s · origin %s · web %q · stripe deposit %v", c.api, c.origin, c.web, c.stripePK != "")

	suffix := fmt.Sprintf("%d%04d", time.Now().Unix(), rand.IntN(10000))
	email := "e2e-" + suffix + "@example.com"
	password := "E2e!" + suffix + "Aa"
	phone := fmt.Sprintf("+62899%08d", rand.IntN(100_000_000))
	user := newClient(c)
	var midPrice float64
	funded := false // the Stripe test deposit succeeded

	t.Run("health", func(t *testing.T) {
		r := user.do(t, "GET", "/healthz", nil)
		expect(t, r, 200, "healthz")
		r = user.do(t, "GET", "/readyz", nil)
		expect(t, r, 200, "readyz (database)")
	})

	t.Run("cors", func(t *testing.T) {
		preflight := func(origin string) resp {
			req, _ := http.NewRequest("OPTIONS", c.api+"/api/v1/auth/login", nil)
			req.Header.Set("Origin", origin)
			req.Header.Set("Access-Control-Request-Method", "POST")
			req.Header.Set("Access-Control-Request-Headers", "content-type")
			res, err := user.hc.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			return resp{code: res.StatusCode, header: res.Header}
		}
		r := preflight(c.origin)
		if r.code != 204 && r.code != 200 {
			t.Fatalf("preflight status %d", r.code)
		}
		if got := r.header.Get("Access-Control-Allow-Origin"); got != c.origin {
			t.Fatalf("Allow-Origin = %q, want %q", got, c.origin)
		}
		if r.header.Get("Access-Control-Allow-Credentials") != "true" {
			t.Fatal("Allow-Credentials is not true")
		}
		if !c.allowAnyOrigin {
			if got := preflight("https://evil.example").header.Get("Access-Control-Allow-Origin"); got != "" {
				t.Fatalf("a foreign origin is allowed (Allow-Origin %q): CORS_ALLOWED_ORIGINS must not be *", got)
			}
		}
	})

	t.Run("register", func(t *testing.T) {
		r := user.do(t, "POST", "/api/v1/auth/register", map[string]string{"email": email, "phone": phone, "password": password})
		expect(t, r, 201, "register")
		var out struct {
			UserID string `json:"user_id"`
		}
		r.json(t, &out)
		if out.UserID == "" {
			t.Fatal("no user_id")
		}
		r = user.do(t, "POST", "/api/v1/auth/register", map[string]string{"email": email, "phone": phone + "1", "password": password})
		expect(t, r, 409, "duplicate email")
	})

	t.Run("login", func(t *testing.T) {
		r := user.do(t, "POST", "/api/v1/auth/login", map[string]string{"email": email, "password": password + "x"})
		expect(t, r, 401, "wrong password")
		r = user.do(t, "POST", "/api/v1/auth/login", map[string]string{"email": email, "password": password})
		expect(t, r, 200, "login")
		if r.header.Get("Access-Control-Allow-Origin") != c.origin {
			t.Errorf("login response lacks Allow-Origin for %s", c.origin)
		}
		seen := map[string]bool{}
		for _, ck := range r.sets {
			if ck.MaxAge < 0 {
				continue // expiring a stale cookie
			}
			seen[ck.Name] = true
			if !ck.Secure || !ck.HttpOnly || ck.SameSite != http.SameSiteNoneMode {
				t.Errorf("cookie %s: Secure=%v HttpOnly=%v SameSite=%v, want Secure HttpOnly None", ck.Name, ck.Secure, ck.HttpOnly, ck.SameSite)
			}
		}
		if !seen["access_token"] || !seen["refresh_token"] {
			t.Fatalf("login set cookies %v, want access_token and refresh_token", seen)
		}
	})

	t.Run("me", func(t *testing.T) {
		r := user.do(t, "GET", "/api/v1/auth/me", nil)
		expect(t, r, 200, "me")
		var me struct {
			Email string `json:"email"`
			Role  string `json:"role"`
		}
		r.json(t, &me)
		if me.Email != email || me.Role != "user" {
			t.Fatalf("me = %+v", me)
		}
		expect(t, newClient(c).do(t, "GET", "/api/v1/auth/me", nil), 401, "me without session")
	})

	t.Run("refresh rotates the token", func(t *testing.T) {
		old := user.cookie("refresh_token")
		if old == nil {
			t.Skip("no session")
		}
		oldValue := old.Value
		r := user.do(t, "POST", "/api/v1/auth/refresh", nil)
		expect(t, r, 200, "refresh")
		if user.cookie("refresh_token").Value == oldValue {
			t.Fatal("refresh token was not rotated")
		}
		replay := newClient(c)
		replay.setCookie(&http.Cookie{Name: "refresh_token", Value: oldValue, Path: old.Path})
		expect(t, replay.do(t, "POST", "/api/v1/auth/refresh", nil), 401, "reused old refresh token")
	})

	t.Run("google login refuses foreign tokens", func(t *testing.T) {
		r := user.do(t, "POST", "/api/v1/auth/google", map[string]string{"id_token": "e2e-not-a-google-token"})
		expect(t, r, 401, "google login with a bogus token")
		if strings.Contains(string(r.body), "not configured") {
			t.Fatal("GOOGLE_CLIENT_ID is not set on the server")
		}
	})

	t.Run("trading PIN", func(t *testing.T) {
		expect(t, user.do(t, "POST", "/api/v1/auth/pin/set", map[string]string{"pin": "246810"}), 200, "set PIN")
		expect(t, user.do(t, "POST", "/api/v1/auth/pin/verify", map[string]string{"pin": "246810"}), 200, "verify PIN")
		expect(t, user.do(t, "POST", "/api/v1/auth/pin/verify", map[string]string{"pin": "135790"}), 401, "wrong PIN")
	})

	t.Run("order book has house liquidity", func(t *testing.T) {
		deadline := time.Now().Add(60 * time.Second)
		for {
			r := user.do(t, "GET", "/api/v1/market/orderbook/BTC_USDT?depth=5", nil)
			expect(t, r, 200, "order book")
			var ob struct {
				Bids, Asks []struct{ Price, Quantity float64 }
			}
			r.json(t, &ob)
			if len(ob.Bids) > 0 && len(ob.Asks) > 0 {
				midPrice = (ob.Bids[0].Price + ob.Asks[0].Price) / 2
				t.Logf("BTC_USDT bid %.2f ask %.2f", ob.Bids[0].Price, ob.Asks[0].Price)
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("order book still empty after 60s: market maker not quoting (Binance price feed reachable?)")
			}
			time.Sleep(3 * time.Second)
		}
		expect(t, user.do(t, "GET", "/api/v1/market/orderbook/NOPE_USDT", nil), 404, "unknown pair")
		// The bare-host form (LegacyAPIPrefix) must keep working for old clients.
		expect(t, user.do(t, "GET", "/market/orderbook/BTC_USDT?depth=1", nil), 200, "legacy path without /api/v1")
	})

	t.Run("klines", func(t *testing.T) {
		r := user.do(t, "GET", "/api/v1/market/klines/BTC_USDT?interval=1m&limit=5", nil)
		expect(t, r, 200, "klines")
		if len(bytes.TrimSpace(r.body)) < 10 {
			t.Fatalf("klines body too small: %s", truncate(r.body))
		}
	})

	t.Run("market websocket", func(t *testing.T) {
		u, _ := url.Parse(c.api + "/api/v1/market/ws")
		u.Scheme = map[string]string{"http": "ws", "https": "wss"}[u.Scheme]
		hdr := http.Header{}
		hdr.Set("Origin", c.origin)
		d := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
		conn, res, err := d.Dial(u.String(), hdr)
		if err != nil {
			code := 0
			if res != nil {
				code = res.StatusCode
			}
			t.Fatalf("dial %s: %v (HTTP %d)", u, err, code)
		}
		defer conn.Close()
		seen := map[string]bool{}
		deadline := time.Now().Add(45 * time.Second)
		for !(seen["orderbook"] && seen["ticker"]) && time.Now().Before(deadline) {
			_ = conn.SetReadDeadline(deadline)
			_, msg, err := conn.ReadMessage()
			if err != nil {
				break
			}
			var m struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(msg, &m) == nil {
				seen[m.Type] = true
			}
		}
		if !seen["orderbook"] || !seen["ticker"] {
			t.Fatalf("message types received: %v, want orderbook and ticker", seen)
		}
	})

	t.Run("orders are validated", func(t *testing.T) {
		one := 1.0
		r := user.do(t, "POST", "/api/v1/orders", map[string]any{"pair_id": "BTC_USDT", "side": "buy", "type": "limit", "quantity": 0.0001, "price": one})
		expect(t, r, 422, "limit buy without funds")
		r = user.do(t, "POST", "/api/v1/orders", map[string]any{"pair_id": "BTC_USDT", "side": "buy", "type": "market", "quantity": 0.00001})
		expect(t, r, 400, "below minimum size")
		r = user.do(t, "POST", "/api/v1/orders", map[string]any{"pair_id": "BTC_USDT", "side": "sell", "type": "market", "quantity": 0.0001})
		expect(t, r, 422, "market sell without BTC")
		r = user.do(t, "GET", "/api/v1/wallet/balances", nil)
		expect(t, r, 200, "balances")
	})

	t.Run("stripe deposit then trade", func(t *testing.T) {
		if c.stripePK == "" {
			t.Skip("E2E_STRIPE_PK not set")
		}
		if !strings.HasPrefix(c.stripePK, "pk_test_") {
			t.Skip("refusing to run the card deposit against a live Stripe key")
		}
		if midPrice == 0 {
			t.Skip("no market price")
		}

		// 1. Deposit $50 with Stripe's test Visa card.
		piID := stripeDeposit(t, c, user, 5000)
		usdt := getBalance(t, user, "USDT")
		if usdt.Available != 50*usdtUnit {
			t.Fatalf("USDT after $50 deposit = %+v, want available %d", usdt, 50*usdtUnit)
		}
		// Verifying twice must not credit twice.
		expect(t, user.do(t, "POST", "/api/v1/payments/deposit/verify", map[string]string{"provider_ref": piID}), 200, "verify again")
		if again := getBalance(t, user, "USDT"); again.Balance != usdt.Balance {
			t.Fatalf("second verify changed the balance: %d → %d", usdt.Balance, again.Balance)
		}

		// 2. Market buy against the house book.
		marketBuy(t, user, "BTC_USDT", 0.0001)
		funded = true
		btc := getBalance(t, user, "BTC")
		after := getBalance(t, user, "USDT")
		if btc.Available <= 0 || after.Available >= usdt.Available {
			t.Fatalf("after buy: BTC %+v, USDT %+v", btc, after)
		}
		t.Logf("bought 0.0001 BTC for %.2f USDT", float64(usdt.Available-after.Available)/usdtUnit)
		r := user.do(t, "GET", "/api/v1/trades?pair_id=BTC_USDT", nil)
		expect(t, r, 200, "trades")
		var trades struct{ Total int }
		r.json(t, &trades)
		if trades.Total < 1 {
			t.Fatal("no trade recorded")
		}

		// 3. Resting limit order below the market locks funds; cancelling releases them.
		px := math.Round(midPrice*0.5*100) / 100
		r = user.do(t, "POST", "/api/v1/orders", map[string]any{"pair_id": "BTC_USDT", "side": "buy", "type": "limit", "quantity": 0.0001, "price": px})
		expect(t, r, 201, "limit buy")
		var lim order
		r.json(t, &lim)
		if locked := getBalance(t, user, "USDT").Locked; locked <= 0 {
			t.Fatalf("limit order locked nothing (status %q)", lim.Status)
		}
		r = user.do(t, "DELETE", "/api/v1/orders/"+lim.OrderID, nil)
		expect(t, r, 200, "cancel")
		r.json(t, &lim)
		if lim.Status != "cancelled" {
			t.Fatalf("cancel status %q", lim.Status)
		}
		if end := getBalance(t, user, "USDT"); end.Locked != 0 || end.Available != after.Available {
			t.Fatalf("after cancel USDT %+v, want unlocked %d", end, after.Available)
		}
		expect(t, user.do(t, "GET", "/api/v1/wallet/transactions", nil), 200, "transactions")
	})

	t.Run("crypto", func(t *testing.T) {
		switch {
		case c.demo:
			r := user.do(t, "GET", "/api/v1/wallet/crypto/address/ETH", nil)
			expect(t, r, 200, "ETH deposit address")
			var addr struct{ Address, Network string }
			r.json(t, &addr)
			if !strings.HasPrefix(addr.Address, "demo-") {
				t.Fatalf("demo mode returned a real-looking address %q", addr.Address)
			}
			r = user.do(t, "POST", "/api/v1/wallet/crypto/webhook", map[string]string{"address": addr.Address, "amount": "1"})
			expect(t, r, 404, "crypto deposit webhook in demo mode")
			if !funded {
				t.Skip("no demo funds (needs E2E_STRIPE_PK)")
			}
			marketBuy(t, user, "ETH_USDT", 0.002)
			eth := getBalance(t, user, "ETH")
			amount := eth.Available / 2
			r = user.do(t, "POST", "/api/v1/wallet/crypto/withdraw", map[string]any{"amount": amount, "currency": "ETH", "to_address": "demo-external-address"})
			expect(t, r, 200, "demo ETH withdrawal")
			if after := getBalance(t, user, "ETH"); after.Balance != eth.Balance-amount {
				t.Fatalf("ETH after withdrawing %d: %d, want %d", amount, after.Balance, eth.Balance-amount)
			}
		case c.crypto:
			r := user.do(t, "GET", "/api/v1/wallet/crypto/address/ETH", nil)
			expect(t, r, 200, "ETH deposit address")
			if !regexp.MustCompile(`"0x[0-9a-fA-F]{40}"`).Match(r.body) {
				t.Fatalf("no ETH address in %s", truncate(r.body))
			}
		default:
			t.Skip("set E2E_DEMO=1 (demo server) or E2E_CRYPTO=1 (real crypto)")
		}
	})

	t.Run("logout", func(t *testing.T) {
		ref := user.cookie("refresh_token")
		if ref == nil {
			t.Skip("no session")
		}
		refresh := ref.Value
		expect(t, user.do(t, "POST", "/api/v1/auth/logout", nil), 200, "logout")
		if user.cookie("access_token") != nil || user.cookie("refresh_token") != nil {
			t.Fatal("logout did not clear the session cookies")
		}
		expect(t, user.do(t, "GET", "/api/v1/auth/me", nil), 401, "me after logout")
		replay := newClient(c)
		replay.setCookie(&http.Cookie{Name: "refresh_token", Value: refresh, Path: ref.Path})
		expect(t, replay.do(t, "POST", "/api/v1/auth/refresh", nil), 401, "refresh after logout (token must be revoked)")
	})

	t.Run("frontend", func(t *testing.T) {
		if c.web == "" {
			t.Skip("E2E_WEB_URL not set")
		}
		web := &http.Client{Timeout: 30 * time.Second}
		get := func(path string) (int, string) {
			res, err := web.Get(c.web + path)
			if err != nil {
				t.Fatalf("GET %s: %v", path, err)
			}
			defer res.Body.Close()
			b, _ := io.ReadAll(res.Body)
			return res.StatusCode, string(b)
		}
		var html string
		for _, p := range []string{"/", "/login", "/register", "/markets", "/trade", "/wallet"} {
			code, body := get(p)
			if code != 200 || !strings.Contains(body, "<html") {
				t.Errorf("GET %s: %d", p, code)
			}
			if p == "/login" {
				html = body
			}
		}
		// The public build-time config is compiled into the JS chunks.
		scripts := regexp.MustCompile(`/_next/static/[^"'\s]+\.js`).FindAllString(html, -1)
		if len(scripts) == 0 {
			t.Fatal("no Next.js chunks on /login")
		}
		var bundle strings.Builder
		for _, s := range dedupe(scripts) {
			_, body := get(s)
			bundle.WriteString(body)
		}
		all := bundle.String()
		apiHost, _ := url.Parse(c.api)
		if !strings.Contains(all, apiHost.Host) {
			t.Errorf("API host %s not found in the frontend bundle (NEXT_PUBLIC_API_URL)", apiHost.Host)
		}
		if c.googleClientID != "" && !strings.Contains(all, c.googleClientID) {
			t.Errorf("Google client ID not found in the frontend bundle (NEXT_PUBLIC_GOOGLE_CLIENT_ID)")
		}
		if regexp.MustCompile(`sk_(test|live)_[0-9A-Za-z]{10,}`).MatchString(all) {
			t.Error("a Stripe SECRET key is in the frontend bundle")
		}
	})
}

// marketBuy places a market buy and waits until it is filled.
func marketBuy(t *testing.T, c *client, pair string, qty float64) {
	t.Helper()
	r := c.do(t, "POST", "/api/v1/orders", map[string]any{"pair_id": pair, "side": "buy", "type": "market", "quantity": qty})
	expect(t, r, 201, "market buy "+pair)
	var o order
	r.json(t, &o)
	deadline := time.Now().Add(15 * time.Second)
	for o.Status != "filled" && time.Now().Before(deadline) {
		time.Sleep(time.Second)
		r = c.do(t, "GET", "/api/v1/orders?pair_id="+pair, nil)
		var list struct{ Orders []order }
		r.json(t, &list)
		for _, x := range list.Orders {
			if x.OrderID == o.OrderID {
				o = x
			}
		}
	}
	if o.Status != "filled" {
		t.Fatalf("market buy %s: status %q, filled %v", pair, o.Status, o.FilledQuantity)
	}
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// stripeDeposit pays `cents` USD into the client's wallet with Stripe's test Visa card:
// the API creates a PaymentIntent, the test confirms it with the publishable key (as
// Stripe.js would), then asks the API to verify it. Returns the PaymentIntent ID.
func stripeDeposit(t *testing.T, c cfg, cl *client, cents int) string {
	t.Helper()
	r := cl.do(t, "POST", "/api/v1/payments/deposit/intent", map[string]any{"amount": cents, "currency": "USD"})
	expect(t, r, 201, "deposit intent")
	var intent struct {
		ClientSecret string `json:"client_secret"`
	}
	r.json(t, &intent)
	piID, _, ok := strings.Cut(intent.ClientSecret, "_secret_")
	if !ok || !strings.HasPrefix(piID, "pi_") {
		t.Fatal("deposit intent returned no PaymentIntent client secret")
	}
	form := url.Values{
		"client_secret":  {intent.ClientSecret},
		"payment_method": {"pm_card_visa"},
		"return_url":     {c.origin + "/wallet"},
	}
	req, _ := http.NewRequest("POST", "https://api.stripe.com/v1/payment_intents/"+piID+"/confirm", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(c.stripePK, "")
	res, err := cl.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	var pi struct {
		Status string `json:"status"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(b, &pi)
	if pi.Status != "succeeded" {
		t.Fatalf("Stripe confirm: HTTP %d status %q %s", res.StatusCode, pi.Status, pi.Error.Message)
	}
	expect(t, cl.do(t, "POST", "/api/v1/payments/deposit/verify", map[string]string{"provider_ref": piID}), 200, "verify deposit")
	return piID
}
