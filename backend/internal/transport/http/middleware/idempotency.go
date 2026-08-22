package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/crypto"
	"github.com/cryptocard/backend/internal/platform/logger"
	"github.com/cryptocard/backend/internal/repository"
)

// idempotencyHeader names the client-supplied key.
const idempotencyHeader = "Idempotency-Key"

// idempotencyTTL is how long a completed response stays replayable. A day
// comfortably covers any client retry policy without growing the table
// unboundedly.
const idempotencyTTL = 24 * time.Hour

// Idempotent makes a mutating endpoint safe to retry.
//
// The difference this makes is concrete: a payment request that times out on a
// flaky mobile connection gets retried by the client, and without this the user
// is charged twice. With it, the retry replays the stored response and the money
// moves once.
//
// The flow is:
//
//   - No key supplied: the request proceeds normally. The header is required
//     only where the router marks it so.
//   - Key claimed for the first time: the request runs, and its response is
//     stored against the key.
//   - Key seen before with the same body: the stored response is replayed
//     verbatim, without executing anything.
//   - Key seen before with a different body: rejected with 409. Reusing a key
//     for a different request is a client bug, and silently treating it as a
//     replay would hide a real double-charge.
//   - Key claimed but still running: rejected with 409, so two concurrent
//     retries cannot both execute.
func Idempotent(repo repository.IdempotencyRepository, log *slog.Logger, required bool) fiber.Handler {
	return func(c *fiber.Ctx) error {
		key := c.Get(idempotencyHeader)

		if key == "" {
			if required {
				return domain.ErrValidation.
					WithMessage("This endpoint requires an %s header.", idempotencyHeader).
					WithViolations(domain.FieldViolation{
						Field:   idempotencyHeader,
						Rule:    "required",
						Message: "Supply a unique key so the request can be safely retried.",
					})
			}
			return c.Next()
		}

		if len(key) > 255 {
			return domain.ErrValidation.WithMessage(
				"The %s header must be at most 255 characters.", idempotencyHeader)
		}

		userID, err := UserID(c)
		if err != nil {
			return err
		}

		endpoint := c.Method() + " " + c.Route().Path
		body := c.Body()
		requestHash := crypto.HashRequestBody(body)

		existing, claimed, err := repo.Claim(
			c.UserContext(), userID, key, endpoint, requestHash, idempotencyTTL)
		if err != nil {
			return err
		}

		if !claimed {
			return replayOrReject(c, existing, requestHash)
		}

		// This request owns the key. Run it, then store whatever it produced.
		if err := c.Next(); err != nil {
			// The request failed. Release the claim so the client can retry
			// cleanly rather than being told the key is in use forever.
			if releaseErr := repo.Release(c.UserContext(), userID, key, endpoint); releaseErr != nil {
				log.ErrorContext(c.UserContext(), "could not release idempotency claim",
					slog.String(logger.KeyRequestID, RequestID(c)),
					slog.String("error", releaseErr.Error()))
			}
			return err
		}

		status := c.Response().StatusCode()

		// Only a success is worth replaying. A stored 4xx would pin the client
		// to a failure it might legitimately retry after fixing something.
		if status >= fiber.StatusOK && status < fiber.StatusMultipleChoices {
			response := c.Response().Body()

			if err := repo.Complete(c.UserContext(), userID, key, endpoint, status, response); err != nil {
				// The work is already done and the response is going out. A
				// failure to record it only costs replay protection on a retry,
				// so log it rather than failing a completed payment.
				log.ErrorContext(c.UserContext(), "could not store idempotent response",
					slog.String(logger.KeyRequestID, RequestID(c)),
					slog.String("error", err.Error()))
			}
		} else {
			if releaseErr := repo.Release(c.UserContext(), userID, key, endpoint); releaseErr != nil {
				log.ErrorContext(c.UserContext(), "could not release idempotency claim",
					slog.String(logger.KeyRequestID, RequestID(c)),
					slog.String("error", releaseErr.Error()))
			}
		}

		return nil
	}
}

// replayOrReject handles a key that was already claimed.
func replayOrReject(c *fiber.Ctx, existing *repository.IdempotencyRecord, requestHash []byte) error {
	if existing == nil {
		return domain.ErrIdempotencyInProgress
	}

	// Same key, different body: the client reused a key it should not have.
	// Executing would be a second, different operation under a key that
	// promises "at most once".
	if !bytes.Equal(existing.RequestHash, requestHash) {
		return domain.ErrIdempotencyConflict
	}

	// Same key, same body, still running.
	if existing.CompletedAt == nil || existing.ResponseStatus == nil {
		c.Set(fiber.HeaderRetryAfter, "1")
		return domain.ErrIdempotencyInProgress
	}

	// Same key, same body, finished: replay the stored response byte for byte.
	c.Set("Idempotent-Replay", "true")
	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)

	if len(existing.ResponseBody) == 0 || json.Valid(existing.ResponseBody) {
		return c.Status(*existing.ResponseStatus).Send(existing.ResponseBody)
	}

	// A stored body that is not valid JSON means the record is corrupt.
	// Failing loudly beats returning something a client cannot parse.
	return domain.ErrInternal
}
