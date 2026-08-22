package postgres

import (
	"context"
	"fmt"
	"sort"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/cryptocard/backend/internal/domain"
)

// walletRepository reads wallets and creates them on demand. It never writes a
// balance: that is ledgerRepository.Post's exclusive job.
type walletRepository struct {
	base
}

// EnsureForUser returns the user's wallet for an asset, creating it if this is
// the first time the asset is used.
//
// Two concurrent first-time deposits in the same asset would both try to
// insert. ON CONFLICT DO NOTHING plus a re-read makes the loser of that race
// pick up the winner's row instead of failing.
func (r *walletRepository) EnsureForUser(
	ctx context.Context,
	tx *gorm.DB,
	userID uuid.UUID,
	asset domain.AssetCode,
) (*domain.Wallet, error) {
	if !asset.IsValid() {
		return nil, domain.ErrAssetNotSupported.WithMessage("Asset %q is not supported.", asset)
	}

	conn := r.conn(ctx, tx)

	wallet := domain.Wallet{
		UserID:    &userID,
		OwnerKind: domain.WalletOwnerUser,
		AssetCode: asset,
	}

	err := conn.Clauses(clause.OnConflict{DoNothing: true}).Create(&wallet).Error
	if err != nil {
		return nil, translate(err, "wallet: ensure for user")
	}

	// A conflict leaves the struct without a generated id; read the existing row.
	if wallet.ID == uuid.Nil {
		return r.FindForUser(ctx, userID, asset)
	}

	return &wallet, nil
}

// FindByID returns a wallet by its identifier.
func (r *walletRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Wallet, error) {
	var wallet domain.Wallet

	if err := r.conn(ctx, nil).Where("id = ?", id).Take(&wallet).Error; err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrWalletNotFound.WithCause(err)
		}
		return nil, translate(err, "wallet: find by id")
	}

	return &wallet, nil
}

// FindForUser returns a user's wallet for one asset.
func (r *walletRepository) FindForUser(ctx context.Context, userID uuid.UUID, asset domain.AssetCode) (*domain.Wallet, error) {
	var wallet domain.Wallet

	err := r.conn(ctx, nil).
		Where("user_id = ? AND asset_code = ? AND owner_kind = ?", userID, asset, domain.WalletOwnerUser).
		Take(&wallet).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrWalletNotFound.
				WithMessage("You do not hold a %s balance yet.", asset).
				WithCause(err)
		}
		return nil, translate(err, "wallet: find for user")
	}

	return &wallet, nil
}

// ListForUser returns every wallet a user holds, ordered so the app renders a
// stable list: crypto first, then fiat, alphabetically within each group.
func (r *walletRepository) ListForUser(ctx context.Context, userID uuid.UUID) ([]domain.Wallet, error) {
	var wallets []domain.Wallet

	err := r.conn(ctx, nil).
		Joins("JOIN assets ON assets.code = wallets.asset_code").
		Where("wallets.user_id = ? AND wallets.owner_kind = ?", userID, domain.WalletOwnerUser).
		Order("assets.kind ASC, wallets.asset_code ASC").
		Find(&wallets).Error
	if err != nil {
		return nil, translate(err, "wallet: list for user")
	}

	return wallets, nil
}

// FindSystem returns the platform's counterparty wallet for an asset.
func (r *walletRepository) FindSystem(ctx context.Context, tx *gorm.DB, asset domain.AssetCode) (*domain.Wallet, error) {
	var wallet domain.Wallet

	err := r.conn(ctx, tx).
		Where("owner_kind = ? AND asset_code = ?", domain.WalletOwnerSystem, asset).
		Take(&wallet).Error
	if err != nil {
		if pgNoRows(err) {
			// Seeded by migration 000003, so absence means the schema is wrong.
			return nil, domain.ErrInternal.WithMessage(
				"no system wallet exists for %s", asset).WithCause(err)
		}
		return nil, translate(err, "wallet: find system")
	}

	return &wallet, nil
}

// Lock reads a wallet FOR UPDATE, serialising concurrent writers.
func (r *walletRepository) Lock(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*domain.Wallet, error) {
	if tx == nil {
		return nil, domain.ErrInternal.WithMessage("wallet: Lock requires a transaction")
	}

	var wallet domain.Wallet

	err := tx.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", id).
		Take(&wallet).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrWalletNotFound.WithCause(err)
		}
		return nil, translate(err, "wallet: lock")
	}

	return &wallet, nil
}

// LockMany locks several wallets in ascending id order.
//
// The ordering is the whole point: any two transactions that need the same set
// of wallets will take them in the same sequence and therefore queue instead of
// deadlocking.
func (r *walletRepository) LockMany(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) (map[uuid.UUID]*domain.Wallet, error) {
	if tx == nil {
		return nil, domain.ErrInternal.WithMessage("wallet: LockMany requires a transaction")
	}

	unique := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		unique[id] = struct{}{}
	}

	ordered := make([]uuid.UUID, 0, len(unique))
	for id := range unique {
		ordered = append(ordered, id)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].String() < ordered[j].String() })

	wallets := make(map[uuid.UUID]*domain.Wallet, len(ordered))
	for _, id := range ordered {
		wallet, err := r.Lock(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		wallets[id] = wallet
	}

	return wallets, nil
}

// AdjustLocked reserves or releases funds held against a pending authorisation.
//
// A positive delta reserves, a negative delta releases. The guard clauses in
// the WHERE mean an over-reservation or an over-release updates zero rows
// rather than producing an impossible state, and the CHECK constraints on the
// table are the backstop if this is ever bypassed.
func (r *walletRepository) AdjustLocked(ctx context.Context, tx *gorm.DB, walletID uuid.UUID, delta domain.Money) error {
	if tx == nil {
		return domain.ErrInternal.WithMessage("wallet: AdjustLocked requires a transaction")
	}
	if delta.IsZero() {
		return nil
	}

	conn := tx.WithContext(ctx)

	query := conn.Model(&domain.Wallet{}).
		Where("id = ? AND asset_code = ?", walletID, delta.Asset)

	if delta.IsPositive() {
		// Reserving: never lock more than is actually there.
		query = query.Where("balance - locked_balance >= ?", domain.NewDecimal(delta.Amount))
	} else {
		// Releasing: never release more than is locked.
		query = query.Where("locked_balance >= ?", domain.NewDecimal(delta.Amount.Abs()))
	}

	result := query.Updates(map[string]any{
		"locked_balance": gorm.Expr("locked_balance + ?", domain.NewDecimal(delta.Amount)),
	})

	if result.Error != nil {
		return translate(result.Error, "wallet: adjust locked")
	}

	if result.RowsAffected == 0 {
		if delta.IsPositive() {
			return domain.ErrInsufficientFunds.WithMessage(
				"There is not enough available balance to reserve %s.", delta)
		}
		return domain.ErrInternal.WithCause(fmt.Errorf(
			"wallet: released %s from wallet %s but no matching reservation exists",
			delta.Abs(), walletID))
	}

	return nil
}
