// Package config loads and validates every runtime setting from the
// environment. It is the single place where the process learns about the
// outside world; nothing below this package reads os.Getenv directly.
//
// The loader fails fast: an invalid or unsafe configuration stops the process
// at boot rather than surfacing as a mysterious 500 under load.
package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
)

// Environment names the deployment tier. Several safety checks key off it.
type Environment string

const (
	EnvDevelopment Environment = "development"
	EnvStaging     Environment = "staging"
	EnvProduction  Environment = "production"
)

// IsProduction reports whether relaxed development defaults must be refused.
func (e Environment) IsProduction() bool { return e == EnvProduction }

// IsDevelopment reports whether developer conveniences may be enabled.
func (e Environment) IsDevelopment() bool { return e == EnvDevelopment }

// Config is the fully resolved application configuration.
type Config struct {
	App      AppConfig
	Log      LogConfig
	HTTP     HTTPConfig
	Postgres PostgresConfig
	Redis    RedisConfig
	JWT      JWTConfig
	Argon2   Argon2Config
	Apple    AppleConfig
	Google   GoogleConfig
	Card     CardProviderConfig
	Custody  CustodyConfig
	FX       FXConfig
	Fees     FeeConfig
	Limits   RateLimitConfig
}

type AppConfig struct {
	Env  Environment `env:"APP_ENV"  envDefault:"development"`
	Name string      `env:"APP_NAME" envDefault:"cryptocard-api"`
}

type LogConfig struct {
	Level  string `env:"LOG_LEVEL"  envDefault:"info"`
	Format string `env:"LOG_FORMAT" envDefault:"json"`
}

type HTTPConfig struct {
	Host            string        `env:"HTTP_HOST"             envDefault:"0.0.0.0"`
	Port            int           `env:"HTTP_PORT"             envDefault:"8080"`
	ReadTimeout     time.Duration `env:"HTTP_READ_TIMEOUT"     envDefault:"15s"`
	WriteTimeout    time.Duration `env:"HTTP_WRITE_TIMEOUT"    envDefault:"15s"`
	ShutdownTimeout time.Duration `env:"HTTP_SHUTDOWN_TIMEOUT" envDefault:"20s"`
	BodyLimitBytes  int           `env:"HTTP_BODY_LIMIT_BYTES" envDefault:"1048576"`
	AllowedOrigins  []string      `env:"CORS_ALLOWED_ORIGINS"  envSeparator:","`
}

// Address renders the listen address for the HTTP server.
func (c HTTPConfig) Address() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

type PostgresConfig struct {
	Host            string        `env:"POSTGRES_HOST"              envDefault:"localhost"`
	Port            int           `env:"POSTGRES_PORT"              envDefault:"5432"`
	User            string        `env:"POSTGRES_USER,required"`
	Password        string        `env:"POSTGRES_PASSWORD,required"`
	Database        string        `env:"POSTGRES_DB,required"`
	SSLMode         string        `env:"POSTGRES_SSLMODE"           envDefault:"require"`
	MaxOpenConns    int           `env:"POSTGRES_MAX_OPEN_CONNS"    envDefault:"25"`
	MaxIdleConns    int           `env:"POSTGRES_MAX_IDLE_CONNS"    envDefault:"10"`
	ConnMaxLifetime time.Duration `env:"POSTGRES_CONN_MAX_LIFETIME" envDefault:"30m"`
}

// DSN renders a lib/pq style connection string.
//
// The password is interpolated here, so the result must never be logged.
func (c PostgresConfig) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		c.Host, c.Port, c.User, c.Password, c.Database, c.SSLMode,
	)
}

// SafeDSN renders the same connection string with the password redacted, for
// logs and error messages.
func (c PostgresConfig) SafeDSN() string {
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=**** dbname=%s sslmode=%s",
		c.Host, c.Port, c.User, c.Database, c.SSLMode,
	)
}

type RedisConfig struct {
	Addr     string `env:"REDIS_ADDR"     envDefault:"localhost:6379"`
	Password string `env:"REDIS_PASSWORD"`
	DB       int    `env:"REDIS_DB"       envDefault:"0"`
}

