package postgres

import (
	"context"
	"fmt"
	"sort"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/cryptocard/backend/internal/domain"
)

// ledgerRepository is the only code in the system permitted to change a
// balance. Everything else reads.
type ledgerRepository struct {
	base
}

// Post applies a balanced entry group atomically.
//
// The sequence matters, and each step exists for a reason:
//
//  1. Validate the group in memory, so an unbalanced posting never reaches the
//     database at all.
//  2. Lock every affected wallet FOR UPDATE, in a deterministic order. Two
//     concurrent payments touching the same pair of wallets therefore queue
//     rather than deadlock.
//  3. Fold the postings into a net delta per wallet, and refuse to overdraw a
//     user wallet.
//  4. Write the entries with the resulting balance_after, then update the
//     balances and bump the version.
//
// The caller supplies the transaction, so the entries, the balances and
// whatever business row triggered the movement all commit together.
func (r *ledgerRepository) Post(ctx context.Context, tx *gorm.DB, group *domain.EntryGroup) error {
	if tx == nil {
		// Posting outside a transaction could leave entries written and
		// balances not, which is exactly the corruption this design prevents.
		return domain.ErrInternal.WithMessage("ledger: Post requires a transaction")
	}
	if group == nil {
		return domain.ErrInternal.WithMessage("ledger: Post received a nil entry group")
	}

	if err := group.Validate(); err != nil {
		return err
	}

	conn := tx.WithContext(ctx)

	wallets, err := r.lockWallets(conn, group.Postings)
	if err != nil {
		return err
	}

	entries, updates, err := applyPostings(group, wallets)
	if err != nil {
		return err
	}

	if err := conn.Create(&entries).Error; err != nil {
		return translate(err, "ledger: insert entries")
	}

	for walletID, newBalance := range updates {
		wallet := wallets[walletID]

		result := conn.Model(&domain.Wallet{}).
			Where("id = ? AND version = ?", walletID, wallet.Version).
			Updates(map[string]any{
				"balance": domain.NewDecimal(newBalance),
				"version": wallet.Version + 1,
			})

		if result.Error != nil {
			return translate(result.Error, "ledger: update balance")
		}
		// The row is locked, so a zero-row update means the version moved
		// underneath us — which should be impossible and is worth failing on
		// rather than silently losing the write.
		if result.RowsAffected == 0 {
			return domain.ErrUnavailable.WithMessage(
				"ledger: wallet %s changed during posting, please retry", walletID)
		}
	}

	return nil
}

// lockWallets takes a row lock on every wallet the group touches.
//
// Locks are acquired one at a time in sorted id order. A single IN-list query
// would be fewer round trips but gives no ordering guarantee, and two
// transactions grabbing the same two wallets in opposite orders deadlock.
func (r *ledgerRepository) lockWallets(conn *gorm.DB, postings []domain.Posting) (map[uuid.UUID]*domain.Wallet, error) {
	unique := make(map[uuid.UUID]struct{}, len(postings))
	for _, posting := range postings {
		unique[posting.WalletID] = struct{}{}
	}

	ids := make([]uuid.UUID, 0, len(unique))
	for id := range unique {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })

	wallets := make(map[uuid.UUID]*domain.Wallet, len(ids))
	for _, id := range ids {
		var wallet domain.Wallet
		err := conn.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).
			Take(&wallet).Error
		if err != nil {
			return nil, translate(err, fmt.Sprintf("ledger: lock wallet %s", id))
		}
		wallets[id] = &wallet
	}

	return wallets, nil
}

