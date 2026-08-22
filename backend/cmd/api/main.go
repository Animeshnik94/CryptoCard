// Command api is the CryptoCard HTTP service.
//
// It wires the layers together, starts the server and the background workers,
// and shuts both down cleanly on a signal. Everything it constructs is explicit
// — there is no dependency injection container to trace through when something
// is wired wrong.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cryptocard/backend/internal/config"
	"github.com/cryptocard/backend/internal/platform/crypto"
	"github.com/cryptocard/backend/internal/platform/jwt"
	"github.com/cryptocard/backend/internal/platform/logger"
	pgplatform "github.com/cryptocard/backend/internal/platform/postgres"
	"github.com/cryptocard/backend/internal/platform/redis"
	"github.com/cryptocard/backend/internal/platform/validator"
	"github.com/cryptocard/backend/internal/provider"
	"github.com/cryptocard/backend/internal/provider/mock"
	pgrepo "github.com/cryptocard/backend/internal/repository/postgres"
	"github.com/cryptocard/backend/internal/service"
	transport "github.com/cryptocard/backend/internal/transport/http"
	"github.com/cryptocard/backend/internal/transport/http/handler"
	"github.com/cryptocard/backend/internal/worker"
)

// Stamped in at build time by the linker. See the Dockerfile and Makefile.
var (
	version   = "dev"
	commit    = "unknown"
	buildTime = "unknown"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false,
		"probe the local health endpoint and exit; used by the container healthcheck")
	showVersion := flag.Bool("version", false, "print version information and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("cryptocard-api %s (commit %s, built %s)\n", version, commit, buildTime)
		return
	}

	if *healthcheck {
		os.Exit(runHealthcheck())
	}

	if err := run(); err != nil {
		// The logger may not exist yet, so this goes to stderr directly.
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

// run starts the service and blocks until it has shut down.
func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := logger.New(cfg.Log.Level, cfg.Log.Format)
	slog.SetDefault(log)

	log.Info("starting cryptocard api",
		slog.String("version", version),
		slog.String("commit", commit),
		slog.String("env", string(cfg.App.Env)),
		slog.String("card_provider", cfg.Card.Provider),
		slog.String("custody_provider", cfg.Custody.Provider),
	)

	// A context cancelled by SIGINT or SIGTERM. Everything long-running takes
	// it, so one signal unwinds the whole process.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// ---- infrastructure ----

	db, err := pgplatform.Open(ctx, cfg.Postgres, log)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			log.Error("could not close database", slog.String("error", closeErr.Error()))
		}
	}()

	redisClient, err := redis.Open(ctx, cfg.Redis, log)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := redisClient.Close(); closeErr != nil {
			log.Error("could not close redis", slog.String("error", closeErr.Error()))
		}
	}()

	val, err := validator.New()
	if err != nil {
		return err
	}

	// ---- platform ----

	tokens := jwt.NewManager(cfg.JWT.AccessSecret, cfg.JWT.Issuer, cfg.JWT.AccessTTL)

	passwords := crypto.NewPasswordHasher(crypto.Argon2Params{
		Memory:      cfg.Argon2.MemoryKiB,
		Iterations:  cfg.Argon2.Iterations,
		Parallelism: cfg.Argon2.Parallelism,
		SaltLength:  cfg.Argon2.SaltLength,
		KeyLength:   cfg.Argon2.KeyLength,
	})

	// The refresh secret peppers stored token digests rather than signing a
	// JWT: refresh tokens are opaque and revocable, which a self-contained
	// token cannot be.
	tokenHasher := crypto.NewTokenHasher(cfg.JWT.RefreshSecret)

	// ---- providers ----

	providers, err := buildProviders(cfg, log)
	if err != nil {
		return err
	}

	// ---- application ----

	repos := pgrepo.NewRegistry(db)

	services := service.New(service.Dependencies{
		Config:      cfg,
		Repos:       repos,
		Providers:   providers,
		Tokens:      tokens,
		Passwords:   passwords,
		TokenHasher: tokenHasher,
		Log:         log,
		Clock:       service.SystemClock{},
	})

	// ---- background workers ----

	workers := worker.NewRunner(worker.DefaultConfig(), repos, services, log)
	workers.Start(ctx)

	// ---- http ----

	app := transport.NewServer(transport.ServerDependencies{
		Config:    cfg,
		Services:  services,
		Repos:     repos,
		Providers: providers,
		Tokens:    tokens,
		Validator: val,
		DB:        db,
		Redis:     redisClient,
		Log:       log,
		Clock:     service.SystemClock{},
		Build: handler.BuildInfo{
			Version: version,
			Commit:  commit,
			Started: time.Now().UTC(),
		},
	})

	serverErrors := make(chan error, 1)

	go func() {
		log.Info("http server listening", slog.String("address", cfg.HTTP.Address()))

		if listenErr := app.Listen(cfg.HTTP.Address()); listenErr != nil {
			serverErrors <- listenErr
		}
	}()

	// ---- wait for shutdown ----

	select {
	case listenErr := <-serverErrors:
		return fmt.Errorf("http server failed: %w", listenErr)

	case <-ctx.Done():
		log.Info("shutdown signal received")
	}

	// Stop accepting new requests, then give in-flight ones time to finish.
	// Cutting a payment off mid-transaction is exactly what this avoids: the
	// database transaction would roll back, but the user would see a failure
	// for work that might have succeeded.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
	defer cancel()

	if shutdownErr := app.ShutdownWithContext(shutdownCtx); shutdownErr != nil {
		log.Error("graceful shutdown failed", slog.String("error", shutdownErr.Error()))
	}

	// Workers observe the same cancelled context; wait for the current
	// iteration of each to finish.
	stop()
	workers.Wait()

	log.Info("shutdown complete")
	return nil
}

