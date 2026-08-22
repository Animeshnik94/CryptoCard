package domain

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// CardProvider names the issuing platform behind a card.
type CardProvider string

const (
	CardProviderMock    CardProvider = "mock"
	CardProviderMarqeta CardProvider = "marqeta"
	CardProviderStripe  CardProvider = "stripe"
)

// CardBrand is the payment network.
type CardBrand string

const (
	CardBrandVisa       CardBrand = "visa"
	CardBrandMastercard CardBrand = "mastercard"
)

// CardStatus is the lifecycle state of a card.
type CardStatus string

const (
	// CardStatusPending means the issuer has accepted the request but has not
	// finished provisioning.
	CardStatusPending CardStatus = "pending"
	// CardStatusActive means the card can authorise payments.
	CardStatusActive CardStatus = "active"
	// CardStatusFrozen is a reversible user-initiated block.
	CardStatusFrozen CardStatus = "frozen"
	// CardStatusTerminated is permanent; a terminated card is never reopened.
	CardStatusTerminated CardStatus = "terminated"
)

// maxActiveCardsPerUser caps how many live cards one account may hold.
const maxActiveCardsPerUser = 5

// MaxActiveCardsPerUser exposes the cap to the service layer.
func MaxActiveCardsPerUser() int { return maxActiveCardsPerUser }

