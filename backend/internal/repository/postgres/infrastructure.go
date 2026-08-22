package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/repository"
)

// ---------------------------------------------------------------------------
// Idempotency
// ---------------------------------------------------------------------------

// idempotencyRepository backs the Idempotency-Key header.
type idempotencyRepository struct {
	base
}

// idempotencyRow mirrors the idempotency_keys table.
type idempotencyRow struct {
	ID             uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID         uuid.UUID `gorm:"type:uuid;not null"`
	IdempotencyKey string    `gorm:"type:text;not null"`
	Endpoint       string    `gorm:"type:text;not null"`
	RequestHash    []byte    `gorm:"type:bytea;not null"`
	ResponseStatus *int      `gorm:"type:smallint"`
	ResponseBody   []byte    `gorm:"type:jsonb"`
	LockedAt       time.Time
	CompletedAt    *time.Time
	ExpiresAt      time.Time
	CreatedAt      time.Time
}

// TableName pins the table name.
func (idempotencyRow) TableName() string { return "idempotency_keys" }

// Claim reserves a key for this request.
//
// The insert either wins (claimed) or hits the unique index, in which case the
// existing row is read back. That single round trip is what makes the claim
// atomic: two simultaneous retries of the same request cannot both proceed.
func (r *idempotencyRepository) Claim(
	ctx context.Context,
	userID uuid.UUID,
	key, endpoint string,
	requestHash []byte,
	ttl time.Duration,
) (*repository.IdempotencyRecord, bool, error) {
	now := time.Now().UTC()

	row := idempotencyRow{
		UserID:         userID,
		IdempotencyKey: key,
		Endpoint:       endpoint,
		RequestHash:    requestHash,
		LockedAt:       now,
		ExpiresAt:      now.Add(ttl),
	}

	result := r.conn(ctx, nil).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "user_id"}, {Name: "idempotency_key"}, {Name: "endpoint"},
			},
			DoNothing: true,
		}).
		Create(&row)

	if result.Error != nil {
		return nil, false, translate(result.Error, "idempotency: claim")
	}

	if result.RowsAffected == 1 {
		return nil, true, nil
	}

	// Someone already holds this key. Read what they stored.
	var existing idempotencyRow
	err := r.conn(ctx, nil).
		Where("user_id = ? AND idempotency_key = ? AND endpoint = ?", userID, key, endpoint).
		Take(&existing).Error
	if err != nil {
		if pgNoRows(err) {
			// The holder's key expired and was pruned between the two queries.
			// Treating this as unclaimed lets the caller retry cleanly.
			return nil, false, domain.ErrIdempotencyInProgress
		}
		return nil, false, translate(err, "idempotency: read existing claim")
	}

	return &repository.IdempotencyRecord{
		Key:            existing.IdempotencyKey,
		Endpoint:       existing.Endpoint,
		RequestHash:    existing.RequestHash,
		ResponseStatus: existing.ResponseStatus,
		ResponseBody:   existing.ResponseBody,
		CompletedAt:    existing.CompletedAt,
	}, false, nil
}

// Complete stores the response so a later retry replays it verbatim.
func (r *idempotencyRepository) Complete(
	ctx context.Context,
	userID uuid.UUID,
	key, endpoint string,
	status int,
	body []byte,
) error {
	now := time.Now().UTC()

	// jsonb rejects an empty value, so store an explicit null object.
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte("null")
	}
	if !json.Valid(body) {
		return domain.ErrInternal.WithMessage("idempotency: response body is not valid JSON")
	}

	result := r.conn(ctx, nil).
		Model(&idempotencyRow{}).
		Where("user_id = ? AND idempotency_key = ? AND endpoint = ?", userID, key, endpoint).
		Updates(map[string]any{
			"response_status": status,
			"response_body":   body,
			"completed_at":    now,
		})

	if result.Error != nil {
		return translate(result.Error, "idempotency: complete")
	}
	return nil
}

// Release drops a claim whose request failed before producing a response.
func (r *idempotencyRepository) Release(ctx context.Context, userID uuid.UUID, key, endpoint string) error {
	err := r.conn(ctx, nil).
		Where("user_id = ? AND idempotency_key = ? AND endpoint = ? AND completed_at IS NULL",
			userID, key, endpoint).
		Delete(&idempotencyRow{}).Error
	if err != nil {
		return translate(err, "idempotency: release")
	}
	return nil
}

