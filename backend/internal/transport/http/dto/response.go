// Package dto defines the wire format of the API: what a client sends and what
// it receives.
//
// These types exist so the domain model can change without breaking clients,
// and so nothing internal leaks by accident. A domain struct is never
// serialised directly — every response is built by an explicit mapper in this
// package, which means adding a sensitive field to a domain type cannot
// silently publish it.
package dto

import (
	"time"

	"github.com/cryptocard/backend/internal/domain"
)

// Envelope wraps every successful response.
//
// A consistent shape means the client has one parser and one error path rather
// than a special case per endpoint.
type Envelope struct {
	Data any   `json:"data"`
	Meta *Meta `json:"meta,omitempty"`
}

// Meta carries pagination and any other response-level context.
type Meta struct {
	Total   int64 `json:"total,omitempty"`
	Limit   int   `json:"limit,omitempty"`
	Offset  int   `json:"offset,omitempty"`
	HasMore bool  `json:"has_more,omitempty"`
	// RequestID lets a user quote one value to support and have the exact
	// request found in the logs.
	RequestID string `json:"request_id,omitempty"`
}

// ErrorResponse is the single error shape for the whole API.
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody describes what went wrong.
type ErrorBody struct {
	// Code is stable and machine-readable. Clients switch on this.
	Code string `json:"code"`
	// Message is safe to show a user as-is.
	Message string `json:"message"`
	// Violations is present for validation failures, addressed per field.
	Violations []domain.FieldViolation `json:"violations,omitempty"`
	RequestID  string                  `json:"request_id,omitempty"`
}

// MoneyResponse renders an amount.
//
// The amount is a string, never a JSON number: a Dart or JavaScript client
// parses JSON numbers into a double, and 105.42 does not survive that intact.
type MoneyResponse struct {
	Amount   string `json:"amount"`
	Asset    string `json:"asset"`
	Decimals int32  `json:"decimals"`
	// Formatted is ready to display, e.g. "105.42 USDC".
	Formatted string `json:"formatted"`
}

// NewMoney maps a domain amount onto the wire format.
func NewMoney(money domain.Money) MoneyResponse {
	return MoneyResponse{
		Amount:    money.StringFixed(),
		Asset:     money.Asset.String(),
		Decimals:  money.Asset.Decimals(),
		Formatted: money.String(),
	}
}

// NewMoneyPtr maps an optional amount.
func NewMoneyPtr(money *domain.Money) *MoneyResponse {
	if money == nil {
		return nil
	}
	value := NewMoney(*money)
	return &value
}

// ---------------------------------------------------------------------------
// Auth
// ---------------------------------------------------------------------------

// TokenResponse is a freshly issued session.
type TokenResponse struct {
	AccessToken      string    `json:"access_token"`
	RefreshToken     string    `json:"refresh_token"`
	TokenType        string    `json:"token_type"`
	AccessExpiresAt  time.Time `json:"access_expires_at"`
	RefreshExpiresAt time.Time `json:"refresh_expires_at"`
	// ExpiresIn is seconds until the access token expires, so a client can set
	// a refresh timer without comparing clocks with the server.
	ExpiresIn int `json:"expires_in"`
}

// AuthResponse is what sign-in returns.
type AuthResponse struct {
	User   UserResponse  `json:"user"`
	Tokens TokenResponse `json:"tokens"`
}

// UserResponse is an account as the client sees it.
type UserResponse struct {
	ID            string           `json:"id"`
	Email         string           `json:"email"`
	Status        string           `json:"status"`
	KYCLevel      int              `json:"kyc_level"`
	EmailVerified bool             `json:"email_verified"`
	CanSpend      bool             `json:"can_spend"`
	CreatedAt     time.Time        `json:"created_at"`
	Profile       *ProfileResponse `json:"profile,omitempty"`
}

// ProfileResponse is a user's personal details.
type ProfileResponse struct {
	FirstName       *string `json:"first_name"`
	LastName        *string `json:"last_name"`
	FullName        string  `json:"full_name"`
	CountryCode     *string `json:"country_code"`
	AvatarURL       *string `json:"avatar_url"`
	DisplayCurrency string  `json:"display_currency"`
	Locale          string  `json:"locale"`
}

