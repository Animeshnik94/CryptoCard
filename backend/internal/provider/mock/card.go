// Package mock implements every provider interface in process.
//
// These are working sandboxes, not stubs. They exist so the whole product can
// be run, demonstrated and tested end to end before any vendor contract is
// signed — and so the test suite never depends on a third party being up.
package mock

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/provider"
)

// CardIssuer is an in-process card platform.
type CardIssuer struct {
	mu    sync.RWMutex
	cards map[string]*mockCard
	// issued tracks idempotency keys so a retried issue request returns the
	// same card rather than creating a second one, exactly as a real issuer
	// behaves.
	issued map[string]string
}

// mockCard is the issuer's own record of a card.
type mockCard struct {
	ProviderCardID string
	Token          string
	PAN            string
	CVV            string
	LastFour       string
	Brand          domain.CardBrand
	ExpMonth       int
	ExpYear        int
	Cardholder     string
	Frozen         bool
	Terminated     bool
}

// NewCardIssuer builds an empty sandbox issuer.
func NewCardIssuer() *CardIssuer {
	return &CardIssuer{
		cards:  make(map[string]*mockCard),
		issued: make(map[string]string),
	}
}

// Name identifies the provider.
func (i *CardIssuer) Name() domain.CardProvider { return domain.CardProviderMock }

// Issue creates a card.
func (i *CardIssuer) Issue(_ context.Context, req provider.IssueCardRequest) (*provider.IssuedCard, error) {
	i.mu.Lock()
	defer i.mu.Unlock()

	// A repeated idempotency key returns the original card.
	if req.IdempotencyKey != "" {
		if existingID, ok := i.issued[req.IdempotencyKey]; ok {
			card := i.cards[existingID]
			return &provider.IssuedCard{
				ProviderCardID: card.ProviderCardID,
				ProviderToken:  card.Token,
				LastFour:       card.LastFour,
				Brand:          card.Brand,
				ExpMonth:       card.ExpMonth,
				ExpYear:        card.ExpYear,
			}, nil
		}
	}

	pan, err := generateTestPAN()
	if err != nil {
		return nil, fmt.Errorf("mock issuer: generate pan: %w", err)
	}

	cvv, err := randomDigits(3)
	if err != nil {
		return nil, fmt.Errorf("mock issuer: generate cvv: %w", err)
	}

	cardID, err := randomID("card")
	if err != nil {
		return nil, fmt.Errorf("mock issuer: generate id: %w", err)
	}

	token, err := randomID("tok")
	if err != nil {
		return nil, fmt.Errorf("mock issuer: generate token: %w", err)
	}

	// Cards expire three years out, at the end of the current month.
	expiry := time.Now().UTC().AddDate(3, 0, 0)

	card := &mockCard{
		ProviderCardID: cardID,
		Token:          token,
		PAN:            pan,
		CVV:            cvv,
		LastFour:       pan[len(pan)-4:],
		Brand:          domain.CardBrandVisa,
		ExpMonth:       int(expiry.Month()),
		ExpYear:        expiry.Year(),
		Cardholder:     strings.ToUpper(req.CardholderName),
	}

	i.cards[cardID] = card
	if req.IdempotencyKey != "" {
		i.issued[req.IdempotencyKey] = cardID
	}

	return &provider.IssuedCard{
		ProviderCardID: card.ProviderCardID,
		ProviderToken:  card.Token,
		LastFour:       card.LastFour,
		Brand:          card.Brand,
		ExpMonth:       card.ExpMonth,
		ExpYear:        card.ExpYear,
	}, nil
}

// FetchDetails returns the full card number for a one-time reveal.
func (i *CardIssuer) FetchDetails(_ context.Context, providerCardID string) (*provider.CardDetails, error) {
	i.mu.RLock()
	defer i.mu.RUnlock()

	card, ok := i.cards[providerCardID]
	if !ok {
		return nil, domain.ErrCardNotFound
	}
	if card.Terminated {
		return nil, domain.ErrCardTerminated
	}

	return &provider.CardDetails{
		PAN:        card.PAN,
		CVV:        card.CVV,
		ExpMonth:   card.ExpMonth,
		ExpYear:    card.ExpYear,
		Cardholder: card.Cardholder,
		// The client must discard the details shortly after showing them.
		ExpiresAt: time.Now().UTC().Add(60 * time.Second),
	}, nil
}

