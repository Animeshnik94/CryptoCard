package postgres

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/repository"
)

// transactionRepository persists the user-facing history.
type transactionRepository struct {
	base
}

// Create inserts a transaction.
func (r *transactionRepository) Create(ctx context.Context, tx *gorm.DB, transaction *domain.Transaction) error {
	if err := r.conn(ctx, tx).Create(transaction).Error; err != nil {
		return translate(err, "transaction: create")
	}
	return nil
}

// Update writes the mutable transaction columns.
func (r *transactionRepository) Update(ctx context.Context, tx *gorm.DB, transaction *domain.Transaction) error {
	result := r.conn(ctx, tx).
		Model(&domain.Transaction{}).
		Where("id = ?", transaction.ID).
		Select("status", "authorized_at", "settled_at", "reversed_at", "decline_reason",
			"entry_group_id", "provider_transaction_id", "fee_total", "metadata",
			"merchant_name", "merchant_category_code", "merchant_country", "merchant_city").
		Updates(transaction)

	if result.Error != nil {
		return translate(result.Error, "transaction: update")
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound.WithMessage("Transaction not found.")
	}
	return nil
}

// FindByID returns one transaction with its fee breakdown.
func (r *transactionRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Transaction, error) {
	var transaction domain.Transaction

	err := r.conn(ctx, nil).Preload("Fees").Where("id = ?", id).Take(&transaction).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Transaction not found.").WithCause(err)
		}
		return nil, translate(err, "transaction: find by id")
	}

	return &transaction, nil
}

// FindForUser returns a transaction scoped to its owner.
func (r *transactionRepository) FindForUser(ctx context.Context, userID, transactionID uuid.UUID) (*domain.Transaction, error) {
	var transaction domain.Transaction

	err := r.conn(ctx, nil).
		Preload("Fees").
		Where("id = ? AND user_id = ?", transactionID, userID).
		Take(&transaction).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Transaction not found.").WithCause(err)
		}
		return nil, translate(err, "transaction: find for user")
	}

	return &transaction, nil
}

// FindByProviderID resolves the issuer's identifier, the deduplication point
// for card webhooks.
func (r *transactionRepository) FindByProviderID(ctx context.Context, tx *gorm.DB, providerTransactionID string) (*domain.Transaction, error) {
	var transaction domain.Transaction

	err := r.conn(ctx, tx).
		Where("provider_transaction_id = ?", providerTransactionID).
		Take(&transaction).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Transaction not found.").WithCause(err)
		}
		return nil, translate(err, "transaction: find by provider id")
	}

	return &transaction, nil
}

// List returns a filtered page of history plus the total row count.
//
// The count is what lets the app show "showing 50 of 1,284" and know when to
// stop paginating. It runs as a separate query against the same filter so both
// numbers describe the same set.
func (r *transactionRepository) List(
	ctx context.Context,
	userID uuid.UUID,
	filter repository.TransactionFilter,
) ([]domain.Transaction, int64, error) {
	applyFilter := func(query *gorm.DB) *gorm.DB {
		query = query.Where("user_id = ?", userID)

		if len(filter.Types) > 0 {
			query = query.Where("type IN ?", filter.Types)
		}
		if len(filter.Statuses) > 0 {
			query = query.Where("status IN ?", filter.Statuses)
		}
		if filter.CardID != nil {
			query = query.Where("card_id = ?", *filter.CardID)
		}
		if filter.Asset != nil {
			query = query.Where("source_asset_code = ? OR target_asset_code = ?", *filter.Asset, *filter.Asset)
		}
		if filter.From != nil {
			query = query.Where("created_at >= ?", *filter.From)
		}
		if filter.To != nil {
			query = query.Where("created_at <= ?", *filter.To)
		}
		if filter.Search != nil && strings.TrimSpace(*filter.Search) != "" {
			// lower(merchant_name) matches the expression index created in
			// migration 000006, so this stays an index scan.
			needle := "%" + strings.ToLower(strings.TrimSpace(*filter.Search)) + "%"
			query = query.Where("lower(merchant_name) LIKE ?", needle)
		}

		return query
	}

	var total int64
	if err := applyFilter(r.conn(ctx, nil).Model(&domain.Transaction{})).Count(&total).Error; err != nil {
		return nil, 0, translate(err, "transaction: count")
	}

	var transactions []domain.Transaction
	err := applyFilter(r.conn(ctx, nil)).
		Preload("Fees").
		Order("created_at DESC, id DESC").
		Limit(clampLimit(filter.Limit)).
		Offset(max(filter.Offset, 0)).
		Find(&transactions).Error
	if err != nil {
		return nil, 0, translate(err, "transaction: list")
	}

	return transactions, total, nil
}

// CreateFees inserts the itemised fee breakdown.
func (r *transactionRepository) CreateFees(ctx context.Context, tx *gorm.DB, fees []domain.TransactionFee) error {
	if len(fees) == 0 {
		return nil
	}
	if err := r.conn(ctx, tx).Create(&fees).Error; err != nil {
		return translate(err, "transaction: create fees")
	}
	return nil
}

