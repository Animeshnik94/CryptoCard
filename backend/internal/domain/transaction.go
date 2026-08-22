package domain

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// TransactionType classifies a history entry.
type TransactionType string

const (
	TxTypeDeposit     TransactionType = "deposit"
	TxTypeCardPayment TransactionType = "card_payment"
	TxTypeCardRefund  TransactionType = "card_refund"
	TxTypeConversion  TransactionType = "conversion"
	TxTypeWithdrawal  TransactionType = "withdrawal"
	TxTypeFee         TransactionType = "fee"
	TxTypeReversal    TransactionType = "reversal"
	TxTypeAdjustment  TransactionType = "adjustment"
)

// TransactionStatus tracks a transaction through its lifecycle.
type TransactionStatus string

const (
	TxStatusPending    TransactionStatus = "pending"
	TxStatusAuthorized TransactionStatus = "authorized"
	TxStatusSettled    TransactionStatus = "settled"
	TxStatusDeclined   TransactionStatus = "declined"
	TxStatusReversed   TransactionStatus = "reversed"
	TxStatusFailed     TransactionStatus = "failed"
)

// IsTerminal reports whether the status can still change.
func (s TransactionStatus) IsTerminal() bool {
	return s == TxStatusSettled || s == TxStatusDeclined ||
		s == TxStatusReversed || s == TxStatusFailed
}

// IsSuccessful reports whether money actually moved.
func (s TransactionStatus) IsSuccessful() bool {
	return s == TxStatusSettled || s == TxStatusAuthorized
}

// TransactionDirection says whether the user gained or lost value.
type TransactionDirection string

const (
	DirectionIn  TransactionDirection = "in"
	DirectionOut TransactionDirection = "out"
)

// FeeKind classifies one line of the fee breakdown shown in the payment
// preview.
type FeeKind string

const (
	// FeeKindSpread is the platform's margin on the conversion rate.
	FeeKindSpread FeeKind = "spread"
	// FeeKindNetwork covers the on-chain transfer cost.
	FeeKindNetwork FeeKind = "network"
	// FeeKindFX is the cost of converting between two fiat currencies.
	FeeKindFX FeeKind = "fx"
	// FeeKindIssuance is the one-off charge for issuing a card.
	FeeKindIssuance FeeKind = "issuance"
	// FeeKindATM applies to cash withdrawals.
	FeeKindATM FeeKind = "atm"
	// FeeKindForeignExchange applies when a merchant bills in a currency other
	// than the card's settlement currency.
	FeeKindForeignExchange FeeKind = "foreign_exchange"
)

// Transaction is the user-facing record of one movement.
//
// The authoritative money movement lives in ledger_entries; this row is the
// readable projection over it, joined by EntryGroupID.
type Transaction struct {
	ID        uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID    uuid.UUID  `gorm:"type:uuid;not null"`
	CardID    *uuid.UUID `gorm:"type:uuid"`
	DepositID *uuid.UUID `gorm:"type:uuid"`

	Type      TransactionType      `gorm:"type:text;not null"`
	Status    TransactionStatus    `gorm:"type:text;not null"`
	Direction TransactionDirection `gorm:"type:text;not null"`

	SourceAssetCode AssetCode `gorm:"type:text;not null"`
	SourceAmount    Decimal   `gorm:"type:numeric(38,18);not null"`
	TargetAssetCode AssetCode `gorm:"type:text;not null"`
	TargetAmount    Decimal   `gorm:"type:numeric(38,18);not null"`
	FXRate          Decimal   `gorm:"column:fx_rate;type:numeric(38,18);not null;default:1"`
	FeeTotal        Decimal   `gorm:"type:numeric(38,18);not null;default:0"`

	MerchantName         *string `gorm:"type:text"`
	MerchantCategoryCode *string `gorm:"type:char(4)"`
	MerchantCountry      *string `gorm:"type:char(2)"`
	MerchantCity         *string `gorm:"type:text"`

	ProviderTransactionID *string    `gorm:"type:text"`
	EntryGroupID          *uuid.UUID `gorm:"type:uuid"`

	AuthorizedAt  *time.Time
	SettledAt     *time.Time
	ReversedAt    *time.Time
	DeclineReason *string `gorm:"type:text"`
	Metadata      JSONMap `gorm:"type:jsonb;not null;default:'{}'"`

	CreatedAt time.Time
	UpdatedAt time.Time

	// Fees is loaded on demand for the transaction detail screen.
	Fees []TransactionFee `gorm:"foreignKey:TransactionID"`
}

