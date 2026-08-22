// Package service holds the business logic. It is the only layer that decides
// what may happen; the transport layer decides how a request is shaped, and the
// repository layer decides how state is stored.
//
// Services never touch *gorm.DB directly except to pass a transaction handle
// they obtained from the TxManager. Anything that moves money opens exactly one
// transaction and does all of its work inside it.
package service

import (
	"log/slog"
	"time"

	"github.com/cryptocard/backend/internal/config"
	"github.com/cryptocard/backend/internal/platform/crypto"
	"github.com/cryptocard/backend/internal/platform/jwt"
	"github.com/cryptocard/backend/internal/provider"
	"github.com/cryptocard/backend/internal/repository"
)

// Clock supplies the current time.
//
// Injecting it rather than calling time.Now() directly is what lets the tests
// prove that a quote expires, a card lapses and an account unlocks, without
// sleeping.
type Clock interface {
	Now() time.Time
}

// SystemClock reads the real wall clock in UTC.
type SystemClock struct{}

// Now returns the current UTC time.
func (SystemClock) Now() time.Time { return time.Now().UTC() }

// Dependencies is everything the services need to be constructed.
type Dependencies struct {
	Config    *config.Config
	Repos     *repository.Registry
	Providers *provider.Set
	Tokens    *jwt.Manager
	Passwords *crypto.PasswordHasher
	// TokenHasher peppers refresh tokens before they are stored, so a database
	// dump on its own cannot be replayed against the API.
	TokenHasher *crypto.TokenHasher
	Log         *slog.Logger
	Clock       Clock
}

// Set bundles every service, so the HTTP layer receives one value.
type Set struct {
	Auth        *AuthService
	Wallet      *WalletService
	Card        *CardService
	Deposit     *DepositService
	Routing     *RoutingService
	Payment     *PaymentService
	Transaction *TransactionService
	Profile     *ProfileService
}

// New constructs every service from one set of dependencies.
func New(deps Dependencies) *Set {
	if deps.Clock == nil {
		deps.Clock = SystemClock{}
	}

	wallet := NewWalletService(deps)
	routing := NewRoutingService(deps, wallet)

	return &Set{
		Auth:        NewAuthService(deps),
		Wallet:      wallet,
		Card:        NewCardService(deps),
		Deposit:     NewDepositService(deps, wallet),
		Routing:     routing,
		Payment:     NewPaymentService(deps, wallet, routing),
		Transaction: NewTransactionService(deps),
		Profile:     NewProfileService(deps),
	}
}
