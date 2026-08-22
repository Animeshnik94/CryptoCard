package domain

import (
	"encoding/json"
	"testing"

	"github.com/shopspring/decimal"
)

// mustDecimal parses a decimal literal in a test, failing loudly on typos.
func mustDecimal(t *testing.T, value string) decimal.Decimal {
	t.Helper()
	d, err := decimal.NewFromString(value)
	if err != nil {
		t.Fatalf("bad decimal literal %q: %v", value, err)
	}
	return d
}

// TestMoneyAdditionIsExact is the reason the whole codebase avoids float64:
// in binary floating point 0.1 + 0.2 == 0.30000000000000004.
func TestMoneyAdditionIsExact(t *testing.T) {
	a := NewMoney(mustDecimal(t, "0.1"), AssetUSDC)
	b := NewMoney(mustDecimal(t, "0.2"), AssetUSDC)

	sum, err := a.Add(b)
	if err != nil {
		t.Fatalf("Add returned an error: %v", err)
	}

	want := mustDecimal(t, "0.3")
	if !sum.Amount.Equal(want) {
		t.Errorf("0.1 + 0.2 = %s, want exactly %s", sum.Amount, want)
	}

	// The same sum through float64, to document what is being avoided.
	if 0.1+0.2 == 0.3 {
		t.Log("note: float64 happened to agree here, but it is not guaranteed")
	}
}

// TestMoneyRepeatedAdditionDoesNotDrift adds a third of a cent 300 times and
// insists the result is exact. Accumulated drift is how ledgers go wrong.
func TestMoneyRepeatedAdditionDoesNotDrift(t *testing.T) {
	total := ZeroMoney(AssetUSDC)
	increment := NewMoney(mustDecimal(t, "0.000001"), AssetUSDC)

	for i := 0; i < 1_000_000; i++ {
		var err error
		total, err = total.Add(increment)
		if err != nil {
			t.Fatalf("Add failed on iteration %d: %v", i, err)
		}
	}

	want := mustDecimal(t, "1")
	if !total.Amount.Equal(want) {
		t.Errorf("one million increments of 0.000001 = %s, want %s", total.Amount, want)
	}
}

// TestMoneyRefusesMixedAssets guards the invariant that USDC and EUR can never
// be combined without an explicit rate.
func TestMoneyRefusesMixedAssets(t *testing.T) {
	usdc := NewMoney(mustDecimal(t, "100"), AssetUSDC)
	eur := NewMoney(mustDecimal(t, "100"), AssetEUR)

	if _, err := usdc.Add(eur); err == nil {
		t.Error("Add across assets succeeded, want an error")
	}
	if _, err := usdc.Sub(eur); err == nil {
		t.Error("Sub across assets succeeded, want an error")
	}
	if _, err := usdc.GreaterThan(eur); err == nil {
		t.Error("GreaterThan across assets succeeded, want an error")
	}
	if usdc.Equal(eur) {
		t.Error("100 USDC reported equal to 100 EUR")
	}
}

// TestMoneyRoundingDirection checks the asymmetry that protects the platform
// from sub-unit leakage: fees round up, credits round down.
func TestMoneyRoundingDirection(t *testing.T) {
	tests := []struct {
		name  string
		asset AssetCode
		value string
		up    string
		down  string
		half  string
	}{
		{"eur two decimals", AssetEUR, "10.005", "10.01", "10.00", "10.01"},
		{"eur below half", AssetEUR, "10.004", "10.01", "10.00", "10.00"},
		{"usdc six decimals", AssetUSDC, "1.0000005", "1.000001", "1.000000", "1.000001"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			money := NewMoney(mustDecimal(t, tc.value), tc.asset)

			if got := money.RoundUp().StringFixed(); got != tc.up {
				t.Errorf("RoundUp(%s) = %s, want %s", tc.value, got, tc.up)
			}
			if got := money.RoundDown().StringFixed(); got != tc.down {
				t.Errorf("RoundDown(%s) = %s, want %s", tc.value, got, tc.down)
			}
			if got := money.Round().StringFixed(); got != tc.half {
				t.Errorf("Round(%s) = %s, want %s", tc.value, got, tc.half)
			}
		})
	}
}