// Card is an issued payment card.
//
// The full PAN and CVV are never stored. ProviderToken is an opaque handle
// used to fetch the details from the issuer on demand, which keeps this
// database out of PCI scope.
type Card struct {
	ID                    uuid.UUID    `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID                uuid.UUID    `gorm:"type:uuid;not null"`
	Provider              CardProvider `gorm:"type:text;not null"`
	ProviderCardID        string       `gorm:"type:text;not null"`
	ProviderToken         *string      `gorm:"type:text"`
	LastFour              string       `gorm:"type:char(4);not null"`
	Brand                 CardBrand    `gorm:"type:text;not null"`
	ExpMonth              int          `gorm:"type:smallint;not null"`
	ExpYear               int          `gorm:"type:smallint;not null"`
	CardholderName        string       `gorm:"type:text;not null"`
	SettlementCurrency    AssetCode    `gorm:"type:char(3);not null;default:EUR"`
	IsVirtual             bool         `gorm:"not null;default:true"`
	Status                CardStatus   `gorm:"type:text;not null;default:active"`
	FrozenAt              *time.Time
	ApplePayProvisionedAt *time.Time

	LimitPerTransaction *Decimal `gorm:"type:numeric(20,4)"`
	LimitDaily          *Decimal `gorm:"type:numeric(20,4)"`
	LimitMonthly        *Decimal `gorm:"type:numeric(20,4)"`

	CreatedAt    time.Time
	UpdatedAt    time.Time
	TerminatedAt *time.Time
}

// TableName pins the table name.
func (Card) TableName() string { return "cards" }

// CanAuthorize reports whether the card may approve a payment right now.
func (c *Card) CanAuthorize() error {
	switch c.Status {
	case CardStatusActive:
		// fall through to the expiry check
	case CardStatusFrozen:
		return ErrCardFrozen
	case CardStatusTerminated:
		return ErrCardTerminated
	case CardStatusPending:
		return ErrCardFrozen.WithMessage("This card is still being issued.")
	default:
		return ErrCardTerminated.WithMessage("This card cannot be used.")
	}

	if c.IsExpired(time.Now().UTC()) {
		return ErrCardTerminated.WithMessage("This card has expired.")
	}
	return nil
}

// IsExpired reports whether the card is past its expiry.
//
// A card is valid through the final day of its expiry month, which is the
// convention every card network uses.
func (c *Card) IsExpired(now time.Time) bool {
	// The first instant of the month after expiry.
	expiryEnd := time.Date(c.ExpYear, time.Month(c.ExpMonth), 1, 0, 0, 0, 0, time.UTC).
		AddDate(0, 1, 0)
	return !now.UTC().Before(expiryEnd)
}

// IsApplePayProvisioned reports whether the card has been added to Apple Pay.
func (c *Card) IsApplePayProvisioned() bool { return c.ApplePayProvisionedAt != nil }

// Freeze blocks the card. Freezing an already frozen card is a no-op so a
// retried request stays idempotent.
func (c *Card) Freeze(now time.Time) error {
	switch c.Status {
	case CardStatusFrozen:
		return nil
	case CardStatusTerminated:
		return ErrCardTerminated
	case CardStatusPending:
		return ErrCardFrozen.WithMessage("This card is still being issued.")
	}
	c.Status = CardStatusFrozen
	c.FrozenAt = &now
	return nil
}

// Unfreeze restores a frozen card.
func (c *Card) Unfreeze() error {
	switch c.Status {
	case CardStatusActive:
		return nil
	case CardStatusTerminated:
		return ErrCardTerminated
	case CardStatusPending:
		return ErrCardFrozen.WithMessage("This card is still being issued.")
	}
	c.Status = CardStatusActive
	c.FrozenAt = nil
	return nil
}

// Terminate closes the card permanently.
func (c *Card) Terminate(now time.Time) error {
	if c.Status == CardStatusTerminated {
		return nil
	}
	c.Status = CardStatusTerminated
	c.TerminatedAt = &now
	// A terminated card is not also "frozen"; the database CHECK constraint
	// enforces that status and frozen_at agree.
	c.FrozenAt = nil
	return nil
}

// MaskedNumber renders the card for display, e.g. "•••• •••• •••• 4242".
func (c *Card) MaskedNumber() string {
	return fmt.Sprintf("•••• •••• •••• %s", c.LastFour)
}

// ExpiryString renders the expiry as MM/YY.
func (c *Card) ExpiryString() string {
	return fmt.Sprintf("%02d/%02d", c.ExpMonth, c.ExpYear%100)
}

// PerTransactionLimit returns the per-payment cap, if one is set.
func (c *Card) PerTransactionLimit() *Money {
	return c.limit(c.LimitPerTransaction)
}

// DailyLimit returns the daily cap, if one is set.
func (c *Card) DailyLimit() *Money { return c.limit(c.LimitDaily) }

// MonthlyLimit returns the monthly cap, if one is set.
func (c *Card) MonthlyLimit() *Money { return c.limit(c.LimitMonthly) }

// limit converts a nullable decimal column into a Money value.
func (c *Card) limit(value *Decimal) *Money {
	if value == nil {
		return nil
	}
	money := NewMoney(value.Decimal, c.SettlementCurrency)
	return &money
}

// SpendWindow carries how much a card has already spent in the current day and
// month, so limits can be checked in one place.
type SpendWindow struct {
	Daily   Money
	Monthly Money
}

// CheckLimits verifies a proposed payment against every configured cap.
//
// amount and the spend window must be denominated in the card's settlement
// currency; converting to it is the caller's job, done once, before this check.
func (c *Card) CheckLimits(amount Money, spent SpendWindow) error {
	if amount.Asset != c.SettlementCurrency {
		return ErrInternal.WithMessage(
			"card settles in %s but the amount is %s", c.SettlementCurrency, amount.Asset)
	}

	if limit := c.PerTransactionLimit(); limit != nil && amount.Amount.GreaterThan(limit.Amount) {
		return ErrCardLimitExceeded.WithMessage(
			"This payment of %s is over the %s per-transaction limit.", amount, *limit)
	}

	if limit := c.DailyLimit(); limit != nil {
		projected := spent.Daily.Amount.Add(amount.Amount)
		if projected.GreaterThan(limit.Amount) {
			remaining := NewMoney(limit.Amount.Sub(spent.Daily.Amount), c.SettlementCurrency)
			return ErrCardLimitExceeded.WithMessage(
				"This payment would exceed your daily limit. %s remaining today.", remaining)
		}
	}

	if limit := c.MonthlyLimit(); limit != nil {
		projected := spent.Monthly.Amount.Add(amount.Amount)
		if projected.GreaterThan(limit.Amount) {
			remaining := NewMoney(limit.Amount.Sub(spent.Monthly.Amount), c.SettlementCurrency)
			return ErrCardLimitExceeded.WithMessage(
				"This payment would exceed your monthly limit. %s remaining this month.", remaining)
		}
	}

	return nil
}

// DefaultLimitsForKYC returns the spend caps granted at a KYC tier, in the
// given settlement currency. Higher verification unlocks higher limits, which
// is both a regulatory expectation and a fraud control.
func DefaultLimitsForKYC(level int, currency AssetCode) (perTransaction, daily, monthly *Money) {
	amount := func(units int64) *Money {
		money := NewMoney(decimal.NewFromInt(units), currency)
		return &money
	}

	switch {
	case level >= KYCLevelEnhanced:
		return amount(20000), amount(50000), amount(200000)
	case level >= KYCLevelVerified:
		return amount(5000), amount(10000), amount(50000)
	case level >= KYCLevelBasic:
		return amount(500), amount(1000), amount(5000)
	default:
		// KYCLevelNone cannot spend at all; the service refuses card issuance
		// before limits are ever consulted.
		return amount(0), amount(0), amount(0)
	}
}