// buildProviders selects the integrations named by the configuration.
//
// Only the mock implementations exist today. The real ones slot in here behind
// the same interfaces, which is the whole point of the indirection: swapping
// Marqeta in is a change to this function and nothing else.
func buildProviders(cfg *config.Config, log *slog.Logger) (*provider.Set, error) {
	set := &provider.Set{}

	switch cfg.Card.Provider {
	case "mock":
		set.Cards = mock.NewCardIssuer()
	default:
		return nil, fmt.Errorf(
			"card provider %q is not implemented yet; only 'mock' is available",
			cfg.Card.Provider)
	}

	switch cfg.Custody.Provider {
	case "mock":
		set.Custody = mock.NewCustodian(cfg.Custody.WebhookSecret)
	default:
		return nil, fmt.Errorf(
			"custody provider %q is not implemented yet; only 'mock' is available",
			cfg.Custody.Provider)
	}

	switch cfg.FX.Provider {
	case "mock":
		set.Prices = mock.NewPriceFeed()
	default:
		return nil, fmt.Errorf(
			"price feed %q is not implemented yet; only 'mock' is available",
			cfg.FX.Provider)
	}

	log.Info("providers wired",
		slog.String("cards", string(set.Cards.Name())),
		slog.String("custody", string(set.Custody.Name())),
		slog.String("prices", set.Prices.Name()),
	)

	return set, nil
}

// runHealthcheck probes the local health endpoint.
//
// Used as the container healthcheck so the image needs no curl or wget: the
// binary probes itself, and the runtime image stays minimal.
func runHealthcheck() int {
	port := os.Getenv("HTTP_PORT")
	if port == "" {
		port = "8080"
	}

	client := &http.Client{Timeout: 3 * time.Second}

	response, err := client.Get("http://127.0.0.1:" + port + "/health")
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
		return 1
	}
	defer func() {
		_ = response.Body.Close()
	}()

	if response.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "healthcheck returned %d\n", response.StatusCode)
		return 1
	}

	return 0
}