// DeleteExpired prunes keys past their retention window.
func (r *idempotencyRepository) DeleteExpired(ctx context.Context, before time.Time) (int64, error) {
	result := r.conn(ctx, nil).Where("expires_at < ?", before).Delete(&idempotencyRow{})
	if result.Error != nil {
		return 0, translate(result.Error, "idempotency: delete expired")
	}
	return result.RowsAffected, nil
}

// ---------------------------------------------------------------------------
// Audit trail
// ---------------------------------------------------------------------------

// auditRepository appends to the audit trail.
type auditRepository struct {
	base
}

// Append writes one audit entry.
//
// There is no Update or Delete, and there could not be: the table rejects both
// with a trigger.
func (r *auditRepository) Append(ctx context.Context, tx *gorm.DB, entry *domain.AuditEntry) error {
	if err := r.conn(ctx, tx).Create(entry).Error; err != nil {
		return translate(err, "audit: append")
	}
	return nil
}

// ListForUser returns a user's audit trail, newest first.
func (r *auditRepository) ListForUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]domain.AuditEntry, error) {
	var entries []domain.AuditEntry

	err := r.conn(ctx, nil).
		Where("user_id = ?", userID).
		Order("created_at DESC, id DESC").
		Limit(clampLimit(limit)).
		Offset(max(offset, 0)).
		Find(&entries).Error
	if err != nil {
		return nil, translate(err, "audit: list for user")
	}

	return entries, nil
}

// ---------------------------------------------------------------------------
// Webhook inbox
// ---------------------------------------------------------------------------

// webhookRepository backs the provider webhook inbox.
type webhookRepository struct {
	base
}

// Store persists an inbound event.
//
// It returns false when the provider's event id has already been recorded,
// which is the deduplication point for at-least-once delivery. The caller
// acknowledges either way: replying 200 to a duplicate stops the provider
// retrying forever.
func (r *webhookRepository) Store(ctx context.Context, event *domain.WebhookEvent) (bool, error) {
	result := r.conn(ctx, nil).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "provider"}, {Name: "external_id"}},
			DoNothing: true,
		}).
		Create(event)

	if result.Error != nil {
		return false, translate(result.Error, "webhook: store")
	}

	return result.RowsAffected == 1, nil
}

// ClaimNext takes the oldest due event for processing.
//
// SKIP LOCKED is what makes this a work queue: several workers can run the same
// query concurrently and each takes a different row instead of blocking on the
// one another worker already holds.
func (r *webhookRepository) ClaimNext(ctx context.Context, tx *gorm.DB) (*domain.WebhookEvent, error) {
	if tx == nil {
		return nil, domain.ErrInternal.WithMessage("webhook: ClaimNext requires a transaction")
	}

	now := time.Now().UTC()

	var event domain.WebhookEvent
	err := tx.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
		Where("status = ? OR (status = ? AND next_retry_at <= ?)",
			domain.WebhookPending, domain.WebhookFailed, now).
		Order("received_at ASC").
		Take(&event).Error
	if err != nil {
		if pgNoRows(err) {
			// An empty queue is the normal state, not a failure.
			return nil, nil
		}
		return nil, translate(err, "webhook: claim next")
	}

	err = tx.WithContext(ctx).
		Model(&domain.WebhookEvent{}).
		Where("id = ?", event.ID).
		Updates(map[string]any{
			"status":   domain.WebhookProcessing,
			"attempts": gorm.Expr("attempts + 1"),
		}).Error
	if err != nil {
		return nil, translate(err, "webhook: mark processing")
	}

	event.Status = domain.WebhookProcessing
	event.Attempts++

	return &event, nil
}

// MarkProcessed records a successful handling.
func (r *webhookRepository) MarkProcessed(ctx context.Context, tx *gorm.DB, id uuid.UUID, at time.Time) error {
	err := r.conn(ctx, tx).
		Model(&domain.WebhookEvent{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status":        domain.WebhookProcessed,
			"processed_at":  at,
			"next_retry_at": nil,
			"last_error":    nil,
		}).Error
	if err != nil {
		return translate(err, "webhook: mark processed")
	}
	return nil
}

// MarkFailed records a failed attempt and schedules the retry.
func (r *webhookRepository) MarkFailed(ctx context.Context, tx *gorm.DB, id uuid.UUID, reason string, nextRetryAt time.Time) error {
	err := r.conn(ctx, tx).
		Model(&domain.WebhookEvent{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status":        domain.WebhookFailed,
			"last_error":    reason,
			"next_retry_at": nextRetryAt,
		}).Error
	if err != nil {
		return translate(err, "webhook: mark failed")
	}
	return nil
}
