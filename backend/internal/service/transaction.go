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

// TransactionService serves the history screen.
type TransactionService struct {
	repos *repository.Registry
	log   *slog.Logger
	clock Clock
}

// NewTransactionService builds the transaction service.
func NewTransactionService(deps Dependencies) *TransactionService {
	return &TransactionService{
		repos: deps.Repos,
		log:   logger.Component(deps.Log, "transaction"),
		clock: deps.Clock,
	}
}

// HistoryFilter is the set of filters the history screen exposes.
type HistoryFilter struct {
	Types    []domain.TransactionType
	Statuses []domain.TransactionStatus
	CardID   *uuid.UUID
	Asset    *domain.AssetCode
	From     *time.Time
	To       *time.Time
	Search   *string
	Limit    int
	Offset   int
}

// Page is one page of history with enough context to paginate.
type Page struct {
	Transactions []domain.Transaction
	Total        int64
	Limit        int
	Offset       int
	HasMore      bool
}

// List returns a filtered page of a user's history.
func (s *TransactionService) List(ctx context.Context, userID uuid.UUID, filter HistoryFilter) (*Page, error) {
	repoFilter := repository.TransactionFilter{
		Types:    filter.Types,
		Statuses: filter.Statuses,
		CardID:   filter.CardID,
		Asset:    filter.Asset,
		From:     filter.From,
		To:       filter.To,
		Search:   filter.Search,
		Limit:    filter.Limit,
		Offset:   filter.Offset,
	}

	transactions, total, err := s.repos.Transactions.List(ctx, userID, repoFilter)
	if err != nil {
		return nil, err
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = len(transactions)
	}

	return &Page{
		Transactions: transactions,
		Total:        total,
		Limit:        limit,
		Offset:       filter.Offset,
		HasMore:      int64(filter.Offset+len(transactions)) < total,
	}, nil
}

// Get returns one transaction with its fee breakdown, scoped to its owner.
func (s *TransactionService) Get(ctx context.Context, userID, transactionID uuid.UUID) (*domain.Transaction, error) {
	return s.repos.Transactions.FindForUser(ctx, userID, transactionID)
}

// LedgerEntries returns the raw postings behind a transaction.
//
// Exposed so a user can see exactly how a payment moved through their accounts,
// and so support can answer "where did my money go" with the actual record
// rather than a reconstruction.
func (s *TransactionService) LedgerEntries(ctx context.Context, userID, transactionID uuid.UUID) ([]domain.LedgerEntry, error) {
	transaction, err := s.repos.Transactions.FindForUser(ctx, userID, transactionID)
	if err != nil {
		return nil, err
	}
	if transaction.EntryGroupID == nil {
		return []domain.LedgerEntry{}, nil
	}

	return s.repos.Ledger.ListForGroup(ctx, *transaction.EntryGroupID)
}

// Stats summarises spending over a window, for the yield and analytics panel in
// the profile screen.
type Stats struct {
	Currency     domain.AssetCode
	TotalSpent   domain.Money
	TotalFees    domain.Money
	Count        int64
	From         time.Time
	To           time.Time
	ByCategory   map[string]domain.Money
	LargestSpend *domain.Money
}

