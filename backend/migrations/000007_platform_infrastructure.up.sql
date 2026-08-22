-- ============================================================================
--  000007 — platform infrastructure: idempotency, audit trail, webhook inbox
-- ============================================================================

-- ----------------------------------------------------------------------------
--  Idempotency. Every mutating endpoint accepts an Idempotency-Key header.
--  A repeat of the same key replays the stored response instead of executing
--  again — the difference between a flaky network and a double charge.
-- ----------------------------------------------------------------------------

CREATE TABLE idempotency_keys (
    id              UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    idempotency_key TEXT        NOT NULL,
    endpoint        TEXT        NOT NULL,
    -- SHA-256 of the request body. Same key with a different body is a client
    -- bug and must be rejected loudly (409), never silently replayed.
    request_hash    BYTEA       NOT NULL,
    -- NULL while the original request is still in flight; a concurrent retry
    -- sees the row, finds no response, and is told to back off (409).
    response_status SMALLINT,
    response_body   JSONB,
    locked_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at    TIMESTAMPTZ,
    expires_at      TIMESTAMPTZ NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT idempotency_keys_response_consistency_check
        CHECK ((completed_at IS NULL) = (response_status IS NULL))
);

CREATE UNIQUE INDEX idempotency_keys_user_key_endpoint_key
    ON idempotency_keys (user_id, idempotency_key, endpoint);
CREATE INDEX idempotency_keys_expires_idx ON idempotency_keys (expires_at);

-- ----------------------------------------------------------------------------
--  Audit trail. Append-only, retained independently of the business tables.
-- ----------------------------------------------------------------------------

CREATE TABLE audit_logs (
    id          BIGSERIAL   PRIMARY KEY,
    -- Nullable: failed logins and webhook events have no authenticated user.
    user_id     UUID        REFERENCES users(id) ON DELETE SET NULL,
    actor_type  TEXT        NOT NULL DEFAULT 'user',
    action      TEXT        NOT NULL,
    entity_type TEXT,
    entity_id   TEXT,
    ip_address  INET,
    user_agent  TEXT,
    -- Must never contain PAN, CVV, passwords or raw tokens.
    metadata    JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT audit_logs_actor_type_check
        CHECK (actor_type IN ('user', 'system', 'admin', 'provider'))
);

CREATE INDEX audit_logs_user_created_idx
    ON audit_logs (user_id, created_at DESC) WHERE user_id IS NOT NULL;
CREATE INDEX audit_logs_action_created_idx ON audit_logs (action, created_at DESC);
CREATE INDEX audit_logs_entity_idx
    ON audit_logs (entity_type, entity_id) WHERE entity_type IS NOT NULL;

CREATE TRIGGER audit_logs_no_update
    BEFORE UPDATE ON audit_logs
    FOR EACH ROW EXECUTE FUNCTION forbid_mutation();
CREATE TRIGGER audit_logs_no_delete
    BEFORE DELETE ON audit_logs
    FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

-- ----------------------------------------------------------------------------
--  Webhook inbox. Providers deliver at-least-once and out of order, so events
--  are persisted first, acknowledged immediately, then processed asynchronously
--  with retries. Nothing is dropped because a handler happened to be down.
-- ----------------------------------------------------------------------------

CREATE TABLE webhook_events (
    id              UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    provider        TEXT        NOT NULL,
    -- Provider's own event id; the deduplication anchor.
    external_id     TEXT        NOT NULL,
    event_type      TEXT        NOT NULL,
    payload         JSONB       NOT NULL,
    signature_valid BOOLEAN     NOT NULL,
    status          TEXT        NOT NULL DEFAULT 'pending',
    attempts        SMALLINT    NOT NULL DEFAULT 0,
    last_error      TEXT,
    next_retry_at   TIMESTAMPTZ,
    processed_at    TIMESTAMPTZ,
    received_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT webhook_events_provider_check
        CHECK (provider IN ('mock', 'marqeta', 'stripe', 'fireblocks', 'circle')),
    CONSTRAINT webhook_events_status_check
        CHECK (status IN ('pending', 'processing', 'processed', 'failed', 'rejected')),
    CONSTRAINT webhook_events_processed_consistency_check
        CHECK ((status = 'processed') = (processed_at IS NOT NULL))
);

CREATE UNIQUE INDEX webhook_events_provider_external_key
    ON webhook_events (provider, external_id);
-- Worker claim query: oldest due job first.
CREATE INDEX webhook_events_queue_idx
    ON webhook_events (status, next_retry_at NULLS FIRST)
    WHERE status IN ('pending', 'failed');
