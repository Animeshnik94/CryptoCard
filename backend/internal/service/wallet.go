package service

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/logger"
	"github.com/cryptocard/backend/internal/provider"
	"github.com/cryptocard/backend/internal/repository"
)

// WalletService reads balances and converts them for display.
type WalletService struct {
	repos  *repository.Registry
	prices provider.PriceFeed
	log    *slog.Logger
	clock  Clock
}

// NewWalletService builds the wallet service.
func NewWalletService(deps Dependencies) *WalletService {
	return &WalletService{
		repos:  deps.Repos,
		prices: deps.Providers.Prices,
		log:    logger.Component(deps.Log, "wallet"),
		clock:  deps.Clock,
	}
}

// Balance is one wallet, with its value in the user's display currency.
type Balance struct {
	WalletID  uuid.UUID
	Asset     domain.AssetCode
	Total     domain.Money
	Available domain.Money
	Locked    domain.Money
	// ValueInDisplay is Total converted into the display currency. It is nil
	// when no rate is available, so the app can show the crypto amount and omit
	// the fiat line rather than printing a wrong number.
	ValueInDisplay *domain.Money
	Rate           *domain.Rate
}

// Portfolio is the whole balance screen in one value.
type Portfolio struct {
	DisplayCurrency domain.AssetCode
	TotalValue      domain.Money
	Balances        []Balance
	// Partial reports that at least one rate was unavailable, so TotalValue
	// understates the true holdings. The app must say so rather than presenting
	// an incomplete sum as authoritative.
	Partial bool
}

// GetPortfolio returns every balance a user holds, valued in their display
// currency.
func (s *WalletService) GetPortfolio(ctx context.Context, userID uuid.UUID) (*Portfolio, error) {
	profile, err := s.repos.Users.FindProfile(ctx, userID)
	if err != nil {
		return nil, err
	}
	displayCurrency := profile.DisplayCurrency

	wallets, err := s.repos.Wallets.ListForUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	portfolio := &Portfolio{
		DisplayCurrency: displayCurrency,
		TotalValue:      domain.ZeroMoney(displayCurrency),
		Balances:        make([]Balance, 0, len(wallets)),
	}

	if len(wallets) == 0 {
		return portfolio, nil
	}

	// One batched rate lookup rather than one call per wallet.
	assets := make([]domain.AssetCode, 0, len(wallets))
	for _, wallet := range wallets {
		if wallet.AssetCode != displayCurrency {
			assets = append(assets, wallet.AssetCode)
		}
	}

	rates := map[domain.AssetCode]domain.Rate{}
	if len(assets) > 0 {
		for _, asset := range assets {
			rate, rateErr := s.prices.Rate(ctx, asset, displayCurrency)
			if rateErr != nil {
				s.log.WarnContext(ctx, "rate unavailable",
					slog.String("base", asset.String()),
					slog.String("quote", displayCurrency.String()))
				continue
			}
			rates[asset] = rate
		}
	}

	for i := range wallets {
		wallet := &wallets[i]

		balance := Balance{
			WalletID:  wallet.ID,
			Asset:     wallet.AssetCode,
			Total:     wallet.Money(),
			Available: wallet.Available(),
			Locked:    wallet.Locked(),
		}

		switch {
		case wallet.AssetCode == displayCurrency:
			value := wallet.Money()
			balance.ValueInDisplay = &value

		default:
			rate, ok := rates[wallet.AssetCode]
			if !ok {
				// No rate: report the holding without a fiat value and mark the
				// portfolio partial.
				if wallet.Money().IsPositive() {
					portfolio.Partial = true
				}
				portfolio.Balances = append(portfolio.Balances, balance)
				continue
			}

			converted, convErr := rate.Convert(wallet.Money())
			if convErr != nil {
				portfolio.Partial = true
				portfolio.Balances = append(portfolio.Balances, balance)
				continue
			}

			rounded := converted.Round()
			balance.ValueInDisplay = &rounded
			balance.Rate = &rate
		}

		if balance.ValueInDisplay != nil {
			total, addErr := portfolio.TotalValue.Add(*balance.ValueInDisplay)
			if addErr != nil {
				return nil, addErr
			}
			portfolio.TotalValue = total
		}

		portfolio.Balances = append(portfolio.Balances, balance)
	}

	portfolio.TotalValue = portfolio.TotalValue.Round()

	return portfolio, nil
}

