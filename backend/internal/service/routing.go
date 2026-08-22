package service

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/logger"
	"github.com/cryptocard/backend/internal/provider"
	"github.com/cryptocard/backend/internal/repository"
)

// RoutingService decides which wallet funds a payment and at what price.
//
// It answers one question: to deliver exactly this amount to the merchant,
// which of the user's holdings costs them least, and what is the itemised
// breakdown? The answer is frozen into a Quote so the number shown in the
// Pre-Payment Preview is the number that gets charged.
type RoutingService struct {
	repos         *repository.Registry
	prices        provider.PriceFeed
	wallet        *WalletService
	spread        domain.BasisPoints
	networkFeeUSD decimal.Decimal
	quoteTTL      time.Duration
	log           *slog.Logger
	clock         Clock
}

// NewRoutingService builds the routing service.
func NewRoutingService(deps Dependencies, wallet *WalletService) *RoutingService {
	return &RoutingService{
		repos:         deps.Repos,
		prices:        deps.Providers.Prices,
		wallet:        wallet,
		spread:        domain.BasisPoints(deps.Config.Fees.SpreadBPS),
		networkFeeUSD: decimal.NewFromFloat(deps.Config.Fees.NetworkFlatUSD),
		quoteTTL:      deps.Config.FX.QuoteTTL,
		log:           logger.Component(deps.Log, "routing"),
		clock:         deps.Clock,
	}
}

// Route is one candidate way to fund a payment.
type Route struct {
	WalletID    uuid.UUID
	SourceAsset domain.AssetCode
	// SourceAmount is the total that leaves the wallet, fees included.
	SourceAmount domain.Money
	TargetAmount domain.Money
	Rate         domain.Rate
	Fees         []domain.FeeLine
	FeeTotal     domain.Money
	// Sufficient reports whether the wallet can actually cover SourceAmount.
	// Insufficient routes are still returned so the app can explain why a
	// balance was skipped instead of silently hiding it.
	Sufficient bool
	Available  domain.Money
}

// QuoteRequest asks for a price.
type QuoteRequest struct {
	UserID uuid.UUID
	// TargetAmount is what must reach the counterparty, exactly.
	TargetAmount domain.Money
	Kind         domain.QuoteKind
	// PreferredAsset pins the funding wallet. When empty, routing picks the
	// cheapest one.
	PreferredAsset domain.AssetCode
	// Network is set for withdrawals, where an on-chain fee applies.
	Network domain.Network
}

// QuoteResult is a priced, time-limited offer plus the routes considered.
type QuoteResult struct {
	Quote *domain.Quote
	// Selected is the winning route.
	Selected Route
	// Alternatives are the other routes, so the app can offer "pay with USDT
	// instead" without a second round trip.
	Alternatives []Route
}

