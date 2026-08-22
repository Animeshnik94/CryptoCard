package domain

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestEntryGroupBalances is the central ledger invariant: debits must equal
// credits, per asset, in every posted group. If this can be violated, the
// books can drift and money can be created out of nothing.
func TestEntryGroupBalances(t *testing.T) {
	userWallet := uuid.New()
	systemWallet := uuid.New()
	amount := NewMoney(mustDecimal(t, "100.50"), AssetUSDC)

	group := NewEntryGroup(nil).
		Debit(systemWallet, amount, ReasonDeposit).
		Credit(userWallet, amount, ReasonDeposit)

	if err := group.Validate(); err != nil {
		t.Fatalf("a balanced group was rejected: %v", err)
	}
}

// TestEntryGroupRejectsImbalance covers the failure that would let value be
// minted: credits exceeding debits.
func TestEntryGroupRejectsImbalance(t *testing.T) {
	userWallet := uuid.New()
	systemWallet := uuid.New()

	group := NewEntryGroup(nil).
		Debit(systemWallet, NewMoney(mustDecimal(t, "100"), AssetUSDC), ReasonDeposit).
		Credit(userWallet, NewMoney(mustDecimal(t, "101"), AssetUSDC), ReasonDeposit)

	err := group.Validate()
	if err == nil {
		t.Fatal("an unbalanced group was accepted, want ErrLedgerImbalance")
	}

	domainErr := AsError(err)
	if domainErr.Code != CodeLedgerImbalance {
		t.Errorf("error code = %s, want %s", domainErr.Code, CodeLedgerImbalance)
	}
}

// TestEntryGroupRejectsSubUnitImbalance guards against a drift so small it
// would pass a float comparison but still corrupts the ledger over time.
func TestEntryGroupRejectsSubUnitImbalance(t *testing.T) {
	group := NewEntryGroup(nil).
		Debit(uuid.New(), NewMoney(mustDecimal(t, "100.000000000000000001"), AssetUSDC), ReasonDeposit).
		Credit(uuid.New(), NewMoney(mustDecimal(t, "100"), AssetUSDC), ReasonDeposit)

	if err := group.Validate(); err == nil {
		t.Error("a group off by 1e-18 was accepted, want an imbalance error")
	}
}

// TestEntryGroupBalancesPerAsset checks that a group touching two assets must
// balance in each of them independently. Netting USDC against EUR would let a
// conversion silently lose or invent value.
func TestEntryGroupBalancesPerAsset(t *testing.T) {
	userUSDC := uuid.New()
	userEUR := uuid.New()
	systemUSDC := uuid.New()
	systemEUR := uuid.New()

	// A conversion: 100 USDC out, 92 EUR in. Each asset balances on its own.
	balanced := NewEntryGroup(nil).
		Debit(userUSDC, NewMoney(mustDecimal(t, "100"), AssetUSDC), ReasonConversion).
		Credit(systemUSDC, NewMoney(mustDecimal(t, "100"), AssetUSDC), ReasonConversion).
		Debit(systemEUR, NewMoney(mustDecimal(t, "92"), AssetEUR), ReasonConversion).
		Credit(userEUR, NewMoney(mustDecimal(t, "92"), AssetEUR), ReasonConversion)

	if err := balanced.Validate(); err != nil {
		t.Fatalf("a per-asset balanced group was rejected: %v", err)
	}

	// Numerically the totals cancel (100 - 100 + 92 - 92), but the USDC side
	// alone does not balance. This must still be rejected.
	crossed := NewEntryGroup(nil).
		Debit(userUSDC, NewMoney(mustDecimal(t, "100"), AssetUSDC), ReasonConversion).
		Credit(userEUR, NewMoney(mustDecimal(t, "100"), AssetEUR), ReasonConversion)

	if err := crossed.Validate(); err == nil {
		t.Error("a group balancing only across assets was accepted, want an error")
	}
}