// applyPostings folds a group into ledger entries and the resulting balances.
//
// It is a pure function of the group and the locked wallet state, which makes
// the balance arithmetic testable without a database.
func applyPostings(
	group *domain.EntryGroup,
	wallets map[uuid.UUID]*domain.Wallet,
) ([]domain.LedgerEntry, map[uuid.UUID]decimal.Decimal, error) {
	// Running balance per wallet, seeded from the locked rows.
	running := make(map[uuid.UUID]decimal.Decimal, len(wallets))
	for id, wallet := range wallets {
		running[id] = wallet.Balance.Decimal
	}

	entries := make([]domain.LedgerEntry, 0, len(group.Postings))

	for _, posting := range group.Postings {
		wallet, ok := wallets[posting.WalletID]
		if !ok {
			return nil, nil, domain.ErrInternal.WithMessage(
				"ledger: wallet %s was not locked", posting.WalletID)
		}

		if wallet.AssetCode != posting.Amount.Asset {
			return nil, nil, domain.ErrInternal.WithMessage(
				"ledger: wallet %s holds %s but the posting is in %s",
				wallet.ID, wallet.AssetCode, posting.Amount.Asset)
		}

		balance := running[posting.WalletID].Add(posting.Direction.Signed(posting.Amount.Amount))

		// A user balance may never go negative. A system wallet may: it is the
		// counterparty to every user credit and is expected to carry a debit
		// balance equal to the total customer float.
		if !wallet.IsSystem() && balance.IsNegative() {
			available := domain.NewMoney(
				running[posting.WalletID].Sub(wallet.LockedBalance.Decimal),
				wallet.AssetCode,
			)
			return nil, nil, domain.ErrInsufficientFunds.WithMessage(
				"This payment needs %s but only %s is available.",
				posting.Amount, available)
		}

		// Reserved funds must stay reserved: a debit may not eat into the
		// portion locked by a pending authorisation.
		if !wallet.IsSystem() && balance.LessThan(wallet.LockedBalance.Decimal) {
			return nil, nil, domain.ErrInsufficientFunds.WithMessage(
				"This payment would use funds reserved by a pending transaction.")
		}

		running[posting.WalletID] = balance

		metadata := posting.Metadata
		if metadata == nil {
			metadata = domain.JSONMap{}
		}

		entries = append(entries, domain.LedgerEntry{
			EntryGroupID:  group.ID,
			WalletID:      posting.WalletID,
			AssetCode:     posting.Amount.Asset,
			Direction:     posting.Direction,
			Amount:        domain.NewDecimal(posting.Amount.Amount),
			BalanceAfter:  domain.NewDecimal(balance),
			Reason:        posting.Reason,
			TransactionID: group.TransactionID,
			Metadata:      metadata,
		})
	}

	return entries, running, nil
}

// ListForWallet returns a wallet's entries, newest first.
func (r *ledgerRepository) ListForWallet(ctx context.Context, walletID uuid.UUID, limit, offset int) ([]domain.LedgerEntry, error) {
	var entries []domain.LedgerEntry

	err := r.conn(ctx, nil).
		Where("wallet_id = ?", walletID).
		Order("created_at DESC, id DESC").
		Limit(clampLimit(limit)).
		Offset(max(offset, 0)).
		Find(&entries).Error
	if err != nil {
		return nil, translate(err, "ledger: list for wallet")
	}

	return entries, nil
}

// ListForGroup returns every leg of one movement.
func (r *ledgerRepository) ListForGroup(ctx context.Context, entryGroupID uuid.UUID) ([]domain.LedgerEntry, error) {
	var entries []domain.LedgerEntry

	err := r.conn(ctx, nil).
		Where("entry_group_id = ?", entryGroupID).
		Order("id ASC").
		Find(&entries).Error
	if err != nil {
		return nil, translate(err, "ledger: list for group")
	}

	return entries, nil
}

// SumForWallet recomputes a balance from the entries themselves.
//
// This is the reconciliation check: the stored wallets.balance and this sum
// must always agree. A divergence means something wrote a balance outside
// Post, and is a stop-the-line event.
func (r *ledgerRepository) SumForWallet(ctx context.Context, walletID uuid.UUID) (domain.Money, error) {
	var result struct {
		AssetCode domain.AssetCode
		Total     domain.Decimal
	}

	err := r.conn(ctx, nil).
		Model(&domain.LedgerEntry{}).
		Select(`asset_code,
		        COALESCE(SUM(CASE WHEN direction = 'credit' THEN amount ELSE -amount END), 0) AS total`).
		Where("wallet_id = ?", walletID).
		Group("asset_code").
		Take(&result).Error

	if err != nil {
		if pgNoRows(err) {
			// A wallet with no entries has a zero balance, which is not an error.
			var wallet domain.Wallet
			if walletErr := r.conn(ctx, nil).Where("id = ?", walletID).Take(&wallet).Error; walletErr != nil {
				return domain.Money{}, translate(walletErr, "ledger: sum for wallet")
			}
			return domain.ZeroMoney(wallet.AssetCode), nil
		}
		return domain.Money{}, translate(err, "ledger: sum for wallet")
	}

	return domain.NewMoney(result.Total.Decimal, result.AssetCode), nil
}