// TestParseMoneyRejectsGarbage confirms that malformed client input becomes a
// validation error rather than a silent zero.
func TestParseMoneyRejectsGarbage(t *testing.T) {
	for _, input := range []string{"", "abc", "1.2.3", "1,5", "0x10", "NaN"} {
		if _, err := ParseMoney(input, AssetUSDC); err == nil {
			t.Errorf("ParseMoney(%q) succeeded, want an error", input)
		}
	}

	money, err := ParseMoney("  105.42  ", AssetUSDC)
	if err != nil {
		t.Fatalf("ParseMoney with surrounding spaces failed: %v", err)
	}
	if got := money.StringFixed(); got != "105.420000" {
		t.Errorf("parsed amount = %s, want 105.420000", got)
	}
}

// TestMoneyJSONRoundTrip checks that an amount survives serialisation as a
// string, which is what keeps a Dart or JavaScript client from parsing it into
// a lossy double.
func TestMoneyJSONRoundTrip(t *testing.T) {
	original := NewMoney(mustDecimal(t, "12345678.123456"), AssetUSDC)

	encoded, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(encoded, &payload); err != nil {
		t.Fatalf("Unmarshal into map failed: %v", err)
	}
	if _, isString := payload["amount"].(string); !isString {
		t.Errorf("amount was encoded as %T, want string", payload["amount"])
	}

	var decoded Money
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("Unmarshal into Money failed: %v", err)
	}
	if !decoded.Equal(original) {
		t.Errorf("round trip produced %s, want %s", decoded, original)
	}
}

// TestRateConversion checks conversion and its inverse.
func TestRateConversion(t *testing.T) {
	rate := NewRate(AssetUSDC, AssetEUR, mustDecimal(t, "0.92"))

	converted, err := rate.Convert(NewMoney(mustDecimal(t, "100"), AssetUSDC))
	if err != nil {
		t.Fatalf("Convert failed: %v", err)
	}
	if got := converted.StringFixed(); got != "92.00" {
		t.Errorf("100 USDC at 0.92 = %s, want 92.00", got)
	}
	if converted.Asset != AssetEUR {
		t.Errorf("converted asset = %s, want EUR", converted.Asset)
	}

	// Converting an amount denominated in the wrong asset must fail.
	if _, err := rate.Convert(NewMoney(mustDecimal(t, "100"), AssetEUR)); err == nil {
		t.Error("converting EUR with a USDC/EUR rate succeeded, want an error")
	}

	inverse, err := rate.Invert()
	if err != nil {
		t.Fatalf("Invert failed: %v", err)
	}
	if inverse.Base != AssetEUR || inverse.Quote != AssetUSDC {
		t.Errorf("inverted rate is %s/%s, want EUR/USDC", inverse.Base, inverse.Quote)
	}

	// Round-tripping through both rates must land within one minor unit.
	back, err := inverse.Convert(converted)
	if err != nil {
		t.Fatalf("inverse Convert failed: %v", err)
	}
	diff := back.Amount.Sub(mustDecimal(t, "100")).Abs()
	if diff.GreaterThan(mustDecimal(t, "0.000001")) {
		t.Errorf("round trip drifted by %s, want at most 0.000001", diff)
	}
}

// TestRateRejectsZero stops a missing rate from being treated as free money.
func TestRateRejectsZero(t *testing.T) {
	rate := NewRate(AssetUSDC, AssetEUR, decimal.Zero)

	if _, err := rate.Convert(NewMoney(mustDecimal(t, "100"), AssetUSDC)); err == nil {
		t.Error("converting at a zero rate succeeded, want an error")
	}
	if _, err := rate.Invert(); err == nil {
		t.Error("inverting a zero rate succeeded, want an error")
	}
}

