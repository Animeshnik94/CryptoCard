package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/logger"
	"github.com/cryptocard/backend/internal/provider"
	"github.com/cryptocard/backend/internal/repository"
)

// CardService owns the card lifecycle.
type CardService struct {
	repos  *repository.Registry
	issuer provider.CardIssuer
	log    *slog.Logger
	clock  Clock
}

// NewCardService builds the card service.
func NewCardService(deps Dependencies) *CardService {
	return &CardService{
		repos:  deps.Repos,
		issuer: deps.Providers.Cards,
		log:    logger.Component(deps.Log, "card"),
		clock:  deps.Clock,
	}
}

// IssueCardInput requests a new card.
type IssueCardInput struct {
	UserID             uuid.UUID
	SettlementCurrency domain.AssetCode
	IsVirtual          bool
	IdempotencyKey     string
}

// Issue creates a card at the provider and records it.
//
// The provider call happens before the transaction opens. Holding a database
// transaction across a network call to a third party would pin a connection for
// as long as the vendor takes to respond, and a slow issuer would exhaust the
// pool. The cost is that a crash between the two steps leaves a card at the
// issuer with no local row; the reconciliation job picks those up by listing
// provider cards with no match here.
func (s *CardService) Issue(ctx context.Context, in IssueCardInput, rc RequestContext) (*domain.Card, error) {
	user, err := s.repos.Users.FindByID(ctx, in.UserID)
	if err != nil {
		return nil, err
	}

	if !user.IsActive() {
		if user.Status == domain.UserStatusPendingVerification {
			return nil, domain.ErrEmailNotVerified
		}
		return nil, domain.ErrAccountSuspended
	}

	// Card issuance is a regulated act; an unverified account cannot spend.
	if user.KYCLevel < domain.KYCLevelBasic {
		return nil, domain.ErrKYCRequired.WithMessage(
			"Verify your identity to order a card.")
	}

	count, err := s.repos.Cards.CountActiveForUser(ctx, in.UserID)
	if err != nil {
		return nil, err
	}
	if count >= int64(domain.MaxActiveCardsPerUser()) {
		return nil, domain.ErrCardLimitReached.WithMessage(
			"You can hold at most %d cards.", domain.MaxActiveCardsPerUser())
	}

	currency := in.SettlementCurrency
	if currency == "" {
		profile, profileErr := s.repos.Users.FindProfile(ctx, in.UserID)
		if profileErr != nil {
			return nil, profileErr
		}
		currency = profile.DisplayCurrency
	}
	if !currency.IsFiat() {
		return nil, domain.ErrValidation.WithMessage(
			"A card must settle in a fiat currency, not %s.", currency)
	}

	profile, err := s.repos.Users.FindProfile(ctx, in.UserID)
	if err != nil {
		return nil, err
	}
	cardholderName := profile.FullName()
	if cardholderName == "" {
		cardholderName = "CARDHOLDER"
	}

	issued, err := s.issuer.Issue(ctx, provider.IssueCardRequest{
		UserID:             in.UserID.String(),
		CardholderName:     cardholderName,
		SettlementCurrency: currency,
		IsVirtual:          in.IsVirtual,
		IdempotencyKey:     in.IdempotencyKey,
	})
	if err != nil {
		s.log.ErrorContext(ctx, "issuer rejected card request",
			slog.String(logger.KeyUserID, in.UserID.String()),
			slog.String(logger.KeyProvider, string(s.issuer.Name())),
			slog.String("error", err.Error()))
		return nil, domain.ErrUnavailable.
			WithMessage("The card could not be issued right now. Please try again.").
			WithCause(err)
	}

	perTx, daily, monthly := domain.DefaultLimitsForKYC(user.KYCLevel, currency)

	card := &domain.Card{
		ID:                 uuid.New(),
		UserID:             in.UserID,
		Provider:           s.issuer.Name(),
		ProviderCardID:     issued.ProviderCardID,
		LastFour:           issued.LastFour,
		Brand:              issued.Brand,
		ExpMonth:           issued.ExpMonth,
		ExpYear:            issued.ExpYear,
		CardholderName:     cardholderName,
		SettlementCurrency: currency,
		IsVirtual:          in.IsVirtual,
		Status:             domain.CardStatusActive,
	}
	if issued.ProviderToken != "" {
		card.ProviderToken = &issued.ProviderToken
	}
	if perTx != nil {
		value := domain.NewDecimal(perTx.Amount)
		card.LimitPerTransaction = &value
	}
	if daily != nil {
		value := domain.NewDecimal(daily.Amount)
		card.LimitDaily = &value
	}
	if monthly != nil {
		value := domain.NewDecimal(monthly.Amount)
		card.LimitMonthly = &value
	}

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.Cards.Create(ctx, tx, card); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(in.UserID, domain.ActionCardIssued).
			WithEntity("card", card.ID.String()).
			WithRequest(rc.IP, rc.UserAgent).
			WithMetadata(domain.JSONMap{
				"last_four": card.LastFour,
				"currency":  string(currency),
				"virtual":   card.IsVirtual,
			})
		return s.repos.Audit.Append(ctx, tx, entry)
	})
	if err != nil {
		return nil, err
	}

	s.log.InfoContext(ctx, "card issued",
		slog.String(logger.KeyUserID, in.UserID.String()),
		slog.String("card_id", card.ID.String()))

	return card, nil
}

