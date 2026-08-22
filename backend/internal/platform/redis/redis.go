// Package redis provides the shared Redis client used for rate limiting,
// idempotency locks and short-lived quote caching.
//
// Nothing authoritative lives here: Redis is a cache and a coordination
// primitive. If it goes down the service degrades, it does not lose money.
package redis

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/cryptocard/backend/internal/config"
)

// Client wraps the go-redis client with the helpers the services need.
type Client struct {
	*goredis.Client
	log *slog.Logger
}

// ErrNotFound is returned when a key is absent, hiding the go-redis sentinel
// from callers.
var ErrNotFound = errors.New("redis: key not found")

// Open connects to Redis and verifies the connection.
func Open(ctx context.Context, cfg config.RedisConfig, log *slog.Logger) (*Client, error) {
	client := goredis.NewClient(&goredis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
		// A rate-limit check must never become the slowest part of a request.
		DialTimeout:  5 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
		PoolSize:     20,
		MinIdleConns: 5,
	})

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		return nil, fmt.Errorf("redis: ping %s: %w", cfg.Addr, err)
	}

	log.Info("connected to redis",
		slog.String("addr", cfg.Addr),
		slog.Int("db", cfg.DB),
	)

	return &Client{Client: client, log: log}, nil
}

// Close releases the connection pool.
func (c *Client) Close() error { return c.Client.Close() }

// Ping checks liveness for the health endpoint.
func (c *Client) Ping(ctx context.Context) error {
	return c.Client.Ping(ctx).Err()
}

// slidingWindowScript increments a counter and sets its expiry atomically.
//
// Doing this as INCR followed by EXPIRE has a real race: if the process dies
// between the two commands the key never expires and the caller is locked out
// permanently. A Lua script executes as one atomic unit on the server.
var slidingWindowScript = goredis.NewScript(`
local current = redis.call("INCR", KEYS[1])
if current == 1 then
    redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
local ttl = redis.call("PTTL", KEYS[1])
return {current, ttl}
`)

// RateLimitResult describes the outcome of one rate-limit check.
type RateLimitResult struct {
	Allowed    bool
	Count      int64
	Limit      int64
	RetryAfter time.Duration
}

// Allow increments the counter for key and reports whether the caller is
// within limit for the current window.
//
// On a Redis failure it fails open: a cache outage must not take authentication
// offline. The trade-off is deliberate and worth stating — a brief window of
// unthrottled requests is preferable to a full outage, and the per-account
// lockout in the users table still applies.
func (c *Client) Allow(ctx context.Context, key string, limit int64, window time.Duration) (RateLimitResult, error) {
	res, err := slidingWindowScript.Run(ctx, c.Client, []string{key}, window.Milliseconds()).Result()
	if err != nil {
		c.log.WarnContext(ctx, "rate limiter unavailable, failing open",
			slog.String("error", err.Error()),
			slog.String("key", key),
		)
		return RateLimitResult{Allowed: true, Limit: limit}, nil
	}

	values, ok := res.([]any)
	if !ok || len(values) != 2 {
		return RateLimitResult{Allowed: true, Limit: limit}, nil
	}

	count, _ := values[0].(int64)
	ttlMS, _ := values[1].(int64)

	retryAfter := time.Duration(0)
	if ttlMS > 0 {
		retryAfter = time.Duration(ttlMS) * time.Millisecond
	}

	return RateLimitResult{
		Allowed:    count <= limit,
		Count:      count,
		Limit:      limit,
		RetryAfter: retryAfter,
	}, nil
}

// AcquireLock takes a short-lived exclusive lock, returning false when another
// holder has it. Used to stop two concurrent requests from processing the same
// idempotency key or the same deposit at once.
func (c *Client) AcquireLock(ctx context.Context, key, holder string, ttl time.Duration) (bool, error) {
	ok, err := c.SetNX(ctx, key, holder, ttl).Result()
	if err != nil {
		return false, fmt.Errorf("redis: acquire lock %q: %w", key, err)
	}
	return ok, nil
}

// releaseLockScript deletes a lock only if this holder still owns it, so a
// caller whose lock already expired cannot delete someone else's.
var releaseLockScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
    return redis.call("DEL", KEYS[1])
end
return 0
`)

// ReleaseLock releases a lock previously taken by holder.
func (c *Client) ReleaseLock(ctx context.Context, key, holder string) error {
	if err := releaseLockScript.Run(ctx, c.Client, []string{key}, holder).Err(); err != nil &&
		!errors.Is(err, goredis.Nil) {
		return fmt.Errorf("redis: release lock %q: %w", key, err)
	}
	return nil
}

// GetString reads a string value, returning ErrNotFound when the key is absent.
func (c *Client) GetString(ctx context.Context, key string) (string, error) {
	value, err := c.Get(ctx, key).Result()
	if errors.Is(err, goredis.Nil) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("redis: get %q: %w", key, err)
	}
	return value, nil
}

// SetString writes a string value with an expiry.
func (c *Client) SetString(ctx context.Context, key, value string, ttl time.Duration) error {
	if err := c.Set(ctx, key, value, ttl).Err(); err != nil {
		return fmt.Errorf("redis: set %q: %w", key, err)
	}
	return nil
}
