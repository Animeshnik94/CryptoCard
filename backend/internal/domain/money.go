package domain

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

// AssetCode identifies a currency or token: USDC, USDT, EUR, USD, GBP.
type AssetCode string

// Supported asset codes. These mirror the rows seeded by migration 000003.
const (
	AssetUSDC AssetCode = "USDC"
	AssetUSDT AssetCode = "USDT"
	AssetEUR  AssetCode = "EUR"
	AssetUSD  AssetCode = "USD"
	AssetGBP  AssetCode = "GBP"
)

// AssetKind separates on-chain tokens from fiat currencies.
type AssetKind string

const (
	AssetKindCrypto AssetKind = "crypto"
	AssetKindFiat   AssetKind = "fiat"
)

// assetMetadata records the fixed properties of every supported asset.
var assetMetadata = map[AssetCode]struct {
	Kind     AssetKind
	Decimals int32
	Name     string
}{
	AssetUSDC: {AssetKindCrypto, 6, "USD Coin"},
	AssetUSDT: {AssetKindCrypto, 6, "Tether USD"},
	AssetEUR:  {AssetKindFiat, 2, "Euro"},
	AssetUSD:  {AssetKindFiat, 2, "US Dollar"},
	AssetGBP:  {AssetKindFiat, 2, "Pound Sterling"},
}

// ParseAssetCode normalises and validates an asset code from user input.
func ParseAssetCode(raw string) (AssetCode, error) {
	code := AssetCode(strings.ToUpper(strings.TrimSpace(raw)))
	if _, ok := assetMetadata[code]; !ok {
		return "", ErrAssetNotSupported.WithMessage("Asset %q is not supported.", raw)
	}
	return code, nil
}

// IsValid reports whether the code names a supported asset.
func (a AssetCode) IsValid() bool {
	_, ok := assetMetadata[a]
	return ok
}

// Kind returns whether the asset is crypto or fiat.
func (a AssetCode) Kind() AssetKind { return assetMetadata[a].Kind }

// IsCrypto reports whether the asset is an on-chain token.
func (a AssetCode) IsCrypto() bool { return a.Kind() == AssetKindCrypto }

// IsFiat reports whether the asset is a fiat currency.
func (a AssetCode) IsFiat() bool { return a.Kind() == AssetKindFiat }

// Decimals returns the asset's display precision: 6 for USDC/USDT, 2 for fiat.
func (a AssetCode) Decimals() int32 { return assetMetadata[a].Decimals }

// DisplayName returns the human-readable asset name.
func (a AssetCode) DisplayName() string { return assetMetadata[a].Name }

// String implements fmt.Stringer.
func (a AssetCode) String() string { return string(a) }

// SupportedAssets lists every asset the platform accepts, for the /assets
// endpoint and for validation.
func SupportedAssets() []AssetCode {
	return []AssetCode{AssetUSDC, AssetUSDT, AssetEUR, AssetUSD, AssetGBP}
}

// ---------------------------------------------------------------------------
// Money
// ---------------------------------------------------------------------------

// Money is an exact amount denominated in one asset.
//
// The amount is a decimal, never a float: in binary floating point
// 0.1 + 0.2 != 0.3, and a payment system cannot afford that. Arithmetic
// between different assets is refused rather than silently coerced, because
// adding USDC to EUR without an explicit rate is always a bug.
type Money struct {
	Amount decimal.Decimal
	Asset  AssetCode
}

// NewMoney builds a Money value.
func NewMoney(amount decimal.Decimal, asset AssetCode) Money {
	return Money{Amount: amount, Asset: asset}
}

// ZeroMoney returns a zero amount in the given asset.
func ZeroMoney(asset AssetCode) Money {
	return Money{Amount: decimal.Zero, Asset: asset}
}

// ParseMoney builds a Money value from a decimal string, as sent by clients.
//
// Amounts cross the API as strings precisely so that a JSON number never gets
// through a float64 on the way in.
func ParseMoney(amount string, asset AssetCode) (Money, error) {
	if !asset.IsValid() {
		return Money{}, ErrAssetNotSupported.WithMessage("Asset %q is not supported.", asset)
	}
	value, err := decimal.NewFromString(strings.TrimSpace(amount))
	if err != nil {
		return Money{}, ErrValidation.
			WithMessage("%q is not a valid amount.", amount).
			WithCause(err)
	}
	return Money{Amount: value, Asset: asset}, nil
}

// IsZero reports whether the amount is exactly zero.
func (m Money) IsZero() bool { return m.Amount.IsZero() }

// IsPositive reports whether the amount is greater than zero.
func (m Money) IsPositive() bool { return m.Amount.IsPositive() }

