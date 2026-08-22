package postgres

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/cryptocard/backend/internal/domain"
)

// depositRepository persists deposit addresses and observed on-chain transfers.
type depositRepository struct {
	base
}

// CreateAddress assigns a new chain address to a user.
func (r *depositRepository) CreateAddress(ctx context.Context, tx *gorm.DB, address *domain.DepositAddress) error {
	if err := r.conn(ctx, tx).Create(address).Error; err != nil {
		return translate(err, "deposit: create address")
	}
	return nil
}

// FindActiveAddress returns the address currently in use for an asset on a chain.
func (r *depositRepository) FindActiveAddress(
	ctx context.Context,
	userID uuid.UUID,
	asset domain.AssetCode,
	network domain.Network,
) (*domain.DepositAddress, error) {
	var address domain.DepositAddress

	err := r.conn(ctx, nil).
		Where("user_id = ? AND asset_code = ? AND network = ? AND is_active", userID, asset, network).
		Take(&address).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.
				WithMessage("No %s deposit address exists on %s yet.", asset, network.DisplayName()).
				WithCause(err)
		}
		return nil, translate(err, "deposit: find active address")
	}

	return &address, nil
}

// FindAddressByValue resolves an on-chain address back to its owner, which is
// how an inbound transfer is attributed to a user.
func (r *depositRepository) FindAddressByValue(ctx context.Context, network domain.Network, address string) (*domain.DepositAddress, error) {
	var record domain.DepositAddress

	err := r.conn(ctx, nil).
		Where("network = ? AND address = ?", network, address).
		Take(&record).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.
				WithMessage("This address is not known to the platform.").
				WithCause(err)
		}
		return nil, translate(err, "deposit: find address by value")
	}

	return &record, nil
}

// ListAddresses returns every address assigned to a user.
func (r *depositRepository) ListAddresses(ctx context.Context, userID uuid.UUID) ([]domain.DepositAddress, error) {
	var addresses []domain.DepositAddress

	err := r.conn(ctx, nil).
		Where("user_id = ? AND is_active", userID).
		Order("asset_code ASC, network ASC").
		Find(&addresses).Error
	if err != nil {
		return nil, translate(err, "deposit: list addresses")
	}

	return addresses, nil
}

// Create records a newly observed transfer.
//
// The unique index on (network, tx_hash, output_index) turns a duplicated
// webhook into ErrDepositDuplicate rather than a second credit.
func (r *depositRepository) Create(ctx context.Context, tx *gorm.DB, deposit *domain.Deposit) error {
	if err := r.conn(ctx, tx).Create(deposit).Error; err != nil {
		return translate(err, "deposit: create")
	}
	return nil
}

// Update writes the mutable deposit columns.
func (r *depositRepository) Update(ctx context.Context, tx *gorm.DB, deposit *domain.Deposit) error {
	result := r.conn(ctx, tx).
		Model(&domain.Deposit{}).
		Where("id = ?", deposit.ID).
		Select("confirmations", "status", "entry_group_id", "credited_at", "failure_reason").
		Updates(deposit)

	if result.Error != nil {
		return translate(result.Error, "deposit: update")
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound.WithMessage("Deposit not found.")
	}
	return nil
}

// FindByID returns one deposit.
func (r *depositRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Deposit, error) {
	var deposit domain.Deposit

	if err := r.conn(ctx, nil).Where("id = ?", id).Take(&deposit).Error; err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Deposit not found.").WithCause(err)
		}
		return nil, translate(err, "deposit: find by id")
	}

	return &deposit, nil
}

// FindByChainIdentity resolves the triple that uniquely identifies one transfer.
func (r *depositRepository) FindByChainIdentity(
	ctx context.Context,
	tx *gorm.DB,
	network domain.Network,
	txHash string,
	outputIndex int,
) (*domain.Deposit, error) {
	var deposit domain.Deposit

	err := r.conn(ctx, tx).
		Where("network = ? AND tx_hash = ? AND output_index = ?", network, txHash, outputIndex).
		Take(&deposit).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Deposit not found.").WithCause(err)
		}
		return nil, translate(err, "deposit: find by chain identity")
	}

	return &deposit, nil
}

// ListForUser returns a user's deposits, newest first.
func (r *depositRepository) ListForUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]domain.Deposit, error) {
	var deposits []domain.Deposit

	err := r.conn(ctx, nil).
		Where("user_id = ?", userID).
		Order("created_at DESC").
		Limit(clampLimit(limit)).
		Offset(max(offset, 0)).
		Find(&deposits).Error
	if err != nil {
		return nil, translate(err, "deposit: list for user")
	}

	return deposits, nil
}

// ListPending returns transfers still accumulating confirmations, oldest first
// so nothing starves.
func (r *depositRepository) ListPending(ctx context.Context, limit int) ([]domain.Deposit, error) {
	var deposits []domain.Deposit

	err := r.conn(ctx, nil).
		Where("status IN ?", []domain.DepositStatus{
			domain.DepositStatusDetected, domain.DepositStatusConfirming,
		}).
		Order("updated_at ASC").
		Limit(clampLimit(limit)).
		Find(&deposits).Error
	if err != nil {
		return nil, translate(err, "deposit: list pending")
	}

	return deposits, nil
}

// LockForCredit reads a deposit FOR UPDATE.
//
// Two workers can pick up the same confirmed deposit at the same moment; this
// lock plus the CanCredit guard means only the first one credits it.
func (r *depositRepository) LockForCredit(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*domain.Deposit, error) {
	if tx == nil {
		return nil, domain.ErrInternal.WithMessage("deposit: LockForCredit requires a transaction")
	}

	var deposit domain.Deposit

	err := tx.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", id).
		Take(&deposit).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Deposit not found.").WithCause(err)
		}
		return nil, translate(err, "deposit: lock for credit")
	}

	return &deposit, nil
}
