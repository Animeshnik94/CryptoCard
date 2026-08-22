package domain

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// WalletOwnerKind separates customer wallets from the platform's own.
type WalletOwnerKind string

const (
	// WalletOwnerUser is a customer-held balance.
	WalletOwnerUser WalletOwnerKind = "user"
	// WalletOwnerSystem is a platform account: fee revenue, settlement float.
	// Its balance is expected to run negative, since it is the counterparty to
	// every user credit.
	WalletOwnerSystem WalletOwnerKind = "system"
)

// Asset is a supported currency or token.
type Asset struct {
	Code      AssetCode `gorm:"type:text;primaryKey"`
	Kind      AssetKind `gorm:"type:text;not null"`
	Name      string    `gorm:"type:text;not null"`
	Decimals  int32     `gorm:"type:smallint;not null"`
	IsActive  bool      `gorm:"not null;default:true"`
	CreatedAt time.Time
}

// TableName pins the table name.
func (Asset) TableName() string { return "assets" }

// Wallet holds a balance in one asset for one owner.
type Wallet struct {
	ID            uuid.UUID       `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID        *uuid.UUID      `gorm:"type:uuid"`
	OwnerKind     WalletOwnerKind `gorm:"type:text;not null;default:user"`
	AssetCode     AssetCode       `gorm:"type:text;not null"`
	Balance       Decimal         `gorm:"type:numeric(38,18);not null;default:0"`
	LockedBalance Decimal         `gorm:"type:numeric(38,18);not null;default:0"`
	Version       int64           `gorm:"not null;default:0"`
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// TableName pins the table name.
func (Wallet) TableName() string { return "wallets" }

// Money returns the total balance as a Money value.
func (w *Wallet) Money() Money {
	return NewMoney(w.Balance.Decimal, w.AssetCode)
}

// Available returns the balance that can actually be spent: the total less any
// amount reserved by a pending card authorisation.
func (w *Wallet) Available() Money {
	return NewMoney(w.Balance.Decimal.Sub(w.LockedBalance.Decimal), w.AssetCode)
}

// Locked returns the reserved portion of the balance.
func (w *Wallet) Locked() Money {
	return NewMoney(w.LockedBalance.Decimal, w.AssetCode)
}

// CanCover reports whether the available balance covers amount.
func (w *Wallet) CanCover(amount Money) (bool, error) {
	if amount.Asset != w.AssetCode {
		return false, ErrInternal.WithMessage(
			"wallet holds %s but the amount is %s", w.AssetCode, amount.Asset)
	}
	return w.Available().Amount.GreaterThanOrEqual(amount.Amount), nil
}

// IsSystem reports whether this is a platform wallet.
func (w *Wallet) IsSystem() bool { return w.OwnerKind == WalletOwnerSystem }

// LedgerDirection is the side of a double-entry posting.
type LedgerDirection string

const (
	// DirectionDebit decreases the wallet's balance.
	DirectionDebit LedgerDirection = "debit"
	// DirectionCredit increases the wallet's balance.
	DirectionCredit LedgerDirection = "credit"
)

// Opposite returns the other side of the entry.
func (d LedgerDirection) Opposite() LedgerDirection {
	if d == DirectionDebit {
		return DirectionCredit
	}
	return DirectionDebit
}

// Signed applies the direction's sign to an amount: credits positive, debits
// negative. Used when folding entries back into a balance.
func (d LedgerDirection) Signed(amount decimal.Decimal) decimal.Decimal {
	if d == DirectionDebit {
		return amount.Neg()
	}
	return amount
}

// LedgerReason records why money moved. It is written to every entry and is
// what makes the ledger auditable after the fact.
type LedgerReason string

const (
	ReasonDeposit           LedgerReason = "deposit"
	ReasonCardAuthorization LedgerReason = "card_authorization"
	ReasonCardSettlement    LedgerReason = "card_settlement"
	ReasonCardRefund        LedgerReason = "card_refund"
	ReasonCardReversal      LedgerReason = "card_reversal"
	ReasonConversion        LedgerReason = "conversion"
	ReasonWithdrawal        LedgerReason = "withdrawal"
	ReasonFeeSpread         LedgerReason = "fee_spread"
	ReasonFeeNetwork        LedgerReason = "fee_network"
	ReasonFeeIssuance       LedgerReason = "fee_issuance"
	ReasonAdjustment        LedgerReason = "adjustment"
)

// LedgerEntry is one leg of a balanced posting.
//
// Entries are never updated or deleted — the database enforces that with a
// trigger. A correction is a new, opposing entry, so the history of what the
// system believed at each point in time survives intact.
type LedgerEntry struct {
	ID            int64           `gorm:"primaryKey;autoIncrement"`
	EntryGroupID  uuid.UUID       `gorm:"type:uuid;not null"`
	WalletID      uuid.UUID       `gorm:"type:uuid;not null"`
	AssetCode     AssetCode       `gorm:"type:text;not null"`
	Direction     LedgerDirection `gorm:"type:text;not null"`
	Amount        Decimal         `gorm:"type:numeric(38,18);not null"`
	BalanceAfter  Decimal         `gorm:"type:numeric(38,18);not null"`
	Reason        LedgerReason    `gorm:"type:text;not null"`
	TransactionID *uuid.UUID      `gorm:"type:uuid"`
	Metadata      JSONMap         `gorm:"type:jsonb;not null;default:'{}'"`
	CreatedAt     time.Time
}

// TableName pins the table name.
func (LedgerEntry) TableName() string { return "ledger_entries" }

// Money returns the entry amount as a Money value.
func (e *LedgerEntry) Money() Money {
	return NewMoney(e.Amount.Decimal, e.AssetCode)
}

// SignedAmount returns the amount with the direction's sign applied.
func (e *LedgerEntry) SignedAmount() decimal.Decimal {
	return e.Direction.Signed(e.Amount.Decimal)
}

// Posting describes one leg of a movement before it is written.
//
// Services build a set of postings and hand them to the ledger, which balances
// and persists them atomically. Nothing writes a LedgerEntry directly.
type Posting struct {
	WalletID  uuid.UUID
	Direction LedgerDirection
	Amount    Money
	Reason    LedgerReason
	Metadata  JSONMap
}

// EntryGroup is a complete, balanced movement: the postings that must be
// written together or not at all.
type EntryGroup struct {
	ID            uuid.UUID
	TransactionID *uuid.UUID
	Postings      []Posting
}

// NewEntryGroup starts a new balanced movement.
func NewEntryGroup(transactionID *uuid.UUID) *EntryGroup {
	return &EntryGroup{ID: uuid.New(), TransactionID: transactionID}
}

// Add appends a posting to the group.
func (g *EntryGroup) Add(walletID uuid.UUID, direction LedgerDirection, amount Money, reason LedgerReason) *EntryGroup {
	g.Postings = append(g.Postings, Posting{
		WalletID:  walletID,
		Direction: direction,
		Amount:    amount,
		Reason:    reason,
	})
	return g
}

// Debit appends a debit posting.
func (g *EntryGroup) Debit(walletID uuid.UUID, amount Money, reason LedgerReason) *EntryGroup {
	return g.Add(walletID, DirectionDebit, amount, reason)
}

// Credit appends a credit posting.
func (g *EntryGroup) Credit(walletID uuid.UUID, amount Money, reason LedgerReason) *EntryGroup {
	return g.Add(walletID, DirectionCredit, amount, reason)
}

// Validate checks that the group is well formed and balanced.
//
// Per asset, the sum of debits must equal the sum of credits. This is the
// invariant that makes the ledger trustworthy: if it holds for every group,
// the books cannot drift, because money is only ever moved, never created.
func (g *EntryGroup) Validate() error {
	if len(g.Postings) < 2 {
		return ErrLedgerImbalance.WithMessage(
			"an entry group needs at least two postings, got %d", len(g.Postings))
	}

	netByAsset := make(map[AssetCode]decimal.Decimal, 2)

	for i, p := range g.Postings {
		if !p.Amount.IsPositive() {
			return ErrLedgerImbalance.WithMessage(
				"posting %d has a non-positive amount (%s); direction carries the sign",
				i, p.Amount)
		}
		if p.WalletID == uuid.Nil {
			return ErrLedgerImbalance.WithMessage("posting %d has no wallet", i)
		}
		if p.Direction != DirectionDebit && p.Direction != DirectionCredit {
			return ErrLedgerImbalance.WithMessage(
				"posting %d has an unknown direction %q", i, p.Direction)
		}

		netByAsset[p.Amount.Asset] = netByAsset[p.Amount.Asset].
			Add(p.Direction.Signed(p.Amount.Amount))
	}

	for asset, net := range netByAsset {
		if !net.IsZero() {
			return ErrLedgerImbalance.WithMessage(
				"entry group does not balance in %s: net %s", asset, net.String())
		}
	}

	return nil
}
