package service

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/cryptocard/backend/internal/config"
	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/logger"
	"github.com/cryptocard/backend/internal/provider"
	"github.com/cryptocard/backend/internal/repository"
)

// DepositService owns receive addresses and the crediting of inbound transfers.
type DepositService struct {
	repos     *repository.Registry
	custodian provider.Custodian
	wallet    *WalletService
	custody   config.CustodyConfig
	log       *slog.Logger
	clock     Clock
}

// NewDepositService builds the deposit service.
func NewDepositService(deps Dependencies, wallet *WalletService) *DepositService {
	return &DepositService{
		repos:     deps.Repos,
		custodian: deps.Providers.Custody,
		wallet:    wallet,
		custody:   deps.Config.Custody,
		log:       logger.Component(deps.Log, "deposit"),
		clock:     deps.Clock,
	}
}

// GetAddress returns the user's receive address, assigning one on first use.
func (s *DepositService) GetAddress(
	ctx context.Context,
	userID uuid.UUID,
	asset domain.AssetCode,
	network domain.Network,
) (*domain.DepositAddress, error) {
	if !asset.IsValid() {
		return nil, domain.ErrAssetNotSupported
	}
	if !network.IsValid() {
		return nil, domain.ErrNetworkNotSupported
	}

	// Refusing an unsupported pairing here is what prevents the most expensive
	// user mistake in the product: sending USDC to a Tron address, where it is
	// simply gone.
	if !network.SupportsAsset(asset) {
		return nil, domain.ErrNetworkNotSupported.WithMessage(
			"%s cannot be deposited on %s.", asset, network.DisplayName())
	}

	existing, err := s.repos.Deposits.FindActiveAddress(ctx, userID, asset, network)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}

	assigned, err := s.custodian.AssignAddress(ctx, provider.DepositAddressRequest{
		UserID:  userID.String(),
		Asset:   asset,
		Network: network,
	})
	if err != nil {
		return nil, domain.ErrUnavailable.
			WithMessage("A deposit address could not be created right now.").
			WithCause(err)
	}

	address := &domain.DepositAddress{
		ID:        uuid.New(),
		UserID:    userID,
		AssetCode: asset,
		Network:   network,
		Address:   assigned.Address,
		Provider:  s.custodian.Name(),
		IsActive:  true,
	}
	if assigned.AddressTag != "" {
		address.AddressTag = &assigned.AddressTag
	}
	if assigned.ProviderRef != "" {
		address.ProviderRef = &assigned.ProviderRef
	}

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		return s.repos.Deposits.CreateAddress(ctx, tx, address)
	})
	if err != nil {
		// A concurrent request may have created the address first; prefer the
		// stored one over failing.
		if existing, findErr := s.repos.Deposits.FindActiveAddress(ctx, userID, asset, network); findErr == nil {
			return existing, nil
		}
		return nil, err
	}

	return address, nil
}

// ListAddresses returns every address assigned to a user.
func (s *DepositService) ListAddresses(ctx context.Context, userID uuid.UUID) ([]domain.DepositAddress, error) {
	return s.repos.Deposits.ListAddresses(ctx, userID)
}

// List returns a user's deposits.
func (s *DepositService) List(ctx context.Context, userID uuid.UUID, limit, offset int) ([]domain.Deposit, error) {
	return s.repos.Deposits.ListForUser(ctx, userID, limit, offset)
}

