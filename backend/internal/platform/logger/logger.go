// Package logger builds the application logger and carries it through
// context, so every log line inside one request shares the same request id
// without any handler having to pass a logger around by hand.
//
// It wraps log/slog from the standard library rather than a third-party
// logger: one less dependency in a service that handles money.
package logger

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

// contextKey is unexported so no other package can collide with our key.
type contextKey struct{}

var loggerKey = contextKey{}

// Attribute keys used across the service. Centralising them keeps log queries
// stable — searching for "request_id" always finds every occurrence.
const (
	KeyRequestID     = "request_id"
	KeyUserID        = "user_id"
	KeyMethod        = "method"
	KeyPath          = "path"
	KeyStatus        = "status"
	KeyDurationMS    = "duration_ms"
	KeyErrorCode     = "error_code"
	KeyRemoteIP      = "remote_ip"
	KeyComponent     = "component"
	KeyTransactionID = "transaction_id"
	KeyWalletID      = "wallet_id"
	KeyProvider      = "provider"
)

// redactedFields never appear in logs in cleartext, no matter which layer
// tries to log them. Financial and credential data leaking into a log
// aggregator is a breach in itself.
var redactedFields = map[string]struct{}{
	"password":        {},
	"password_hash":   {},
	"pan":             {},
	"card_number":     {},
	"cvv":             {},
	"cvc":             {},
	"access_token":    {},
	"refresh_token":   {},
	"authorization":   {},
	"api_key":         {},
	"secret":          {},
	"private_key":     {},
	"idempotency_key": {},
	"token_hash":      {},
	"seed_phrase":     {},
	"mnemonic":        {},
}

const redactedPlaceholder = "[REDACTED]"

// New builds a logger for the given level and format.
//
// format "json" emits one JSON object per line for log aggregators; "text"
// emits a human-readable line for local development.
func New(level, format string) *slog.Logger {
	opts := &slog.HandlerOptions{
		Level:       parseLevel(level),
		ReplaceAttr: redactAttr,
	}

	var handler slog.Handler
	if strings.EqualFold(format, "text") {
		handler = slog.NewTextHandler(os.Stdout, opts)
	} else {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	}

	return slog.New(handler)
}

// parseLevel maps a configured level name onto a slog level, defaulting to
// info for anything unrecognised.
func parseLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// redactAttr replaces the value of any sensitive attribute before it reaches
// the output. It runs on every attribute of every record, which is the point:
// a developer who logs a password by accident still cannot leak it.
func redactAttr(_ []string, attr slog.Attr) slog.Attr {
	if _, sensitive := redactedFields[strings.ToLower(attr.Key)]; sensitive {
		return slog.String(attr.Key, redactedPlaceholder)
	}
	return attr
}

// WithContext stores a logger in the context so downstream calls inherit its
// attributes (request id, user id) without an extra parameter.
func WithContext(ctx context.Context, log *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey, log)
}

// FromContext returns the logger stored in ctx, or the default logger when the
// context carries none. It never returns nil, so callers can log immediately.
func FromContext(ctx context.Context) *slog.Logger {
	if log, ok := ctx.Value(loggerKey).(*slog.Logger); ok && log != nil {
		return log
	}
	return slog.Default()
}

// Component returns a logger tagged with the component name, for use as a
// long-lived field on a service or worker struct.
func Component(log *slog.Logger, name string) *slog.Logger {
	return log.With(slog.String(KeyComponent, name))
}
