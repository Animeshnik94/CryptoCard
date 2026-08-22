-- ============================================================================
--  000006 — transactions, fee breakdown, price quotes, FX rate history
--
--  A `transaction` is the user-facing history item. A card payment moves
--  through one row: authorized -> settled (or -> declined / -> reversed).
--  The money movement itself always lives in ledger_entries, joined by
--  entry_group_id; this table is the human-readable projection over it.
-- ============================================================================

CREATE TABLE transactions (
    id                    UUID           PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id               UUID           NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    card_id               UUID           REFERENCES cards(id) ON DELETE SET NULL,
    deposit_id            UUID           REFERENCES deposits(id) ON DELETE SET NULL,

    type                  TEXT           NOT NULL,
    status                TEXT           NOT NULL,
    -- 'in' increases the user's holdings, 'out' decreases them.
    direction             TEXT           NOT NULL,

    -- What the user spent (e.g. 105.42 USDC).
    source_asset_code     TEXT           NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    source_amount         NUMERIC(38,18) NOT NULL,
    -- What the counterparty received (e.g. 99.00 EUR at the merchant).
    target_asset_code     TEXT           NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    target_amount         NUMERIC(38,18) NOT NULL,
    -- Rate actually applied, locked at authorisation time. Never recomputed.
    fx_rate               NUMERIC(38,18) NOT NULL DEFAULT 1,

    -- Denormalised sum of transaction_fees, in source_asset_code, for fast lists.
    fee_total             NUMERIC(38,18) NOT NULL DEFAULT 0,

    merchant_name         TEXT,
    merchant_category_code CHAR(4),
    merchant_country      CHAR(2),
    merchant_city         TEXT,

    provider_transaction_id TEXT,
    -- Ledger group holding the balanced legs for this transaction.
    entry_group_id        UUID,

    authorized_at         TIMESTAMPTZ,
    settled_at            TIMESTAMPTZ,
    reversed_at           TIMESTAMPTZ,
    decline_reason        TEXT,
    metadata              JSONB          NOT NULL DEFAULT '{}'::jsonb,

    created_at            TIMESTAMPTZ    NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ    NOT NULL DEFAULT NOW(),

    CONSTRAINT transactions_type_check
        CHECK (type IN ('deposit', 'card_payment', 'card_refund', 'conversion',
                        'withdrawal', 'fee', 'reversal', 'adjustment')),
    CONSTRAINT transactions_status_check
        CHECK (status IN ('pending', 'authorized', 'settled', 'declined',
                          'reversed', 'failed')),
    CONSTRAINT transactions_direction_check
        CHECK (direction IN ('in', 'out')),
    CONSTRAINT transactions_amounts_check
        CHECK (source_amount >= 0 AND target_amount >= 0 AND fee_total >= 0),
    CONSTRAINT transactions_fx_rate_positive_check
        CHECK (fx_rate > 0),
    -- A declined transaction must say why; a settled one must not pretend to.
    CONSTRAINT transactions_decline_consistency_check
        CHECK ((status = 'declined') = (decline_reason IS NOT NULL)),
    CONSTRAINT transactions_settled_consistency_check
        CHECK (status <> 'settled' OR settled_at IS NOT NULL),
    CONSTRAINT transactions_reversed_consistency_check
        CHECK ((status = 'reversed') = (reversed_at IS NOT NULL)),
    CONSTRAINT transactions_merchant_country_check
        CHECK (merchant_country IS NULL OR merchant_country ~ '^[A-Z]{2}$'),
    CONSTRAINT transactions_mcc_check
        CHECK (merchant_category_code IS NULL OR merchant_category_code ~ '^[0-9]{4}$')
);

-- Primary access path: the Transaction History screen, newest first.
CREATE INDEX transactions_user_created_idx
    ON transactions (user_id, created_at DESC);
-- Supports the history filters (type / status chips) without a full scan.
CREATE INDEX transactions_user_type_created_idx
    ON transactions (user_id, type, created_at DESC);
CREATE INDEX transactions_user_status_created_idx
    ON transactions (user_id, status, created_at DESC);
CREATE INDEX transactions_card_created_idx
    ON transactions (card_id, created_at DESC) WHERE card_id IS NOT NULL;
CREATE INDEX transactions_entry_group_idx
    ON transactions (entry_group_id) WHERE entry_group_id IS NOT NULL;
-- Merchant search in the history screen.
CREATE INDEX transactions_merchant_name_trgm_idx
    ON transactions (user_id, lower(merchant_name)) WHERE merchant_name IS NOT NULL;

-- Provider webhooks are at-least-once: this makes replays idempotent.
CREATE UNIQUE INDEX transactions_provider_tx_key
    ON transactions (provider_transaction_id) WHERE provider_transaction_id IS NOT NULL;

CREATE TRIGGER transactions_set_updated_at
    BEFORE UPDATE ON transactions
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ----------------------------------------------------------------------------
--  Itemised fees. The Pre-Payment Preview renders exactly these rows, so the
--  number the user approved and the number they are charged share one source.
-- ----------------------------------------------------------------------------