// RecordTransfer registers an observed inbound transfer.
//
// Called from the custody webhook and from the polling worker. Both can deliver
// the same transfer more than once, so a duplicate is a normal outcome, not an
// error: the existing record is returned unchanged.
func (s *DepositService) RecordTransfer(ctx context.Context, transfer provider.ObservedTransfer) (*domain.Deposit, error) {
	address, err := s.repos.Deposits.FindAddressByValue(ctx, transfer.Network, transfer.ToAddress)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			// A transfer to an address we do not manage. Nothing to credit, and
			// nothing wrong — log it and move on.
			s.log.WarnContext(ctx, "transfer to unknown address ignored",
				slog.String("network", transfer.Network.String()),
				slog.String("tx_hash", transfer.TxHash))
			return nil, domain.ErrNotFound.WithMessage("This address is not known to the platform.")
		}
		return nil, err
	}

	if transfer.Asset != address.AssetCode {
		// The wrong token arrived at this address. Crediting it would value one
		// asset as another.
		s.log.WarnContext(ctx, "asset mismatch on deposit address",
			slog.String("expected", address.AssetCode.String()),
			slog.String("received", transfer.Asset.String()),
			slog.String("tx_hash", transfer.TxHash))
		return nil, domain.ErrValidation.WithMessage(
			"This address only accepts %s.", address.AssetCode)
	}

	if !transfer.Amount.IsPositive() {
		return nil, domain.ErrValidation.WithMessage("A deposit must be a positive amount.")
	}

	var deposit *domain.Deposit

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		existing, findErr := s.repos.Deposits.FindByChainIdentity(
			ctx, tx, transfer.Network, transfer.TxHash, transfer.OutputIndex)

		switch {
		case findErr == nil:
			// Already recorded. Refresh the confirmation count and stop.
			if transfer.Confirmations > existing.Confirmations {
				existing.Confirmations = transfer.Confirmations
				if !existing.Status.IsTerminal() && existing.Confirmations > 0 {
					existing.Status = domain.DepositStatusConfirming
				}
				if updErr := s.repos.Deposits.Update(ctx, tx, existing); updErr != nil {
					return updErr
				}
			}
			deposit = existing
			return nil

		case errors.Is(findErr, domain.ErrNotFound):
			// New transfer.

		default:
			return findErr
		}

		required := s.custody.RequiredConfirmations(transfer.Network.String())

		status := domain.DepositStatusDetected
		if transfer.Confirmations > 0 {
			status = domain.DepositStatusConfirming
		}

		created := &domain.Deposit{
			ID:                    uuid.New(),
			UserID:                address.UserID,
			DepositAddressID:      &address.ID,
			AssetCode:             transfer.Asset,
			Network:               transfer.Network,
			Amount:                domain.NewDecimal(transfer.Amount.Amount),
			TxHash:                transfer.TxHash,
			OutputIndex:           transfer.OutputIndex,
			Confirmations:         transfer.Confirmations,
			RequiredConfirmations: required,
			Status:                status,
		}
		if transfer.FromAddress != "" {
			created.FromAddress = &transfer.FromAddress
		}

		if err := s.repos.Deposits.Create(ctx, tx, created); err != nil {
			return err
		}

		entry := domain.NewSystemAuditEntry(domain.ActionDepositDetected).
			WithEntity("deposit", created.ID.String()).
			WithMetadata(domain.JSONMap{
				"network": transfer.Network.String(),
				"asset":   transfer.Asset.String(),
				"amount":  transfer.Amount.StringFixed(),
				"tx_hash": transfer.TxHash,
			})
		entry.UserID = &address.UserID

		if err := s.repos.Audit.Append(ctx, tx, entry); err != nil {
			return err
		}

		deposit = created
		return nil
	})

	if err != nil {
		return nil, err
	}

	return deposit, nil
}