type JWTConfig struct {
	AccessSecret  string        `env:"JWT_ACCESS_SECRET,required"`
	RefreshSecret string        `env:"JWT_REFRESH_SECRET,required"`
	AccessTTL     time.Duration `env:"JWT_ACCESS_TTL"  envDefault:"15m"`
	RefreshTTL    time.Duration `env:"JWT_REFRESH_TTL" envDefault:"720h"`
	Issuer        string        `env:"JWT_ISSUER"      envDefault:"cryptocard"`
}

// Argon2Config holds the password hashing parameters. Defaults follow the
// OWASP Password Storage Cheat Sheet recommendation for Argon2id.
type Argon2Config struct {
	MemoryKiB   uint32 `env:"ARGON2_MEMORY_KIB"  envDefault:"65536"`
	Iterations  uint32 `env:"ARGON2_ITERATIONS"  envDefault:"3"`
	Parallelism uint8  `env:"ARGON2_PARALLELISM" envDefault:"2"`
	SaltLength  uint32 `env:"ARGON2_SALT_LENGTH" envDefault:"16"`
	KeyLength   uint32 `env:"ARGON2_KEY_LENGTH"  envDefault:"32"`
}

type AppleConfig struct {
	ClientID       string `env:"APPLE_CLIENT_ID"`
	TeamID         string `env:"APPLE_TEAM_ID"`
	KeyID          string `env:"APPLE_KEY_ID"`
	PrivateKeyPath string `env:"APPLE_PRIVATE_KEY_PATH"`
}

// Enabled reports whether Sign in with Apple is configured.
func (c AppleConfig) Enabled() bool { return c.ClientID != "" }

type GoogleConfig struct {
	ClientIDIOS string `env:"GOOGLE_CLIENT_ID_IOS"`
	ClientIDWeb string `env:"GOOGLE_CLIENT_ID_WEB"`
}

// Enabled reports whether Google Sign-In is configured.
func (c GoogleConfig) Enabled() bool { return c.ClientIDIOS != "" || c.ClientIDWeb != "" }

// Audiences lists every client id accepted when verifying a Google ID token.
func (c GoogleConfig) Audiences() []string {
	out := make([]string, 0, 2)
	if c.ClientIDIOS != "" {
		out = append(out, c.ClientIDIOS)
	}
	if c.ClientIDWeb != "" {
		out = append(out, c.ClientIDWeb)
	}
	return out
}

type CardProviderConfig struct {
	Provider string `env:"CARD_PROVIDER"          envDefault:"mock"`
	APIKey   string `env:"CARD_PROVIDER_API_KEY"`
	BaseURL  string `env:"CARD_PROVIDER_BASE_URL"`
}

type CustodyConfig struct {
	Provider      string `env:"CUSTODY_PROVIDER"          envDefault:"mock"`
	APIKey        string `env:"CUSTODY_PROVIDER_API_KEY"`
	BaseURL       string `env:"CUSTODY_PROVIDER_BASE_URL"`
	WebhookSecret string `env:"CUSTODY_WEBHOOK_SECRET"`

	ConfirmationsEthereum int `env:"DEPOSIT_CONFIRMATIONS_ETHEREUM" envDefault:"12"`
	ConfirmationsPolygon  int `env:"DEPOSIT_CONFIRMATIONS_POLYGON"  envDefault:"64"`
	ConfirmationsTron     int `env:"DEPOSIT_CONFIRMATIONS_TRON"     envDefault:"19"`
	ConfirmationsSolana   int `env:"DEPOSIT_CONFIRMATIONS_SOLANA"   envDefault:"32"`
}

// RequiredConfirmations returns how many blocks must bury a deposit on the
// given network before the balance is credited. Unknown networks fall back to
// the most conservative configured value rather than crediting early.
func (c CustodyConfig) RequiredConfirmations(network string) int {
	switch strings.ToLower(network) {
	case "ethereum":
		return c.ConfirmationsEthereum
	case "polygon":
		return c.ConfirmationsPolygon
	case "arbitrum", "base":
		// L2s inherit the Ethereum finality assumption.
		return c.ConfirmationsEthereum
	case "tron":
		return c.ConfirmationsTron
	case "solana":
		return c.ConfirmationsSolana
	default:
		return max(
			max(c.ConfirmationsEthereum, c.ConfirmationsPolygon),
			max(c.ConfirmationsTron, c.ConfirmationsSolana),
		)
	}
}

