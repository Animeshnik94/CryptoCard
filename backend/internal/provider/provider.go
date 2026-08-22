// Package provider declares the external systems the platform depends on and
// ships a working in-process implementation of each.
//
// Three integrations sit behind these interfaces: a card issuer, a crypto
// custodian, and a price feed. All three are vendors with long onboarding —
// Marqeta, Fireblocks, a market data provider — and none of them can be signed
// up for in an afternoon.
//
// The mock implementations are therefore not stubs that return zero values.
// They model the real behaviour: cards get plausible PANs that pass Luhn,
// deposits accumulate confirmations over time, rates move. The whole product
// runs end to end against them with no vendor account at all, and swapping in
// the real integration later changes one line of wiring.
package provider

import (
	"context"
	"time"

	"github.com/cryptocard/backend/internal/domain"
)

// ---------------------------------------------------------------------------
// Card issuing
// ---------------------------------------------------------------------------

// IssueCardRequest asks the issuer to create a card.
type IssueCardRequest struct {
	UserID             string
	CardholderName     string
	SettlementCurrency domain.AssetCode
	IsVirtual          bool
	// IdempotencyKey lets the issuer collapse a retried request rather than
	// issuing two cards.
	IdempotencyKey string
}

// IssuedCard is what the issuer returns. It deliberately carries no PAN: the
// full number is fetched separately, on demand, and never stored.
type IssuedCard struct {
	ProviderCardID string
	ProviderToken  string
	LastFour       string
	Brand          domain.CardBrand
	ExpMonth       int
	ExpYear        int
}

// CardDetails is the sensitive payload shown once, in the app, on request.
//
// It is never written to the database, never logged, and never cached. It
// travels from the issuer through the API to the client and is then discarded.
type CardDetails struct {
	PAN        string
	CVV        string
	ExpMonth   int
	ExpYear    int
	Cardholder string
	// ExpiresAt is when this fetched copy stops being valid client-side.
	ExpiresAt time.Time
}

// CardIssuer is the contract with the card platform.
type CardIssuer interface {
	Name() domain.CardProvider

	Issue(ctx context.Context, req IssueCardRequest) (*IssuedCard, error)
	// FetchDetails returns the full card number for a one-time reveal.
	FetchDetails(ctx context.Context, providerCardID string) (*CardDetails, error)

	Freeze(ctx context.Context, providerCardID string) error
	Unfreeze(ctx context.Context, providerCardID string) error
	Terminate(ctx context.Context, providerCardID string) error

	// ProvisionApplePay starts in-app provisioning and returns the encrypted
	// payload the iOS PassKit flow expects.
	ProvisionApplePay(ctx context.Context, providerCardID string, certificates []string, nonce, nonceSignature string) (*ApplePayProvisioning, error)
}

// ApplePayProvisioning is the encrypted bundle PassKit needs to add a card to
// the Wallet.
type ApplePayProvisioning struct {
	EncryptedPassData  string
	ActivationData     string
	EphemeralPublicKey string
	WrappedKey         string
}

// ---------------------------------------------------------------------------
// Crypto custody
// ---------------------------------------------------------------------------

// DepositAddressRequest asks the custodian for a receive address.
type DepositAddressRequest struct {
	UserID  string
	Asset   domain.AssetCode
	Network domain.Network
}

// AssignedAddress is a chain address the custodian will watch.
type AssignedAddress struct {
	Address     string
	AddressTag  string
	ProviderRef string
}

// ObservedTransfer is one inbound transfer the custodian has seen.
type ObservedTransfer struct {
	Network       domain.Network
	Asset         domain.AssetCode
	ToAddress     string
	FromAddress   string
	Amount        domain.Money
	TxHash        string
	OutputIndex   int
	Confirmations int
	ObservedAt    time.Time
}

// Custodian is the contract with the crypto custody platform.
type Custodian interface {
	Name() domain.CustodyProvider

	AssignAddress(ctx context.Context, req DepositAddressRequest) (*AssignedAddress, error)
	// Confirmations reports how many blocks currently bury a transfer. Used by
	// the polling worker as a backstop when a webhook is missed.
	Confirmations(ctx context.Context, network domain.Network, txHash string) (int, error)
	// VerifyWebhook checks the signature on an inbound notification.
	VerifyWebhook(payload []byte, signature string) bool
}

// ---------------------------------------------------------------------------
// Price feed
// ---------------------------------------------------------------------------

// PriceFeed supplies exchange rates.
type PriceFeed interface {
	Name() string
	// Rate returns the current price of one unit of base in quote.
	Rate(ctx context.Context, base, quote domain.AssetCode) (domain.Rate, error)
	// Rates fetches several pairs at once, which is what the balance screen
	// needs to convert every wallet into the user's display currency.
	Rates(ctx context.Context, base domain.AssetCode, quotes []domain.AssetCode) (map[domain.AssetCode]domain.Rate, error)
}

// Set bundles the three integrations so wiring passes one value.
type Set struct {
	Cards   CardIssuer
	Custody Custodian
	Prices  PriceFeed
}
