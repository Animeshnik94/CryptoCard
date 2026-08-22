package mock

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/crypto"
	"github.com/cryptocard/backend/internal/provider"
)

// Custodian is an in-process crypto custody platform.
//
// Addresses look right for their chain, and confirmations accumulate with wall
// clock time at roughly each chain's real block interval, so the confirmation
// progress bar in the app can be exercised properly.
type Custodian struct {
	mu sync.RWMutex
	// addresses maps a chain address back to when it was assigned.
	addresses map[string]time.Time
	// transfers records simulated inbound transfers by tx hash.
	transfers     map[string]*simulatedTransfer
	webhookSecret string
}

// simulatedTransfer is a deposit the sandbox is tracking.
type simulatedTransfer struct {
	Network  domain.Network
	SeenAt   time.Time
	Finished bool
}

// NewCustodian builds a sandbox custodian.
func NewCustodian(webhookSecret string) *Custodian {
	return &Custodian{
		addresses:     make(map[string]time.Time),
		transfers:     make(map[string]*simulatedTransfer),
		webhookSecret: webhookSecret,
	}
}

// Name identifies the provider.
func (c *Custodian) Name() domain.CustodyProvider { return domain.CustodyProviderMock }

// AssignAddress returns a receive address in the right format for the chain.
func (c *Custodian) AssignAddress(_ context.Context, req provider.DepositAddressRequest) (*provider.AssignedAddress, error) {
	if !req.Network.SupportsAsset(req.Asset) {
		return nil, domain.ErrNetworkNotSupported.WithMessage(
			"%s is not available on %s.", req.Asset, req.Network.DisplayName())
	}

	address, err := generateAddress(req.Network)
	if err != nil {
		return nil, fmt.Errorf("mock custodian: generate address: %w", err)
	}

	ref, err := randomID("wallet")
	if err != nil {
		return nil, fmt.Errorf("mock custodian: generate reference: %w", err)
	}

	c.mu.Lock()
	c.addresses[address] = time.Now().UTC()
	c.mu.Unlock()

	return &provider.AssignedAddress{
		Address:     address,
		ProviderRef: ref,
	}, nil
}

// blockInterval is roughly how long each chain takes to produce a block. Used
// to age simulated confirmations realistically.
var blockInterval = map[domain.Network]time.Duration{
	domain.NetworkEthereum: 12 * time.Second,
	domain.NetworkPolygon:  2 * time.Second,
	domain.NetworkArbitrum: 250 * time.Millisecond,
	domain.NetworkBase:     2 * time.Second,
	domain.NetworkTron:     3 * time.Second,
	domain.NetworkSolana:   400 * time.Millisecond,
}

// Confirmations reports how many blocks currently bury a transfer.
//
// An unknown hash starts being tracked on first sight, so a transfer reported
// by a webhook can then be polled for progress.
func (c *Custodian) Confirmations(_ context.Context, network domain.Network, txHash string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	transfer, known := c.transfers[txHash]
	if !known {
		transfer = &simulatedTransfer{Network: network, SeenAt: time.Now().UTC()}
		c.transfers[txHash] = transfer
	}

	interval, ok := blockInterval[transfer.Network]
	if !ok {
		interval = 12 * time.Second
	}

	elapsed := time.Since(transfer.SeenAt)
	confirmations := int(elapsed / interval)

	return confirmations, nil
}

// SimulateDeposit registers an inbound transfer, for tests and for the sandbox
// endpoint that lets the app be exercised without a real chain.
func (c *Custodian) SimulateDeposit(network domain.Network, txHash string, confirmedAgo time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.transfers[txHash] = &simulatedTransfer{
		Network: network,
		SeenAt:  time.Now().UTC().Add(-confirmedAgo),
	}
}

// VerifyWebhook checks the HMAC signature on an inbound notification.
//
// This is the single most security-critical method in the sandbox: an
// unverified webhook can credit an arbitrary balance. It is implemented
// properly rather than stubbed to true, so the real signature path is
// exercised in development too.
func (c *Custodian) VerifyWebhook(payload []byte, signature string) bool {
	if c.webhookSecret == "" || signature == "" {
		return false
	}

	expected, err := hex.DecodeString(strings.TrimPrefix(signature, "sha256="))
	if err != nil {
		return false
	}

	return crypto.VerifyHMACSHA256([]byte(c.webhookSecret), payload, expected)
}

// SignWebhook produces the signature a caller must send. Used by the sandbox
// endpoint and by tests to build a valid request.
func (c *Custodian) SignWebhook(payload []byte) string {
	hasher := crypto.NewTokenHasher(c.webhookSecret)
	return "sha256=" + hex.EncodeToString(hasher.Hash(string(payload)))
}

// generateAddress builds an address in the right shape for its chain. Format
// matters: the app validates and renders these, and QR codes are built from them.
func generateAddress(network domain.Network) (string, error) {
	switch network {
	case domain.NetworkEthereum, domain.NetworkPolygon, domain.NetworkArbitrum, domain.NetworkBase:
		// EVM: 0x followed by 40 hex characters.
		raw := make([]byte, 20)
		if _, err := rand.Read(raw); err != nil {
			return "", err
		}
		return "0x" + hex.EncodeToString(raw), nil

	case domain.NetworkTron:
		// Tron: base58, 34 characters, always starting with T.
		body, err := randomBase58(33)
		if err != nil {
			return "", err
		}
		return "T" + body, nil

	case domain.NetworkSolana:
		// Solana: base58, 32 to 44 characters.
		return randomBase58(44)

	default:
		return "", domain.ErrNetworkNotSupported.WithMessage(
			"No address format is defined for %s.", network)
	}
}

// base58Alphabet omits 0, O, I and l, which are easy to confuse by eye.
const base58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// randomBase58 returns n random base58 characters.
func randomBase58(n int) (string, error) {
	var builder strings.Builder
	builder.Grow(n)

	for i := 0; i < n; i++ {
		index, err := rand.Int(rand.Reader, big.NewInt(int64(len(base58Alphabet))))
		if err != nil {
			return "", err
		}
		builder.WriteByte(base58Alphabet[index.Int64()])
	}

	return builder.String(), nil
}
