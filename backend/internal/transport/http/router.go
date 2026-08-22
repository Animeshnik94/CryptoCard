// Package http wires the routing table: which URL reaches which handler, and
// which middleware guards it.
//
// The router is the security perimeter. Every route below is either explicitly
// public or sits behind Authenticate, and the mutating money endpoints
// additionally require an Idempotency-Key. A route added without thinking about
// which group it belongs to is a route added without authentication, so the
// groups are named for what they mean rather than for their path.
package http

import (
	"log/slog"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/compress"
	"github.com/gofiber/fiber/v2/middleware/cors"

	"github.com/cryptocard/backend/internal/config"
	"github.com/cryptocard/backend/internal/platform/jwt"
	pgplatform "github.com/cryptocard/backend/internal/platform/postgres"
	"github.com/cryptocard/backend/internal/platform/redis"
	"github.com/cryptocard/backend/internal/platform/validator"
	"github.com/cryptocard/backend/internal/provider"
	"github.com/cryptocard/backend/internal/repository"
	"github.com/cryptocard/backend/internal/service"
	"github.com/cryptocard/backend/internal/transport/http/handler"
	"github.com/cryptocard/backend/internal/transport/http/middleware"
)

// ServerDependencies is everything the HTTP layer needs.
type ServerDependencies struct {
	Config    *config.Config
	Services  *service.Set
	Repos     *repository.Registry
	Providers *provider.Set
	Tokens    *jwt.Manager
	Validator *validator.Validator
	DB        *pgplatform.DB
	Redis     *redis.Client
	Log       *slog.Logger
	Clock     service.Clock
	Build     handler.BuildInfo
}

// NewServer builds the configured Fiber application.
func NewServer(deps ServerDependencies) *fiber.App {
	cfg := deps.Config

	app := fiber.New(fiber.Config{
		AppName:      cfg.App.Name,
		ReadTimeout:  cfg.HTTP.ReadTimeout,
		WriteTimeout: cfg.HTTP.WriteTimeout,
		BodyLimit:    cfg.HTTP.BodyLimitBytes,
		// One error renderer for the whole application. Handlers return errors
		// and stop; nothing writes an error body itself.
		ErrorHandler: middleware.ErrorHandler(deps.Log),
		// Fiber's banner writes to stdout and would corrupt structured logs.
		DisableStartupMessage: true,
		// Trust only proxies we control when reading X-Forwarded-For.
		// Without this, any client could claim any IP and defeat per-IP rate
		// limiting simply by setting a header.
		EnableTrustedProxyCheck: !cfg.App.Env.IsDevelopment(),
		TrustedProxies:          trustedProxies(cfg),
		// Return 404 rather than redirecting /v1/cards/ to /v1/cards: a
		// redirect on a POST silently drops the body.
		StrictRouting: false,
		CaseSensitive: true,
	})

	registerGlobalMiddleware(app, deps)
	registerRoutes(app, deps)

	// Anything that reaches here matched no route.
	app.Use(func(c *fiber.Ctx) error {
		return fiber.NewError(fiber.StatusNotFound)
	})

	return app
}

// registerGlobalMiddleware installs the middleware every request passes
// through, in the order it must run.
func registerGlobalMiddleware(app *fiber.App, deps ServerDependencies) {
	cfg := deps.Config

	// Recovery is outermost so a panic anywhere still produces a response.
	app.Use(middleware.Recover(deps.Log))
	// The request id is assigned before anything that logs.
	app.Use(middleware.RequestIDMiddleware())
	app.Use(middleware.RequestLogger(deps.Log))
	app.Use(middleware.SecurityHeaders())
	app.Use(middleware.HSTS(!cfg.App.Env.IsDevelopment()))

	app.Use(cors.New(cors.Config{
		AllowOrigins: strings.Join(cfg.HTTP.AllowedOrigins, ","),
		AllowMethods: strings.Join([]string{
			fiber.MethodGet, fiber.MethodPost, fiber.MethodPatch,
			fiber.MethodDelete, fiber.MethodOptions,
		}, ","),
		AllowHeaders: strings.Join([]string{
			fiber.HeaderContentType, fiber.HeaderAuthorization,
			"Idempotency-Key", "X-Request-ID",
		}, ","),
		ExposeHeaders: strings.Join([]string{
			"X-Request-ID", "RateLimit-Limit", "RateLimit-Remaining",
			"RateLimit-Reset", "Idempotent-Replay",
		}, ","),
		// Credentials stay off: this API authenticates with a bearer token, not
		// a cookie, so there is no cross-site request forgery surface to open.
		AllowCredentials: false,
		MaxAge:           int((12 * time.Hour).Seconds()),
	}))

	app.Use(compress.New(compress.Config{Level: compress.LevelDefault}))
}

