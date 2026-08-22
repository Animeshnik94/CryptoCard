// Package worker runs the background jobs that keep state moving without a
// request to drive them.
//
// Three jobs run: deposits are polled for confirmations, queued webhooks are
// processed, and expired rows are pruned. All three are safe to run in several
// replicas at once — the deposit and webhook paths take row locks, and the
// cleanup job is idempotent by construction.
package worker

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/logger"
	"github.com/cryptocard/backend/internal/provider"
	"github.com/cryptocard/backend/internal/repository"
	"github.com/cryptocard/backend/internal/service"
)

// Config tunes the worker intervals.
type Config struct {
	DepositPollInterval time.Duration
	WebhookPollInterval time.Duration
	CleanupInterval     time.Duration
	BatchSize           int
}

// DefaultConfig returns sensible intervals.
//
// Deposits are polled every 15 seconds: fast enough that a confirmed transfer
// credits promptly, slow enough not to hammer the custodian's rate limit.
func DefaultConfig() Config {
	return Config{
		DepositPollInterval: 15 * time.Second,
		WebhookPollInterval: 2 * time.Second,
		CleanupInterval:     time.Hour,
		BatchSize:           50,
	}
}

// Runner supervises the background jobs.
type Runner struct {
	cfg      Config
	repos    *repository.Registry
	services *service.Set
	log      *slog.Logger

	wg sync.WaitGroup
}

// NewRunner builds the worker runner.
func NewRunner(cfg Config, repos *repository.Registry, services *service.Set, log *slog.Logger) *Runner {
	return &Runner{
		cfg:      cfg,
		repos:    repos,
		services: services,
		log:      logger.Component(log, "worker"),
	}
}

// Start launches every job. It returns immediately; Wait blocks until they stop.
//
// Each job exits when ctx is cancelled, so a shutdown does not leave a
// half-processed deposit behind: the current iteration finishes, the next never
// starts.
func (r *Runner) Start(ctx context.Context) {
	r.run(ctx, "deposit-poller", r.cfg.DepositPollInterval, r.pollDeposits)
	r.run(ctx, "webhook-processor", r.cfg.WebhookPollInterval, r.processWebhooks)
	r.run(ctx, "cleanup", r.cfg.CleanupInterval, r.cleanup)

	r.log.Info("background workers started",
		slog.Duration("deposit_interval", r.cfg.DepositPollInterval),
		slog.Duration("webhook_interval", r.cfg.WebhookPollInterval),
		slog.Duration("cleanup_interval", r.cfg.CleanupInterval))
}

// Wait blocks until every job has stopped.
func (r *Runner) Wait() { r.wg.Wait() }

// run starts one job on a ticker.
func (r *Runner) run(ctx context.Context, name string, interval time.Duration, job func(context.Context) error) {
	r.wg.Add(1)

	go func() {
		defer r.wg.Done()

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		jobLog := r.log.With(slog.String("job", name))

		for {
			select {
			case <-ctx.Done():
				jobLog.Info("worker stopped")
				return

			case <-ticker.C:
				// A panic in one job must not take the process down with it.
				func() {
					defer func() {
						if recovered := recover(); recovered != nil {
							jobLog.Error("worker panicked", slog.Any("panic", recovered))
						}
					}()

					if err := job(ctx); err != nil {
						jobLog.Error("worker iteration failed", slog.String("error", err.Error()))
					}
				}()
			}
		}
	}()
}

// pollDeposits advances confirmations and credits matured deposits.
//
// This is the backstop for a missed webhook, and it is sufficient on its own:
// polling alone will credit every deposit eventually, and the webhook only
// makes it faster.
func (r *Runner) pollDeposits(ctx context.Context) error {
	credited, err := r.services.Deposit.RefreshConfirmations(ctx, r.cfg.BatchSize)
	if err != nil {
		return err
	}

	if credited > 0 {
		r.log.InfoContext(ctx, "deposits credited", slog.Int("count", credited))
	}

	return nil
}