// TestBasisPoints checks proportional fee arithmetic.
func TestBasisPoints(t *testing.T) {
	amount := NewMoney(mustDecimal(t, "1000"), AssetEUR)

	// 75 bps = 0.75% of 1000 = 7.50
	fee := BasisPoints(75).Apply(amount)
	if got := fee.StringFixed(); got != "7.50" {
		t.Errorf("75bps of 1000 EUR = %s, want 7.50", got)
	}
	if got := BasisPoints(75).Percent(); got != "0.75" {
		t.Errorf("75bps as percent = %s, want 0.75", got)
	}

	// A sub-cent fee must round up, never down to zero.
	tiny := BasisPoints(1).Apply(NewMoney(mustDecimal(t, "0.10"), AssetEUR))
	if got := tiny.StringFixed(); got != "0.01" {
		t.Errorf("1bps of 0.10 EUR = %s, want 0.01 (rounded up)", got)
	}
	if tiny.IsZero() {
		t.Error("a positive fee rounded to zero")
	}
}

// TestAssetMetadata checks precision and classification, which drive both
// rounding and which networks are offered.
func TestAssetMetadata(t *testing.T) {
	tests := []struct {
		asset    AssetCode
		decimals int32
		crypto   bool
	}{
		{AssetUSDC, 6, true},
		{AssetUSDT, 6, true},
		{AssetEUR, 2, false},
		{AssetUSD, 2, false},
		{AssetGBP, 2, false},
	}

	for _, tc := range tests {
		if got := tc.asset.Decimals(); got != tc.decimals {
			t.Errorf("%s decimals = %d, want %d", tc.asset, got, tc.decimals)
		}
		if got := tc.asset.IsCrypto(); got != tc.crypto {
			t.Errorf("%s IsCrypto = %v, want %v", tc.asset, got, tc.crypto)
		}
		if !tc.asset.IsValid() {
			t.Errorf("%s reported invalid", tc.asset)
		}
	}

	if _, err := ParseAssetCode("DOGE"); err == nil {
		t.Error("ParseAssetCode(DOGE) succeeded, want an error")
	}
	if code, err := ParseAssetCode(" usdc "); err != nil || code != AssetUSDC {
		t.Errorf("ParseAssetCode(' usdc ') = %q, %v; want USDC, nil", code, err)
	}
}

// TestDecimalDatabaseRoundTrip checks the driver.Valuer / sql.Scanner pair used
// for every NUMERIC(38,18) column.
func TestDecimalDatabaseRoundTrip(t *testing.T) {
	original := NewDecimal(mustDecimal(t, "123456789.123456789012345678"))

	value, err := original.Value()
	if err != nil {
		t.Fatalf("Value failed: %v", err)
	}

	var scanned Decimal
	if err := scanned.Scan(value); err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if !scanned.Decimal.Equal(original.Decimal) {
		t.Errorf("round trip produced %s, want %s", scanned.Decimal, original.Decimal)
	}

	// Postgres hands NUMERIC back as []byte through some drivers.
	var fromBytes Decimal
	if err := fromBytes.Scan([]byte("42.5")); err != nil {
		t.Fatalf("Scan from []byte failed: %v", err)
	}
	if !fromBytes.Decimal.Equal(mustDecimal(t, "42.5")) {
		t.Errorf("scan from bytes = %s, want 42.5", fromBytes.Decimal)
	}

	// A NULL column becomes zero, not an error.
	var fromNil Decimal
	if err := fromNil.Scan(nil); err != nil {
		t.Fatalf("Scan(nil) failed: %v", err)
	}
	if !fromNil.Decimal.IsZero() {
		t.Errorf("scan from nil = %s, want 0", fromNil.Decimal)
	}
}