// IsNegative reports whether the amount is less than zero.
func (m Money) IsNegative() bool { return m.Amount.IsNegative() }

// Add returns m + other, refusing to mix assets.
func (m Money) Add(other Money) (Money, error) {
	if err := m.assertSameAsset(other, "add"); err != nil {
		return Money{}, err
	}
	return Money{Amount: m.Amount.Add(other.Amount), Asset: m.Asset}, nil
}

// Sub returns m - other, refusing to mix assets.
func (m Money) Sub(other Money) (Money, error) {
	if err := m.assertSameAsset(other, "subtract"); err != nil {
		return Money{}, err
	}
	return Money{Amount: m.Amount.Sub(other.Amount), Asset: m.Asset}, nil
}

// Mul scales the amount by a factor, keeping the asset.
func (m Money) Mul(factor decimal.Decimal) Money {
	return Money{Amount: m.Amount.Mul(factor), Asset: m.Asset}
}

// Neg returns the amount with the opposite sign.
func (m Money) Neg() Money {
	return Money{Amount: m.Amount.Neg(), Asset: m.Asset}
}

// Abs returns the absolute amount.
func (m Money) Abs() Money {
	return Money{Amount: m.Amount.Abs(), Asset: m.Asset}
}

// GreaterThan compares two amounts of the same asset.
func (m Money) GreaterThan(other Money) (bool, error) {
	if err := m.assertSameAsset(other, "compare"); err != nil {
		return false, err
	}
	return m.Amount.GreaterThan(other.Amount), nil
}

// GreaterThanOrEqual compares two amounts of the same asset.
func (m Money) GreaterThanOrEqual(other Money) (bool, error) {
	if err := m.assertSameAsset(other, "compare"); err != nil {
		return false, err
	}
	return m.Amount.GreaterThanOrEqual(other.Amount), nil
}

// LessThan compares two amounts of the same asset.
func (m Money) LessThan(other Money) (bool, error) {
	if err := m.assertSameAsset(other, "compare"); err != nil {
		return false, err
	}
	return m.Amount.LessThan(other.Amount), nil
}

// Equal reports whether both the asset and the amount match.
func (m Money) Equal(other Money) bool {
	return m.Asset == other.Asset && m.Amount.Equal(other.Amount)
}

// Round returns the amount rounded to the asset's own precision, half away
// from zero.
//
// Rounding is applied only at the boundaries of a calculation — when charging
// a card or displaying a figure — never between intermediate steps, where it
// would accumulate error.
func (m Money) Round() Money {
	return Money{Amount: m.Amount.Round(m.Asset.Decimals()), Asset: m.Asset}
}

// RoundUp rounds away from zero at the asset's precision. Used for fees, so
// that a sub-cent remainder is never absorbed as a loss.
func (m Money) RoundUp() Money {
	return Money{Amount: m.Amount.RoundUp(m.Asset.Decimals()), Asset: m.Asset}
}

// RoundDown rounds towards zero at the asset's precision. Used for amounts
// credited to a user, so a rounding artefact can never mint value.
func (m Money) RoundDown() Money {
	return Money{Amount: m.Amount.RoundDown(m.Asset.Decimals()), Asset: m.Asset}
}

// String renders the amount at the asset's precision with its code, e.g.
// "105.420000 USDC".
func (m Money) String() string {
	return fmt.Sprintf("%s %s", m.Amount.StringFixed(m.Asset.Decimals()), m.Asset)
}

// StringFixed renders just the number at the asset's precision.
func (m Money) StringFixed() string {
	return m.Amount.StringFixed(m.Asset.Decimals())
}

// assertSameAsset refuses arithmetic across different assets.
func (m Money) assertSameAsset(other Money, op string) error {
	if m.Asset != other.Asset {
		return ErrInternal.WithMessage(
			"cannot %s %s and %s: assets differ", op, m.Asset, other.Asset)
	}
	return nil
}

// MarshalJSON renders Money as an object with a string amount, so a JavaScript
// or Dart client cannot lose precision by parsing it into a float.
func (m Money) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Amount   string `json:"amount"`
		Asset    string `json:"asset"`
		Decimals int32  `json:"decimals"`
	}{
		Amount:   m.Amount.StringFixed(m.Asset.Decimals()),
		Asset:    string(m.Asset),
		Decimals: m.Asset.Decimals(),
	})
}

