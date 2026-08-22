package mock

import (
	"context"
	"crypto/rand"
	"math/big"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"github.com/cryptocard/backend/internal/domain"
)

// PriceFeed is an in-process market data source.
//
// Rates drift slightly on every read rather than being frozen constants. That
// matters: a quote priced at a fixed rate would never expire in any meaningful
// sense, and the 30-second countdown in the payment preview would be theatre.
// With movement, the expiry rule is doing real work in development too.
type PriceFeed struct {
	mu sync.RWMutex
	// base holds the reference mid-market rate for each pair.
	base map[pair]decimal.Decimal
	// drift accumulates a small random walk on top of the reference rate.
	drift      map[pair]decimal.Decimal
	lastUpdate time.Time
}

// pair identifies a currency pair.
type pair struct {
	Base  domain.AssetCode
	Quote domain.AssetCode
}

// referenceRates are plausible mid-market rates. USDC and USDT are dollar
// stablecoins, so their USD rate sits at 1 with only a tiny deviation.
var referenceRates = map[pair]string{
	{domain.AssetUSDC, domain.AssetUSD}: "0.9998",
	{domain.AssetUSDC, domain.AssetEUR}: "0.9210",
	{domain.AssetUSDC, domain.AssetGBP}: "0.7890",
	{domain.AssetUSDT, domain.AssetUSD}: "0.9995",
	{domain.AssetUSDT, domain.AssetEUR}: "0.9207",
	{domain.AssetUSDT, domain.AssetGBP}: "0.7887",
	{domain.AssetEUR, domain.AssetUSD}:  "1.0858",
	{domain.AssetGBP, domain.AssetUSD}:  "1.2674",
	{domain.AssetEUR, domain.AssetGBP}:  "0.8567",
}

// NewPriceFeed builds a sandbox price feed seeded with the reference rates.
func NewPriceFeed() *PriceFeed {
	feed := &PriceFeed{
		base:       make(map[pair]decimal.Decimal, len(referenceRates)),
		drift:      make(map[pair]decimal.Decimal, len(referenceRates)),
		lastUpdate: time.Now().UTC(),
	}

	for key, value := range referenceRates {
		rate, err := decimal.NewFromString(value)
		if err != nil {
			// The table is a compile-time constant; a bad literal is a bug that
			// should surface immediately rather than at the first payment.
			panic("mock price feed: invalid reference rate " + value + ": " + err.Error())
		}
		feed.base[key] = rate
		feed.drift[key] = decimal.Zero
	}

	return feed
}

// Name identifies the provider.
func (f *PriceFeed) Name() string { return "mock" }

// Rate returns the current price of one unit of base in quote.
func (f *PriceFeed) Rate(_ context.Context, base, quote domain.AssetCode) (domain.Rate, error) {
	if base == quote {
		return domain.NewRate(base, quote, decimal.NewFromInt(1)), nil
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	return f.rateLocked(base, quote)
}

// Rates fetches several pairs at once.
func (f *PriceFeed) Rates(_ context.Context, base domain.AssetCode, quotes []domain.AssetCode) (map[domain.AssetCode]domain.Rate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make(map[domain.AssetCode]domain.Rate, len(quotes))

	for _, quote := range quotes {
		if base == quote {
			out[quote] = domain.NewRate(base, quote, decimal.NewFromInt(1))
			continue
		}

		rate, err := f.rateLocked(base, quote)
		if err != nil {
			// One unavailable pair must not fail the whole balance screen.
			continue
		}
		out[quote] = rate
	}

	return out, nil
}

// rateLocked resolves a pair directly, by inversion, or by triangulating
// through USD. The caller must hold the lock.
func (f *PriceFeed) rateLocked(base, quote domain.AssetCode) (domain.Rate, error) {
	f.advanceDriftLocked()

	if value, ok := f.currentLocked(pair{base, quote}); ok {
		return domain.NewRate(base, quote, value), nil
	}

	// The inverse pair, if that is the direction the table stores.
	if value, ok := f.currentLocked(pair{quote, base}); ok && value.IsPositive() {
		return domain.NewRate(base, quote, decimal.NewFromInt(1).DivRound(value, 18)), nil
	}

	// Triangulate: base -> USD -> quote.
	baseUSD, baseOK := f.currentLocked(pair{base, domain.AssetUSD})
	quoteUSD, quoteOK := f.currentLocked(pair{quote, domain.AssetUSD})
	if baseOK && quoteOK && quoteUSD.IsPositive() {
		return domain.NewRate(base, quote, baseUSD.DivRound(quoteUSD, 18)), nil
	}

	return domain.Rate{}, domain.ErrRateStale.WithMessage(
		"No %s/%s rate is available.", base, quote)
}

// currentLocked returns the reference rate plus accumulated drift.
func (f *PriceFeed) currentLocked(key pair) (decimal.Decimal, bool) {
	reference, ok := f.base[key]
	if !ok {
		return decimal.Zero, false
	}

	current := reference.Add(f.drift[key])
	if !current.IsPositive() {
		// Drift can never push a rate to zero or below.
		return reference, true
	}

	return current, true
}

// advanceDriftLocked applies a small random walk, at most once per second.
//
// The step is bounded at five basis points, which is realistic intraday
// movement for a stablecoin pair and enough that two quotes taken a minute
// apart genuinely differ.
func (f *PriceFeed) advanceDriftLocked() {
	now := time.Now().UTC()
	if now.Sub(f.lastUpdate) < time.Second {
		return
	}
	f.lastUpdate = now

	for key, reference := range f.base {
		step, err := randomSignedFraction(5) // up to 5 bps
		if err != nil {
			continue
		}

		newDrift := f.drift[key].Add(reference.Mul(step))

		// Keep the walk anchored: drift never exceeds 2% of the reference, so
		// the sandbox cannot wander into nonsense over a long-running session.
		limit := reference.Mul(decimal.NewFromFloat(0.02))
		if newDrift.GreaterThan(limit) {
			newDrift = limit
		}
		if newDrift.LessThan(limit.Neg()) {
			newDrift = limit.Neg()
		}

		f.drift[key] = newDrift
	}
}

// randomSignedFraction returns a random value in [-maxBPS, +maxBPS], expressed
// as a fraction of one.
func randomSignedFraction(maxBPS int64) (decimal.Decimal, error) {
	span := maxBPS*2 + 1

	value, err := rand.Int(rand.Reader, big.NewInt(span))
	if err != nil {
		return decimal.Zero, err
	}

	bps := value.Int64() - maxBPS
	return decimal.NewFromInt(bps).Div(decimal.NewFromInt(10000)), nil
}
