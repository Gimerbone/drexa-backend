package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// DemoCryptoProvider replaces Tatum when DEMO_MODE is on. It never calls a
// blockchain or Tatum and needs no keys: deposit addresses are deliberately
// invalid ("demo-…") so nobody can send real coins to them, and a withdrawal
// only moves the demo balance on the internal ledger.
type DemoCryptoProvider struct{}

func NewDemoCryptoProvider() *DemoCryptoProvider { return &DemoCryptoProvider{} }

func (DemoCryptoProvider) GenerateWallet(_ context.Context, chain string) (string, error) {
	return "demo-xpub-" + chain, nil
}

func (DemoCryptoProvider) GetXpub(chain string) (string, error) {
	return "demo-xpub-" + chain, nil
}

func (DemoCryptoProvider) DeriveAddress(_ context.Context, chain, _ string, index int) (string, error) {
	return fmt.Sprintf("demo-%s-%08d", chain, index), nil
}

func (DemoCryptoProvider) GetBalance(context.Context, string, string) (string, error) {
	return "0", nil
}

func (DemoCryptoProvider) SendTransaction(context.Context, string, string, string) (string, error) {
	return "demo-tx-" + uuid.NewString(), nil
}

func (DemoCryptoProvider) SubscribeAddressWebhook(context.Context, string, string) (string, error) {
	return "", nil
}

// NetworkLabel is shown to users next to their deposit address.
func (DemoCryptoProvider) NetworkLabel(chain string) string {
	return "Demo " + chain + " (not a real network: do not send real coins)"
}