// NewUser maps an account onto the wire format.
//
// The password hash, lockout counters and federated subject claims are absent
// by construction: this mapper lists what goes out, so nothing joins the
// response by being added to the domain type.
func NewUser(user *domain.User) UserResponse {
	response := UserResponse{
		ID:            user.ID.String(),
		Email:         user.Email,
		Status:        string(user.Status),
		KYCLevel:      user.KYCLevel,
		EmailVerified: user.EmailVerified(),
		CanSpend:      user.CanSpend(),
		CreatedAt:     user.CreatedAt,
	}

	if user.Profile != nil {
		response.Profile = NewProfile(user.Profile)
	}

	return response
}

// NewProfile maps personal details onto the wire format.
func NewProfile(profile *domain.UserProfile) *ProfileResponse {
	if profile == nil {
		return nil
	}

	return &ProfileResponse{
		FirstName:       profile.FirstName,
		LastName:        profile.LastName,
		FullName:        profile.FullName(),
		CountryCode:     profile.CountryCode,
		AvatarURL:       profile.AvatarURL,
		DisplayCurrency: profile.DisplayCurrency.String(),
		Locale:          profile.Locale,
	}
}

// ---------------------------------------------------------------------------
// Wallet
// ---------------------------------------------------------------------------

// BalanceResponse is one wallet on the balance screen.
type BalanceResponse struct {
	WalletID       string         `json:"wallet_id"`
	Asset          string         `json:"asset"`
	AssetName      string         `json:"asset_name"`
	IsCrypto       bool           `json:"is_crypto"`
	Total          MoneyResponse  `json:"total"`
	Available      MoneyResponse  `json:"available"`
	Locked         MoneyResponse  `json:"locked"`
	ValueInDisplay *MoneyResponse `json:"value_in_display"`
	Rate           *string        `json:"rate"`
}

// PortfolioResponse is the whole balance screen.
type PortfolioResponse struct {
	DisplayCurrency string            `json:"display_currency"`
	TotalValue      MoneyResponse     `json:"total_value"`
	Balances        []BalanceResponse `json:"balances"`
	// Partial warns that at least one rate was unavailable, so TotalValue
	// understates the real holdings. The app must say so rather than presenting
	// an incomplete number as final.
	Partial bool `json:"partial"`
}

// ---------------------------------------------------------------------------
// Cards
// ---------------------------------------------------------------------------

// CardResponse is an issued card as the client sees it.
//
// There is no PAN and no CVV here, ever. Those are fetched from a separate
// endpoint, pass straight through from the issuer, and are never stored.
type CardResponse struct {
	ID                 string         `json:"id"`
	MaskedNumber       string         `json:"masked_number"`
	LastFour           string         `json:"last_four"`
	Brand              string         `json:"brand"`
	Expiry             string         `json:"expiry"`
	CardholderName     string         `json:"cardholder_name"`
	SettlementCurrency string         `json:"settlement_currency"`
	IsVirtual          bool           `json:"is_virtual"`
	Status             string         `json:"status"`
	IsFrozen           bool           `json:"is_frozen"`
	ApplePayAdded      bool           `json:"apple_pay_added"`
	Limits             LimitsResponse `json:"limits"`
	CreatedAt          time.Time      `json:"created_at"`
}

// LimitsResponse is a card's spend caps and how much of them is left.
type LimitsResponse struct {
	PerTransaction *MoneyResponse `json:"per_transaction"`
	Daily          *MoneyResponse `json:"daily"`
	Monthly        *MoneyResponse `json:"monthly"`
	SpentToday     *MoneyResponse `json:"spent_today,omitempty"`
	SpentThisMonth *MoneyResponse `json:"spent_this_month,omitempty"`
	RemainingToday *MoneyResponse `json:"remaining_today,omitempty"`
}