// GetQuote prices a payment and stores the offer.
//
// Fees round up and conversions round to the source asset's precision, so the
// quoted source amount is always enough to deliver the exact target amount. The
// alternative — rounding in the user's favour — leaves the platform a fraction
// short on every transaction.
func (s *RoutingService) GetQuote(ctx context.Context, req QuoteRequest) (*QuoteResult, error) {
	if !req.TargetAmount.IsPositive() {
		return nil, domain.ErrValidation.WithMessage("The amount must be greater than zero.")
	}
	if !req.TargetAmount.Asset.IsValid() {
		return nil, domain.ErrAssetNotSupported
	}

	routes, err := s.buildRoutes(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(routes) == 0 {
		return nil, domain.ErrNoRouteFound.WithMessage(
			"You have no balance that can fund a %s payment.", req.TargetAmount.Asset)
	}

	// Cheapest first: the route that takes the least value out of the user's
	// holdings, measured in the target currency to compare across assets fairly.
	sort.SliceStable(routes, func(i, j int) bool {
		if routes[i].Sufficient != routes[j].Sufficient {
			return routes[i].Sufficient
		}
		costI := s.costInTarget(routes[i])
		costJ := s.costInTarget(routes[j])
		if !costI.Equal(costJ) {
			return costI.LessThan(costJ)
		}
		// Deterministic tiebreak so an identical request gives an identical
		// answer rather than flapping between two equally priced wallets.
		return routes[i].SourceAsset < routes[j].SourceAsset
	})

	selected := routes[0]
	if !selected.Sufficient {
		return nil, domain.ErrInsufficientFunds.WithMessage(
			"You need %s but only %s is available.", selected.SourceAmount, selected.Available)
	}

	now := s.clock.Now()

	quote := &domain.Quote{
		ID:               uuid.New(),
		UserID:           req.UserID,
		Kind:             req.Kind,
		SourceAssetCode:  selected.SourceAsset,
		SourceAmount:     domain.NewDecimal(selected.SourceAmount.Amount),
		TargetAssetCode:  req.TargetAmount.Asset,
		TargetAmount:     domain.NewDecimal(req.TargetAmount.Amount),
		FXRate:           domain.NewDecimal(selected.Rate.Value),
		FeeTotal:         domain.NewDecimal(selected.FeeTotal.Amount),
		SelectedWalletID: &selected.WalletID,
		ExpiresAt:        now.Add(s.quoteTTL),
		Breakdown:        breakdownJSON(selected),
	}

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.Quotes.Create(ctx, tx, quote); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(req.UserID, domain.ActionQuoteIssued).
			WithEntity("quote", quote.ID.String()).
			WithMetadata(domain.JSONMap{
				"source_asset":  string(selected.SourceAsset),
				"source_amount": selected.SourceAmount.StringFixed(),
				"target_asset":  string(req.TargetAmount.Asset),
				"target_amount": req.TargetAmount.StringFixed(),
			})
		return s.repos.Audit.Append(ctx, tx, entry)
	})
	if err != nil {
		return nil, err
	}

	return &QuoteResult{
		Quote:        quote,
		Selected:     selected,
		Alternatives: routes[1:],
	}, nil
}

// buildRoutes prices every wallet that could fund the payment.
func (s *RoutingService) buildRoutes(ctx context.Context, req QuoteRequest) ([]Route, error) {
	wallets, err := s.repos.Wallets.ListForUser(ctx, req.UserID)
	if err != nil {
		return nil, err
	}

	routes := make([]Route, 0, len(wallets))

	for i := range wallets {
		wallet := &wallets[i]

		// A pinned asset narrows the search to one wallet.
		if req.PreferredAsset != "" && wallet.AssetCode != req.PreferredAsset {
			continue
		}

		// An empty wallet is not a route; listing it would only add noise to
		// the alternatives.
		if !wallet.Available().IsPositive() {
			continue
		}

		route, err := s.priceRoute(ctx, wallet, req)
		if err != nil {
			// A missing rate rules out this wallet, not the whole payment.
			s.log.DebugContext(ctx, "route unavailable",
				slog.String("asset", wallet.AssetCode.String()),
				slog.String("error", err.Error()))
			continue
		}

		routes = append(routes, *route)
	}

	return routes, nil
}

// priceRoute computes what one wallet would cost to fund the payment.
func (s *RoutingService) priceRoute(ctx context.Context, wallet *domain.Wallet, req QuoteRequest) (*Route, error) {
	target := req.TargetAmount

	// Rate from the wallet's asset into the target currency.
	rate, err := s.prices.Rate(ctx, wallet.AssetCode, target.Asset)
	if err != nil {
		return nil, err
	}
	if !rate.Value.IsPositive() {
		return nil, domain.ErrRateStale
	}

	// Invert to find how much source is needed for the exact target amount.
	// Rounding up at the source asset's precision guarantees the conversion
	// covers the target rather than falling a fraction short.
	grossSource := domain.NewMoney(
		target.Amount.DivRound(rate.Value, 18),
		wallet.AssetCode,
	).RoundUp()

	fees := make([]domain.FeeLine, 0, 2)

	if s.spread > 0 {
		// The description carries no percentage: the rate travels separately as
		// rate_bps, and the client renders it. Embedding it here too made the
		// app print "Conversion spread (0.75%) (0.75%)".
		fees = append(fees, domain.NewProportionalFeeLine(
			domain.FeeKindSpread,
			grossSource,
			s.spread,
			"Conversion spread",
		))
	}

	// An on-chain withdrawal carries a network fee; a card payment does not.
	if req.Kind == domain.QuoteKindWithdrawal && s.networkFeeUSD.IsPositive() {
		networkFee, err := s.networkFeeIn(ctx, wallet.AssetCode)
		if err == nil && networkFee.IsPositive() {
			fees = append(fees, domain.NewFeeLine(
				domain.FeeKindNetwork, networkFee, "Network fee"))
		}
	}

	feeTotal, err := domain.SumFeeLines(fees, wallet.AssetCode)
	if err != nil {
		return nil, err
	}

	totalSource, err := grossSource.Add(feeTotal)
	if err != nil {
		return nil, err
	}

	available := wallet.Available()
	sufficient, err := wallet.CanCover(totalSource)
	if err != nil {
		return nil, err
	}

	return &Route{
		WalletID:     wallet.ID,
		SourceAsset:  wallet.AssetCode,
		SourceAmount: totalSource,
		TargetAmount: target,
		Rate:         rate,
		Fees:         fees,
		FeeTotal:     feeTotal,
		Sufficient:   sufficient,
		Available:    available,
	}, nil
}