// Freeze blocks the card at the issuer.
func (i *CardIssuer) Freeze(_ context.Context, providerCardID string) error {
	return i.mutate(providerCardID, func(card *mockCard) error {
		card.Frozen = true
		return nil
	})
}

// Unfreeze restores the card at the issuer.
func (i *CardIssuer) Unfreeze(_ context.Context, providerCardID string) error {
	return i.mutate(providerCardID, func(card *mockCard) error {
		card.Frozen = false
		return nil
	})
}

// Terminate closes the card permanently.
func (i *CardIssuer) Terminate(_ context.Context, providerCardID string) error {
	return i.mutate(providerCardID, func(card *mockCard) error {
		card.Terminated = true
		card.Frozen = false
		return nil
	})
}

// mutate applies a change to a card under the write lock.
func (i *CardIssuer) mutate(providerCardID string, fn func(*mockCard) error) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	card, ok := i.cards[providerCardID]
	if !ok {
		return domain.ErrCardNotFound
	}
	if card.Terminated {
		return domain.ErrCardTerminated
	}

	return fn(card)
}

// ProvisionApplePay returns a plausible provisioning payload.
//
// The real flow encrypts the card data against certificates supplied by
// PassKit; here the shape is right but the contents are synthetic, so the iOS
// integration can be wired and exercised without an issuer contract. Adding a
// card to a real Wallet requires an entitlement Apple only grants to card
// issuers, so this cannot be made genuinely functional in a sandbox.
func (i *CardIssuer) ProvisionApplePay(
	_ context.Context,
	providerCardID string,
	_ []string,
	nonce, _ string,
) (*provider.ApplePayProvisioning, error) {
	i.mu.RLock()
	defer i.mu.RUnlock()

	if _, ok := i.cards[providerCardID]; !ok {
		return nil, domain.ErrCardNotFound
	}

	return &provider.ApplePayProvisioning{
		EncryptedPassData:  "mock-encrypted-pass-data-" + nonce,
		ActivationData:     "mock-activation-data",
		EphemeralPublicKey: "mock-ephemeral-public-key",
		WrappedKey:         "mock-wrapped-key",
	}, nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// testPANPrefix is the Visa test BIN range. Numbers starting 4111 11 are
// reserved for testing and are declined by every real payment network, so a
// leaked sandbox PAN cannot be charged.
const testPANPrefix = "411111"

// generateTestPAN builds a 16-digit number in the test BIN range with a valid
// Luhn check digit, so client-side validation behaves exactly as in production.
func generateTestPAN() (string, error) {
	middle, err := randomDigits(9)
	if err != nil {
		return "", err
	}

	partial := testPANPrefix + middle
	check := luhnCheckDigit(partial)

	return partial + string(rune('0'+check)), nil
}

// luhnCheckDigit computes the digit that makes the number pass the Luhn test.
func luhnCheckDigit(partial string) int {
	sum := 0
	// The check digit will sit at the end, so the rightmost existing digit is
	// in a doubling position.
	double := true

	for idx := len(partial) - 1; idx >= 0; idx-- {
		digit := int(partial[idx] - '0')
		if double {
			digit *= 2
			if digit > 9 {
				digit -= 9
			}
		}
		sum += digit
		double = !double
	}

	return (10 - (sum % 10)) % 10
}

// randomDigits returns n cryptographically random decimal digits.
func randomDigits(n int) (string, error) {
	var builder strings.Builder
	builder.Grow(n)

	for i := 0; i < n; i++ {
		value, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		builder.WriteByte(byte('0' + value.Int64()))
	}

	return builder.String(), nil
}

// randomID builds a provider-style identifier such as "card_a1b2c3...".
func randomID(prefix string) (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

	var builder strings.Builder
	builder.WriteString(prefix)
	builder.WriteByte('_')

	for i := 0; i < 24; i++ {
		index, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		builder.WriteByte(alphabet[index.Int64()])
	}

	return builder.String(), nil
}