// List returns a user's cards.
func (s *CardService) List(ctx context.Context, userID uuid.UUID) ([]domain.Card, error) {
	return s.repos.Cards.ListForUser(ctx, userID)
}

// Get returns one card, scoped to its owner.
func (s *CardService) Get(ctx context.Context, userID, cardID uuid.UUID) (*domain.Card, error) {
	return s.repos.Cards.FindForUser(ctx, userID, cardID)
}

// RevealDetails fetches the full card number for a one-time display.
//
// The details are never stored, never logged and never cached; they pass
// straight through to the client. Every reveal is audited, because a burst of
// them on one card is exactly what account takeover looks like.
func (s *CardService) RevealDetails(ctx context.Context, userID, cardID uuid.UUID, rc RequestContext) (*provider.CardDetails, error) {
	card, err := s.repos.Cards.FindForUser(ctx, userID, cardID)
	if err != nil {
		return nil, err
	}
	if card.Status == domain.CardStatusTerminated {
		return nil, domain.ErrCardTerminated
	}

	details, err := s.issuer.FetchDetails(ctx, card.ProviderCardID)
	if err != nil {
		return nil, domain.ErrUnavailable.
			WithMessage("Card details are not available right now.").
			WithCause(err)
	}

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		entry := domain.NewAuditEntry(userID, domain.ActionCardDetailsViewed).
			WithEntity("card", card.ID.String()).
			WithRequest(rc.IP, rc.UserAgent)
		return s.repos.Audit.Append(ctx, tx, entry)
	})
	if err != nil {
		// The audit write failed. Refuse the reveal rather than hand over card
		// details that leave no trace.
		s.log.ErrorContext(ctx, "could not audit card reveal, refusing",
			slog.String(logger.KeyUserID, userID.String()),
			slog.String("card_id", card.ID.String()),
			slog.String("error", err.Error()))
		return nil, domain.ErrInternal
	}

	return details, nil
}

// Freeze blocks a card locally and at the issuer.
func (s *CardService) Freeze(ctx context.Context, userID, cardID uuid.UUID, rc RequestContext) (*domain.Card, error) {
	return s.setFrozen(ctx, userID, cardID, true, rc)
}

// Unfreeze restores a frozen card.
func (s *CardService) Unfreeze(ctx context.Context, userID, cardID uuid.UUID, rc RequestContext) (*domain.Card, error) {
	return s.setFrozen(ctx, userID, cardID, false, rc)
}

// setFrozen applies a freeze state change.
//
// The issuer is updated first: if the provider call fails, nothing has changed
// locally and the card keeps working, which is the honest outcome. Recording a
// freeze we could not actually apply would tell the user their card is blocked
// while it still authorises payments.
func (s *CardService) setFrozen(ctx context.Context, userID, cardID uuid.UUID, freeze bool, rc RequestContext) (*domain.Card, error) {
	card, err := s.repos.Cards.FindForUser(ctx, userID, cardID)
	if err != nil {
		return nil, err
	}

	now := s.clock.Now()

	if freeze {
		if card.Status == domain.CardStatusFrozen {
			return card, nil
		}
		if err := s.issuer.Freeze(ctx, card.ProviderCardID); err != nil {
			return nil, domain.ErrUnavailable.
				WithMessage("The card could not be frozen right now.").
				WithCause(err)
		}
		if err := card.Freeze(now); err != nil {
			return nil, err
		}
	} else {
		if card.Status == domain.CardStatusActive {
			return card, nil
		}
		if err := s.issuer.Unfreeze(ctx, card.ProviderCardID); err != nil {
			return nil, domain.ErrUnavailable.
				WithMessage("The card could not be unfrozen right now.").
				WithCause(err)
		}
		if err := card.Unfreeze(); err != nil {
			return nil, err
		}
	}

	action := domain.ActionCardUnfrozen
	if freeze {
		action = domain.ActionCardFrozen
	}

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.Cards.Update(ctx, tx, card); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(userID, action).
			WithEntity("card", card.ID.String()).
			WithRequest(rc.IP, rc.UserAgent)
		return s.repos.Audit.Append(ctx, tx, entry)
	})
	if err != nil {
		return nil, err
	}

	return card, nil
}