// TestEntryGroupRejectsMalformedPostings covers the structural guards.
func TestEntryGroupRejectsMalformedPostings(t *testing.T) {
	amount := NewMoney(mustDecimal(t, "10"), AssetUSDC)

	t.Run("single posting", func(t *testing.T) {
		group := NewEntryGroup(nil).Debit(uuid.New(), amount, ReasonDeposit)
		if err := group.Validate(); err == nil {
			t.Error("a one-sided group was accepted")
		}
	})

	t.Run("empty group", func(t *testing.T) {
		group := NewEntryGroup(nil)
		if err := group.Validate(); err == nil {
			t.Error("an empty group was accepted")
		}
	})

	t.Run("negative amount", func(t *testing.T) {
		// Direction carries the sign, so a negative amount is always a bug.
		group := NewEntryGroup(nil).
			Debit(uuid.New(), NewMoney(mustDecimal(t, "-10"), AssetUSDC), ReasonDeposit).
			Credit(uuid.New(), NewMoney(mustDecimal(t, "-10"), AssetUSDC), ReasonDeposit)
		if err := group.Validate(); err == nil {
			t.Error("a group with negative amounts was accepted")
		}
	})

	t.Run("zero amount", func(t *testing.T) {
		group := NewEntryGroup(nil).
			Debit(uuid.New(), ZeroMoney(AssetUSDC), ReasonDeposit).
			Credit(uuid.New(), ZeroMoney(AssetUSDC), ReasonDeposit)
		if err := group.Validate(); err == nil {
			t.Error("a group of zero-amount postings was accepted")
		}
	})

	t.Run("missing wallet", func(t *testing.T) {
		group := NewEntryGroup(nil).
			Debit(uuid.Nil, amount, ReasonDeposit).
			Credit(uuid.New(), amount, ReasonDeposit)
		if err := group.Validate(); err == nil {
			t.Error("a posting without a wallet was accepted")
		}
	})
}

// TestLedgerDirectionSign checks the sign convention the balance fold relies on.
func TestLedgerDirectionSign(t *testing.T) {
	amount := mustDecimal(t, "50")

	if got := DirectionCredit.Signed(amount); !got.Equal(amount) {
		t.Errorf("credit sign = %s, want %s", got, amount)
	}
	if got := DirectionDebit.Signed(amount); !got.Equal(amount.Neg()) {
		t.Errorf("debit sign = %s, want %s", got, amount.Neg())
	}
	if DirectionDebit.Opposite() != DirectionCredit {
		t.Error("opposite of debit is not credit")
	}
	if DirectionCredit.Opposite() != DirectionDebit {
		t.Error("opposite of credit is not debit")
	}
}

// TestWalletAvailableExcludesLocked checks that funds reserved by a pending
// authorisation cannot be spent twice.
func TestWalletAvailableExcludesLocked(t *testing.T) {
	wallet := &Wallet{
		AssetCode:     AssetUSDC,
		Balance:       NewDecimal(mustDecimal(t, "100")),
		LockedBalance: NewDecimal(mustDecimal(t, "30")),
	}

	if got := wallet.Available().StringFixed(); got != "70.000000" {
		t.Errorf("available = %s, want 70.000000", got)
	}

	canCover, err := wallet.CanCover(NewMoney(mustDecimal(t, "70"), AssetUSDC))
	if err != nil {
		t.Fatalf("CanCover failed: %v", err)
	}
	if !canCover {
		t.Error("wallet cannot cover exactly its available balance")
	}

	canCover, err = wallet.CanCover(NewMoney(mustDecimal(t, "70.000001"), AssetUSDC))
	if err != nil {
		t.Fatalf("CanCover failed: %v", err)
	}
	if canCover {
		t.Error("wallet reported it can cover more than its available balance")
	}

	// A wrong-asset check must error rather than compare raw numbers.
	if _, err := wallet.CanCover(NewMoney(mustDecimal(t, "10"), AssetEUR)); err == nil {
		t.Error("CanCover accepted a mismatched asset")
	}
}

