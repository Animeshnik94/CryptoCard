package domain

import (
	"net"
	"time"

	"github.com/google/uuid"
)

// ActorType says who performed an audited action.
type ActorType string

const (
	ActorUser     ActorType = "user"
	ActorSystem   ActorType = "system"
	ActorAdmin    ActorType = "admin"
	ActorProvider ActorType = "provider"
)

// Audited action names. Keeping them as constants means a query for
// "auth.login.failed" finds every occurrence, forever.
const (
	ActionLoginSucceeded    = "auth.login.succeeded"
	ActionLoginFailed       = "auth.login.failed"
	ActionAccountLocked     = "auth.account.locked"
	ActionRegistered        = "auth.registered"
	ActionTokenRefreshed    = "auth.token.refreshed"
	ActionTokenReuseDetect  = "auth.token.reuse_detected"
	ActionLoggedOut         = "auth.logout"
	ActionPasswordChanged   = "auth.password.changed"
	ActionCardIssued        = "card.issued"
	ActionCardFrozen        = "card.frozen"
	ActionCardUnfrozen      = "card.unfrozen"
	ActionCardTerminated    = "card.terminated"
	ActionCardDetailsViewed = "card.details.viewed"
	ActionCardLimitsChanged = "card.limits.changed"
	ActionDepositDetected   = "deposit.detected"
	ActionDepositCredited   = "deposit.credited"
	ActionQuoteIssued       = "quote.issued"
	ActionPaymentExecuted   = "payment.executed"
	ActionPaymentDeclined   = "payment.declined"
	ActionProfileUpdated    = "profile.updated"
	ActionWebhookReceived   = "webhook.received"
	ActionWebhookRejected   = "webhook.rejected"
)

// AuditEntry is one immutable record of something that happened.
//
// Metadata must never carry a PAN, CVV, password or token: the audit table is
// queryable and ends up in backups like any other.
type AuditEntry struct {
	ID         int64      `gorm:"primaryKey;autoIncrement"`
	UserID     *uuid.UUID `gorm:"type:uuid"`
	ActorType  ActorType  `gorm:"type:text;not null;default:user"`
	Action     string     `gorm:"type:text;not null"`
	EntityType *string    `gorm:"type:text"`
	EntityID   *string    `gorm:"type:text"`
	IPAddress  *IPAddress `gorm:"type:inet"`
	UserAgent  *string    `gorm:"type:text"`
	Metadata   JSONMap    `gorm:"type:jsonb;not null;default:'{}'"`
	CreatedAt  time.Time
}

// TableName pins the table name.
func (AuditEntry) TableName() string { return "audit_logs" }

// NewAuditEntry builds an entry attributed to a user.
func NewAuditEntry(userID uuid.UUID, action string) *AuditEntry {
	return &AuditEntry{
		UserID:    &userID,
		ActorType: ActorUser,
		Action:    action,
		Metadata:  JSONMap{},
	}
}

// NewSystemAuditEntry builds an entry for an action with no signed-in user,
// such as a webhook or a scheduled job.
func NewSystemAuditEntry(action string) *AuditEntry {
	return &AuditEntry{
		ActorType: ActorSystem,
		Action:    action,
		Metadata:  JSONMap{},
	}
}

// WithEntity records which object the action touched.
func (e *AuditEntry) WithEntity(entityType string, entityID string) *AuditEntry {
	e.EntityType = &entityType
	e.EntityID = &entityID
	return e
}

// WithRequest records where the action came from.
func (e *AuditEntry) WithRequest(ip net.IP, userAgent string) *AuditEntry {
	if address := NewIPAddress(ip); address != nil {
		e.IPAddress = address
	}
	if userAgent != "" {
		e.UserAgent = &userAgent
	}
	return e
}

// WithMetadata attaches contextual detail.
func (e *AuditEntry) WithMetadata(metadata JSONMap) *AuditEntry {
	e.Metadata.Merge(metadata)
	return e
}

// WebhookStatus tracks an inbound provider event through processing.
type WebhookStatus string

const (
	WebhookPending    WebhookStatus = "pending"
	WebhookProcessing WebhookStatus = "processing"
	WebhookProcessed  WebhookStatus = "processed"
	WebhookFailed     WebhookStatus = "failed"
	// WebhookRejected means the signature did not verify. The event is kept
	// for investigation but never acted on.
	WebhookRejected WebhookStatus = "rejected"
)

// WebhookEvent is one inbound provider notification.
//
// Events are persisted before they are processed and acknowledged immediately.
// Providers deliver at least once and out of order, so processing is a separate,
// retried step rather than something done inline in the HTTP handler.
type WebhookEvent struct {
	ID             uuid.UUID     `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	Provider       string        `gorm:"type:text;not null"`
	ExternalID     string        `gorm:"type:text;not null"`
	EventType      string        `gorm:"type:text;not null"`
	Payload        JSONMap       `gorm:"type:jsonb;not null"`
	SignatureValid bool          `gorm:"not null"`
	Status         WebhookStatus `gorm:"type:text;not null;default:pending"`
	Attempts       int           `gorm:"type:smallint;not null;default:0"`
	LastError      *string       `gorm:"type:text"`
	NextRetryAt    *time.Time
	ProcessedAt    *time.Time
	ReceivedAt     time.Time
}

// TableName pins the table name.
func (WebhookEvent) TableName() string { return "webhook_events" }

// maxWebhookAttempts is how many times processing is retried before the event
// is parked for manual review.
const maxWebhookAttempts = 8

// CanRetry reports whether another processing attempt is worthwhile.
func (e *WebhookEvent) CanRetry() bool {
	return e.Status == WebhookFailed && e.Attempts < maxWebhookAttempts
}

// NextBackoff returns the delay before the next attempt, doubling each time and
// capped at an hour. Retrying a provider outage every second only makes it worse.
func (e *WebhookEvent) NextBackoff() time.Duration {
	backoff := time.Duration(1<<uint(e.Attempts)) * time.Second
	if backoff > time.Hour {
		return time.Hour
	}
	return backoff
}
