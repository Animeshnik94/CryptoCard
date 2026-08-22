package middleware

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/jwt"
)

// bearerPrefix is the only accepted authorization scheme.
const bearerPrefix = "Bearer "

// Authenticate verifies the access token and puts the caller on the context.
//
// Verification is delegated entirely to the JWT manager, which pins the signing
// method, issuer and audience. Nothing here decodes claims by hand — an
// unverified claim read from a token is the same as no authentication at all.
func Authenticate(tokens *jwt.Manager) fiber.Handler {
	return func(c *fiber.Ctx) error {
		header := c.Get(fiber.HeaderAuthorization)
		if header == "" {
			return domain.ErrUnauthorized
		}

		// The scheme comparison is case-insensitive per RFC 7235, but the token
		// itself must not be trimmed or altered.
		if len(header) <= len(bearerPrefix) ||
			!strings.EqualFold(header[:len(bearerPrefix)], bearerPrefix) {
			return domain.ErrTokenInvalid.WithMessage(
				"The Authorization header must use the Bearer scheme.")
		}

		raw := strings.TrimSpace(header[len(bearerPrefix):])
		if raw == "" {
			return domain.ErrUnauthorized
		}

		claims, err := tokens.Verify(raw)
		if err != nil {
			return translateTokenError(err)
		}

		userID, err := claims.UserID()
		if err != nil {
			return domain.ErrTokenInvalid
		}

		c.Locals(keyUserID, userID)
		c.Locals(keyKYCLevel, claims.KYCLevel)
		c.Locals(keyTokenID, claims.ID)

		return c.Next()
	}
}

// translateTokenError maps a verification failure onto a domain error.
//
// The jwt package returns its own sentinels, which are plain errors. Passing
// them through domain.AsError would classify every one of them as an internal
// error and answer 500 — so an expired token, a forged token and a genuine
// server fault would be indistinguishable to the client, and every bad token
// would raise a false alarm in the error logs. A rejected token is a 401.
func translateTokenError(err error) error {
	switch {
	case errors.Is(err, jwt.ErrTokenExpired):
		return domain.ErrTokenExpired
	case errors.Is(err, jwt.ErrTokenMalformed):
		return domain.ErrTokenInvalid.WithCause(err)
	case errors.Is(err, jwt.ErrWrongTokenType):
		return domain.ErrTokenInvalid.
			WithMessage("This token cannot be used to authenticate a request.").
			WithCause(err)
	case errors.Is(err, jwt.ErrTokenInvalid):
		return domain.ErrTokenInvalid.WithCause(err)
	default:
		// An error the jwt package did not classify. Still an authentication
		// failure from the caller's perspective, and the cause reaches the log.
		return domain.ErrTokenInvalid.WithCause(err)
	}
}

// RequireKYC refuses a request below a verification tier.
//
// The tier is read from the access token rather than the database, so a token
// issued before an upgrade carries the old level until it is refreshed. That is
// the correct trade-off for a 15-minute token: it keeps the hot path free of a
// database round trip, and a user who just verified sees the new limits within
// one refresh cycle.
//
// A downgrade — suspension, a compliance hold — must not wait 15 minutes, and
// does not: those revoke the session outright rather than lowering the tier.
func RequireKYC(minimum int) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if _, err := UserID(c); err != nil {
			return domain.ErrUnauthorized
		}

		if KYCLevel(c) < minimum {
			return domain.ErrKYCRequired.WithMessage(
				"This action requires identity verification.")
		}

		return c.Next()
	}
}

// SandboxOnly blocks a route unless the sandbox endpoints are enabled.
//
// Used for the deposit simulator. The configuration validator already refuses
// to start with mock providers outside development, so this is the second lock
// on the same door — the one that matters if the first is ever misconfigured.
func SandboxOnly(enabled bool) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if !enabled {
			return domain.ErrNotFound.WithMessage("The requested endpoint does not exist.")
		}
		return c.Next()
	}
}
