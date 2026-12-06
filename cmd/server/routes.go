package main

import (
	"net/http"

	"drexa/internal/auth"
	"drexa/internal/kyc"
	"drexa/internal/market"
	"drexa/internal/order"
	"drexa/internal/p2p"
	"drexa/internal/wallet"
	"drexa/pkg/config"
)

func addRoutes(
	mux *http.ServeMux,
	cfg *config.Config,
	authUc auth.AuthUsecase,
	kycH *kyc.Handler,
	orderSvc order.Service,
	walletUc wallet.WalletUsecase,
	adminWalletUc wallet.AdminWalletUsecase,
	cryptoWalletUc wallet.CryptoWalletUsecase,
	marketHub *market.Hub,
	tokenSvc auth.TokenService,
	p2pH *p2p.Handler,
) {
	mux.Handle("/", http.NotFoundHandler())

	jwt := auth.JWTMiddleware(tokenSvc)
	admin := auth.RequireRole(auth.RoleAdmin)



	// ── Public auth ───────────────────────────────────────────────────────────
	mux.Handle("POST /api/v1/auth/register", auth.HandleRegister(authUc))
	mux.Handle("POST /api/v1/auth/login", auth.HandleLogin(authUc))
	mux.Handle("POST /api/v1/auth/google", auth.HandleGoogleLogin(authUc))
	mux.Handle("POST /api/v1/auth/logout", auth.HandleLogout(authUc))
	mux.Handle("POST /api/v1/auth/refresh", auth.HandleRefreshToken(authUc))

	// ── Protected auth (JWT required) ─────────────────────────────────────────
	mux.Handle("GET /api/v1/auth/me",                jwt(auth.HandleGetMe(authUc)))
	mux.Handle("POST /api/v1/auth/logout/all",       jwt(auth.HandleLogoutAll(authUc)))
	mux.Handle("POST /api/v1/auth/password/change",  jwt(auth.HandleChangePassword(authUc)))
	mux.Handle("POST /api/v1/auth/otp/phone/send",   jwt(auth.HandleSendPhoneOTP(authUc)))
	mux.Handle("POST /api/v1/auth/otp/phone/verify", jwt(auth.HandleVerifyPhoneOTP(authUc)))
	mux.Handle("POST /api/v1/auth/pin/set", jwt(auth.HandleSetTradingPIN(authUc)))
	mux.Handle("POST /api/v1/auth/pin/verify", jwt(auth.HandleVerifyTradingPIN(authUc)))

	// ── 2FA (TOTP) ────────────────────────────────────────────────────────────
	mux.Handle("POST /api/v1/auth/login/2fa", auth.HandleLoginTwoFA(authUc, tokenSvc))
	mux.Handle("POST /api/v1/auth/2fa/setup", jwt(auth.HandleTwoFASetup(authUc)))
	mux.Handle("POST /api/v1/auth/2fa/enable", jwt(auth.HandleTwoFAEnable(authUc)))
	mux.Handle("POST /api/v1/auth/2fa/disable", jwt(auth.HandleTwoFADisable(authUc)))

	// ── KYC — user facing (JWT required) ──────────────────────────────────────
	mux.Handle("POST /api/v1/kyc/submit", jwt(http.HandlerFunc(kycH.HandleSubmit)))
	mux.Handle("GET /api/v1/kyc/status", jwt(http.HandlerFunc(kycH.HandleGetStatus)))



	// ── KYC — admin facing (JWT + admin role) ─────────────────────────────────
	mux.Handle("GET /api/v1/admin/kyc", jwt(admin(http.HandlerFunc(kycH.HandleAdminList))))
	mux.Handle("GET /api/v1/admin/kyc/{id}", jwt(admin(http.HandlerFunc(kycH.HandleAdminGet))))
	mux.Handle("POST /api/v1/admin/kyc/{id}/approve", jwt(admin(http.HandlerFunc(kycH.HandleAdminApprove))))
	mux.Handle("POST /api/v1/admin/kyc/{id}/reject", jwt(admin(http.HandlerFunc(kycH.HandleAdminReject))))

	// ── Orders (JWT required) ─────────────────────────────────────────────────
	mux.Handle("POST /api/v1/orders", jwt(order.HandleOrder(orderSvc)))
	mux.Handle("GET /api/v1/orders", jwt(order.HandleListOrders(orderSvc)))
	mux.Handle("DELETE /api/v1/orders/{orderID}", jwt(order.HandleCancelOrder(orderSvc)))

	// ── Trades (JWT required) ─────────────────────────────────────────────────
	mux.Handle("GET /api/v1/trades", jwt(order.HandleListTrades(orderSvc)))

	// ── Payments — Stripe PaymentIntent (embedded Elements flow) ──────────────
	// The frontend's DepositPanel posts here to get a client_secret for Stripe.js.
	mux.Handle("POST /api/v1/payments/deposit/intent", jwt(wallet.HandleCreateDepositIntent(walletUc)))
	// The frontend's DepositPanel posts here to explicitly verify the payment intent.
	mux.Handle("POST /api/v1/payments/deposit/verify", jwt(wallet.HandleVerifyDeposit(walletUc)))
	// Stripe webhook alias (mirrors /wallet/deposit/webhook) — signature-verified, public.
	mux.Handle("POST /api/v1/payments/webhook",        wallet.HandleDepositWebhook(walletUc, cfg.Stripe.WebhookSecret))

	// ── Wallet — user facing (JWT required) ───────────────────────────────────
	mux.Handle("GET /api/v1/wallet/balances", jwt(wallet.HandleGetBalances(walletUc)))
	mux.Handle("GET /api/v1/wallet/balances/{currency}", jwt(wallet.HandleGetBalance(walletUc)))
	// Singular alias — the frontend calls GET /wallet/balance/{currency}.
	mux.Handle("GET /api/v1/wallet/balance/{currency}",  jwt(wallet.HandleGetBalance(walletUc)))
	mux.Handle("POST /api/v1/wallet/deposit",            jwt(wallet.HandleInitiateDeposit(walletUc)))
	mux.Handle("POST /api/v1/wallet/withdraw",           jwt(wallet.HandleInitiateWithdrawal(walletUc)))
	mux.Handle("GET /api/v1/wallet/transactions",        jwt(wallet.HandleGetTransactions(walletUc)))
	mux.Handle("POST /api/v1/wallet/transfer",           jwt(wallet.HandleTransfer(walletUc)))

	// ── Wallet — Crypto (JWT required) ────────────────────────────────────────
	mux.Handle("GET /api/v1/wallet/crypto/address/{currency}", jwt(wallet.HandleGetCryptoAddress(cryptoWalletUc)))
	mux.Handle("GET /api/v1/wallet/crypto/assets", jwt(wallet.HandleGetCryptoAssets(cryptoWalletUc)))
	mux.Handle("POST /api/v1/wallet/crypto/withdraw", jwt(wallet.HandleCryptoWithdrawal(walletUc)))

	// ── Wallet — payment provider webhook (public; verify signature in prod) ───
	mux.Handle("POST /api/v1/wallet/deposit/webhook", wallet.HandleDepositWebhook(walletUc, cfg.Stripe.WebhookSecret))
	// Tatum deposit webhooks. Not registered in demo mode: nothing subscribes,
	// so any call would be forged.
	if !cfg.App.DemoMode {
		mux.Handle("POST /api/v1/wallet/crypto/webhook", wallet.HandleCryptoWebhook(cryptoWalletUc))
	}

	// ── Wallet — admin facing (JWT + admin role) ──────────────────────────────
	mux.Handle("GET /api/v1/admin/wallet/withdrawals", jwt(admin(wallet.HandleAdminListWithdrawals(adminWalletUc))))
	mux.Handle("POST /api/v1/admin/wallet/withdrawals/{withdrawal_id}/approve", jwt(admin(wallet.HandleAdminApproveWithdrawal(adminWalletUc))))
	mux.Handle("POST /api/v1/admin/wallet/withdrawals/{withdrawal_id}/reject", jwt(admin(wallet.HandleAdminRejectWithdrawal(adminWalletUc))))

	// ── Market data (public) ──────────────────────────────────────────────────
	// WebSocket: streams orderbook + ticker events.
	mux.Handle("/api/v1/market/ws", market.HandleWebSocket(marketHub))
	// Order book depth snapshot.
	mux.Handle("GET /api/v1/market/orderbook/{pairID}", order.HandleOrderBook(orderSvc))
	// OHLCV klines — proxied from Binance, no auth required.
	mux.Handle("GET /api/v1/market/klines/{pairID}", market.HandleKlines())

	// ── P2P Marketplace (JWT required for most) ───────────────────────────────
	mux.Handle("GET /api/v1/p2p/ads", jwt(http.HandlerFunc(p2pH.ListAds)))
	mux.Handle("GET /api/v1/p2p/ads/{id}", jwt(http.HandlerFunc(p2pH.GetAd)))
	mux.Handle("POST /api/v1/p2p/ads", jwt(http.HandlerFunc(p2pH.CreateAd)))
	// GET /mine must come before /{id} to avoid collision
	mux.Handle("GET /api/v1/p2p/ads/mine", jwt(http.HandlerFunc(p2pH.MyAds))) // note: standard net/http mux does exact match or trailing slash
	mux.Handle("POST /api/v1/p2p/ads/{id}/status", jwt(http.HandlerFunc(p2pH.SetAdStatus)))

	mux.Handle("POST /api/v1/p2p/orders", jwt(http.HandlerFunc(p2pH.CreateOrder)))
	mux.Handle("GET /api/v1/p2p/orders/mine", jwt(http.HandlerFunc(p2pH.MyOrders)))
	mux.Handle("GET /api/v1/p2p/orders/{id}", jwt(http.HandlerFunc(p2pH.GetOrder)))
	mux.Handle("GET /api/v1/p2p/orders/{id}/escrow", jwt(http.HandlerFunc(p2pH.EscrowInfo)))
	mux.Handle("POST /api/v1/p2p/orders/{id}/paid", jwt(http.HandlerFunc(p2pH.MarkPaid)))
	mux.Handle("POST /api/v1/p2p/orders/{id}/release", jwt(http.HandlerFunc(p2pH.ReleaseOrder)))
	mux.Handle("POST /api/v1/p2p/orders/{id}/cancel", jwt(http.HandlerFunc(p2pH.CancelOrder)))
	mux.Handle("POST /api/v1/p2p/orders/{id}/dispute", jwt(http.HandlerFunc(p2pH.OpenDispute)))

	// ── P2P Admin (JWT + Admin) ───────────────────────────────────────────────
	mux.Handle("GET /api/v1/admin/p2p/disputes", jwt(admin(http.HandlerFunc(p2pH.AdminListDisputes))))
	mux.Handle("POST /api/v1/admin/p2p/disputes/{id}/resolve", jwt(admin(http.HandlerFunc(p2pH.AdminResolveDispute))))

}
