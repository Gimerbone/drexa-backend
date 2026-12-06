package config

import (
	"log"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

// splitCSV turns a comma-separated env value into a trimmed, non-empty slice.
func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

type Config struct {
	App      AppConfig
	DB       DBConfig
	JWT      JWTConfig
	Twilio   TwilioConfig
	SendGrid SendGridConfig
	Resend   ResendConfig
	Tatum    TatumConfig
	Stripe   StripeConfig
	PayPal   PayPalConfig
	Didit    DiditConfig
	Google   GoogleConfig
	Escrow   EscrowConfig
}

type GoogleConfig struct {
	ClientID string
}

type AppConfig struct {
	Port           string
	Env            string
	AllowedOrigins []string
	ReadTimeout    time.Duration
	WriteTimeout   time.Duration
	IdleTimeout    time.Duration
	DemoMode       bool // DEMO_MODE: simulated crypto (no Tatum, no blockchain, no keys)
}

type DBConfig struct {
	DSN             string
	MaxIdleConns    int
	MaxOpenConns    int
	ConnMaxLifetime time.Duration
}

type JWTConfig struct {
	Secret            string
	AccessExpiration  time.Duration
	RefreshExpiration time.Duration
}

type TwilioConfig struct {
	AccountSID string
	AuthToken  string
	FromPhone  string
}

type SendGridConfig struct {
	APIKey    string
	FromEmail string
	FromName  string
	AppURL    string
}

type ResendConfig struct {
	APIKey    string
	FromEmail string
	FromName  string
}

type TatumConfig struct {
	APIKey         string
	BTCGatewayURL  string
	ETHGatewayURL  string
	WebhookBaseURL string
	BTCXpub        string
	ETHXpub        string
	SOLAddress     string // Solana hot-wallet address (all users share one address)
	BNBXpub        string // BSC master xpub for per-user HD derivation
	BTCAddress     string
	BTCPrivateKey  string
	ETHPrivateKey  string
}

type StripeConfig struct {
	SecretKey      string
	WebhookSecret  string
	PublishableKey string
}

// PayPalConfig holds PayPal REST API credentials, used for the withdrawal payout leg
// (PayPal Payouts). BaseURL selects sandbox vs live.
type PayPalConfig struct {
	ClientID string
	Secret   string
	BaseURL  string // e.g. https://api-m.sandbox.paypal.com (sandbox) or https://api-m.paypal.com (live)
}

// DiditConfig holds Didit identity-verification credentials.
// WorkflowID is per-session config (not a secret) — kept here for convenience.
type DiditConfig struct {
	APIKey        string
	WebhookSecret string
	WorkflowID    string
}

// EscrowConfig configures the on-chain P2P escrow smart-contract integration.
// Leave RPCURL / ContractAddress / PrivateKey empty to disable on-chain escrow
// (P2P escrow endpoints then return a clear "not configured" error).
type EscrowConfig struct {
	RPCURL          string        // EVM JSON-RPC endpoint (local node or Sepolia)
	ChainID         int64         // 0 = auto-detect from the node
	ContractAddress string        // deployed P2PEscrow address
	PrivateKey      string        // platform signer = contract arbiter (SECRET; never log)
	ConfirmTimeout  time.Duration // max wait for a tx to be mined
}

func Load() *Config {
	_ = godotenv.Load() // optional; env vars take precedence
	if err := applyFileSecrets(secretKeys); err != nil {
		log.Fatalf("config: %v", err)
	}
	viper.AutomaticEnv()

	viper.SetDefault("APP_PORT", ":8080")
	viper.SetDefault("APP_ENV", "development")
	// Demo money unless DEMO_MODE=false is set explicitly: real Stripe charges and
	// on-chain withdrawals must be opted into, never reached by a missing variable.
	viper.SetDefault("DEMO_MODE", true)
	viper.SetDefault("CORS_ALLOWED_ORIGINS", "http://localhost:3000")
	viper.SetDefault("DB_MAX_IDLE_CONNS", 10)
	viper.SetDefault("DB_MAX_OPEN_CONNS", 100)
	viper.SetDefault("DB_CONN_MAX_LIFETIME", "1h")
	viper.SetDefault("JWT_ACCESS_EXPIRATION", "15m")
	viper.SetDefault("JWT_REFRESH_EXPIRATION", "168h")
	viper.SetDefault("SENDGRID_FROM_NAME", "Drexa")
	viper.SetDefault("APP_URL", "http://localhost:3000")
	// Resend (email provider). onboarding@resend.dev works in test mode without a
	// verified domain, but can only deliver to the Resend account owner's address.
	viper.SetDefault("RESEND_FROM_EMAIL", "onboarding@resend.dev")
	viper.SetDefault("RESEND_FROM_NAME", "Drexa")
	// PayPal Payouts — default to sandbox so local dev never hits live money.
	viper.SetDefault("PAYPAL_BASE_URL", "https://api-m.sandbox.paypal.com")
	// Didit "Drexa" KYC workflow. Per-session config, not a secret — overridable via env.
	viper.SetDefault("DIDIT_WORKFLOW_ID", "3b3ef226-0f3f-49cb-9be6-9fbfc19a0885")
	// On-chain P2P escrow. ChainID 0 auto-detects from the node.
	viper.SetDefault("ESCROW_CHAIN_ID", 0)
	viper.SetDefault("ESCROW_CONFIRM_TIMEOUT", "90s")

	// Tatum: pick the API key for the active network and tolerate both env-var
	// naming conventions; the master xpub may live under *_XPUB or *_ADDRESS.
	tatumKey := viper.GetString("TATUM_API_KEY_TESTNET")
	if viper.GetString("TATUM_ENV") == "mainnet" {
		tatumKey = viper.GetString("TATUM_API_KEY_MAINNET")
	}
	if tatumKey == "" {
		tatumKey = viper.GetString("TATUM_TESTNET_API_KEY")
	}
	if tatumKey == "" {
		tatumKey = viper.GetString("TATUM_WALLET_API_KEY")
	}
	btcXpub := viper.GetString("BTC_MASTER_XPUB")
	if btcXpub == "" {
		btcXpub = viper.GetString("BTC_MASTER_ADDRESS")
	}
	ethXpub := viper.GetString("ETH_MASTER_XPUB")
	if ethXpub == "" {
		ethXpub = viper.GetString("ETH_MASTER_ADDRESS")
	}
	bnbXpub := viper.GetString("BNB_MASTER_XPUB")
	solAddress := viper.GetString("SOL_HOT_ADDRESS")

	return &Config{
		App: AppConfig{
			Port:           viper.GetString("APP_PORT"),
			Env:            viper.GetString("APP_ENV"),
			DemoMode:       viper.GetBool("DEMO_MODE"),
			AllowedOrigins: splitCSV(viper.GetString("CORS_ALLOWED_ORIGINS")),
			ReadTimeout:    5 * time.Second,
			WriteTimeout:   10 * time.Second,
			IdleTimeout:    120 * time.Second,
		},
		DB: DBConfig{
			DSN:             viper.GetString("DB_DSN"),
			MaxIdleConns:    viper.GetInt("DB_MAX_IDLE_CONNS"),
			MaxOpenConns:    viper.GetInt("DB_MAX_OPEN_CONNS"),
			ConnMaxLifetime: viper.GetDuration("DB_CONN_MAX_LIFETIME"),
		},
		JWT: JWTConfig{
			Secret:            viper.GetString("JWT_SECRET"),
			AccessExpiration:  viper.GetDuration("JWT_ACCESS_EXPIRATION"),
			RefreshExpiration: viper.GetDuration("JWT_REFRESH_EXPIRATION"),
		},
		Twilio: TwilioConfig{
			AccountSID: viper.GetString("TWILIO_ACCOUNT_SID"),
			AuthToken:  viper.GetString("TWILIO_AUTH_TOKEN"),
			FromPhone:  viper.GetString("TWILIO_FROM_PHONE"),
		},
		SendGrid: SendGridConfig{
			APIKey:    viper.GetString("SENDGRID_API_KEY"),
			FromEmail: viper.GetString("SENDGRID_FROM_EMAIL"),
			FromName:  viper.GetString("SENDGRID_FROM_NAME"),
			AppURL:    viper.GetString("APP_URL"),
		},
		Resend: ResendConfig{
			APIKey:    viper.GetString("RESEND_API_KEY"),
			FromEmail: viper.GetString("RESEND_FROM_EMAIL"),
			FromName:  viper.GetString("RESEND_FROM_NAME"),
		},
		Tatum: TatumConfig{
			APIKey:         tatumKey,
			BTCGatewayURL:  viper.GetString("TATUM_BTC_GATEWAY_URL"),
			ETHGatewayURL:  viper.GetString("TATUM_ETH_GATEWAY_URL"),
			WebhookBaseURL: viper.GetString("TATUM_WEBHOOK_BASE_URL"),
			BTCXpub:        btcXpub,
			ETHXpub:        ethXpub,
			SOLAddress:     solAddress,
			BNBXpub:        bnbXpub,
			BTCAddress:     viper.GetString("BTC_HOT_ADDRESS"),
			BTCPrivateKey:  viper.GetString("BTC_MASTER_PRIVATE_KEY"),
			ETHPrivateKey:  viper.GetString("ETH_MASTER_PRIVATE_KEY"),
		},
		Stripe: StripeConfig{
			SecretKey:      viper.GetString("STRIPE_SECRET_KEY"),
			WebhookSecret:  viper.GetString("STRIPE_WEBHOOK_SECRET"),
			PublishableKey: viper.GetString("STRIPE_PUBLISHABLE_KEY"),
		},
		PayPal: PayPalConfig{
			ClientID: viper.GetString("PAYPAL_CLIENT_ID"),
			Secret:   viper.GetString("PAYPAL_SECRET"),
			BaseURL:  viper.GetString("PAYPAL_BASE_URL"),
		},
		Didit: DiditConfig{
			APIKey:        viper.GetString("DIDIT_API_KEY"),
			WebhookSecret: viper.GetString("DIDIT_WEBHOOK_SECRET"),
			WorkflowID:    viper.GetString("DIDIT_WORKFLOW_ID"),
		},
		Google: GoogleConfig{
			ClientID: viper.GetString("GOOGLE_CLIENT_ID"),
		},
		Escrow: EscrowConfig{
			RPCURL:          viper.GetString("ESCROW_RPC_URL"),
			ChainID:         viper.GetInt64("ESCROW_CHAIN_ID"),
			ContractAddress: viper.GetString("ESCROW_CONTRACT_ADDRESS"),
			PrivateKey:      viper.GetString("ESCROW_PRIVATE_KEY"),
			ConfirmTimeout:  viper.GetDuration("ESCROW_CONFIRM_TIMEOUT"),
		},
	}
}