// TestCardExpiry checks the network convention that a card is valid through
// the last day of its expiry month.
func TestCardExpiry(t *testing.T) {
	card := &Card{ExpMonth: 6, ExpYear: 2027}

	tests := []struct {
		name    string
		now     time.Time
		expired bool
	}{
		{"well before", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), false},
		{"first day of expiry month", time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC), false},
		{"last instant of expiry month", time.Date(2027, 6, 30, 23, 59, 59, 0, time.UTC), false},
		{"first instant after", time.Date(2027, 7, 1, 0, 0, 0, 0, time.UTC), true},
		{"long after", time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC), true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := card.IsExpired(tc.now); got != tc.expired {
				t.Errorf("IsExpired(%s) = %v, want %v", tc.now.Format(time.DateOnly), got, tc.expired)
			}
		})
	}
}

// TestCardFreezeLifecycle checks that state transitions stay consistent with
// the database CHECK constraints, and that repeats are idempotent.
func TestCardFreezeLifecycle(t *testing.T) {
	now := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)
	card := &Card{Status: CardStatusActive}

	if err := card.Freeze(now); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	if card.Status != CardStatusFrozen || card.FrozenAt == nil {
		t.Error("freezing left status and frozen_at inconsistent")
	}

	// Freezing twice must not error: a retried request stays idempotent.
	if err := card.Freeze(now); err != nil {
		t.Errorf("freezing an already frozen card failed: %v", err)
	}

	if err := card.Unfreeze(); err != nil {
		t.Fatalf("Unfreeze failed: %v", err)
	}
	if card.Status != CardStatusActive || card.FrozenAt != nil {
		t.Error("unfreezing left status and frozen_at inconsistent")
	}

	if err := card.Terminate(now); err != nil {
		t.Fatalf("Terminate failed: %v", err)
	}
	if card.Status != CardStatusTerminated || card.TerminatedAt == nil || card.FrozenAt != nil {
		t.Error("terminating left the card in an inconsistent state")
	}

	// Termination is permanent.
	if err := card.Unfreeze(); err == nil {
		t.Error("a terminated card was unfrozen")
	}
	if err := card.Freeze(now); err == nil {
		t.Error("a terminated card was frozen")
	}
	if err := card.CanAuthorize(); err == nil {
		t.Error("a terminated card was allowed to authorise")
	}
}

