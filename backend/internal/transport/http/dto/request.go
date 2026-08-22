package dto

// Request bodies. Validation tags are enforced by the shared validator, so a
// handler never has to check a field by hand and no endpoint can forget to.

// RegisterRequest is a sign-up.
type RegisterRequest struct {
	Email     string `json:"email"     validate:"required,email,max=254"`
	Password  string `json:"password"  validate:"required,strongpassword"`
	FirstName string `json:"first_name" validate:"omitempty,max=100"`
	LastName  string `json:"last_name"  validate:"omitempty,max=100"`
	Country   string `json:"country"    validate:"omitempty,len=2,alpha,uppercase"`
}

// LoginRequest is an email and password sign-in.
type LoginRequest struct {
	Email string `json:"email" validate:"required,email,max=254"`
	// No strongpassword rule here: an existing account may hold a password
	// created under older rules, and rejecting it at login would lock the user
	// out of their own account.
	Password string `json:"password" validate:"required,min=1,max=256"`
}

// RefreshRequest exchanges a refresh token.
type RefreshRequest struct {
	RefreshToken string `json:"refresh_token" validate:"required"`
}

// LogoutRequest ends a session.
type LogoutRequest struct {
	RefreshToken string `json:"refresh_token" validate:"required"`
	// AllDevices ends every session for the account, not just this one.
	AllDevices bool `json:"all_devices"`
}

// IssueCardRequest orders a card.
type IssueCardRequest struct {
	SettlementCurrency string `json:"settlement_currency" validate:"omitempty,assetcode"`
	IsVirtual          *bool  `json:"is_virtual"`
}

// UpdateLimitsRequest changes a card's spend caps. Amounts are strings so the
// exact decimal value survives the round trip.
type UpdateLimitsRequest struct {
	PerTransaction *string `json:"per_transaction" validate:"omitempty,decimalpositive"`
	Daily          *string `json:"daily"           validate:"omitempty,decimalpositive"`
	Monthly        *string `json:"monthly"         validate:"omitempty,decimalpositive"`
}

// ApplePayProvisionRequest starts in-app provisioning.
type ApplePayProvisionRequest struct {
	Certificates   []string `json:"certificates"    validate:"required,min=1,dive,required"`
	Nonce          string   `json:"nonce"           validate:"required"`
	NonceSignature string   `json:"nonce_signature" validate:"required"`
}

// DepositAddressRequest asks for a receive address.
type DepositAddressRequest struct {
	Asset   string `json:"asset"   validate:"required,assetcode"`
	Network string `json:"network" validate:"required,network"`
}

// QuoteRequest asks for a price.
type QuoteRequest struct {
	// TargetAmount is what must reach the counterparty, exactly.
	TargetAmount string `json:"target_amount" validate:"required,decimalpositive"`
	TargetAsset  string `json:"target_asset"  validate:"required,assetcode"`
	Kind         string `json:"kind"          validate:"omitempty,oneof=payment conversion withdrawal"`
	// PreferredAsset pins the funding wallet; empty lets routing choose.
	PreferredAsset string `json:"preferred_asset" validate:"omitempty,assetcode"`
	Network        string `json:"network"         validate:"omitempty,network"`
}

// ExecutePaymentRequest pays against a quote.
type ExecutePaymentRequest struct {
	QuoteID string `json:"quote_id" validate:"required,uuid4"`
	CardID  string `json:"card_id"  validate:"omitempty,uuid4"`

	MerchantName     string `json:"merchant_name"     validate:"omitempty,max=200"`
	MerchantCategory string `json:"merchant_category" validate:"omitempty,len=4,number"`
	MerchantCountry  string `json:"merchant_country"  validate:"omitempty,len=2,alpha,uppercase"`
	MerchantCity     string `json:"merchant_city"     validate:"omitempty,max=100"`
}

// UpdateProfileRequest changes personal details.
type UpdateProfileRequest struct {
	FirstName       *string `json:"first_name"       validate:"omitempty,max=100"`
	LastName        *string `json:"last_name"        validate:"omitempty,max=100"`
	CountryCode     *string `json:"country_code"     validate:"omitempty,len=2,alpha,uppercase"`
	DisplayCurrency *string `json:"display_currency" validate:"omitempty,oneof=EUR USD GBP"`
	Locale          *string `json:"locale"           validate:"omitempty,max=10"`
}

// SimulateDepositRequest drives the sandbox deposit endpoint.
//
// Available only when the custody provider is the mock, and refused outright in
// production by the configuration validator. It exists so the app's deposit and
// confirmation flow can be exercised without moving real funds on a chain.
type SimulateDepositRequest struct {
	Asset       string `json:"asset"        validate:"required,assetcode"`
	Network     string `json:"network"      validate:"required,network"`
	Amount      string `json:"amount"       validate:"required,decimalpositive"`
	Confirmed   bool   `json:"confirmed"`
	FromAddress string `json:"from_address" validate:"omitempty,max=100"`
}
