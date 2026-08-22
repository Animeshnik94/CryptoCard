-- ============================================================================
--  000002 — identity: users, profiles, federated logins, refresh tokens
-- ============================================================================

CREATE TABLE users (
    id              UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    email           CITEXT      NOT NULL,
    -- NULL for federated-only accounts (Sign in with Apple / Google).
    password_hash   TEXT,
    phone           TEXT,
    status          TEXT        NOT NULL DEFAULT 'pending_verification',
    kyc_level       SMALLINT    NOT NULL DEFAULT 0,
    email_verified_at TIMESTAMPTZ,
    last_login_at   TIMESTAMPTZ,
    -- Brute-force throttling, evaluated alongside the Redis rate limiter.
    failed_login_count SMALLINT NOT NULL DEFAULT 0,
    locked_until    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at      TIMESTAMPTZ,

    CONSTRAINT users_status_check
        CHECK (status IN ('pending_verification', 'active', 'suspended', 'closed')),
    CONSTRAINT users_kyc_level_check
        CHECK (kyc_level BETWEEN 0 AND 3),
    CONSTRAINT users_email_format_check
        CHECK (email ~ '^[^@[:space:]]+@[^@[:space:]]+\.[^@[:space:]]+$')
);

-- Partial unique index: a soft-deleted account frees its email for re-signup.
CREATE UNIQUE INDEX users_email_active_key
    ON users (email) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX users_phone_active_key
    ON users (phone) WHERE phone IS NOT NULL AND deleted_at IS NULL;
CREATE INDEX users_status_idx ON users (status) WHERE deleted_at IS NULL;

CREATE TRIGGER users_set_updated_at
    BEFORE UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ----------------------------------------------------------------------------

CREATE TABLE user_profiles (
    user_id       UUID        PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    first_name    TEXT,
    last_name     TEXT,
    date_of_birth DATE,
    country_code  CHAR(2),
    avatar_url    TEXT,
    -- Display currency for the Home balance. Settlement currency is separate.
    display_currency CHAR(3) NOT NULL DEFAULT 'EUR',
    locale        TEXT        NOT NULL DEFAULT 'en',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT user_profiles_display_currency_check
        CHECK (display_currency IN ('EUR', 'USD', 'GBP')),
    CONSTRAINT user_profiles_country_code_check
        CHECK (country_code IS NULL OR country_code ~ '^[A-Z]{2}$')
);

CREATE TRIGGER user_profiles_set_updated_at
    BEFORE UPDATE ON user_profiles
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ----------------------------------------------------------------------------

CREATE TABLE oauth_identities (
    id           UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider     TEXT        NOT NULL,
    -- Stable provider subject claim ("sub"). Never the email: Apple lets users
    -- rotate a private relay address, which would orphan the account.
    provider_uid TEXT        NOT NULL,
    email        CITEXT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT oauth_identities_provider_check
        CHECK (provider IN ('apple', 'google'))
);

CREATE UNIQUE INDEX oauth_identities_provider_uid_key
    ON oauth_identities (provider, provider_uid);
CREATE INDEX oauth_identities_user_id_idx ON oauth_identities (user_id);

-- ----------------------------------------------------------------------------

CREATE TABLE refresh_tokens (
    id          UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- SHA-256 of the opaque token. The plaintext never touches the database,
    -- so a database dump alone cannot be replayed against the API.
    token_hash  BYTEA       NOT NULL,
    -- Rotation chain: the token this one replaced. Reuse of a rotated token is
    -- a theft signal and revokes the entire family.
    parent_id   UUID        REFERENCES refresh_tokens(id) ON DELETE SET NULL,
    family_id   UUID        NOT NULL,
    user_agent  TEXT,
    ip_address  INET,
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX refresh_tokens_hash_key ON refresh_tokens (token_hash);
CREATE INDEX refresh_tokens_user_active_idx
    ON refresh_tokens (user_id) WHERE revoked_at IS NULL;
CREATE INDEX refresh_tokens_family_idx ON refresh_tokens (family_id);
CREATE INDEX refresh_tokens_expires_at_idx ON refresh_tokens (expires_at);