// TableName pins the table name.
func (Transaction) TableName() string { return "transactions" }

// SourceMoney returns what the user spent.
func (t *Transaction) SourceMoney() Money {
	return NewMoney(t.SourceAmount.Decimal, t.SourceAssetCode)
}

// TargetMoney returns what the counterparty received.
func (t *Transaction) TargetMoney() Money {
	return NewMoney(t.TargetAmount.Decimal, t.TargetAssetCode)
}

// FeeMoney returns the total fee, denominated in the source asset.
func (t *Transaction) FeeTotalMoney() Money {
	return NewMoney(t.FeeTotal.Decimal, t.SourceAssetCode)
}

// Rate returns the conversion rate that was locked in at authorisation.
func (t *Transaction) Rate() Rate {
	return NewRate(t.SourceAssetCode, t.TargetAssetCode, t.FXRate.Decimal)
}

// IsCardTransaction reports whether the movement came from a card.
func (t *Transaction) IsCardTransaction() bool {
	return t.Type == TxTypeCardPayment || t.Type == TxTypeCardRefund
}

// Authorize marks the transaction as approved but not yet settled.
func (t *Transaction) Authorize(now time.Time) {
	t.Status = TxStatusAuthorized
	t.AuthorizedAt = &now
}

// Settle marks the transaction as final.
func (t *Transaction) Settle(now time.Time) {
	t.Status = TxStatusSettled
	t.SettledAt = &now
}

// Decline records a refusal and its reason.
func (t *Transaction) Decline(reason string) {
	t.Status = TxStatusDeclined
	t.DeclineReason = &reason
}

// Reverse records that a settled transaction was undone.
func (t *Transaction) Reverse(now time.Time) {
	t.Status = TxStatusReversed
	t.ReversedAt = &now
}

// TransactionFee is one itemised charge.
//
// The rows the Pre-Payment Preview displays and the rows the user is charged
// are the same rows, which is what makes the preview trustworthy.
type TransactionFee struct {
	ID            uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	TransactionID uuid.UUID `gorm:"type:uuid;not null"`
	Kind          FeeKind   `gorm:"type:text;not null"`
	Amount        Decimal   `gorm:"type:numeric(38,18);not null"`
	AssetCode     AssetCode `gorm:"type:text;not null"`
	RateBPS       *int      `gorm:"column:rate_bps"`
	Description   string    `gorm:"type:text;not null"`
	CreatedAt     time.Time
}

// TableName pins the table name.
func (TransactionFee) TableName() string { return "transaction_fees" }

// Money returns the fee amount.
func (f *TransactionFee) Money() Money { return NewMoney(f.Amount.Decimal, f.AssetCode) }

// QuoteKind says what a quote is for.
type QuoteKind string

const (
	QuoteKindPayment    QuoteKind = "payment"
	QuoteKindConversion QuoteKind = "conversion"
	QuoteKindWithdrawal QuoteKind = "withdrawal"
)

// Quote is a price the user was shown and may act on until it expires.
//
// Smart Routing produces it, the Pre-Payment Preview renders it, and executing
// a payment consumes it. Binding execution to a quote is what stops the amount
// the user approved from differing from the amount they are charged.
type Quote struct {
	ID     uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID uuid.UUID `gorm:"type:uuid;not null"`
	Kind   QuoteKind `gorm:"type:text;not null"`

	SourceAssetCode AssetCode `gorm:"type:text;not null"`
	SourceAmount    Decimal   `gorm:"type:numeric(38,18);not null"`
	TargetAssetCode AssetCode `gorm:"type:text;not null"`
	TargetAmount    Decimal   `gorm:"type:numeric(38,18);not null"`
	FXRate          Decimal   `gorm:"column:fx_rate;type:numeric(38,18);not null"`
	FeeTotal        Decimal   `gorm:"type:numeric(38,18);not null;default:0"`
	Breakdown       JSONMap   `gorm:"type:jsonb;not null;default:'{}'"`

	SelectedWalletID *uuid.UUID `gorm:"type:uuid"`

	ExpiresAt             time.Time
	ConsumedAt            *time.Time
	ConsumedTransactionID *uuid.UUID `gorm:"type:uuid"`
	CreatedAt             time.Time
}

