package middleware

import (
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/redis"
)

// rateLimitWindow is the counting period. Per-minute windows are coarse enough
// to be cheap and fine enough that a blocked client recovers quickly.
const rateLimitWindow = time.Minute

// RateLimit throttles requests per caller.
//
// Authenticated requests are keyed by user id, anonymous ones by IP. Keying an
// authenticated user by IP would punish everyone behind one corporate NAT for
// a single noisy account.
//
// The limiter fails open when Redis is unreachable. That is a deliberate
// trade-off, stated plainly: a cache outage briefly allows unthrottled traffic
// rather than taking authentication offline for everyone. The account lockout
// in the users table still applies, so credential stuffing stays bounded even
// while the limiter is down.
func RateLimit(client *redis.Client, limit int, scope string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		key := rateLimitKey(c, scope)

		result, err := client.Allow(c.UserContext(), key, int64(limit), rateLimitWindow)
		if err != nil {
			return domain.AsError(err)
		}

		remaining := result.Limit - result.Count
		if remaining < 0 {
			remaining = 0
		}

		c.Set("RateLimit-Limit", strconv.FormatInt(result.Limit, 10))
		c.Set("RateLimit-Remaining", strconv.FormatInt(remaining, 10))
		c.Set("RateLimit-Reset", strconv.Itoa(int(result.RetryAfter.Seconds())))

		if !result.Allowed {
			retryAfter := int(result.RetryAfter.Seconds())
			if retryAfter < 1 {
				retryAfter = 1
			}
			c.Set(fiber.HeaderRetryAfter, strconv.Itoa(retryAfter))

			return domain.ErrRateLimited.WithMessage(
				"Too many requests. Try again in %d seconds.", retryAfter)
		}

		return c.Next()
	}
}

// rateLimitKey builds the counter key for this caller and scope.
func rateLimitKey(c *fiber.Ctx, scope string) string {
	if userID, err := UserID(c); err == nil {
		return "ratelimit:" + scope + ":user:" + userID.String()
	}
	return "ratelimit:" + scope + ":ip:" + c.IP()
}
