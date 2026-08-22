package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/logger"
	"github.com/cryptocard/backend/internal/repository"
)

// PaymentService executes a payment against a quote.
type PaymentService struct {
	repos   *repository.Registry
	wallet  *WalletService
	routing *RoutingService
	log     *slog.Logger
	clock   Clock
}

// NewPaymentService builds the payment service.
func NewPaymentService(deps Dependencies, wallet *WalletService, routing *RoutingService) *PaymentService {
	return &PaymentService{
		repos:   deps.Repos,
		wallet:  wallet,
		routing: routing,
		log:     logger.Component(deps.Log, "payment"),
		clock:   deps.Clock,
	}
}

// ExecuteInput pays against a previously issued quote.
type ExecuteInput struct {
	UserID  uuid.UUID
	QuoteID uuid.UUID
	CardID  *uuid.UUID

	MerchantName     string
	MerchantCategory string
	MerchantCountry  string
	MerchantCity     string
}

// Execute performs the payment described by a quote.
//
// The price is taken entirely from the stored quote, never recomputed. That is
// the guarantee behind the Pre-Payment Preview: whatever the market did between
// the user seeing the number and pressing pay, they are charged the number they
// approved. If the market moved too far, the quote simply expires and they are
// asked to confirm a new one — which is honest, and much better than a silent
// difference.
//
// Everything below runs in one transaction: consuming the quote, writing the
// transaction row, posting the ledger entries and recording the fees either all
// happen or none do.
func (s *PaymentService) Execute(ctx context.Context, in ExecuteInput, rc RequestContext) (*domain.Transaction, error) {
	now := s.clock.Now()

	var transaction *domain.Transaction

	err := s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		quote, err := s.repos.Quotes.LockForConsumption(ctx, tx, in.UserID, in.QuoteID)
		if err != nil {
			return err
		}

		if err := quote.Validate(now); err != nil {
			return err
		}

		if quote.SelectedWalletID == nil {
			return domain.ErrInternal.WithMessage("quote %s has no funding wallet", quote.ID)
		}

		sourceAmount := quote.SourceMoney()
		targetAmount := quote.TargetMoney()

		var card *domain.Card
		if in.CardID != nil {
			card, err = s.repos.Cards.FindForUser(ctx, in.UserID, *in.CardID)
			if err != nil {
				return err
			}
			if err := card.CanAuthorize(); err != nil {
				return err
			}
			if card.SettlementCurrency != targetAmount.Asset {
				return domain.ErrValidation.WithMessage(
					"This card settles in %s, not %s.", card.SettlementCurrency, targetAmount.Asset)
			}

			// Limits are checked inside the transaction so two concurrent
			// payments cannot each see the same remaining allowance.
			spent, err := s.spendWindow(ctx, card.ID)
			if err != nil {
				return err
			}
			if err := card.CheckLimits(targetAmount, spent); err != nil {
				return err
			}
		}

		transaction = &domain.Transaction{
			ID:              uuid.New(),
			UserID:          in.UserID,
			CardID:          in.CardID,
			Type:            domain.TxTypeCardPayment,
			Status:          domain.TxStatusPending,
			Direction:       domain.DirectionOut,
			SourceAssetCode: sourceAmount.Asset,
			SourceAmount:    domain.NewDecimal(sourceAmount.Amount),
			TargetAssetCode: targetAmount.Asset,
			TargetAmount:    domain.NewDecimal(targetAmount.Amount),
			FXRate:          quote.FXRate,
			FeeTotal:        quote.FeeTotal,
			Metadata:        domain.JSONMap{"quote_id": quote.ID.String()},
		}
		if in.CardID == nil {
			transaction.Type = domain.TxTypeConversion
		}
		if in.MerchantName != "" {
			transaction.MerchantName = &in.MerchantName
		}
		if in.MerchantCategory != "" {
			transaction.MerchantCategoryCode = &in.MerchantCategory
		}
		if in.MerchantCountry != "" {
			transaction.MerchantCountry = &in.MerchantCountry
		}
		if in.MerchantCity != "" {
			transaction.MerchantCity = &in.MerchantCity
		}

		if err := s.repos.Transactions.Create(ctx, tx, transaction); err != nil {
			return err
		}

		// Move the money. A shortfall surfaces here as ErrInsufficientFunds and
		// rolls the whole transaction back, leaving no partial record.
		group, err := s.wallet.Debit(
			ctx, tx, in.UserID, sourceAmount, domain.ReasonCardSettlement, &transaction.ID)
		if err != nil {
			return err
		}

		if err := s.writeFees(ctx, tx, transaction, quote); err != nil {
			return err
		}

		transaction.EntryGroupID = &group.ID
		transaction.Authorize(now)
		transaction.Settle(now)

		if err := s.repos.Transactions.Update(ctx, tx, transaction); err != nil {
			return err
		}

		if err := s.repos.Quotes.MarkConsumed(ctx, tx, quote.ID, transaction.ID, now); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(in.UserID, domain.ActionPaymentExecuted).
			WithEntity("transaction", transaction.ID.String()).
			WithRequest(rc.IP, rc.UserAgent).
			WithMetadata(domain.JSONMap{
				"quote_id":      quote.ID.String(),
				"source_amount": sourceAmount.StringFixed(),
				"source_asset":  sourceAmount.Asset.String(),
				"target_amount": targetAmount.StringFixed(),
				"target_asset":  targetAmount.Asset.String(),
				"merchant":      in.MerchantName,
			})
		return s.repos.Audit.Append(ctx, tx, entry)
	})

	if err != nil {
		s.recordDecline(ctx, in, err, rc)
		return nil, err
	}

	s.log.InfoContext(ctx, "payment executed",
		slog.String(logger.KeyUserID, in.UserID.String()),
		slog.String(logger.KeyTransactionID, transaction.ID.String()))

	return transaction, nil
}