// ListFees returns the breakdown for one transaction.
func (r *transactionRepository) ListFees(ctx context.Context, transactionID uuid.UUID) ([]domain.TransactionFee, error) {
	var fees []domain.TransactionFee

	err := r.conn(ctx, nil).
		Where("transaction_id = ?", transactionID).
		Order("created_at ASC").
		Find(&fees).Error
	if err != nil {
		return nil, translate(err, "transaction: list fees")
	}

	return fees, nil
}

// ---------------------------------------------------------------------------
// Quotes
// ---------------------------------------------------------------------------

// quoteRepository persists issued price quotes.
type quoteRepository struct {
	base
}

// Create stores a newly issued quote.
func (r *quoteRepository) Create(ctx context.Context, tx *gorm.DB, quote *domain.Quote) error {
	if err := r.conn(ctx, tx).Create(quote).Error; err != nil {
		return translate(err, "quote: create")
	}
	return nil
}

// FindByID returns one quote.
func (r *quoteRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Quote, error) {
	var quote domain.Quote

	if err := r.conn(ctx, nil).Where("id = ?", id).Take(&quote).Error; err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Quote not found.").WithCause(err)
		}
		return nil, translate(err, "quote: find by id")
	}

	return &quote, nil
}

// FindForUser returns a quote scoped to its owner.
func (r *quoteRepository) FindForUser(ctx context.Context, userID, quoteID uuid.UUID) (*domain.Quote, error) {
	var quote domain.Quote

	err := r.conn(ctx, nil).
		Where("id = ? AND user_id = ?", quoteID, userID).
		Take(&quote).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Quote not found.").WithCause(err)
		}
		return nil, translate(err, "quote: find for user")
	}

	return &quote, nil
}

// LockForConsumption reads a quote FOR UPDATE.
//
// Without the lock, two requests submitted at the same moment could both read
// an unconsumed quote and both execute a payment against it. The lock makes the
// second one wait and then see it consumed.
func (r *quoteRepository) LockForConsumption(ctx context.Context, tx *gorm.DB, userID, quoteID uuid.UUID) (*domain.Quote, error) {
	if tx == nil {
		return nil, domain.ErrInternal.WithMessage("quote: LockForConsumption requires a transaction")
	}

	var quote domain.Quote

	err := tx.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND user_id = ?", quoteID, userID).
		Take(&quote).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Quote not found.").WithCause(err)
		}
		return nil, translate(err, "quote: lock for consumption")
	}

	return &quote, nil
}

// MarkConsumed ties a quote to the transaction that spent it.
//
// The consumed_at IS NULL guard makes this the second half of the single-use
// guarantee: even if the lock were somehow bypassed, the update matches no rows
// the second time.
func (r *quoteRepository) MarkConsumed(ctx context.Context, tx *gorm.DB, quoteID, transactionID uuid.UUID, at time.Time) error {
	result := r.conn(ctx, tx).
		Model(&domain.Quote{}).
		Where("id = ? AND consumed_at IS NULL", quoteID).
		Updates(map[string]any{
			"consumed_at":             at,
			"consumed_transaction_id": transactionID,
		})

	if result.Error != nil {
		return translate(result.Error, "quote: mark consumed")
	}
	if result.RowsAffected == 0 {
		return domain.ErrQuoteConsumed
	}
	return nil
}

// ---------------------------------------------------------------------------
// FX rates
// ---------------------------------------------------------------------------

// fxRepository stores and reads observed exchange rates.
type fxRepository struct {
	base
}

// Record appends an observed rate.
func (r *fxRepository) Record(ctx context.Context, rate *domain.FXRateRecord) error {
	if err := r.conn(ctx, nil).Create(rate).Error; err != nil {
		return translate(err, "fx: record")
	}
	return nil
}

// Latest returns the most recent rate for a pair.
func (r *fxRepository) Latest(ctx context.Context, base, quote domain.AssetCode) (*domain.FXRateRecord, error) {
	var record domain.FXRateRecord

	err := r.conn(ctx, nil).
		Where("base_asset_code = ? AND quote_asset_code = ?", base, quote).
		Order("observed_at DESC").
		Take(&record).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrRateStale.
				WithMessage("No %s/%s rate is available.", base, quote).
				WithCause(err)
		}
		return nil, translate(err, "fx: latest")
	}

	return &record, nil
}

// LatestBatch fetches the newest rate for several pairs in one round trip.
//
// DISTINCT ON is a PostgreSQL feature that returns the first row of each group
// under the given ordering — exactly "the newest rate per pair" without a
// correlated subquery per pair.
func (r *fxRepository) LatestBatch(
	ctx context.Context,
	base domain.AssetCode,
	quotes []domain.AssetCode,
) (map[domain.AssetCode]*domain.FXRateRecord, error) {
	if len(quotes) == 0 {
		return map[domain.AssetCode]*domain.FXRateRecord{}, nil
	}

	var records []domain.FXRateRecord

	err := r.conn(ctx, nil).
		Raw(`SELECT DISTINCT ON (quote_asset_code) *
		     FROM fx_rates
		     WHERE base_asset_code = ? AND quote_asset_code IN ?
		     ORDER BY quote_asset_code, observed_at DESC`, base, quotes).
		Scan(&records).Error
	if err != nil {
		return nil, translate(err, "fx: latest batch")
	}

	out := make(map[domain.AssetCode]*domain.FXRateRecord, len(records))
	for i := range records {
		out[records[i].QuoteAssetCode] = &records[i]
	}

	return out, nil
}