// GetBalance returns one wallet's balance, creating the wallet on first access
// so a user can always be shown a zero balance rather than an error.
func (s *WalletService) GetBalance(ctx context.Context, userID uuid.UUID, asset domain.AssetCode) (*Balance, error) {
	if !asset.IsValid() {
		return nil, domain.ErrAssetNotSupported.WithMessage("Asset %q is not supported.", asset)
	}

	var wallet *domain.Wallet

	err := s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		var err error
		wallet, err = s.repos.Wallets.EnsureForUser(ctx, tx, userID, asset)
		return err
	})
	if err != nil {
		return nil, err
	}

	return &Balance{
		WalletID:  wallet.ID,
		Asset:     wallet.AssetCode,
		Total:     wallet.Money(),
		Available: wallet.Available(),
		Locked:    wallet.Locked(),
	}, nil
}

// Credit moves funds from the platform into a user's wallet.
//
// This is the deposit path: the system wallet is debited and the user credited,
// which is what keeps the books balanced. The caller owns the transaction, so
// the credit commits together with whatever recorded it.
func (s *WalletService) Credit(
	ctx context.Context,
	tx *gorm.DB,
	userID uuid.UUID,
	amount domain.Money,
	reason domain.LedgerReason,
	transactionID *uuid.UUID,
) (*domain.EntryGroup, error) {
	if !amount.IsPositive() {
		return nil, domain.ErrValidation.WithMessage("A credit must be a positive amount.")
	}

	userWallet, err := s.repos.Wallets.EnsureForUser(ctx, tx, userID, amount.Asset)
	if err != nil {
		return nil, err
	}

	systemWallet, err := s.repos.Wallets.FindSystem(ctx, tx, amount.Asset)
	if err != nil {
		return nil, err
	}

	group := domain.NewEntryGroup(transactionID).
		Debit(systemWallet.ID, amount, reason).
		Credit(userWallet.ID, amount, reason)

	if err := s.repos.Ledger.Post(ctx, tx, group); err != nil {
		return nil, err
	}

	return group, nil
}

// Debit moves funds from a user's wallet back to the platform.
func (s *WalletService) Debit(
	ctx context.Context,
	tx *gorm.DB,
	userID uuid.UUID,
	amount domain.Money,
	reason domain.LedgerReason,
	transactionID *uuid.UUID,
) (*domain.EntryGroup, error) {
	if !amount.IsPositive() {
		return nil, domain.ErrValidation.WithMessage("A debit must be a positive amount.")
	}

	userWallet, err := s.repos.Wallets.FindForUser(ctx, userID, amount.Asset)
	if err != nil {
		return nil, err
	}

	systemWallet, err := s.repos.Wallets.FindSystem(ctx, tx, amount.Asset)
	if err != nil {
		return nil, err
	}

	group := domain.NewEntryGroup(transactionID).
		Debit(userWallet.ID, amount, reason).
		Credit(systemWallet.ID, amount, reason)

	if err := s.repos.Ledger.Post(ctx, tx, group); err != nil {
		return nil, err
	}

	return group, nil
}

// Reconcile recomputes a wallet's balance from its ledger entries and reports
// any divergence.
//
// The stored balance and the sum of entries must always agree. If they do not,
// something wrote a balance outside LedgerRepository.Post, and that is a
// stop-the-line event rather than something to paper over: the returned error
// names the exact discrepancy.
func (s *WalletService) Reconcile(ctx context.Context, walletID uuid.UUID) error {
	wallet, err := s.repos.Wallets.FindByID(ctx, walletID)
	if err != nil {
		return err
	}

	computed, err := s.repos.Ledger.SumForWallet(ctx, walletID)
	if err != nil {
		return err
	}

	if !wallet.Balance.Decimal.Equal(computed.Amount) {
		difference := wallet.Balance.Decimal.Sub(computed.Amount)

		s.log.ErrorContext(ctx, "ledger reconciliation failed",
			slog.String(logger.KeyWalletID, walletID.String()),
			slog.String("stored_balance", wallet.Balance.String()),
			slog.String("computed_balance", computed.Amount.String()),
			slog.String("difference", difference.String()))

		return domain.ErrLedgerImbalance.WithMessage(
			"wallet %s: stored balance %s but entries sum to %s (difference %s)",
			walletID, wallet.Balance.String(), computed.Amount.String(), difference.String())
	}

	return nil
}

// ReconcileAll checks every wallet belonging to a user.
func (s *WalletService) ReconcileAll(ctx context.Context, userID uuid.UUID) error {
	wallets, err := s.repos.Wallets.ListForUser(ctx, userID)
	if err != nil {
		return err
	}

	for i := range wallets {
		if err := s.Reconcile(ctx, wallets[i].ID); err != nil {
			return err
		}
	}

	return nil
}
