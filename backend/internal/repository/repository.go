// Package repository declares the persistence contracts the service layer
// depends on. The interfaces live here, next to the consumer; the concrete
// implementations live in repository/postgres.
//
// Every method takes a context and, where it participates in a larger unit of
// work, a *gorm.DB handle representing the enclosing transaction. Passing the
// transaction explicitly keeps the boundary visible: reading a signature tells
// you whether a call is atomic with its neighbours or not.
package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/cryptocard/backend/internal/domain"
)

// TxManager runs a function inside one database transaction.
//
// The ledger depends on this: postings, balance updates and the transaction
// row must commit together or not at all.
type TxManager interface {
	// Transaction runs fn inside a transaction, rolling back on any error or
	// panic. Nested calls join the outer transaction rather than opening a new
	// one, so a service can be composed without accidentally splitting atomicity.
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// UserRepository persists accounts and their credentials.
type UserRepository interface {
	Create(ctx context.Context, tx *gorm.DB, user *domain.User) error
	Update(ctx context.Context, tx *gorm.DB, user *domain.User) error

	// FindByID returns domain.ErrNotFound when no live account matches.
	FindByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
	// FindByEmail matches case-insensitively and ignores soft-deleted rows.
	FindByEmail(ctx context.Context, email string) (*domain.User, error)
	// EmailExists reports whether a live account already holds this address.
	EmailExists(ctx context.Context, email string) (bool, error)

	// FindByOAuth resolves a federated login to a local account.
	FindByOAuth(ctx context.Context, provider domain.OAuthProvider, providerUID string) (*domain.User, error)
	LinkOAuth(ctx context.Context, tx *gorm.DB, identity *domain.OAuthIdentity) error

	// Profile access.
	CreateProfile(ctx context.Context, tx *gorm.DB, profile *domain.UserProfile) error
	UpdateProfile(ctx context.Context, tx *gorm.DB, profile *domain.UserProfile) error
	FindProfile(ctx context.Context, userID uuid.UUID) (*domain.UserProfile, error)
}

// RefreshTokenRepository persists the refresh token rotation chain.
type RefreshTokenRepository interface {
	Create(ctx context.Context, tx *gorm.DB, token *domain.RefreshToken) error
	// FindByHash looks a token up by its peppered digest. The plaintext token
	// is never stored, so this is the only way to resolve one.
	FindByHash(ctx context.Context, hash []byte) (*domain.RefreshToken, error)
	Revoke(ctx context.Context, tx *gorm.DB, id uuid.UUID, at time.Time) error
	// RevokeFamily kills every token descended from one login. Called when a
	// rotated token is presented again, which means it was captured.
	RevokeFamily(ctx context.Context, tx *gorm.DB, familyID uuid.UUID, at time.Time) error
	RevokeAllForUser(ctx context.Context, tx *gorm.DB, userID uuid.UUID, at time.Time) error
	// DeleteExpired prunes tokens past their expiry; run by a maintenance job.
	DeleteExpired(ctx context.Context, before time.Time) (int64, error)
}

// WalletRepository reads and creates wallets. Balances are never written here
// directly — only LedgerRepository.Post may change them.
type WalletRepository interface {
	// EnsureForUser returns the user's wallet for an asset, creating it on
	// first use. Safe to call concurrently.
	EnsureForUser(ctx context.Context, tx *gorm.DB, userID uuid.UUID, asset domain.AssetCode) (*domain.Wallet, error)
	FindByID(ctx context.Context, id uuid.UUID) (*domain.Wallet, error)
	FindForUser(ctx context.Context, userID uuid.UUID, asset domain.AssetCode) (*domain.Wallet, error)
	ListForUser(ctx context.Context, userID uuid.UUID) ([]domain.Wallet, error)
	// FindSystem returns the platform's counterparty wallet for an asset.
	FindSystem(ctx context.Context, tx *gorm.DB, asset domain.AssetCode) (*domain.Wallet, error)

	// Lock reads a wallet FOR UPDATE, serialising concurrent debits against it.
	Lock(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*domain.Wallet, error)
	// LockMany locks several wallets in a deterministic order to avoid deadlock.
	LockMany(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) (map[uuid.UUID]*domain.Wallet, error)

	// AdjustLocked reserves or releases funds held by a pending authorisation.
	AdjustLocked(ctx context.Context, tx *gorm.DB, walletID uuid.UUID, delta domain.Money) error
}

// LedgerRepository is the only writer of balances.
//
// Post applies a balanced EntryGroup: it locks every affected wallet, verifies
// the group balances per asset, refuses to overdraw a user wallet, writes the
// entries and updates the balances — all inside the caller's transaction.
type LedgerRepository interface {
	Post(ctx context.Context, tx *gorm.DB, group *domain.EntryGroup) error

	ListForWallet(ctx context.Context, walletID uuid.UUID, limit, offset int) ([]domain.LedgerEntry, error)
	ListForGroup(ctx context.Context, entryGroupID uuid.UUID) ([]domain.LedgerEntry, error)

	// SumForWallet recomputes a balance from the entries themselves. Used by
	// the reconciliation job to prove the stored balance has not drifted.
	SumForWallet(ctx context.Context, walletID uuid.UUID) (domain.Money, error)
}

// CardRepository persists issued cards.
type CardRepository interface {
	Create(ctx context.Context, tx *gorm.DB, card *domain.Card) error
	Update(ctx context.Context, tx *gorm.DB, card *domain.Card) error
	FindByID(ctx context.Context, id uuid.UUID) (*domain.Card, error)
	// FindForUser scopes the lookup to an owner, so one user can never address
	// another user's card by guessing an id.
	FindForUser(ctx context.Context, userID, cardID uuid.UUID) (*domain.Card, error)
	FindByProviderID(ctx context.Context, provider domain.CardProvider, providerCardID string) (*domain.Card, error)
	ListForUser(ctx context.Context, userID uuid.UUID) ([]domain.Card, error)
	CountActiveForUser(ctx context.Context, userID uuid.UUID) (int64, error)

	// SpendInWindow totals settled card spend since a point in time, for limit
	// enforcement.
	SpendInWindow(ctx context.Context, cardID uuid.UUID, since time.Time) (domain.Money, error)
}

// DepositRepository persists deposit addresses and observed transfers.
type DepositRepository interface {
	CreateAddress(ctx context.Context, tx *gorm.DB, address *domain.DepositAddress) error
	FindActiveAddress(ctx context.Context, userID uuid.UUID, asset domain.AssetCode, network domain.Network) (*domain.DepositAddress, error)
	FindAddressByValue(ctx context.Context, network domain.Network, address string) (*domain.DepositAddress, error)
	ListAddresses(ctx context.Context, userID uuid.UUID) ([]domain.DepositAddress, error)

	Create(ctx context.Context, tx *gorm.DB, deposit *domain.Deposit) error
	Update(ctx context.Context, tx *gorm.DB, deposit *domain.Deposit) error
	FindByID(ctx context.Context, id uuid.UUID) (*domain.Deposit, error)
	// FindByChainIdentity resolves the (network, tx_hash, output_index) triple
	// that uniquely identifies one on-chain transfer.
	FindByChainIdentity(ctx context.Context, tx *gorm.DB, network domain.Network, txHash string, outputIndex int) (*domain.Deposit, error)
	ListForUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]domain.Deposit, error)
	// ListPending returns deposits still accumulating confirmations, for the
	// confirmation worker.
	ListPending(ctx context.Context, limit int) ([]domain.Deposit, error)

	// LockForCredit reads a deposit FOR UPDATE so two workers cannot credit the
	// same transfer concurrently.
	LockForCredit(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*domain.Deposit, error)
}

