package usecase

import (
	"context"
	"errors"
	"testing"

	"drexa/internal/wallet"
)

// Fakes embed the interface: any method a test does not expect panics.

type fakeWallets struct {
	wallet.WalletRepository
	w *wallet.Wallet
}

func (f *fakeWallets) FindByUserAndCurrency(context.Context, string, wallet.CurrencyCode) (*wallet.Wallet, error) {
	return f.w, nil
}
func (f *fakeWallets) FindByIDForUpdate(context.Context, string) (*wallet.Wallet, error) {
	c := *f.w
	return &c, nil
}
func (f *fakeWallets) UpdateBalance(_ context.Context, _ string, b int64) error {
	f.w.Balance = b
	return nil
}

type fakeTxs struct {
	wallet.TransactionRepository
	rows map[string]*wallet.Transaction
}

func (f *fakeTxs) Create(_ context.Context, tx *wallet.Transaction) error {
	f.rows[tx.TxID] = tx
	return nil
}
func (f *fakeTxs) FindByID(_ context.Context, id string) (*wallet.Transaction, error) {
	if tx, ok := f.rows[id]; ok {
		return tx, nil
	}
	return nil, errors.New("not found")
}

type noAddresses struct{ wallet.CryptoAddressRepository }

func (noAddresses) FindByAddress(context.Context, string) (*wallet.CryptoAddress, error) {
	return nil, errors.New("not found")
}

type fakeChain struct {
	wallet.CryptoProvider
	err   error
	calls int
}

func (f *fakeChain) SendTransaction(context.Context, string, string, string) (string, error) {
	f.calls++
	return "0xhash", f.err
}

type inlineTx struct{}

func (inlineTx) Do(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func TestInitiateCryptoWithdrawal(t *testing.T) {
	const start = int64(1_000_000)
	tests := []struct {
		name        string
		currency    wallet.CurrencyCode
		sendErr     error
		wantErr     bool
		wantBalance int64
		wantSends   int
		wantRows    int // withdrawal + reversal rows written
	}{
		{"sent", wallet.CurrencyETH, nil, false, start - 400_000, 1, 1},
		{"send fails: balance refunded", wallet.CurrencyBTC, errors.New("hot wallet not configured"), true, start, 1, 2},
		{"unsupported currency: nothing debited", wallet.CurrencyUSDT, nil, true, start, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wallets := &fakeWallets{w: &wallet.Wallet{WalletID: "w1", UserID: "u1", Currency: tt.currency, Balance: start, Status: wallet.WalletStatusActive}}
			txs := &fakeTxs{rows: map[string]*wallet.Transaction{}}
			chain := &fakeChain{err: tt.sendErr}
			uc := NewWalletUsecase(wallets, txs, nil, nil, noAddresses{}, nil, nil, chain, inlineTx{})

			_, err := uc.InitiateCryptoWithdrawal(context.Background(), "u1", &wallet.InitiateCryptoWithdrawalRequest{
				Amount: 400_000, Currency: tt.currency, ToAddress: "external-address",
			})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if wallets.w.Balance != tt.wantBalance {
				t.Errorf("balance = %d, want %d", wallets.w.Balance, tt.wantBalance)
			}
			if chain.calls != tt.wantSends {
				t.Errorf("on-chain sends = %d, want %d", chain.calls, tt.wantSends)
			}
			if len(txs.rows) != tt.wantRows {
				t.Errorf("transaction rows = %d, want %d", len(txs.rows), tt.wantRows)
			}
		})
	}
}