// UnmarshalJSON parses the object form produced by MarshalJSON.
func (m *Money) UnmarshalJSON(data []byte) error {
	var raw struct {
		Amount string `json:"amount"`
		Asset  string `json:"asset"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("domain: unmarshal money: %w", err)
	}

	asset, err := ParseAssetCode(raw.Asset)
	if err != nil {
		return err
	}
	parsed, err := ParseMoney(raw.Amount, asset)
	if err != nil {
		return err
	}

	*m = parsed
	return nil
}

// ---------------------------------------------------------------------------
// Rate
// ---------------------------------------------------------------------------

// Rate converts one unit of Base into Value units of Quote.
type Rate struct {
	Base  AssetCode
	Quote AssetCode
	Value decimal.Decimal
}

// NewRate builds a conversion rate.
func NewRate(base, quote AssetCode, value decimal.Decimal) Rate {
	return Rate{Base: base, Quote: quote, Value: value}
}

// Convert applies the rate to an amount, returning the equivalent in the quote
// asset. It refuses an amount that is not denominated in the base asset.
func (r Rate) Convert(amount Money) (Money, error) {
	if amount.Asset != r.Base {
		return Money{}, ErrInternal.WithMessage(
			"cannot convert %s with a %s/%s rate", amount.Asset, r.Base, r.Quote)
	}
	if !r.Value.IsPositive() {
		return Money{}, ErrRateStale.WithMessage("The %s/%s rate is not usable.", r.Base, r.Quote)
	}
	return Money{Amount: amount.Amount.Mul(r.Value), Asset: r.Quote}, nil
}

// Invert returns the reciprocal rate, converting in the opposite direction.
func (r Rate) Invert() (Rate, error) {
	if !r.Value.IsPositive() {
		return Rate{}, ErrRateStale.WithMessage("The %s/%s rate is not usable.", r.Base, r.Quote)
	}
	// 18 decimal places matches the NUMERIC(38,18) column, so a round trip
	// through the database cannot change the value.
	return Rate{
		Base:  r.Quote,
		Quote: r.Base,
		Value: decimal.NewFromInt(1).DivRound(r.Value, 18),
	}, nil
}

// String renders the rate as "1 USDC = 0.920000 EUR".
func (r Rate) String() string {
	return fmt.Sprintf("1 %s = %s %s", r.Base, r.Value.StringFixed(r.Quote.Decimals()), r.Quote)
}

// ---------------------------------------------------------------------------
// BasisPoints
// ---------------------------------------------------------------------------

// BasisPoints expresses a proportional fee. 100 bps = 1.00%.
//
// Integer basis points avoid the rounding drift that creeps in when a
// percentage is stored as a float.
type BasisPoints int

// Apply returns the fee charged on amount at this rate, rounded up at the
// asset's precision so the platform never absorbs a sub-unit remainder.
func (b BasisPoints) Apply(amount Money) Money {
	factor := decimal.NewFromInt(int64(b)).Div(decimal.NewFromInt(10000))
	return amount.Mul(factor).RoundUp()
}

// Percent renders the rate as a percentage for display, e.g. "0.75".
func (b BasisPoints) Percent() string {
	return decimal.NewFromInt(int64(b)).Div(decimal.NewFromInt(100)).StringFixed(2)
}

// ---------------------------------------------------------------------------
// Decimal database interop
// ---------------------------------------------------------------------------

// Decimal wraps decimal.Decimal with driver.Valuer and sql.Scanner so it maps
// cleanly onto a NUMERIC(38,18) column through GORM.
type Decimal struct {
	decimal.Decimal
}

// NewDecimal wraps a decimal value.
func NewDecimal(d decimal.Decimal) Decimal { return Decimal{Decimal: d} }

// Value implements driver.Valuer, sending the exact decimal string to Postgres.
func (d Decimal) Value() (driver.Value, error) {
	return d.Decimal.String(), nil
}

// Scan implements sql.Scanner for the NUMERIC column types Postgres returns.
func (d *Decimal) Scan(value any) error {
	if value == nil {
		d.Decimal = decimal.Zero
		return nil
	}

	switch v := value.(type) {
	case string:
		parsed, err := decimal.NewFromString(v)
		if err != nil {
			return fmt.Errorf("domain: scan decimal from string %q: %w", v, err)
		}
		d.Decimal = parsed
	case []byte:
		parsed, err := decimal.NewFromString(string(v))
		if err != nil {
			return fmt.Errorf("domain: scan decimal from bytes %q: %w", v, err)
		}
		d.Decimal = parsed
	case int64:
		d.Decimal = decimal.NewFromInt(v)
	case float64:
		// Reached only if a driver hands back a float for a NUMERIC column.
		// Going through the string form keeps the printed value intact rather
		// than inheriting the binary representation error.
		d.Decimal = decimal.NewFromFloat(v)
	default:
		return fmt.Errorf("domain: cannot scan %T into Decimal", value)
	}

	return nil
}
