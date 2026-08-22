package handler

import (
	"encoding/json"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/logger"
	pgplatform "github.com/cryptocard/backend/internal/platform/postgres"
	"github.com/cryptocard/backend/internal/platform/redis"
	"github.com/cryptocard/backend/internal/platform/validator"
	"github.com/cryptocard/backend/internal/provider"
	"github.com/cryptocard/backend/internal/repository"
	"github.com/cryptocard/backend/internal/service"
	"github.com/cryptocard/backend/internal/transport/http/dto"
)

// BuildInfo identifies the running binary, stamped in at link time.
type BuildInfo struct {
	Version string
	Commit  string
	Started time.Time
}

// SystemHandler serves health and readiness.
type SystemHandler struct {
	db    *pgplatform.DB
	redis *redis.Client
	build BuildInfo
}

// NewSystemHandler builds the system handler.
func NewSystemHandler(db *pgplatform.DB, redisClient *redis.Client, build BuildInfo) *SystemHandler {
	return &SystemHandler{db: db, redis: redisClient, build: build}
}

// Live handles GET /health.
//
// Liveness only: the process is running and can serve. It deliberately does not
// touch the database — a liveness probe that fails during a brief database
// blip would have the orchestrator kill and restart a perfectly healthy
// process, turning a recoverable outage into a crash loop.
func (h *SystemHandler) Live(c *fiber.Ctx) error {
	return c.Status(fiber.StatusOK).JSON(dto.HealthResponse{
		Status:     "ok",
		Version:    h.build.Version,
		Commit:     h.build.Commit,
		UptimeSecs: int64(time.Since(h.build.Started).Seconds()),
	})
}

// Ready handles GET /ready.
//
// Readiness checks the dependencies, because a process that cannot reach its
// database should be taken out of the load balancer rotation even though it is
// alive and should not be restarted.
func (h *SystemHandler) Ready(c *fiber.Ctx) error {
	ctx, cancel := contextWithTimeout(c, 3*time.Second)
	defer cancel()

	dependencies := map[string]string{}
	status := "ok"

	if err := h.db.Ping(ctx); err != nil {
		dependencies["postgres"] = "unavailable"
		status = "degraded"
	} else {
		dependencies["postgres"] = "ok"
	}

	if err := h.redis.Ping(ctx); err != nil {
		// Redis backs rate limiting and idempotency, both of which fail open.
		// The service still works without it, so this is degraded, not down.
		dependencies["redis"] = "unavailable"
		if status == "ok" {
			status = "degraded"
		}
	} else {
		dependencies["redis"] = "ok"
	}

	code := fiber.StatusOK
	if dependencies["postgres"] != "ok" {
		code = fiber.StatusServiceUnavailable
		status = "unavailable"
	}

	return c.Status(code).JSON(dto.HealthResponse{
		Status:       status,
		Version:      h.build.Version,
		Commit:       h.build.Commit,
		UptimeSecs:   int64(time.Since(h.build.Started).Seconds()),
		Dependencies: dependencies,
	})
}

// ---------------------------------------------------------------------------
// Webhooks
// ---------------------------------------------------------------------------

// WebhookHandler receives provider notifications.
type WebhookHandler struct {
	base
	repos     *repository.Registry
	custodian provider.Custodian
	deposits  *service.DepositService
	log       *slog.Logger
}

// NewWebhookHandler builds the webhook handler.
func NewWebhookHandler(
	repos *repository.Registry,
	custodian provider.Custodian,
	deposits *service.DepositService,
	log *slog.Logger,
	val *validator.Validator,
) *WebhookHandler {
	return &WebhookHandler{
		base:      base{validator: val},
		repos:     repos,
		custodian: custodian,
		deposits:  deposits,
		log:       logger.Component(log, "webhook"),
	}
}

// custodyWebhookPayload is the notification shape the custodian sends.
type custodyWebhookPayload struct {
	EventID       string `json:"event_id"`
	EventType     string `json:"event_type"`
	Network       string `json:"network"`
	Asset         string `json:"asset"`
	ToAddress     string `json:"to_address"`
	FromAddress   string `json:"from_address"`
	Amount        string `json:"amount"`
	TxHash        string `json:"tx_hash"`
	OutputIndex   int    `json:"output_index"`
	Confirmations int    `json:"confirmations"`
}

// Custody handles POST /v1/webhooks/custody.
//
// Two things matter here and both are non-negotiable.
//
// First, the signature is verified before the payload is looked at. An
// unauthenticated webhook on this endpoint would let anyone credit any balance,
// which is the single most valuable thing an attacker could do to this system.
//
// Second, the event is persisted and acknowledged immediately, then processed
// separately. Providers deliver at least once, out of order, and retry on any
// non-2xx. Doing the work inline would mean a slow ledger write turns into a
// provider retry storm, and a transient failure loses the event entirely.
func (h *WebhookHandler) Custody(c *fiber.Ctx) error {
	body := c.Body()
	signature := c.Get("X-Signature")

	if !h.custodian.VerifyWebhook(body, signature) {
		h.log.WarnContext(c.UserContext(), "rejected webhook with invalid signature",
			slog.String(logger.KeyProvider, string(h.custodian.Name())),
			slog.String("remote_ip", c.IP()))

		// Record the rejection: a burst of these is an attack in progress.
		h.storeRejected(c, body)

		return domain.ErrUnauthorized.WithMessage("The webhook signature is not valid.")
	}

	var payload custodyWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return domain.NewError(domain.CodeMalformedJSON,
			"The webhook body is not valid JSON.").WithCause(err)
	}

	if payload.EventID == "" {
		return domain.ErrValidation.WithMessage("event_id is required.")
	}

	var raw domain.JSONMap
	if err := json.Unmarshal(body, &raw); err != nil {
		raw = domain.JSONMap{}
	}

	event := &domain.WebhookEvent{
		ID:             uuid.New(),
		Provider:       string(h.custodian.Name()),
		ExternalID:     payload.EventID,
		EventType:      payload.EventType,
		Payload:        raw,
		SignatureValid: true,
		Status:         domain.WebhookPending,
	}

	stored, err := h.repos.Webhooks.Store(c.UserContext(), event)
	if err != nil {
		return err
	}

	if !stored {
		// Already seen. Acknowledging stops the provider retrying forever, and
		// the original event is already queued or processed.
		return c.SendStatus(fiber.StatusOK)
	}

	// Accepted for processing, not processed. The worker picks it up.
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
		"received": true,
		"event_id": payload.EventID,
	})
}

// storeRejected records a webhook that failed signature verification.
//
// Kept for investigation and never acted on. A failure to store must not turn
// into a 500, since that would tell an attacker probing signatures that
// something different happened.
func (h *WebhookHandler) storeRejected(c *fiber.Ctx, body []byte) {
	var raw domain.JSONMap
	if err := json.Unmarshal(body, &raw); err != nil {
		raw = domain.JSONMap{"unparseable": true}
	}

	event := &domain.WebhookEvent{
		ID:             uuid.New(),
		Provider:       string(h.custodian.Name()),
		ExternalID:     "rejected-" + uuid.NewString(),
		EventType:      "signature.invalid",
		Payload:        raw,
		SignatureValid: false,
		Status:         domain.WebhookRejected,
	}

	if _, err := h.repos.Webhooks.Store(c.UserContext(), event); err != nil {
		h.log.ErrorContext(c.UserContext(), "could not record rejected webhook",
			slog.String("error", err.Error()))
	}
}