CREATE TABLE transaction_fees (
    id             UUID           PRIMARY KEY DEFAULT gen_random_uuid(),
    transaction_id UUID           NOT NULL REFERENCES transactions(id) ON DELETE CASCADE,
    kind           TEXT           NOT NULL,
    amount         NUMERIC(38,18) NOT NULL,
    asset_code     TEXT           NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    -- Basis points applied, when the fee is proportional. NULL for flat fees.
    rate_bps       INTEGER,
    description    TEXT           NOT NULL,
    created_at     TIMESTAMPTZ    NOT NULL DEFAULT NOW(),

    CONSTRAINT transaction_fees_kind_check
        CHECK (kind IN ('spread', 'network', 'fx', 'issuance', 'atm', 'foreign_exchange')),
    CONSTRAINT transaction_fees_amount_check CHECK (amount >= 0),
    CONSTRAINT transaction_fees_rate_bps_check
        CHECK (rate_bps IS NULL OR rate_bps BETWEEN 0 AND 10000)
);

CREATE INDEX transaction_fees_transaction_idx ON transaction_fees (transaction_id);

-- ----------------------------------------------------------------------------
--  Quotes: a price the user was shown and can act on until it expires.
--  Smart Routing produces one; Pre-Payment Preview displays it; executing a
--  payment consumes it. An expired or consumed quote can never be reused.
-- ----------------------------------------------------------------------------

CREATE TABLE quotes (
    id                   UUID           PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id              UUID           NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind                 TEXT           NOT NULL,

    source_asset_code    TEXT           NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    source_amount        NUMERIC(38,18) NOT NULL,
    target_asset_code    TEXT           NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    target_amount        NUMERIC(38,18) NOT NULL,
    fx_rate              NUMERIC(38,18) NOT NULL,
    fee_total            NUMERIC(38,18) NOT NULL DEFAULT 0,
    -- Which wallet the router picked and why, plus the itemised fee list the
    -- client renders. Stored verbatim so the shown breakdown is reproducible.
    breakdown            JSONB          NOT NULL DEFAULT '{}'::jsonb,
    selected_wallet_id   UUID           REFERENCES wallets(id) ON DELETE SET NULL,

    expires_at           TIMESTAMPTZ    NOT NULL,
    consumed_at          TIMESTAMPTZ,
    consumed_transaction_id UUID        REFERENCES transactions(id) ON DELETE SET NULL,
    created_at           TIMESTAMPTZ    NOT NULL DEFAULT NOW(),

    CONSTRAINT quotes_kind_check
        CHECK (kind IN ('payment', 'conversion', 'withdrawal')),
    CONSTRAINT quotes_amounts_check
        CHECK (source_amount > 0 AND target_amount > 0 AND fee_total >= 0),
    CONSTRAINT quotes_fx_rate_positive_check CHECK (fx_rate > 0),
    CONSTRAINT quotes_expiry_after_creation_check CHECK (expires_at > created_at),
    CONSTRAINT quotes_consumed_consistency_check
        CHECK ((consumed_at IS NULL) = (consumed_transaction_id IS NULL))
);

CREATE INDEX quotes_user_created_idx ON quotes (user_id, created_at DESC);
CREATE INDEX quotes_live_idx
    ON quotes (expires_at) WHERE consumed_at IS NULL;

-- ----------------------------------------------------------------------------
--  FX rate history. Append-only: an audit must be able to prove which rate was
--  live at the moment a quote was issued.
-- ----------------------------------------------------------------------------

CREATE TABLE fx_rates (
    id                BIGSERIAL      PRIMARY KEY,
    base_asset_code   TEXT           NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    quote_asset_code  TEXT           NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    rate              NUMERIC(38,18) NOT NULL,
    source            TEXT           NOT NULL,
    observed_at       TIMESTAMPTZ    NOT NULL DEFAULT NOW(),

    CONSTRAINT fx_rates_rate_positive_check CHECK (rate > 0),
    CONSTRAINT fx_rates_distinct_pair_check CHECK (base_asset_code <> quote_asset_code)
);

-- "Latest rate for this pair" is the hot query; DESC index answers it with one row.
CREATE INDEX fx_rates_pair_observed_idx
    ON fx_rates (base_asset_code, quote_asset_code, observed_at DESC);

CREATE TRIGGER fx_rates_no_update
    BEFORE UPDATE ON fx_rates
    FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

-- ----------------------------------------------------------------------------
--  Deferred FK: deposits.entry_group_id and transactions link both ways, so the
--  ledger reference is added here once transactions exists.
-- ----------------------------------------------------------------------------

ALTER TABLE ledger_entries
    ADD CONSTRAINT ledger_entries_transaction_fk
    FOREIGN KEY (transaction_id) REFERENCES transactions(id) ON DELETE RESTRICT;