type FXConfig struct {
	Provider string        `env:"FX_PROVIDER"         envDefault:"mock"`
	APIKey   string        `env:"FX_PROVIDER_API_KEY"`
	QuoteTTL time.Duration `env:"FX_QUOTE_TTL"        envDefault:"30s"`
}

// FeeConfig holds pricing in basis points and flat amounts.
type FeeConfig struct {
	SpreadBPS       int     `env:"FEE_SPREAD_BPS"        envDefault:"75"`
	NetworkFlatUSD  float64 `env:"FEE_NETWORK_FLAT_USD"  envDefault:"0.50"`
	CardIssuanceUSD float64 `env:"FEE_CARD_ISSUANCE_USD" envDefault:"9.99"`
}

type RateLimitConfig struct {
	GlobalRPM int `env:"RATE_LIMIT_GLOBAL_RPM" envDefault:"300"`
	AuthRPM   int `env:"RATE_LIMIT_AUTH_RPM"   envDefault:"10"`
}

// Load reads .env when present, parses the environment into a Config and
// validates it. A missing .env is not an error: containers inject real
// environment variables instead.
func Load() (*Config, error) {
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		// Any error other than "no such file" means the file exists but is
		// malformed, which is worth reporting rather than silently ignoring.
		var pathErr *os.PathError
		if !errors.As(err, &pathErr) {
			return nil, fmt.Errorf("config: parse .env: %w", err)
		}
	}

	cfg := &Config{}
	if err := env.Parse(cfg); err != nil {
		return nil, fmt.Errorf("config: parse environment: %w", err)
	}

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}

	return cfg, nil
}

// insecureSecretMarkers are substrings that appear only in the shipped
// placeholder values from .env.example.
var insecureSecretMarkers = []string{"CHANGE_ME", "dev_only", "changeme", "secret123"}