// TransactionFilter narrows a history query. A nil field means "no filter".
type TransactionFilter struct {
	Types    []domain.TransactionType
	Statuses []domain.TransactionStatus
	CardID   *uuid.UUID
	Asset    *domain.AssetCode
	From     *time.Time
	To       *time.Time
	// Search matches the merchant name, case-insensitively.
	Search *string
	Limit  int
	Offset int
}

// TransactionRepository persists the user-facing history.
type TransactionRepository interface {
	Create(ctx context.Context, tx *gorm.DB, transaction *domain.Transaction) error
	Update(ctx context.Context, tx *gorm.DB, transaction *domain.Transaction) error
	FindByID(ctx context.Context, id uuid.UUID) (*domain.Transaction, error)
	FindForUser(ctx context.Context, userID, transactionID uuid.UUID) (*domain.Transaction, error)
	FindByProviderID(ctx context.Context, tx *gorm.DB, providerTransactionID string) (*domain.Transaction, error)

	List(ctx context.Context, userID uuid.UUID, filter TransactionFilter) ([]domain.Transaction, int64, error)

	CreateFees(ctx context.Context, tx *gorm.DB, fees []domain.TransactionFee) error
	ListFees(ctx context.Context, transactionID uuid.UUID) ([]domain.TransactionFee, error)
}

