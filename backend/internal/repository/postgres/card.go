package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/cryptocard/backend/internal/domain"
)

// cardRepository persists issued cards.
type cardRepository struct {
	base
}

// Create inserts a newly issued card.
func (r *cardRepository) Create(ctx context.Context, tx *gorm.DB, card *domain.Card) error {
	if err := r.conn(ctx, tx).Create(card).Error; err != nil {
		return translate(err, "card: create")
	}
	return nil
}

// Update writes the mutable card columns.
func (r *cardRepository) Update(ctx context.Context, tx *gorm.DB, card *domain.Card) error {
	result := r.conn(ctx, tx).
		Model(&domain.Card{}).
		Where("id = ?", card.ID).
		Select("status", "frozen_at", "terminated_at", "apple_pay_provisioned_at",
			"limit_per_transaction", "limit_daily", "limit_monthly", "provider_token").
		Updates(card)

	if result.Error != nil {
		return translate(result.Error, "card: update")
	}
	if result.RowsAffected == 0 {
		return domain.ErrCardNotFound
	}
	return nil
}

// FindByID returns a card by identifier, without scoping to an owner. Use
// FindForUser for anything reachable from a request.
func (r *cardRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Card, error) {
	var card domain.Card

	if err := r.conn(ctx, nil).Where("id = ?", id).Take(&card).Error; err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrCardNotFound.WithCause(err)
		}
		return nil, translate(err, "card: find by id")
	}

	return &card, nil
}

// FindForUser returns a card scoped to its owner.
//
// Scoping in the query rather than checking ownership afterwards means a
// mistake in a handler cannot leak another user's card: the row simply is not
// returned. The error is "not found", not "forbidden", so the response does
// not confirm that the id exists.
func (r *cardRepository) FindForUser(ctx context.Context, userID, cardID uuid.UUID) (*domain.Card, error) {
	var card domain.Card

	err := r.conn(ctx, nil).
		Where("id = ? AND user_id = ?", cardID, userID).
		Take(&card).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrCardNotFound.WithCause(err)
		}
		return nil, translate(err, "card: find for user")
	}

	return &card, nil
}

// FindByProviderID resolves the issuer's own identifier, used when a webhook
// reports activity on a card.
func (r *cardRepository) FindByProviderID(ctx context.Context, provider domain.CardProvider, providerCardID string) (*domain.Card, error) {
	var card domain.Card

	err := r.conn(ctx, nil).
		Where("provider = ? AND provider_card_id = ?", provider, providerCardID).
		Take(&card).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrCardNotFound.WithCause(err)
		}
		return nil, translate(err, "card: find by provider id")
	}

	return &card, nil
}

// ListForUser returns a user's cards, newest first, excluding closed ones.
func (r *cardRepository) ListForUser(ctx context.Context, userID uuid.UUID) ([]domain.Card, error) {
	var cards []domain.Card

	err := r.conn(ctx, nil).
		Where("user_id = ? AND status <> ?", userID, domain.CardStatusTerminated).
		Order("created_at DESC").
		Find(&cards).Error
	if err != nil {
		return nil, translate(err, "card: list for user")
	}

	return cards, nil
}

// CountActiveForUser counts live cards, for the per-account cap.
func (r *cardRepository) CountActiveForUser(ctx context.Context, userID uuid.UUID) (int64, error) {
	var count int64

	err := r.conn(ctx, nil).
		Model(&domain.Card{}).
		Where("user_id = ? AND status <> ?", userID, domain.CardStatusTerminated).
		Count(&count).Error
	if err != nil {
		return 0, translate(err, "card: count active")
	}

	return count, nil
}

// SpendInWindow totals what a card has spent since a point in time.
//
// Only settled and authorised payments count. A declined attempt must not
// consume the user's daily limit, and a reversed payment must give it back.
func (r *cardRepository) SpendInWindow(ctx context.Context, cardID uuid.UUID, since time.Time) (domain.Money, error) {
	var result struct {
		Currency domain.AssetCode
		Total    domain.Decimal
	}

	// Spend is measured in the card's settlement currency, which is the target
	// side of a card payment.
	err := r.conn(ctx, nil).
		Model(&domain.Transaction{}).
		Select(`cards.settlement_currency AS currency,
		        COALESCE(SUM(transactions.target_amount), 0) AS total`).
		Joins("JOIN cards ON cards.id = transactions.card_id").
		Where("transactions.card_id = ?", cardID).
		Where("transactions.type = ?", domain.TxTypeCardPayment).
		Where("transactions.status IN ?", []domain.TransactionStatus{
			domain.TxStatusAuthorized, domain.TxStatusSettled,
		}).
		Where("transactions.created_at >= ?", since).
		Group("cards.settlement_currency").
		Take(&result).Error

	if err != nil {
		if pgNoRows(err) {
			// No spend in the window. Report zero in the card's own currency.
			card, cardErr := r.FindByID(ctx, cardID)
			if cardErr != nil {
				return domain.Money{}, cardErr
			}
			return domain.ZeroMoney(card.SettlementCurrency), nil
		}
		return domain.Money{}, translate(err, "card: spend in window")
	}

	return domain.NewMoney(result.Total.Decimal, result.Currency), nil
}
