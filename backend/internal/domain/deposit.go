package domain

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// Network names a blockchain a deposit can arrive on.
type Network string

const (
	NetworkEthereum Network = "ethereum"
	NetworkPolygon  Network = "polygon"
	NetworkArbitrum Network = "arbitrum"
	NetworkBase     Network = "base"
	NetworkTron     Network = "tron"
	NetworkSolana   Network = "solana"
)

// networkMetadata records the display name and which assets each chain carries.
var networkMetadata = map[Network]struct {
	Name   string
	Assets []AssetCode
}{
	NetworkEthereum: {"Ethereum", []AssetCode{AssetUSDC, AssetUSDT}},
	NetworkPolygon:  {"Polygon", []AssetCode{AssetUSDC, AssetUSDT}},
	NetworkArbitrum: {"Arbitrum One", []AssetCode{AssetUSDC, AssetUSDT}},
	NetworkBase:     {"Base", []AssetCode{AssetUSDC}},
	NetworkTron:     {"Tron", []AssetCode{AssetUSDT}},
	NetworkSolana:   {"Solana", []AssetCode{AssetUSDC, AssetUSDT}},
}

// ParseNetwork normalises and validates a network name from user input.
func ParseNetwork(raw string) (Network, error) {
	network := Network(strings.ToLower(strings.TrimSpace(raw)))
	if _, ok := networkMetadata[network]; !ok {
		return "", ErrNetworkNotSupported.WithMessage("Network %q is not supported.", raw)
	}
	return network, nil
}

// IsValid reports whether the network is supported.
func (n Network) IsValid() bool {
	_, ok := networkMetadata[n]
	return ok
}

// DisplayName returns the human-readable chain name.
func (n Network) DisplayName() string { return networkMetadata[n].Name }

// String implements fmt.Stringer.
func (n Network) String() string { return string(n) }

// SupportsAsset reports whether the asset is available on this chain.
//
// Sending USDC to a Tron address, or USDT to Base, loses the funds. The check
// belongs on the server, not only in the app.
func (n Network) SupportsAsset(asset AssetCode) bool {
	for _, supported := range networkMetadata[n].Assets {
		if supported == asset {
			return true
		}
	}
	return false
}

// SupportedNetworks lists every chain the platform accepts.
func SupportedNetworks() []Network {
	return []Network{
		NetworkEthereum, NetworkPolygon, NetworkArbitrum,
		NetworkBase, NetworkTron, NetworkSolana,
	}
}

// NetworksForAsset lists the chains an asset can be deposited on.
func NetworksForAsset(asset AssetCode) []Network {
	out := make([]Network, 0, len(networkMetadata))
	for _, network := range SupportedNetworks() {
		if network.SupportsAsset(asset) {
			out = append(out, network)
		}
	}
	return out
}

// CustodyProvider names the platform holding the deposit keys.
type CustodyProvider string

const (
	CustodyProviderMock       CustodyProvider = "mock"
	CustodyProviderFireblocks CustodyProvider = "fireblocks"
	CustodyProviderCircle     CustodyProvider = "circle"
)

