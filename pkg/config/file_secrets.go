package config

import (
	"fmt"
	"os"
	"strings"
)

// secretKeys are the config values that may be supplied as a file instead of an
// env var: set KEY_FILE=/path and the file's contents become KEY. This lets
// secrets be mounted as files (e.g. the GKE Secret Manager add-on) rather than
// passed as plain environment variables. The list is explicit on purpose, so
// unrelated variables such as SSL_CERT_FILE are never touched.
var secretKeys = []string{
	"DB_DSN",
	"JWT_SECRET",
	"STRIPE_SECRET_KEY",
	"STRIPE_WEBHOOK_SECRET",
	"TWILIO_AUTH_TOKEN",
	"RESEND_API_KEY",
	"SENDGRID_API_KEY",
	"TATUM_API_KEY_MAINNET",
	"TATUM_API_KEY_TESTNET",
	"TATUM_WALLET_API_KEY",
	"TATUM_TESTNET_API_KEY",
	"BTC_MASTER_PRIVATE_KEY",
	"ETH_MASTER_PRIVATE_KEY",
	"ESCROW_PRIVATE_KEY",
	"PAYPAL_SECRET",
	"DIDIT_API_KEY",
	"DIDIT_WEBHOOK_SECRET",
}

// applyFileSecrets resolves KEY_FILE into KEY for each of keys, so the rest of
// the config (Viper AutomaticEnv) reads it like any other env var. It fails if a
// file can't be read, or if both KEY and KEY_FILE are set, because silently
// picking one would hide a misconfiguration.
func applyFileSecrets(keys []string) error {
	for _, key := range keys {
		fileVar := key + "_FILE"
		path := os.Getenv(fileVar)
		if path == "" {
			continue
		}
		if os.Getenv(key) != "" {
			return fmt.Errorf("both %s and %s are set; use only one", key, fileVar)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			// The error names the variable and path only, never file contents.
			return fmt.Errorf("reading %s (%s): %w", fileVar, path, err)
		}
		if err := os.Setenv(key, strings.TrimSpace(string(data))); err != nil {
			return fmt.Errorf("setting %s: %w", key, err)
		}
	}
	return nil
}