// Summarise aggregates settled card spending over a window.
//
// It works from the transactions already loaded rather than a separate SQL
// aggregate, so the totals shown always match the rows listed underneath them.
func (s *TransactionService) Summarise(ctx context.Context, userID uuid.UUID, from, to time.Time, currency domain.AssetCode) (*Stats, error) {
	filter := repository.TransactionFilter{
		Types:    []domain.TransactionType{domain.TxTypeCardPayment},
		Statuses: []domain.TransactionStatus{domain.TxStatusSettled},
		From:     &from,
		To:       &to,
		Limit:    maxStatsRows,
	}

	transactions, total, err := s.repos.Transactions.List(ctx, userID, filter)
	if err != nil {
		return nil, err
	}

	stats := &Stats{
		Currency:   currency,
		TotalSpent: domain.ZeroMoney(currency),
		TotalFees:  domain.ZeroMoney(currency),
		Count:      total,
		From:       from,
		To:         to,
		ByCategory: make(map[string]domain.Money),
	}

	for i := range transactions {
		transaction := &transactions[i]

		// Only amounts already denominated in the requested currency are summed.
		// Converting historical amounts at today's rate would produce a total
		// that changes every time the page is opened.
		if transaction.TargetAssetCode != currency {
			continue
		}

		spent := transaction.TargetMoney()

		updated, err := stats.TotalSpent.Add(spent)
		if err != nil {
			return nil, err
		}
		stats.TotalSpent = updated

		if stats.LargestSpend == nil || spent.Amount.GreaterThan(stats.LargestSpend.Amount) {
			largest := spent
			stats.LargestSpend = &largest
		}

		category := "other"
		if transaction.MerchantCategoryCode != nil {
			category = *transaction.MerchantCategoryCode
		}
		current, ok := stats.ByCategory[category]
		if !ok {
			current = domain.ZeroMoney(currency)
		}
		summed, err := current.Add(spent)
		if err != nil {
			return nil, err
		}
		stats.ByCategory[category] = summed

		for _, fee := range transaction.Fees {
			if fee.AssetCode != currency {
				continue
			}
			feeTotal, err := stats.TotalFees.Add(fee.Money())
			if err != nil {
				return nil, err
			}
			stats.TotalFees = feeTotal
		}
	}

	return stats, nil
}

// maxStatsRows caps how many transactions a summary walks. A user with more
// than this in one window gets a summary of the most recent slice rather than a
// request that takes seconds.
const maxStatsRows = 200

// ---------------------------------------------------------------------------
// Profile
// ---------------------------------------------------------------------------

// ProfileService serves the profile and settings screen.
type ProfileService struct {
	repos *repository.Registry
	log   *slog.Logger
	clock Clock
}

// NewProfileService builds the profile service.
func NewProfileService(deps Dependencies) *ProfileService {
	return &ProfileService{
		repos: deps.Repos,
		log:   logger.Component(deps.Log, "profile"),
		clock: deps.Clock,
	}
}

// Get returns an account with its profile attached.
func (s *ProfileService) Get(ctx context.Context, userID uuid.UUID) (*domain.User, error) {
	user, err := s.repos.Users.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	profile, err := s.repos.Users.FindProfile(ctx, userID)
	if err != nil {
		return nil, err
	}
	user.Profile = profile

	return user, nil
}

// UpdateProfileInput changes personal details. A nil field is left unchanged.
type UpdateProfileInput struct {
	FirstName       *string
	LastName        *string
	CountryCode     *string
	DisplayCurrency *domain.AssetCode
	Locale          *string
}

// UpdateProfile writes the changed profile fields.
func (s *ProfileService) UpdateProfile(ctx context.Context, userID uuid.UUID, in UpdateProfileInput, rc RequestContext) (*domain.UserProfile, error) {
	profile, err := s.repos.Users.FindProfile(ctx, userID)
	if err != nil {
		return nil, err
	}

	if in.FirstName != nil {
		profile.FirstName = in.FirstName
	}
	if in.LastName != nil {
		profile.LastName = in.LastName
	}
	if in.CountryCode != nil {
		profile.CountryCode = in.CountryCode
	}
	if in.Locale != nil {
		profile.Locale = *in.Locale
	}
	if in.DisplayCurrency != nil {
		if !in.DisplayCurrency.IsFiat() {
			return nil, domain.ErrValidation.WithMessage(
				"The display currency must be a fiat currency.")
		}
		profile.DisplayCurrency = *in.DisplayCurrency
	}

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.Users.UpdateProfile(ctx, tx, profile); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(userID, domain.ActionProfileUpdated).
			WithRequest(rc.IP, rc.UserAgent)
		return s.repos.Audit.Append(ctx, tx, entry)
	})
	if err != nil {
		return nil, err
	}

	return profile, nil
}

// AuditTrail returns a user's own security history, for the settings screen.
func (s *ProfileService) AuditTrail(ctx context.Context, userID uuid.UUID, limit, offset int) ([]domain.AuditEntry, error) {
	return s.repos.Audit.ListForUser(ctx, userID, limit, offset)
}