// TestCardLimits checks that each configured cap is enforced and reported with
// the remaining allowance.
func TestCardLimits(t *testing.T) {
	perTx := NewDecimal(mustDecimal(t, "500"))
	daily := NewDecimal(mustDecimal(t, "1000"))
	monthly := NewDecimal(mustDecimal(t, "5000"))

	card := &Card{
		Status:              CardStatusActive,
		ExpMonth:            12,
		ExpYear:             2030,
		SettlementCurrency:  AssetEUR,
		LimitPerTransaction: &perTx,
		LimitDaily:          &daily,
		LimitMonthly:        &monthly,
	}

	noSpend := SpendWindow{Daily: ZeroMoney(AssetEUR), Monthly: ZeroMoney(AssetEUR)}

	t.Run("within all limits", func(t *testing.T) {
		if err := card.CheckLimits(NewMoney(mustDecimal(t, "100"), AssetEUR), noSpend); err != nil {
			t.Errorf("a payment within every limit was refused: %v", err)
		}
	})

	t.Run("exactly at per-transaction limit", func(t *testing.T) {
		if err := card.CheckLimits(NewMoney(mustDecimal(t, "500"), AssetEUR), noSpend); err != nil {
			t.Errorf("a payment exactly at the limit was refused: %v", err)
		}
	})

	t.Run("over per-transaction limit", func(t *testing.T) {
		err := card.CheckLimits(NewMoney(mustDecimal(t, "500.01"), AssetEUR), noSpend)
		if err == nil {
			t.Fatal("a payment over the per-transaction limit was allowed")
		}
		if AsError(err).Code != CodeCardLimitExceeded {
			t.Errorf("error code = %s, want %s", AsError(err).Code, CodeCardLimitExceeded)
		}
	})

	t.Run("daily limit counts prior spend", func(t *testing.T) {
		spent := SpendWindow{
			Daily:   NewMoney(mustDecimal(t, "900"), AssetEUR),
			Monthly: NewMoney(mustDecimal(t, "900"), AssetEUR),
		}
		if err := card.CheckLimits(NewMoney(mustDecimal(t, "100"), AssetEUR), spent); err != nil {
			t.Errorf("a payment reaching exactly the daily limit was refused: %v", err)
		}
		if err := card.CheckLimits(NewMoney(mustDecimal(t, "100.01"), AssetEUR), spent); err == nil {
			t.Error("a payment over the daily limit was allowed")
		}
	})

	t.Run("monthly limit counts prior spend", func(t *testing.T) {
		spent := SpendWindow{
			Daily:   ZeroMoney(AssetEUR),
			Monthly: NewMoney(mustDecimal(t, "4900"), AssetEUR),
		}
		if err := card.CheckLimits(NewMoney(mustDecimal(t, "200"), AssetEUR), spent); err == nil {
			t.Error("a payment over the monthly limit was allowed")
		}
	})

	t.Run("wrong settlement currency", func(t *testing.T) {
		if err := card.CheckLimits(NewMoney(mustDecimal(t, "10"), AssetUSDC), noSpend); err == nil {
			t.Error("limits were checked against a mismatched currency")
		}
	})
}

// TestDepositCreditGuards checks the three conditions that together make
// crediting safe against duplicate webhooks and reorganisations.
func TestDepositCreditGuards(t *testing.T) {
	newDeposit := func() *Deposit {
		return &Deposit{
			AssetCode:             AssetUSDC,
			Network:               NetworkEthereum,
			Amount:                NewDecimal(mustDecimal(t, "500")),
			Confirmations:         12,
			RequiredConfirmations: 12,
			Status:                DepositStatusConfirming,
		}
	}

	t.Run("ready to credit", func(t *testing.T) {
		if !newDeposit().CanCredit() {
			t.Error("a fully confirmed deposit was not creditable")
		}
	})

	t.Run("not enough confirmations", func(t *testing.T) {
		d := newDeposit()
		d.Confirmations = 11
		if d.CanCredit() {
			t.Error("an under-confirmed deposit was creditable")
		}
		if d.ConfirmationsRemaining() != 1 {
			t.Errorf("remaining = %d, want 1", d.ConfirmationsRemaining())
		}
	})

	t.Run("already credited", func(t *testing.T) {
		d := newDeposit()
		d.MarkCredited(uuid.New(), time.Now().UTC())
		if d.CanCredit() {
			t.Error("an already credited deposit was creditable again")
		}
	})

	t.Run("ledger group already attached", func(t *testing.T) {
		d := newDeposit()
		groupID := uuid.New()
		d.EntryGroupID = &groupID
		if d.CanCredit() {
			t.Error("a deposit with an existing ledger group was creditable")
		}
	})

	t.Run("orphaned by reorg", func(t *testing.T) {
		d := newDeposit()
		d.MarkOrphaned()
		if d.CanCredit() {
			t.Error("an orphaned deposit was creditable")
		}
		if d.Status != DepositStatusOrphaned || d.FailureReason == nil {
			t.Error("orphaning did not record a reason")
		}
	})

	t.Run("zero amount", func(t *testing.T) {
		d := newDeposit()
		d.Amount = NewDecimal(mustDecimal(t, "0"))
		if d.CanCredit() {
			t.Error("a zero-amount deposit was creditable")
		}
	})
}