// NewCard maps a card onto the wire format.
func NewCard(card *domain.Card) CardResponse {
	return CardResponse{
		ID:                 card.ID.String(),
		MaskedNumber:       card.MaskedNumber(),
		LastFour:           card.LastFour,
		Brand:              string(card.Brand),
		Expiry:             card.ExpiryString(),
		CardholderName:     card.CardholderName,
		SettlementCurrency: card.SettlementCurrency.String(),
		IsVirtual:          card.IsVirtual,
		Status:             string(card.Status),
		IsFrozen:           card.Status == domain.CardStatusFrozen,
		ApplePayAdded:      card.IsApplePayProvisioned(),
		Limits: LimitsResponse{
			PerTransaction: NewMoneyPtr(card.PerTransactionLimit()),
			Daily:          NewMoneyPtr(card.DailyLimit()),
			Monthly:        NewMoneyPtr(card.MonthlyLimit()),
		},
		CreatedAt: card.CreatedAt,
	}
}

// CardDetailsResponse is the one-time reveal of the full card number.
type CardDetailsResponse struct {
	PAN        string    `json:"pan"`
	CVV        string    `json:"cvv"`
	Expiry     string    `json:"expiry"`
	Cardholder string    `json:"cardholder_name"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// ---------------------------------------------------------------------------
// Deposits
// ---------------------------------------------------------------------------

// DepositAddressResponse is a receive address.
type DepositAddressResponse struct {
	Asset       string  `json:"asset"`
	Network     string  `json:"network"`
	NetworkName string  `json:"network_name"`
	Address     string  `json:"address"`
	AddressTag  *string `json:"address_tag"`
	// MinConfirmations is shown up front so the wait is not a surprise.
	MinConfirmations int `json:"min_confirmations"`
	// Warning is rendered prominently: sending the wrong asset to this address
	// destroys the funds.
	Warning string `json:"warning"`
}

// DepositResponse is one observed transfer.
type DepositResponse struct {
	ID                     string        `json:"id"`
	Asset                  string        `json:"asset"`
	Network                string        `json:"network"`
	NetworkName            string        `json:"network_name"`
	Amount                 MoneyResponse `json:"amount"`
	TxHash                 string        `json:"tx_hash"`
	Status                 string        `json:"status"`
	Confirmations          int           `json:"confirmations"`
	RequiredConfirmations  int           `json:"required_confirmations"`
	ConfirmationsRemaining int           `json:"confirmations_remaining"`
	Progress               float64       `json:"progress"`
	CreditedAt             *time.Time    `json:"credited_at"`
	CreatedAt              time.Time     `json:"created_at"`
}

// NewDeposit maps a deposit onto the wire format.
func NewDeposit(deposit *domain.Deposit) DepositResponse {
	return DepositResponse{
		ID:                     deposit.ID.String(),
		Asset:                  deposit.AssetCode.String(),
		Network:                deposit.Network.String(),
		NetworkName:            deposit.Network.DisplayName(),
		Amount:                 NewMoney(deposit.Money()),
		TxHash:                 deposit.TxHash,
		Status:                 string(deposit.Status),
		Confirmations:          deposit.Confirmations,
		RequiredConfirmations:  deposit.RequiredConfirmations,
		ConfirmationsRemaining: deposit.ConfirmationsRemaining(),
		Progress:               deposit.Progress(),
		CreditedAt:             deposit.CreditedAt,
		CreatedAt:              deposit.CreatedAt,
	}
}

// NetworkOption is one deposit network offered for an asset.
type NetworkOption struct {
	Network          string `json:"network"`
	Name             string `json:"name"`
	MinConfirmations int    `json:"min_confirmations"`
}

// ---------------------------------------------------------------------------
// Quotes and payments
// ---------------------------------------------------------------------------

// FeeLineResponse is one row of the fee breakdown.
type FeeLineResponse struct {
	Kind        string        `json:"kind"`
	Amount      MoneyResponse `json:"amount"`
	RateBPS     *int          `json:"rate_bps,omitempty"`
	RatePercent *string       `json:"rate_percent,omitempty"`
	Description string        `json:"description"`
}

// RouteResponse is one way to fund a payment.
type RouteResponse struct {
	WalletID     string            `json:"wallet_id"`
	SourceAsset  string            `json:"source_asset"`
	SourceAmount MoneyResponse     `json:"source_amount"`
	TargetAmount MoneyResponse     `json:"target_amount"`
	Rate         string            `json:"rate"`
	RateDisplay  string            `json:"rate_display"`
	Fees         []FeeLineResponse `json:"fees"`
	FeeTotal     MoneyResponse     `json:"fee_total"`
	Sufficient   bool              `json:"sufficient"`
	Available    MoneyResponse     `json:"available"`
}

// QuoteResponse is a priced, time-limited offer.
//
// SecondsRemaining drives the countdown next to the price. When it hits zero
// the app must request a new quote rather than submitting this one.
type QuoteResponse struct {
	ID               string            `json:"id"`
	Kind             string            `json:"kind"`
	SourceAmount     MoneyResponse     `json:"source_amount"`
	TargetAmount     MoneyResponse     `json:"target_amount"`
	Rate             string            `json:"rate"`
	RateDisplay      string            `json:"rate_display"`
	FeeTotal         MoneyResponse     `json:"fee_total"`
	Fees             []FeeLineResponse `json:"fees"`
	ExpiresAt        time.Time         `json:"expires_at"`
	SecondsRemaining int               `json:"seconds_remaining"`
	Selected         RouteResponse     `json:"selected"`
	Alternatives     []RouteResponse   `json:"alternatives"`
}

// ---------------------------------------------------------------------------
// Transactions
// ---------------------------------------------------------------------------

// TransactionResponse is one history row.
type TransactionResponse struct {
	ID            string            `json:"id"`
	Type          string            `json:"type"`
	Status        string            `json:"status"`
	Direction     string            `json:"direction"`
	SourceAmount  MoneyResponse     `json:"source_amount"`
	TargetAmount  MoneyResponse     `json:"target_amount"`
	Rate          string            `json:"rate"`
	FeeTotal      MoneyResponse     `json:"fee_total"`
	Fees          []FeeLineResponse `json:"fees,omitempty"`
	Merchant      *MerchantResponse `json:"merchant,omitempty"`
	CardID        *string           `json:"card_id"`
	AuthorizedAt  *time.Time        `json:"authorized_at"`
	SettledAt     *time.Time        `json:"settled_at"`
	DeclineReason *string           `json:"decline_reason"`
	CreatedAt     time.Time         `json:"created_at"`
}

// MerchantResponse describes where a card payment happened.
type MerchantResponse struct {
	Name         string  `json:"name"`
	CategoryCode *string `json:"category_code"`
	Country      *string `json:"country"`
	City         *string `json:"city"`
}

// NewTransaction maps a transaction onto the wire format.
func NewTransaction(transaction *domain.Transaction) TransactionResponse {
	response := TransactionResponse{
		ID:            transaction.ID.String(),
		Type:          string(transaction.Type),
		Status:        string(transaction.Status),
		Direction:     string(transaction.Direction),
		SourceAmount:  NewMoney(transaction.SourceMoney()),
		TargetAmount:  NewMoney(transaction.TargetMoney()),
		Rate:          transaction.FXRate.String(),
		FeeTotal:      NewMoney(transaction.FeeTotalMoney()),
		AuthorizedAt:  transaction.AuthorizedAt,
		SettledAt:     transaction.SettledAt,
		DeclineReason: transaction.DeclineReason,
		CreatedAt:     transaction.CreatedAt,
	}

	if transaction.CardID != nil {
		cardID := transaction.CardID.String()
		response.CardID = &cardID
	}

	if transaction.MerchantName != nil {
		response.Merchant = &MerchantResponse{
			Name:         *transaction.MerchantName,
			CategoryCode: transaction.MerchantCategoryCode,
			Country:      transaction.MerchantCountry,
			City:         transaction.MerchantCity,
		}
	}

	for i := range transaction.Fees {
		fee := &transaction.Fees[i]
		line := FeeLineResponse{
			Kind:        string(fee.Kind),
			Amount:      NewMoney(fee.Money()),
			RateBPS:     fee.RateBPS,
			Description: fee.Description,
		}
		if fee.RateBPS != nil {
			percent := domain.BasisPoints(*fee.RateBPS).Percent()
			line.RatePercent = &percent
		}
		response.Fees = append(response.Fees, line)
	}

	return response
}

// ---------------------------------------------------------------------------
// Health
// ---------------------------------------------------------------------------

// HealthResponse reports service liveness and its dependencies.
type HealthResponse struct {
	Status       string            `json:"status"`
	Version      string            `json:"version"`
	Commit       string            `json:"commit"`
	UptimeSecs   int64             `json:"uptime_seconds"`
	Dependencies map[string]string `json:"dependencies"`
}