// Terminate closes a card permanently.
func (s *CardService) Terminate(ctx context.Context, userID, cardID uuid.UUID, rc RequestContext) error {
	card, err := s.repos.Cards.FindForUser(ctx, userID, cardID)
	if err != nil {
		return err
	}
	if card.Status == domain.CardStatusTerminated {
		return nil
	}

	if err := s.issuer.Terminate(ctx, card.ProviderCardID); err != nil {
		return domain.ErrUnavailable.
			WithMessage("The card could not be closed right now.").
			WithCause(err)
	}

	if err := card.Terminate(s.clock.Now()); err != nil {
		return err
	}

	return s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.Cards.Update(ctx, tx, card); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(userID, domain.ActionCardTerminated).
			WithEntity("card", card.ID.String()).
			WithRequest(rc.IP, rc.UserAgent)
		return s.repos.Audit.Append(ctx, tx, entry)
	})
}

// UpdateLimitsInput changes a card's spend caps. A nil field is left unchanged.
type UpdateLimitsInput struct {
	PerTransaction *domain.Money
	Daily          *domain.Money
	Monthly        *domain.Money
}

// UpdateLimits lowers or raises a card's caps.
//
// A user may tighten their limits freely but may not raise them above what
// their KYC tier allows: the tier ceiling is a compliance boundary, not a
// default the client can override.
func (s *CardService) UpdateLimits(ctx context.Context, userID, cardID uuid.UUID, in UpdateLimitsInput, rc RequestContext) (*domain.Card, error) {
	card, err := s.repos.Cards.FindForUser(ctx, userID, cardID)
	if err != nil {
		return nil, err
	}
	if card.Status == domain.CardStatusTerminated {
		return nil, domain.ErrCardTerminated
	}

	user, err := s.repos.Users.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	ceilingPerTx, ceilingDaily, ceilingMonthly := domain.DefaultLimitsForKYC(user.KYCLevel, card.SettlementCurrency)

	apply := func(requested *domain.Money, ceiling *domain.Money, name string) (*domain.Decimal, error) {
		if requested == nil {
			return nil, nil
		}
		if requested.Asset != card.SettlementCurrency {
			return nil, domain.ErrValidation.WithMessage(
				"Limits must be set in %s.", card.SettlementCurrency)
		}
		if !requested.IsPositive() {
			return nil, domain.ErrValidation.WithMessage("The %s limit must be positive.", name)
		}
		if ceiling != nil && requested.Amount.GreaterThan(ceiling.Amount) {
			return nil, domain.ErrValidation.WithMessage(
				"Your verification level allows a %s limit of at most %s.", name, *ceiling)
		}
		value := domain.NewDecimal(requested.Amount)
		return &value, nil
	}

	perTx, err := apply(in.PerTransaction, ceilingPerTx, "per-transaction")
	if err != nil {
		return nil, err
	}
	daily, err := apply(in.Daily, ceilingDaily, "daily")
	if err != nil {
		return nil, err
	}
	monthly, err := apply(in.Monthly, ceilingMonthly, "monthly")
	if err != nil {
		return nil, err
	}

	if perTx != nil {
		card.LimitPerTransaction = perTx
	}
	if daily != nil {
		card.LimitDaily = daily
	}
	if monthly != nil {
		card.LimitMonthly = monthly
	}

	// The database enforces this too, but failing here gives a message the user
	// can act on instead of a constraint name.
	if card.LimitDaily != nil && card.LimitMonthly != nil &&
		card.LimitDaily.Decimal.GreaterThan(card.LimitMonthly.Decimal) {
		return nil, domain.ErrValidation.WithMessage(
			"The daily limit cannot exceed the monthly limit.")
	}

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.Cards.Update(ctx, tx, card); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(userID, domain.ActionCardLimitsChanged).
			WithEntity("card", card.ID.String()).
			WithRequest(rc.IP, rc.UserAgent)
		return s.repos.Audit.Append(ctx, tx, entry)
	})
	if err != nil {
		return nil, err
	}

	return card, nil
}

// SpendWindow returns how much a card has spent today and this month.
func (s *CardService) SpendWindow(ctx context.Context, cardID uuid.UUID) (domain.SpendWindow, error) {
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

// ProvisionApplePay starts in-app provisioning for Apple Wallet.
func (s *CardService) ProvisionApplePay(
	ctx context.Context,
	userID, cardID uuid.UUID,
	certificates []string,
	nonce, nonceSignature string,
) (*provider.ApplePayProvisioning, error) {
	card, err := s.repos.Cards.FindForUser(ctx, userID, cardID)
	if err != nil {
		return nil, err
	}
	if err := card.CanAuthorize(); err != nil {
		return nil, err
	}

	payload, err := s.issuer.ProvisionApplePay(ctx, card.ProviderCardID, certificates, nonce, nonceSignature)
	if err != nil {
		return nil, domain.ErrUnavailable.
			WithMessage("Apple Pay provisioning is not available right now.").
			WithCause(err)
	}

	now := s.clock.Now()
	card.ApplePayProvisionedAt = &now

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		return s.repos.Cards.Update(ctx, tx, card)
	})
	if err != nil {
		return nil, err
	}

	return payload, nil
}