// registerRoutes builds the routing table.
func registerRoutes(app *fiber.App, deps ServerDependencies) {
	cfg := deps.Config
	val := deps.Validator

	system := handler.NewSystemHandler(deps.DB, deps.Redis, deps.Build)
	auth := handler.NewAuthHandler(deps.Services.Auth, val)
	wallet := handler.NewWalletHandler(deps.Services.Wallet, val)
	card := handler.NewCardHandler(deps.Services.Card, val)
	deposit := handler.NewDepositHandler(deps.Services.Deposit, cfg.Custody, val)
	payment := handler.NewPaymentHandler(deps.Services.Routing, deps.Services.Payment, deps.Clock, val)
	transaction := handler.NewTransactionHandler(deps.Services.Transaction, deps.Services.Profile, val)
	profile := handler.NewProfileHandler(deps.Services.Profile, val)
	webhook := handler.NewWebhookHandler(deps.Repos, deps.Providers.Custody, deps.Services.Deposit, deps.Log, val)

	// Rate limiters. Authentication gets a much tighter budget than the rest:
	// it is the endpoint worth brute forcing.
	globalLimit := middleware.RateLimit(deps.Redis, cfg.Limits.GlobalRPM, "global")
	authLimit := middleware.RateLimit(deps.Redis, cfg.Limits.AuthRPM, "auth")

	authenticated := middleware.Authenticate(deps.Tokens)
	idempotent := middleware.Idempotent(deps.Repos.Idempotency, deps.Log, true)
	sandboxEnabled := cfg.Custody.Provider == "mock" && cfg.App.Env.IsDevelopment()

	// ---- probes: no auth, no rate limit ----
	// Deliberately unauthenticated and unthrottled. A probe that can be rate
	// limited will eventually be rate limited at exactly the wrong moment.
	app.Get("/health", system.Live)
	app.Get("/ready", system.Ready)

	v1 := app.Group("/v1")

	// ---- public ----
	v1.Get("/assets", globalLimit, wallet.ListAssets)

	authGroup := v1.Group("/auth", authLimit)
	authGroup.Post("/register", auth.Register)
	authGroup.Post("/login", auth.Login)
	authGroup.Post("/refresh", auth.Refresh)
	// Logout is authenticated: it needs to know whose sessions to end.
	authGroup.Post("/logout", authenticated, auth.Logout)

	// ---- provider callbacks ----
	// Not authenticated by a bearer token; authenticated by an HMAC signature
	// that the handler verifies before reading the payload.
	v1.Post("/webhooks/custody", webhook.Custody)

	// ---- authenticated ----
	secured := v1.Group("", authenticated, globalLimit)

	secured.Get("/me", profile.Me)
	secured.Patch("/me", profile.UpdateProfile)
	secured.Get("/me/security-log", profile.SecurityLog)

	secured.Get("/wallets", wallet.GetPortfolio)
	secured.Get("/wallets/:asset", wallet.GetBalance)

	// Card issuance requires verification and must be safely retryable.
	secured.Post("/cards", middleware.RequireKYC(1), idempotent, card.Issue)
	secured.Get("/cards", card.List)
	secured.Get("/cards/:id", card.Get)
	secured.Post("/cards/:id/details", card.RevealDetails)
	secured.Post("/cards/:id/freeze", card.Freeze)
	secured.Post("/cards/:id/unfreeze", card.Unfreeze)
	secured.Patch("/cards/:id/limits", card.UpdateLimits)
	secured.Post("/cards/:id/apple-pay", card.ProvisionApplePay)
	secured.Delete("/cards/:id", card.Terminate)

	secured.Post("/deposits/address", deposit.GetAddress)
	secured.Get("/deposits/addresses", deposit.ListAddresses)
	secured.Get("/deposits", deposit.List)

	secured.Post("/payments/preview", payment.Preview)
	secured.Post("/quotes", payment.CreateQuote)
	// The one endpoint that moves a user's money on request. Idempotency is
	// mandatory: a retried payment must not charge twice.
	secured.Post("/payments", idempotent, payment.Execute)

	// The literal /stats path is registered before /:id so it is not captured
	// as an identifier.
	secured.Get("/transactions/stats", transaction.Stats)
	secured.Get("/transactions", transaction.List)
	secured.Get("/transactions/:id", transaction.Get)
	secured.Get("/transactions/:id/ledger", transaction.LedgerEntries)

	// ---- sandbox ----
	// Mounted only with the mock custodian in development, and guarded again at
	// request time. The config validator refuses to start with mock providers
	// outside development, so this is the second lock on the same door.
	if sandboxEnabled {
		secured.Post("/sandbox/deposits", middleware.SandboxOnly(true), deposit.Simulate)
	}
}

// trustedProxies returns the proxy addresses whose forwarding headers are
// believed.
//
// Empty in development, where the app is reached directly. In production this
// must name the actual load balancer; an empty list there means X-Forwarded-For
// is ignored and every request appears to come from the proxy, which is the
// safe failure rather than the dangerous one.
func trustedProxies(cfg *config.Config) []string {
	if cfg.App.Env.IsDevelopment() {
		return nil
	}

	// Private ranges, covering the usual in-cluster load balancer placement.
	return []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"127.0.0.1/32",
	}
}