// networkFeeIn converts the configured flat USD network fee into an asset.
func (s *RoutingService) networkFeeIn(ctx context.Context, asset domain.AssetCode) (domain.Money, error) {
	if asset == domain.AssetUSD {
		return domain.NewMoney(s.networkFeeUSD, asset).RoundUp(), nil
	}

	rate, err := s.prices.Rate(ctx, domain.AssetUSD, asset)
	if err != nil {
		return domain.Money{}, err
	}

	converted, err := rate.Convert(domain.NewMoney(s.networkFeeUSD, domain.AssetUSD))
	if err != nil {
		return domain.Money{}, err
	}

	return converted.RoundUp(), nil
}

// costInTarget expresses a route's total cost in the target currency, so routes
// funded from different assets can be compared on equal terms.
func (s *RoutingService) costInTarget(route Route) decimal.Decimal {
	if !route.Rate.Value.IsPositive() {
		// An unusable rate sorts last.
		return decimal.NewFromInt(1).Shift(30)
	}
	return route.SourceAmount.Amount.Mul(route.Rate.Value)
}

// GetPreview prices a payment without storing a quote.
//
// Used by the amount screen, where the figure updates as the user types. Not
// persisting these keeps the quotes table from filling with offers nobody acted
// on, and a preview is explicitly not executable: paying requires a real quote.
func (s *RoutingService) GetPreview(ctx context.Context, req QuoteRequest) ([]Route, error) {
	if !req.TargetAmount.IsPositive() {
		return nil, domain.ErrValidation.WithMessage("The amount must be greater than zero.")
	}

	routes, err := s.buildRoutes(ctx, req)
	if err != nil {
		return nil, err
	}

	sort.SliceStable(routes, func(i, j int) bool {
		if routes[i].Sufficient != routes[j].Sufficient {
			return routes[i].Sufficient
		}
		return s.costInTarget(routes[i]).LessThan(s.costInTarget(routes[j]))
	})

	return routes, nil
}

// breakdownJSON renders a route's fee lines for storage on the quote, so the
// breakdown the user approved can be reproduced exactly later.
func breakdownJSON(route Route) domain.JSONMap {
	lines := make([]any, 0, len(route.Fees))

	for _, fee := range route.Fees {
		line := map[string]any{
			"kind":        string(fee.Kind),
			"amount":      fee.Amount.StringFixed(),
			"asset":       string(fee.Amount.Asset),
			"description": fee.Description,
		}
		if fee.RateBPS != nil {
			line["rate_bps"] = *fee.RateBPS
		}
		lines = append(lines, line)
	}

	return domain.JSONMap{
		"wallet_id":     route.WalletID.String(),
		"source_asset":  string(route.SourceAsset),
		"source_amount": route.SourceAmount.StringFixed(),
		"target_asset":  string(route.TargetAmount.Asset),
		"target_amount": route.TargetAmount.StringFixed(),
		"rate":          route.Rate.Value.String(),
		"fee_total":     route.FeeTotal.StringFixed(),
		"fees":          lines,
	}
}
