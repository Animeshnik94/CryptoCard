-- ============================================================================
--  000005 — crypto deposits: per-user addresses and observed on-chain credits
-- ============================================================================

CREATE TABLE deposit_addresses (
    id           UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      UUID        NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    asset_code   TEXT        NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    network      TEXT        NOT NULL,
    address      TEXT        NOT NULL,
    -- Some chains (TRON memo, Solana reference) need a secondary tag.
    address_tag  TEXT,
    provider     TEXT        NOT NULL,
    provider_ref TEXT,
    is_active    BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT deposit_addresses_network_check
        CHECK (network IN ('ethereum', 'polygon', 'arbitrum', 'base', 'tron', 'solana')),
    CONSTRAINT deposit_addresses_provider_check
        CHECK (provider IN ('mock', 'fireblocks', 'circle'))
);

-- One address is unique on its chain, globally.
CREATE UNIQUE INDEX deposit_addresses_network_address_key
    ON deposit_addresses (network, address);
-- One active address per (user, asset, network); rotation deactivates the old.
CREATE UNIQUE INDEX deposit_addresses_active_key
    ON deposit_addresses (user_id, asset_code, network) WHERE is_active;

-- ----------------------------------------------------------------------------

CREATE TABLE deposits (
    id                     UUID           PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id                UUID           NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    deposit_address_id     UUID           REFERENCES deposit_addresses(id) ON DELETE SET NULL,
    asset_code             TEXT           NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    network                TEXT           NOT NULL,
    amount                 NUMERIC(38,18) NOT NULL,
    tx_hash                TEXT           NOT NULL,
    -- Index of the transfer inside the transaction; one tx can carry several.
    output_index           INTEGER        NOT NULL DEFAULT 0,
    from_address           TEXT,
    confirmations          INTEGER        NOT NULL DEFAULT 0,
    required_confirmations INTEGER        NOT NULL,
    status                 TEXT           NOT NULL DEFAULT 'detected',
    -- Ledger group that credited the user; NULL until confirmed and credited.
    entry_group_id         UUID,
    credited_at            TIMESTAMPTZ,
    failure_reason         TEXT,
    created_at             TIMESTAMPTZ    NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ    NOT NULL DEFAULT NOW(),

    CONSTRAINT deposits_amount_positive_check CHECK (amount > 0),
    CONSTRAINT deposits_network_check
        CHECK (network IN ('ethereum', 'polygon', 'arbitrum', 'base', 'tron', 'solana')),
    CONSTRAINT deposits_status_check
        CHECK (status IN ('detected', 'confirming', 'credited', 'failed', 'orphaned')),
    CONSTRAINT deposits_confirmations_check
        CHECK (confirmations >= 0 AND required_confirmations > 0),
    -- Crediting and its ledger group are inseparable.
    CONSTRAINT deposits_credited_consistency_check
        CHECK ((status = 'credited') = (credited_at IS NOT NULL AND entry_group_id IS NOT NULL))
);

-- The replay guard: a chain reorg or a duplicated webhook cannot double-credit.
CREATE UNIQUE INDEX deposits_chain_identity_key
    ON deposits (network, tx_hash, output_index);
CREATE INDEX deposits_user_created_idx ON deposits (user_id, created_at DESC);
CREATE INDEX deposits_pending_idx
    ON deposits (status, updated_at) WHERE status IN ('detected', 'confirming');

CREATE TRIGGER deposits_set_updated_at
    BEFORE UPDATE ON deposits
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