// DepositAddress is a chain address assigned to one user for one asset.
type DepositAddress struct {
	ID          uuid.UUID       `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID      uuid.UUID       `gorm:"type:uuid;not null"`
	AssetCode   AssetCode       `gorm:"type:text;not null"`
	Network     Network         `gorm:"type:text;not null"`
	Address     string          `gorm:"type:text;not null"`
	AddressTag  *string         `gorm:"type:text"`
	Provider    CustodyProvider `gorm:"type:text;not null"`
	ProviderRef *string         `gorm:"type:text"`
	IsActive    bool            `gorm:"not null;default:true"`
	CreatedAt   time.Time
}

// TableName pins the table name.
func (DepositAddress) TableName() string { return "deposit_addresses" }

// DepositStatus tracks a deposit from first sighting to credited funds.
type DepositStatus string

const (
	// DepositStatusDetected means the transfer is in the mempool or in a block
	// but has not reached the confirmation threshold.
	DepositStatusDetected DepositStatus = "detected"
	// DepositStatusConfirming means confirmations are accumulating.
	DepositStatusConfirming DepositStatus = "confirming"
	// DepositStatusCredited means the balance has been written to the ledger.
	DepositStatusCredited DepositStatus = "credited"
	// DepositStatusFailed means the transfer will never credit.
	DepositStatusFailed DepositStatus = "failed"
	// DepositStatusOrphaned means a chain reorganisation removed the block
	// that carried the transfer before it was credited.
	DepositStatusOrphaned DepositStatus = "orphaned"
)

// IsTerminal reports whether the status can still change.
func (s DepositStatus) IsTerminal() bool {
	return s == DepositStatusCredited || s == DepositStatusFailed || s == DepositStatusOrphaned
}

// Deposit is one observed on-chain transfer into a user's address.
type Deposit struct {
	ID                    uuid.UUID     `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID                uuid.UUID     `gorm:"type:uuid;not null"`
	DepositAddressID      *uuid.UUID    `gorm:"type:uuid"`
	AssetCode             AssetCode     `gorm:"type:text;not null"`
	Network               Network       `gorm:"type:text;not null"`
	Amount                Decimal       `gorm:"type:numeric(38,18);not null"`
	TxHash                string        `gorm:"type:text;not null"`
	OutputIndex           int           `gorm:"not null;default:0"`
	FromAddress           *string       `gorm:"type:text"`
	Confirmations         int           `gorm:"not null;default:0"`
	RequiredConfirmations int           `gorm:"not null"`
	Status                DepositStatus `gorm:"type:text;not null;default:detected"`
	EntryGroupID          *uuid.UUID    `gorm:"type:uuid"`
	CreditedAt            *time.Time
	FailureReason         *string `gorm:"type:text"`
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

// TableName pins the table name.
func (Deposit) TableName() string { return "deposits" }

// Money returns the deposited amount.
func (d *Deposit) Money() Money { return NewMoney(d.Amount.Decimal, d.AssetCode) }

// IsConfirmed reports whether enough blocks have buried the transfer.
func (d *Deposit) IsConfirmed() bool {
	return d.Confirmations >= d.RequiredConfirmations
}

// ConfirmationsRemaining returns how many more blocks are needed, for the
// progress indicator in the app.
func (d *Deposit) ConfirmationsRemaining() int {
	remaining := d.RequiredConfirmations - d.Confirmations
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Progress returns confirmation progress as a fraction between 0 and 1.
func (d *Deposit) Progress() float64 {
	if d.RequiredConfirmations <= 0 {
		return 1
	}
	if d.Confirmations >= d.RequiredConfirmations {
		return 1
	}
	return float64(d.Confirmations) / float64(d.RequiredConfirmations)
}

// CanCredit reports whether the deposit is ready to be written to the ledger.
//
// Crediting is guarded three ways: the status must not already be terminal,
// the confirmation threshold must be met, and no ledger group may exist yet.
// Together these make a duplicated webhook or a retried worker harmless.
func (d *Deposit) CanCredit() bool {
	return !d.Status.IsTerminal() &&
		d.IsConfirmed() &&
		d.EntryGroupID == nil &&
		d.Amount.Decimal.IsPositive()
}

// MarkCredited records that the deposit has been written to the ledger.
func (d *Deposit) MarkCredited(entryGroupID uuid.UUID, now time.Time) {
	d.Status = DepositStatusCredited
	d.EntryGroupID = &entryGroupID
	d.CreditedAt = &now
}

// MarkFailed records why a deposit will never credit.
func (d *Deposit) MarkFailed(reason string) {
	d.Status = DepositStatusFailed
	d.FailureReason = &reason
}

// MarkOrphaned records that a reorganisation removed the transfer.
func (d *Deposit) MarkOrphaned() {
	reason := "the transaction was removed by a chain reorganisation"
	d.Status = DepositStatusOrphaned
	d.FailureReason = &reason
}