// TableName pins the table name.
func (Quote) TableName() string { return "quotes" }

// SourceMoney returns the amount that will be debited.
func (q *Quote) SourceMoney() Money {
	return NewMoney(q.SourceAmount.Decimal, q.SourceAssetCode)
}

// TargetMoney returns the amount that will be delivered.
func (q *Quote) TargetMoney() Money {
	return NewMoney(q.TargetAmount.Decimal, q.TargetAssetCode)
}

// FeeTotalMoney returns the total fee in the source asset.
func (q *Quote) FeeTotalMoney() Money {
	return NewMoney(q.FeeTotal.Decimal, q.SourceAssetCode)
}

// IsExpired reports whether the quote may no longer be used.
func (q *Quote) IsExpired(now time.Time) bool { return !q.ExpiresAt.After(now) }

// IsConsumed reports whether the quote has already been executed.
func (q *Quote) IsConsumed() bool { return q.ConsumedAt != nil }

// Validate checks that the quote can be executed right now, returning the
// specific reason it cannot.
func (q *Quote) Validate(now time.Time) error {
	if q.IsConsumed() {
		return ErrQuoteConsumed
	}
	if q.IsExpired(now) {
		return ErrQuoteExpired
	}
	return nil
}

// SecondsRemaining returns the countdown shown next to the price in the app.
func (q *Quote) SecondsRemaining(now time.Time) int {
	remaining := int(q.ExpiresAt.Sub(now).Seconds())
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Consume marks the quote as spent by a transaction.
func (q *Quote) Consume(transactionID uuid.UUID, now time.Time) {
	q.ConsumedAt = &now
	q.ConsumedTransactionID = &transactionID
}

// FXRateRecord is one observed exchange rate, kept so an audit can prove which
// rate was live when a quote was issued.
type FXRateRecord struct {
	ID             int64     `gorm:"primaryKey;autoIncrement"`
	BaseAssetCode  AssetCode `gorm:"type:text;not null"`
	QuoteAssetCode AssetCode `gorm:"type:text;not null"`
	Rate           Decimal   `gorm:"type:numeric(38,18);not null"`
	Source         string    `gorm:"type:text;not null"`
	ObservedAt     time.Time
}

// TableName pins the table name.
func (FXRateRecord) TableName() string { return "fx_rates" }

// ToRate converts the stored record into a usable Rate.
func (r *FXRateRecord) ToRate() Rate {
	return NewRate(r.BaseAssetCode, r.QuoteAssetCode, r.Rate.Decimal)
}

// IsStale reports whether the rate is older than maxAge and must not be used
// to price a new quote.
func (r *FXRateRecord) IsStale(now time.Time, maxAge time.Duration) bool {
	return now.Sub(r.ObservedAt) > maxAge
}

// FeeLine is one row of a fee breakdown before it is persisted. The routing
// service builds these, the preview renders them, and the payment service
// writes them as TransactionFee rows.
type FeeLine struct {
	Kind        FeeKind         `json:"kind"`
	Amount      Money           `json:"amount"`
	RateBPS     *int            `json:"rate_bps,omitempty"`
	Description string          `json:"description"`
	rate        decimal.Decimal // retained for precise recomputation
}

// NewFeeLine builds a flat fee line.
func NewFeeLine(kind FeeKind, amount Money, description string) FeeLine {
	return FeeLine{Kind: kind, Amount: amount, Description: description}
}

// NewProportionalFeeLine builds a fee line charged at a basis-point rate.
func NewProportionalFeeLine(kind FeeKind, base Money, bps BasisPoints, description string) FeeLine {
	rateBPS := int(bps)
	return FeeLine{
		Kind:        kind,
		Amount:      bps.Apply(base),
		RateBPS:     &rateBPS,
		Description: description,
		rate:        decimal.NewFromInt(int64(bps)),
	}
}

// SumFeeLines totals a breakdown, refusing to mix assets.
func SumFeeLines(lines []FeeLine, asset AssetCode) (Money, error) {
	total := ZeroMoney(asset)
	for i, line := range lines {
		if line.Amount.Asset != asset {
			return Money{}, ErrInternal.WithMessage(
				"fee line %d is in %s but the total is in %s", i, line.Amount.Asset, asset)
		}
		sum, err := total.Add(line.Amount)
		if err != nil {
			return Money{}, err
		}
		total = sum
	}
	return total, nil
}