// QuoteRepository persists issued price quotes.
type QuoteRepository interface {
	Create(ctx context.Context, tx *gorm.DB, quote *domain.Quote) error
	FindByID(ctx context.Context, id uuid.UUID) (*domain.Quote, error)
	FindForUser(ctx context.Context, userID, quoteID uuid.UUID) (*domain.Quote, error)
	// LockForConsumption reads a quote FOR UPDATE, so two concurrent payments
	// cannot both spend the same quote.
	LockForConsumption(ctx context.Context, tx *gorm.DB, userID, quoteID uuid.UUID) (*domain.Quote, error)
	MarkConsumed(ctx context.Context, tx *gorm.DB, quoteID, transactionID uuid.UUID, at time.Time) error
}

// FXRepository stores and reads observed exchange rates.
type FXRepository interface {
	Record(ctx context.Context, rate *domain.FXRateRecord) error
	// Latest returns the most recent rate for a pair, or domain.ErrNotFound.
	Latest(ctx context.Context, base, quote domain.AssetCode) (*domain.FXRateRecord, error)
	// LatestBatch fetches the newest rate for several pairs in one round trip.
	LatestBatch(ctx context.Context, base domain.AssetCode, quotes []domain.AssetCode) (map[domain.AssetCode]*domain.FXRateRecord, error)
}

// IdempotencyRecord is a stored response for a completed idempotent request.
type IdempotencyRecord struct {
	Key            string
	Endpoint       string
	RequestHash    []byte
	ResponseStatus *int
	ResponseBody   []byte
	CompletedAt    *time.Time
}

// IdempotencyRepository backs the Idempotency-Key header.
type IdempotencyRepository interface {
	// Claim reserves a key for this request. It returns the existing record
	// when the key has been seen before, so the caller can replay the stored
	// response or reject a mismatched body.
	Claim(ctx context.Context, userID uuid.UUID, key, endpoint string, requestHash []byte, ttl time.Duration) (existing *IdempotencyRecord, claimed bool, err error)
	// Complete stores the response so a later retry replays it verbatim.
	Complete(ctx context.Context, userID uuid.UUID, key, endpoint string, status int, body []byte) error
	// Release drops a claim whose request failed before producing a response,
	// letting the client retry cleanly.
	Release(ctx context.Context, userID uuid.UUID, key, endpoint string) error
	DeleteExpired(ctx context.Context, before time.Time) (int64, error)
}

// AuditRepository appends to the audit trail. There is deliberately no update
// or delete: the table rejects both at the database level.
type AuditRepository interface {
	Append(ctx context.Context, tx *gorm.DB, entry *domain.AuditEntry) error
	ListForUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]domain.AuditEntry, error)
}

// WebhookRepository backs the provider webhook inbox.
type WebhookRepository interface {
	// Store persists an event, returning false when the provider's event id has
	// already been recorded — the deduplication point for at-least-once delivery.
	Store(ctx context.Context, event *domain.WebhookEvent) (stored bool, err error)
	// ClaimNext takes the oldest due event for processing.
	ClaimNext(ctx context.Context, tx *gorm.DB) (*domain.WebhookEvent, error)
	MarkProcessed(ctx context.Context, tx *gorm.DB, id uuid.UUID, at time.Time) error
	MarkFailed(ctx context.Context, tx *gorm.DB, id uuid.UUID, reason string, nextRetryAt time.Time) error
}

// Registry bundles every repository, so wiring passes one value instead of ten.
type Registry struct {
	TxManager     TxManager
	Users         UserRepository
	RefreshTokens RefreshTokenRepository
	Wallets       WalletRepository
	Ledger        LedgerRepository
	Cards         CardRepository
	Deposits      DepositRepository
	Transactions  TransactionRepository
	Quotes        QuoteRepository
	FX            FXRepository
	Idempotency   IdempotencyRepository
	Audit         AuditRepository
	Webhooks      WebhookRepository
}
