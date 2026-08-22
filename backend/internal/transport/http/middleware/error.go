package middleware

import (
	"errors"
	"log/slog"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/logger"
	"github.com/cryptocard/backend/internal/transport/http/dto"
)

// ErrorHandler renders every error the application produces.
//
// It is the only place a response body is built for a failure, which is what
// guarantees two things: the shape is identical across the whole API, and the
// internal cause — SQL text, provider payloads, stack context — is logged but
// never serialised. A handler returns an error and stops; it never writes an
// error body itself.
func ErrorHandler(log *slog.Logger) fiber.ErrorHandler {
	return func(c *fiber.Ctx, err error) error {
		requestID := RequestID(c)

		var (
			status     int
			code       domain.ErrorCode
			message    string
			violations []domain.FieldViolation
		)

		var domainErr *domain.Error
		var fiberErr *fiber.Error

		switch {
		case errors.As(err, &domainErr):
			status = domainErr.Code.HTTPStatus()
			code = domainErr.Code
			message = domainErr.Message
			violations = domainErr.Violations

		case errors.As(err, &fiberErr):
			// Raised by Fiber itself: an unmatched route, a body over the
			// limit, a malformed request line.
			status = fiberErr.Code
			code = fiberCode(fiberErr.Code)
			message = fiberMessage(fiberErr.Code)

		default:
			status = fiber.StatusInternalServerError
			code = domain.CodeInternal
			message = "Something went wrong on our side. Please try again."
		}

		// A 5xx is our fault and gets the full cause at error level. A 4xx is
		// the caller's and is logged at debug, so a client looping on a bad
		// request cannot flood the error stream.
		attrs := []any{
			slog.String(logger.KeyRequestID, requestID),
			slog.String(logger.KeyErrorCode, string(code)),
			slog.String(logger.KeyMethod, c.Method()),
			slog.String(logger.KeyPath, c.Path()),
			slog.Int(logger.KeyStatus, status),
			slog.String("error", err.Error()),
		}
		if userID, uidErr := UserID(c); uidErr == nil {
			attrs = append(attrs, slog.String(logger.KeyUserID, userID.String()))
		}

		if status >= fiber.StatusInternalServerError {
			log.ErrorContext(c.UserContext(), "request failed", attrs...)
		} else {
			log.DebugContext(c.UserContext(), "request rejected", attrs...)
		}

		return c.Status(status).JSON(dto.ErrorResponse{
			Error: dto.ErrorBody{
				Code:       string(code),
				Message:    message,
				Violations: violations,
				RequestID:  requestID,
			},
		})
	}
}

// fiberCode maps a Fiber status onto our stable error vocabulary, so a client
// never has to special-case errors that did not come from a handler.
func fiberCode(status int) domain.ErrorCode {
	switch status {
	case fiber.StatusNotFound:
		return domain.CodeNotFound
	case fiber.StatusMethodNotAllowed:
		return domain.CodeNotFound
	case fiber.StatusRequestEntityTooLarge:
		return domain.CodePayloadTooLarge
	case fiber.StatusBadRequest:
		return domain.CodeMalformedJSON
	case fiber.StatusUnauthorized:
		return domain.CodeUnauthorized
	case fiber.StatusForbidden:
		return domain.CodeForbidden
	case fiber.StatusTooManyRequests:
		return domain.CodeRateLimited
	case fiber.StatusServiceUnavailable:
		return domain.CodeUnavailable
	default:
		return domain.CodeInternal
	}
}

// fiberMessage returns a user-facing message for a Fiber-raised status.
//
// Fiber's own text ("Cannot POST /v1/cards") describes our routing table, so it
// is replaced rather than passed through.
func fiberMessage(status int) string {
	switch status {
	case fiber.StatusNotFound, fiber.StatusMethodNotAllowed:
		return "The requested endpoint does not exist."
	case fiber.StatusRequestEntityTooLarge:
		return "The request body is too large."
	case fiber.StatusBadRequest:
		return "The request could not be understood."
	case fiber.StatusUnauthorized:
		return "Authentication is required."
	case fiber.StatusForbidden:
		return "You do not have access to this resource."
	case fiber.StatusTooManyRequests:
		return "Too many requests. Please slow down."
	case fiber.StatusServiceUnavailable:
		return "The service is temporarily unavailable."
	default:
		return "Something went wrong on our side. Please try again."
	}
}

// RequestIDMiddleware assigns an id to every request and echoes it back.
//
// A client-supplied X-Request-ID is accepted only when it parses as a UUID.
// Reflecting arbitrary header text into logs and responses would be a header
// injection and a log forging vector.
func RequestIDMiddleware() fiber.Handler {
	const header = "X-Request-ID"

	return func(c *fiber.Ctx) error {
		requestID := uuid.NewString()

		if supplied := c.Get(header); supplied != "" {
			if parsed, err := uuid.Parse(supplied); err == nil {
				requestID = parsed.String()
			}
		}

		c.Locals(keyRequestID, requestID)
		c.Set(header, requestID)

		return c.Next()
	}
}

// Recover turns a panic into a 500 rather than a dropped connection.
//
// The panic value goes to the log with the stack; the client gets the generic
// internal error like any other failure.
func Recover(log *slog.Logger) fiber.Handler {
	return func(c *fiber.Ctx) (err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.ErrorContext(c.UserContext(), "panic recovered",
					slog.String(logger.KeyRequestID, RequestID(c)),
					slog.String(logger.KeyMethod, c.Method()),
					slog.String(logger.KeyPath, c.Path()),
					slog.Any("panic", recovered),
					slog.String("stack", stackTrace()),
				)
				err = domain.ErrInternal
			}
		}()

		return c.Next()
	}
}