// custodyEvent is the payload shape stored from a custody webhook.
type custodyEvent struct {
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

// processWebhooks drains the webhook inbox.
//
// Events are claimed with SKIP LOCKED, so several replicas each take different
// rows rather than blocking on one another. A failure schedules an exponential
// retry rather than losing the event.
func (r *Runner) processWebhooks(ctx context.Context) error {
	for i := 0; i < r.cfg.BatchSize; i++ {
		processed, err := r.processOneWebhook(ctx)
		if err != nil {
			return err
		}
		if !processed {
			// Queue empty.
			return nil
		}
	}

	return nil
}

// processOneWebhook claims and handles a single event.
func (r *Runner) processOneWebhook(ctx context.Context) (bool, error) {
	var event *domain.WebhookEvent

	err := r.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		claimed, err := r.repos.Webhooks.ClaimNext(ctx, tx)
		if err != nil {
			return err
		}
		event = claimed
		return nil
	})
	if err != nil {
		return false, err
	}
	if event == nil {
		return false, nil
	}

	handleErr := r.handleCustodyEvent(ctx, event)

	txErr := r.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if handleErr == nil {
			return r.repos.Webhooks.MarkProcessed(ctx, tx, event.ID, time.Now().UTC())
		}

		nextRetry := time.Now().UTC().Add(event.NextBackoff())
		return r.repos.Webhooks.MarkFailed(ctx, tx, event.ID, handleErr.Error(), nextRetry)
	})
	if txErr != nil {
		return true, txErr
	}

	if handleErr != nil {
		r.log.WarnContext(ctx, "webhook processing failed, retry scheduled",
			slog.String("event_id", event.ExternalID),
			slog.Int("attempts", event.Attempts),
			slog.String("error", handleErr.Error()))
	}

	return true, nil
}

// handleCustodyEvent turns a stored event into a recorded deposit.
func (r *Runner) handleCustodyEvent(ctx context.Context, event *domain.WebhookEvent) error {
	raw, err := json.Marshal(event.Payload)
	if err != nil {
		return err
	}

	var payload custodyEvent
	if err := json.Unmarshal(raw, &payload); err != nil {
		return err
	}

	// Only transfer notifications move money. Anything else is recorded and
	// acknowledged without action.
	if payload.EventType != "deposit.detected" && payload.EventType != "deposit.confirmed" {
		return nil
	}

	asset, err := domain.ParseAssetCode(payload.Asset)
	if err != nil {
		return err
	}

	network, err := domain.ParseNetwork(payload.Network)
	if err != nil {
		return err
	}

	amount, err := domain.ParseMoney(payload.Amount, asset)
	if err != nil {
		return err
	}

	deposit, err := r.services.Deposit.RecordTransfer(ctx, provider.ObservedTransfer{
		Network:       network,
		Asset:         asset,
		ToAddress:     payload.ToAddress,
		FromAddress:   payload.FromAddress,
		Amount:        amount,
		TxHash:        payload.TxHash,
		OutputIndex:   payload.OutputIndex,
		Confirmations: payload.Confirmations,
		ObservedAt:    event.ReceivedAt,
	})
	if err != nil {
		return err
	}

	// Credit straight away when the notification already carries enough
	// confirmations, rather than waiting for the next poll.
	if deposit.IsConfirmed() {
		if _, err := r.services.Deposit.CreditIfConfirmed(ctx, deposit.ID); err != nil {
			return err
		}
	}

	return nil
}

// cleanup prunes rows that have outlived their purpose.
//
// Expired refresh tokens and used idempotency keys accumulate forever
// otherwise. Neither is needed once past its window, and both are indexed on
// the column being pruned so the delete stays cheap.
func (r *Runner) cleanup(ctx context.Context) error {
	now := time.Now().UTC()

	tokens, err := r.repos.RefreshTokens.DeleteExpired(ctx, now)
	if err != nil {
		return err
	}

	keys, err := r.repos.Idempotency.DeleteExpired(ctx, now)
	if err != nil {
		return err
	}

	if tokens > 0 || keys > 0 {
		r.log.InfoContext(ctx, "pruned expired records",
			slog.Int64("refresh_tokens", tokens),
			slog.Int64("idempotency_keys", keys))
	}

	return nil
}