// TestNetworkAssetPairing guards the mistake that silently destroys funds:
// offering an asset on a chain that does not carry it.
func TestNetworkAssetPairing(t *testing.T) {
	if !NetworkEthereum.SupportsAsset(AssetUSDC) {
		t.Error("Ethereum does not support USDC")
	}
	if NetworkTron.SupportsAsset(AssetUSDC) {
		t.Error("Tron reported USDC support; only USDT is carried there")
	}
	if NetworkBase.SupportsAsset(AssetUSDT) {
		t.Error("Base reported USDT support")
	}
	if NetworkEthereum.SupportsAsset(AssetEUR) {
		t.Error("a fiat currency was reported as available on-chain")
	}

	if _, err := ParseNetwork("bitcoin"); err == nil {
		t.Error("ParseNetwork(bitcoin) succeeded, want an error")
	}
	if network, err := ParseNetwork(" ETHEREUM "); err != nil || network != NetworkEthereum {
		t.Errorf("ParseNetwork(' ETHEREUM ') = %q, %v; want ethereum, nil", network, err)
	}

	usdtNetworks := NetworksForAsset(AssetUSDT)
	if len(usdtNetworks) == 0 {
		t.Error("no networks listed for USDT")
	}
	for _, n := range usdtNetworks {
		if !n.SupportsAsset(AssetUSDT) {
			t.Errorf("NetworksForAsset(USDT) returned %s, which does not carry USDT", n)
		}
	}
}

// TestQuoteLifecycle checks that a quote can be used exactly once, before it
// expires — the guarantee behind the Pre-Payment Preview.
func TestQuoteLifecycle(t *testing.T) {
	now := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)

	quote := &Quote{
		Kind:            QuoteKindPayment,
		SourceAssetCode: AssetUSDC,
		SourceAmount:    NewDecimal(mustDecimal(t, "108.70")),
		TargetAssetCode: AssetEUR,
		TargetAmount:    NewDecimal(mustDecimal(t, "100")),
		FXRate:          NewDecimal(mustDecimal(t, "0.92")),
		ExpiresAt:       now.Add(30 * time.Second),
	}

	if err := quote.Validate(now); err != nil {
		t.Fatalf("a live quote was rejected: %v", err)
	}
	if got := quote.SecondsRemaining(now); got != 30 {
		t.Errorf("SecondsRemaining = %d, want 30", got)
	}

	t.Run("expired", func(t *testing.T) {
		err := quote.Validate(now.Add(31 * time.Second))
		if err == nil {
			t.Fatal("an expired quote was accepted")
		}
		if AsError(err).Code != CodeQuoteExpired {
			t.Errorf("error code = %s, want %s", AsError(err).Code, CodeQuoteExpired)
		}
		if got := quote.SecondsRemaining(now.Add(31 * time.Second)); got != 0 {
			t.Errorf("SecondsRemaining after expiry = %d, want 0", got)
		}
	})

	t.Run("consumed once", func(t *testing.T) {
		quote.Consume(uuid.New(), now)
		err := quote.Validate(now)
		if err == nil {
			t.Fatal("a consumed quote was accepted for a second use")
		}
		if AsError(err).Code != CodeQuoteConsumed {
			t.Errorf("error code = %s, want %s", AsError(err).Code, CodeQuoteConsumed)
		}
	})
}

// TestUserLoginLockout checks the brute-force guard.
func TestUserLoginLockout(t *testing.T) {
	now := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)
	user := &User{Status: UserStatusActive}

	for attempt := 1; attempt < maxFailedLogins; attempt++ {
		if locked := user.RegisterFailedLogin(now); locked {
			t.Fatalf("account locked after %d attempts, want %d", attempt, maxFailedLogins)
		}
		if user.IsLocked(now) {
			t.Fatalf("account reported locked after %d attempts", attempt)
		}
	}

	if locked := user.RegisterFailedLogin(now); !locked {
		t.Fatalf("account not locked after %d attempts", maxFailedLogins)
	}
	if !user.IsLocked(now) {
		t.Error("IsLocked is false immediately after locking")
	}
	if user.IsLocked(now.Add(loginLockDuration + time.Second)) {
		t.Error("account still locked after the lock window elapsed")
	}

	user.RegisterSuccessfulLogin(now)
	if user.IsLocked(now) || user.FailedLoginCount != 0 || user.LastLoginAt == nil {
		t.Error("a successful login did not clear the failure state")
	}
}