// validate enforces the invariants that make the process safe to run.
func (c *Config) validate() error {
	var problems []string

	switch c.App.Env {
	case EnvDevelopment, EnvStaging, EnvProduction:
	default:
		problems = append(problems, fmt.Sprintf(
			"APP_ENV must be development, staging or production (got %q)", c.App.Env))
	}

	switch strings.ToLower(c.Log.Level) {
	case "debug", "info", "warn", "error":
	default:
		problems = append(problems, fmt.Sprintf(
			"LOG_LEVEL must be debug, info, warn or error (got %q)", c.Log.Level))
	}

	switch strings.ToLower(c.Log.Format) {
	case "text", "json":
	default:
		problems = append(problems, fmt.Sprintf(
			"LOG_FORMAT must be text or json (got %q)", c.Log.Format))
	}

	if c.HTTP.Port < 1 || c.HTTP.Port > 65535 {
		problems = append(problems, fmt.Sprintf("HTTP_PORT out of range (got %d)", c.HTTP.Port))
	}
	if c.HTTP.BodyLimitBytes < 1024 {
		problems = append(problems, "HTTP_BODY_LIMIT_BYTES must be at least 1024")
	}

	// A short secret is a weak secret regardless of environment: HS256 keys
	// below 32 bytes are brute-forceable.
	if len(c.JWT.AccessSecret) < 32 {
		problems = append(problems, "JWT_ACCESS_SECRET must be at least 32 bytes")
	}
	if len(c.JWT.RefreshSecret) < 32 {
		problems = append(problems, "JWT_REFRESH_SECRET must be at least 32 bytes")
	}
	if c.JWT.AccessSecret == c.JWT.RefreshSecret {
		problems = append(problems,
			"JWT_ACCESS_SECRET and JWT_REFRESH_SECRET must differ, "+
				"otherwise a refresh token is accepted as an access token")
	}
	if c.JWT.AccessTTL <= 0 || c.JWT.AccessTTL > time.Hour {
		problems = append(problems, "JWT_ACCESS_TTL must be > 0 and <= 1h")
	}
	if c.JWT.RefreshTTL <= c.JWT.AccessTTL {
		problems = append(problems, "JWT_REFRESH_TTL must exceed JWT_ACCESS_TTL")
	}

	// OWASP minimum for Argon2id: 19 MiB memory, 2 iterations.
	if c.Argon2.MemoryKiB < 19456 {
		problems = append(problems, "ARGON2_MEMORY_KIB must be at least 19456 (19 MiB)")
	}
	if c.Argon2.Iterations < 2 {
		problems = append(problems, "ARGON2_ITERATIONS must be at least 2")
	}
	if c.Argon2.Parallelism < 1 {
		problems = append(problems, "ARGON2_PARALLELISM must be at least 1")
	}
	if c.Argon2.SaltLength < 16 {
		problems = append(problems, "ARGON2_SALT_LENGTH must be at least 16")
	}
	if c.Argon2.KeyLength < 32 {
		problems = append(problems, "ARGON2_KEY_LENGTH must be at least 32")
	}

	if c.Postgres.MaxIdleConns > c.Postgres.MaxOpenConns {
		problems = append(problems,
			"POSTGRES_MAX_IDLE_CONNS must not exceed POSTGRES_MAX_OPEN_CONNS")
	}

	if c.Fees.SpreadBPS < 0 || c.Fees.SpreadBPS > 10000 {
		problems = append(problems, "FEE_SPREAD_BPS must be between 0 and 10000")
	}
	if c.Fees.NetworkFlatUSD < 0 || c.Fees.CardIssuanceUSD < 0 {
		problems = append(problems, "fee amounts must not be negative")
	}

	if c.FX.QuoteTTL <= 0 || c.FX.QuoteTTL > 5*time.Minute {
		problems = append(problems,
			"FX_QUOTE_TTL must be > 0 and <= 5m; a stale quote is a priced-in loss")
	}

	if c.Limits.GlobalRPM < 1 || c.Limits.AuthRPM < 1 {
		problems = append(problems, "rate limits must be at least 1 request per minute")
	}

	problems = append(problems, c.validateProduction()...)

	if len(problems) > 0 {
		return fmt.Errorf("invalid configuration:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}

// validateProduction collects the checks that only apply outside development.
// Shipping with a placeholder secret or an unencrypted database link is the
// single most common way a service like this leaks, so it is a hard failure.
func (c *Config) validateProduction() []string {
	if c.App.Env.IsDevelopment() {
		return nil
	}

	var problems []string

	for name, secret := range map[string]string{
		"JWT_ACCESS_SECRET":      c.JWT.AccessSecret,
		"JWT_REFRESH_SECRET":     c.JWT.RefreshSecret,
		"POSTGRES_PASSWORD":      c.Postgres.Password,
		"CUSTODY_WEBHOOK_SECRET": c.Custody.WebhookSecret,
	} {
		for _, marker := range insecureSecretMarkers {
			if strings.Contains(secret, marker) {
				problems = append(problems, fmt.Sprintf(
					"%s still holds a placeholder value from .env.example", name))
				break
			}
		}
	}

	if c.Postgres.SSLMode == "disable" {
		problems = append(problems,
			"POSTGRES_SSLMODE must not be 'disable' outside development")
	}

	if strings.EqualFold(c.Log.Format, "text") {
		problems = append(problems,
			"LOG_FORMAT must be 'json' outside development so logs stay parseable")
	}

	for _, origin := range c.HTTP.AllowedOrigins {
		if strings.TrimSpace(origin) == "*" {
			problems = append(problems,
				"CORS_ALLOWED_ORIGINS must not be '*' outside development")
		}
	}

	if c.Card.Provider == "mock" {
		problems = append(problems,
			"CARD_PROVIDER must not be 'mock' outside development")
	}
	if c.Custody.Provider == "mock" {
		problems = append(problems,
			"CUSTODY_PROVIDER must not be 'mock' outside development")
	}
	if c.Custody.WebhookSecret == "" {
		problems = append(problems,
			"CUSTODY_WEBHOOK_SECRET is required: unsigned webhooks can mint balances")
	}

	return problems
}
