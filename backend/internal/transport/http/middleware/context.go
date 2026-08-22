// Package middleware holds the cross-cutting HTTP concerns: request identity,
// authentication, rate limiting, idempotency, panic recovery and the single
// error renderer.
//
// Order matters and is fixed in the router. Recovery wraps everything so a
// panic still produces a response; the request id is assigned before anything
// that logs; authentication runs before anything that needs a user.
package middleware

import (
	"net"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/cryptocard/backend/internal/domain"
)

// Keys under which middleware stores values on the request context. They are
// unexported so nothing outside this package can write them — a handler that
// could forge a user id would defeat the point of authentication.
const (
	keyRequestID = "cryptocard.request_id"
	keyUserID    = "cryptocard.user_id"
	keyKYCLevel  = "cryptocard.kyc_level"
	keyTokenID   = "cryptocard.token_id"
)

// RequestID returns the id assigned to this request.
func RequestID(c *fiber.Ctx) string {
	if value, ok := c.Locals(keyRequestID).(string); ok {
		return value
	}
	return ""
}

// UserID returns the authenticated user, or an error when the route was
// reached without authentication.
//
// Returning an error rather than the zero UUID is deliberate: a handler that
// forgets to check would otherwise operate on uuid.Nil and read whatever
// happens to match, instead of failing.
func UserID(c *fiber.Ctx) (uuid.UUID, error) {
	value, ok := c.Locals(keyUserID).(uuid.UUID)
	if !ok || value == uuid.Nil {
		return uuid.Nil, domain.ErrUnauthorized
	}
	return value, nil
}

// KYCLevel returns the verification tier carried by the access token.
func KYCLevel(c *fiber.Ctx) int {
	if value, ok := c.Locals(keyKYCLevel).(int); ok {
		return value
	}
	return domain.KYCLevelNone
}

// TokenID returns the jti of the access token, for audit and revocation.
func TokenID(c *fiber.Ctx) string {
	if value, ok := c.Locals(keyTokenID).(string); ok {
		return value
	}
	return ""
}

// ClientIP resolves the caller's address.
//
// Fiber is configured with the trusted proxy list, so c.IPs() only reflects
// headers from proxies we control. Trusting X-Forwarded-For unconditionally
// would let any client claim any address and defeat per-IP rate limiting.
func ClientIP(c *fiber.Ctx) net.IP {
	return net.ParseIP(c.IP())
}

// UserAgent returns the caller's user agent, truncated so a hostile client
// cannot pad the audit table with a megabyte header.
func UserAgent(c *fiber.Ctx) string {
	const maxLength = 512

	agent := c.Get(fiber.HeaderUserAgent)
	if len(agent) > maxLength {
		return agent[:maxLength]
	}
	return agent
}