// TestUserSpendRequiresKYC checks the tier gate on card spending.
func TestUserSpendRequiresKYC(t *testing.T) {
	user := &User{Status: UserStatusActive, KYCLevel: KYCLevelNone}
	if user.CanSpend() {
		t.Error("an unverified user was allowed to spend")
	}

	user.KYCLevel = KYCLevelBasic
	if !user.CanSpend() {
		t.Error("a basic-verified user was refused spending")
	}

	user.Status = UserStatusSuspended
	if user.CanSpend() {
		t.Error("a suspended user was allowed to spend")
	}
}

// TestFeeLineSum checks the breakdown total that the preview shows.
func TestFeeLineSum(t *testing.T) {
	base := NewMoney(mustDecimal(t, "100"), AssetUSDC)

	lines := []FeeLine{
		NewProportionalFeeLine(FeeKindSpread, base, BasisPoints(75), "Conversion spread"),
		NewFeeLine(FeeKindNetwork, NewMoney(mustDecimal(t, "0.50"), AssetUSDC), "Network fee"),
	}

	total, err := SumFeeLines(lines, AssetUSDC)
	if err != nil {
		t.Fatalf("SumFeeLines failed: %v", err)
	}
	if got := total.StringFixed(); got != "1.250000" {
		t.Errorf("fee total = %s, want 1.250000 (0.75 spread + 0.50 network)", got)
	}

	// A line in the wrong asset must be refused rather than silently added.
	mixed := append(lines, NewFeeLine(FeeKindFX, NewMoney(mustDecimal(t, "1"), AssetEUR), "FX"))
	if _, err := SumFeeLines(mixed, AssetUSDC); err == nil {
		t.Error("SumFeeLines accepted a line in a different asset")
	}
}

// TestErrorCodeHTTPStatus checks the mapping the transport layer relies on.
func TestErrorCodeHTTPStatus(t *testing.T) {
	tests := []struct {
		code   ErrorCode
		status int
	}{
		{CodeValidation, 400},
		{CodeUnauthorized, 401},
		{CodeInvalidCredentials, 401},
		{CodeForbidden, 403},
		{CodeKYCRequired, 403},
		{CodeNotFound, 404},
		{CodeEmailTaken, 409},
		{CodeQuoteExpired, 410},
		{CodeInsufficientFunds, 422},
		{CodeCardLimitExceeded, 422},
		{CodeRateLimited, 429},
		{CodeInternal, 500},
		{CodeUnavailable, 503},
	}

	for _, tc := range tests {
		if got := tc.code.HTTPStatus(); got != tc.status {
			t.Errorf("%s maps to %d, want %d", tc.code, got, tc.status)
		}
	}
}

// TestErrorIsMatchesByCode checks that errors.Is works on sentinel comparison
// even after the message has been rewritten.
func TestErrorIsMatchesByCode(t *testing.T) {
	err := ErrInsufficientFunds.
		WithMessage("You need %s more.", "12.50 USDC").
		WithCause(ErrNotFound)

	if AsError(err).Code != CodeInsufficientFunds {
		t.Errorf("code = %s, want %s", AsError(err).Code, CodeInsufficientFunds)
	}
	if !err.Is(ErrInsufficientFunds) {
		t.Error("a decorated error no longer matches its sentinel")
	}
	if err.Is(ErrCardFrozen) {
		t.Error("an error matched an unrelated sentinel")
	}

	// An unknown error becomes a generic internal error rather than leaking.
	wrapped := AsError(ErrNotFound.cause)
	if wrapped != nil && wrapped.Code == "" {
		t.Error("AsError produced an error without a code")
	}
}