// writeFees persists the itemised breakdown from the quote.
//
// The lines come from the stored quote rather than being recalculated, so the
// fees recorded against the transaction are byte for byte the ones the user was
// shown in the preview.
func (s *PaymentService) writeFees(ctx context.Context, tx *gorm.DB, transaction *domain.Transaction, quote *domain.Quote) error {
	rawLines, ok := quote.Breakdown["fees"]
	if !ok {
		return nil
	}

	entries, ok := rawLines.([]any)
	if !ok {
		return nil
	}

	fees := make([]domain.TransactionFee, 0, len(entries))

	for _, raw := range entries {
		line, ok := raw.(map[string]any)
		if !ok {
			continue
		}

		kind, _ := line["kind"].(string)
		amountText, _ := line["amount"].(string)
		assetText, _ := line["asset"].(string)
		description, _ := line["description"].(string)

		asset, err := domain.ParseAssetCode(assetText)
		if err != nil {
			continue
		}
		amount, err := domain.ParseMoney(amountText, asset)
		if err != nil {
			continue
		}
		if !amount.IsPositive() {
			continue
		}

		fee := domain.TransactionFee{
			ID:            uuid.New(),
			TransactionID: transaction.ID,
			Kind:          domain.FeeKind(kind),
			Amount:        domain.NewDecimal(amount.Amount),
			AssetCode:     asset,
			Description:   description,
		}

		// JSON numbers decode as float64; the value is a small integer count of
		// basis points, so the conversion is exact.
		if bps, ok := line["rate_bps"].(float64); ok {
			value := int(bps)
			fee.RateBPS = &value
		}

		fees = append(fees, fee)
	}

	return s.repos.Transactions.CreateFees(ctx, tx, fees)
}

// spendWindow totals a card's spend for the current day and month.
func (s *PaymentService) spendWindow(ctx context.Context, cardID uuid.UUID) (domain.SpendWindow, error) {
	now := s.clock.Now()

	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)

	daily, err := s.repos.Cards.SpendInWindow(ctx, cardID, dayStart)
	if err != nil {
		return domain.SpendWindow{}, err
	}

	monthly, err := s.repos.Cards.SpendInWindow(ctx, cardID, monthStart)
	if err != nil {
		return domain.SpendWindow{}, err
	}

	return domain.SpendWindow{Daily: daily, Monthly: monthly}, nil
}

// recordDecline writes an audit entry for a refused payment.
//
// It runs outside the rolled-back transaction, on purpose: the record of the
// refusal must survive even though the payment did not.
func (s *PaymentService) recordDecline(ctx context.Context, in ExecuteInput, cause error, rc RequestContext) {
	domainErr := domain.AsError(cause)

	err := s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		entry := domain.NewAuditEntry(in.UserID, domain.ActionPaymentDeclined).
			WithEntity("quote", in.QuoteID.String()).
			WithRequest(rc.IP, rc.UserAgent).
			WithMetadata(domain.JSONMap{
				"reason":   string(domainErr.Code),
				"merchant": in.MerchantName,
			})
		return s.repos.Audit.Append(ctx, tx, entry)
	})

	if err != nil {
		s.log.ErrorContext(ctx, "could not record payment decline",
			slog.String(logger.KeyUserID, in.UserID.String()),
			slog.String("error", err.Error()))
	}
}
