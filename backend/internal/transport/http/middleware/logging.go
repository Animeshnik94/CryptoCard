package middleware

import (
	"log/slog"
	"runtime"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/cryptocard/backend/internal/platform/logger"
)

// stackTrace captures the current stack for a panic report, capped so one
// pathological goroutine cannot write a megabyte into the log.
func stackTrace() string {
	const maxStack = 8 << 10

	buffer := make([]byte, maxStack)
	written := runtime.Stack(buffer, false)

	return string(buffer[:written])
}

// RequestLogger logs one line per completed request and attaches a
// request-scoped logger to the context.
//
// Every downstream log line therefore carries the request id and user id
// without any handler passing a logger around by hand.
func RequestLogger(log *slog.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		start := time.Now()

		requestLog := log.With(
			slog.String(logger.KeyRequestID, RequestID(c)),
			slog.String(logger.KeyMethod, c.Method()),
			slog.String(logger.KeyPath, c.Path()),
		)
		c.SetUserContext(logger.WithContext(c.UserContext(), requestLog))

		err := c.Next()

		status := c.Response().StatusCode()
		duration := time.Since(start)

		attrs := []any{
			slog.Int(logger.KeyStatus, status),
			slog.Int64(logger.KeyDurationMS, duration.Milliseconds()),
			slog.String(logger.KeyRemoteIP, c.IP()),
		}
		if userID, uidErr := UserID(c); uidErr == nil {
			attrs = append(attrs, slog.String(logger.KeyUserID, userID.String()))
		}

		// Failures are logged by ErrorHandler with their cause; logging them
		// again here would double every 4xx and 5xx.
		if err == nil && status < fiber.StatusBadRequest {
			requestLog.InfoContext(c.UserContext(), "request completed", attrs...)
		}

		return err
	}
}

// SecurityHeaders sets the response headers that matter for an API.
//
// This is a JSON API with no browser UI, so the useful set is small and
// deliberately does not include a Content-Security-Policy for pages we do not
// serve. What it does do is stop a response from ever being interpreted as
// something other than data.
func SecurityHeaders() fiber.Handler {
	return func(c *fiber.Ctx) error {
		// Never let a browser sniff a JSON body into HTML or a script.
		c.Set("X-Content-Type-Options", "nosniff")
		// This API is never framed.
		c.Set("X-Frame-Options", "DENY")
		// Do not leak the API path to third parties through the Referer header.
		c.Set("Referrer-Policy", "no-referrer")
		// Card and balance responses must never sit in a shared cache.
		c.Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
		c.Set("Pragma", "no-cache")

		return c.Next()
	}
}

// HSTS instructs browsers to use TLS for a year.
//
// Only enabled outside development: sending it from a plain-HTTP localhost
// would pin the developer's browser to https for the whole domain and break
// every other local project on it.
func HSTS(enabled bool) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if enabled {
			c.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		return c.Next()
	}
}
