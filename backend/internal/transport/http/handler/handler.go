// Package handler translates HTTP requests into service calls and service
// results into responses.
//
// Handlers are deliberately thin. They parse, they delegate, they map the
// result. No business rule lives here: if a handler is deciding something, that
// decision belongs in a service where it can be tested without a web server.
package handler

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/validator"
	"github.com/cryptocard/backend/internal/service"
	"github.com/cryptocard/backend/internal/transport/http/dto"
	"github.com/cryptocard/backend/internal/transport/http/middleware"
)

// base carries what every handler needs.
type base struct {
	validator *validator.Validator
}

// bind parses the JSON body into target and validates it.
//
// Both failures are turned into domain errors, so a malformed body and an
// invalid field produce the same response shape as everything else.
func (b *base) bind(c *fiber.Ctx, target any) error {
	if err := c.BodyParser(target); err != nil {
		return domain.NewError(domain.CodeMalformedJSON,
			"The request body is not valid JSON.").WithCause(err)
	}

	return b.validator.Struct(target)
}

// requestContext extracts the caller's origin for auditing.
func requestContext(c *fiber.Ctx) service.RequestContext {
	return service.RequestContext{
		IP:        middleware.ClientIP(c),
		UserAgent: middleware.UserAgent(c),
	}
}

// ok writes a 200 with the standard envelope.
func ok(c *fiber.Ctx, data any) error {
	return respond(c, fiber.StatusOK, data, nil)
}

// created writes a 201 with the standard envelope.
func created(c *fiber.Ctx, data any) error {
	return respond(c, fiber.StatusCreated, data, nil)
}

// noContent writes a 204.
func noContent(c *fiber.Ctx) error {
	return c.SendStatus(fiber.StatusNoContent)
}

// paginated writes a 200 with pagination metadata.
func paginated(c *fiber.Ctx, data any, meta *dto.Meta) error {
	return respond(c, fiber.StatusOK, data, meta)
}

// respond writes the envelope, always attaching the request id so a user can
// quote one value to support.
func respond(c *fiber.Ctx, status int, data any, meta *dto.Meta) error {
	if meta == nil {
		meta = &dto.Meta{}
	}
	meta.RequestID = middleware.RequestID(c)

	return c.Status(status).JSON(dto.Envelope{Data: data, Meta: meta})
}

// pathUUID reads a UUID path parameter.
//
// An unparseable id is "not found" rather than "bad request": the two are
// indistinguishable to a legitimate client, and a distinct error would confirm
// that a well-formed id exists.
func pathUUID(c *fiber.Ctx, name string) (uuid.UUID, error) {
	raw := c.Params(name)

	parsed, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, domain.ErrNotFound.WithMessage("The requested resource does not exist.")
	}

	return parsed, nil
}

// queryInt reads an integer query parameter with a fallback.
func queryInt(c *fiber.Ctx, name string, fallback int) int {
	raw := c.Query(name)
	if raw == "" {
		return fallback
	}

	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}

	return value
}

// pagination reads limit and offset, clamped to sane bounds.
func pagination(c *fiber.Ctx) (limit, offset int) {
	const (
		defaultLimit = 50
		maxLimit     = 200
	)

	limit = queryInt(c, "limit", defaultLimit)
	if limit < 1 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}

	offset = queryInt(c, "offset", 0)
	if offset < 0 {
		offset = 0
	}

	return limit, offset
}

// queryTime reads an RFC 3339 timestamp query parameter.
func queryTime(c *fiber.Ctx, name string) *time.Time {
	raw := c.Query(name)
	if raw == "" {
		return nil
	}

	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil
	}

	return &parsed
}

// contextWithTimeout derives a bounded context from the request.
//
// Used by probes and any handler that must not hang on a slow dependency: the
// caller gets a definite answer rather than a connection held open until the
// server's write timeout fires.
func contextWithTimeout(c *fiber.Ctx, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.UserContext(), timeout)
}

// queryCSV splits a comma-separated query parameter, dropping empty entries.
func queryCSV(c *fiber.Ctx, name string) []string {
	raw := c.Query(name)
	if raw == "" {
		return nil
	}

	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))

	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}

	return out
}