// CreditIfConfirmed credits a deposit once it has enough confirmations.
//
// The whole operation runs in one transaction with the deposit row locked. Two
// workers can reach this at the same moment; the second one blocks on the lock,
// then finds the deposit already credited and does nothing. Combined with the
// unique index on the chain identity, a transfer can be credited exactly once
// no matter how many times it is reported.
func (s *DepositService) CreditIfConfirmed(ctx context.Context, depositID uuid.UUID) (bool, error) {
	var credited bool

	err := s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		deposit, err := s.repos.Deposits.LockForCredit(ctx, tx, depositID)
		if err != nil {
			return err
		}

		if !deposit.CanCredit() {
			return nil
		}

		amount := deposit.Money()
		now := s.clock.Now()

		transaction := &domain.Transaction{
			ID:              uuid.New(),
			UserID:          deposit.UserID,
			DepositID:       &deposit.ID,
			Type:            domain.TxTypeDeposit,
			Status:          domain.TxStatusSettled,
			Direction:       domain.DirectionIn,
			SourceAssetCode: deposit.AssetCode,
			SourceAmount:    domain.NewDecimal(amount.Amount),
			TargetAssetCode: deposit.AssetCode,
			TargetAmount:    domain.NewDecimal(amount.Amount),
			// A deposit is not a conversion: the rate is exactly 1.
			FXRate:    domain.NewDecimal(decimal.NewFromInt(1)),
			SettledAt: &now,
			Metadata: domain.JSONMap{
				"network": deposit.Network.String(),
				"tx_hash": deposit.TxHash,
			},
		}

		if err := s.repos.Transactions.Create(ctx, tx, transaction); err != nil {
			return err
		}

		group, err := s.wallet.Credit(ctx, tx, deposit.UserID, amount, domain.ReasonDeposit, &transaction.ID)
		if err != nil {
			return err
		}

		transaction.EntryGroupID = &group.ID
		if err := s.repos.Transactions.Update(ctx, tx, transaction); err != nil {
			return err
		}

		deposit.MarkCredited(group.ID, now)
		if err := s.repos.Deposits.Update(ctx, tx, deposit); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(deposit.UserID, domain.ActionDepositCredited).
			WithEntity("deposit", deposit.ID.String()).
			WithMetadata(domain.JSONMap{
				"amount":         amount.StringFixed(),
				"asset":          amount.Asset.String(),
				"transaction_id": transaction.ID.String(),
			})
		if err := s.repos.Audit.Append(ctx, tx, entry); err != nil {
			return err
		}

		credited = true
		return nil
	})

	if err != nil {
		return false, err
	}

	if credited {
		s.log.InfoContext(ctx, "deposit credited",
			slog.String("deposit_id", depositID.String()))
	}

	return credited, nil
}

// RefreshConfirmations polls the custodian for pending deposits and credits any
// that have matured.
//
// This runs as a worker and is the backstop for a missed webhook. Nothing here
// assumes the webhook arrived: polling alone is sufficient to credit a deposit,
// and the webhook only makes it faster.
func (s *DepositService) RefreshConfirmations(ctx context.Context, batchSize int) (int, error) {
	pending, err := s.repos.Deposits.ListPending(ctx, batchSize)
	if err != nil {
		return 0, err
	}

	creditedCount := 0

	for i := range pending {
		deposit := &pending[i]

		confirmations, err := s.custodian.Confirmations(ctx, deposit.Network, deposit.TxHash)
		if err != nil {
			s.log.WarnContext(ctx, "could not read confirmations",
				slog.String("deposit_id", deposit.ID.String()),
				slog.String("error", err.Error()))
			continue
		}

		if confirmations > deposit.Confirmations {
			deposit.Confirmations = confirmations
			deposit.Status = domain.DepositStatusConfirming

			err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
				return s.repos.Deposits.Update(ctx, tx, deposit)
			})
			if err != nil {
				s.log.ErrorContext(ctx, "could not update confirmations",
					slog.String("deposit_id", deposit.ID.String()),
					slog.String("error", err.Error()))
				continue
			}
		}

		if !deposit.IsConfirmed() {
			continue
		}

		credited, err := s.CreditIfConfirmed(ctx, deposit.ID)
		if err != nil {
			s.log.ErrorContext(ctx, "could not credit deposit",
				slog.String("deposit_id", deposit.ID.String()),
				slog.String("error", err.Error()))
			continue
		}
		if credited {
			creditedCount++
		}
	}

	return creditedCount, nil
}
