-- ============================================================================
--  000003 — money core: assets, wallets, append-only double-entry ledger
--
--  Invariant enforced by this schema plus the ledger service:
--    wallets.balance == SUM(credits) - SUM(debits) over that wallet's entries
--  Every balance change is written as a balanced entry group (debits == credits)
--  inside one transaction. No code path may UPDATE a balance without also
--  writing the matching ledger legs.
-- ============================================================================

CREATE TABLE assets (
    code        TEXT        PRIMARY KEY,
    kind        TEXT        NOT NULL,
    name        TEXT        NOT NULL,
    -- On-chain / minor-unit precision. USDC and USDT are 6, EUR/USD are 2.
    decimals    SMALLINT    NOT NULL,
    is_active   BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT assets_kind_check     CHECK (kind IN ('crypto', 'fiat')),
    CONSTRAINT assets_decimals_check CHECK (decimals BETWEEN 0 AND 18),
    CONSTRAINT assets_code_check     CHECK (code ~ '^[A-Z0-9]{2,10}$')
);

INSERT INTO assets (code, kind, name, decimals) VALUES
    ('USDC', 'crypto', 'USD Coin',   6),
    ('USDT', 'crypto', 'Tether USD', 6),
    ('EUR',  'fiat',   'Euro',       2),
    ('USD',  'fiat',   'US Dollar',  2),
    ('GBP',  'fiat',   'Pound Sterling', 2);

-- ----------------------------------------------------------------------------

CREATE TABLE wallets (
    id             UUID          PRIMARY KEY DEFAULT gen_random_uuid(),
    -- NULL for system-owned wallets (fee revenue, settlement float, treasury).
    user_id        UUID          REFERENCES users(id) ON DELETE RESTRICT,
    owner_kind     TEXT          NOT NULL DEFAULT 'user',
    asset_code     TEXT          NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    -- 38,18 holds any on-chain amount without rounding; application code uses
    -- shopspring/decimal end to end and never float64.
    balance        NUMERIC(38,18) NOT NULL DEFAULT 0,
    -- Funds reserved by a pending authorisation but not yet settled.
    locked_balance NUMERIC(38,18) NOT NULL DEFAULT 0,
    -- Optimistic concurrency guard for concurrent debits on the same wallet.
    version        BIGINT        NOT NULL DEFAULT 0,
    created_at     TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ   NOT NULL DEFAULT NOW(),

    CONSTRAINT wallets_owner_kind_check
        CHECK (owner_kind IN ('user', 'system')),
    -- A user wallet must name its user; a system wallet must not.
    CONSTRAINT wallets_owner_consistency_check
        CHECK ((owner_kind = 'user' AND user_id IS NOT NULL)
            OR (owner_kind = 'system' AND user_id IS NULL)),
    -- User balances can never go negative. System wallets may (they represent
    -- the other side of user credit and are expected to carry a debit balance).
    CONSTRAINT wallets_non_negative_check
        CHECK (owner_kind = 'system' OR (balance >= 0 AND locked_balance >= 0)),
    CONSTRAINT wallets_locked_within_balance_check
        CHECK (owner_kind = 'system' OR locked_balance <= balance)
);

CREATE UNIQUE INDEX wallets_user_asset_key
    ON wallets (user_id, asset_code) WHERE owner_kind = 'user';
CREATE UNIQUE INDEX wallets_system_asset_key
    ON wallets (asset_code) WHERE owner_kind = 'system';

CREATE TRIGGER wallets_set_updated_at
    BEFORE UPDATE ON wallets
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- System counterparty wallets, one per asset.
INSERT INTO wallets (owner_kind, asset_code)
SELECT 'system', code FROM assets;

-- ----------------------------------------------------------------------------

CREATE TABLE ledger_entries (
    id             BIGSERIAL     PRIMARY KEY,
    -- Both legs of one movement share an entry_group_id and must net to zero.
    entry_group_id UUID          NOT NULL,
    wallet_id      UUID          NOT NULL REFERENCES wallets(id) ON DELETE RESTRICT,
    asset_code     TEXT          NOT NULL REFERENCES assets(code) ON DELETE RESTRICT,
    direction      TEXT          NOT NULL,
    -- Always positive; `direction` carries the sign.
    amount         NUMERIC(38,18) NOT NULL,
    -- Wallet balance immediately after this entry, for cheap auditing.
    balance_after  NUMERIC(38,18) NOT NULL,
    -- Business event that caused the movement (deposit, card_settlement, fee...).
    reason         TEXT          NOT NULL,
    transaction_id UUID,
    metadata       JSONB         NOT NULL DEFAULT '{}'::jsonb,
    created_at     TIMESTAMPTZ   NOT NULL DEFAULT NOW(),

    CONSTRAINT ledger_entries_direction_check
        CHECK (direction IN ('debit', 'credit')),
    CONSTRAINT ledger_entries_amount_positive_check
        CHECK (amount > 0)
);

CREATE INDEX ledger_entries_wallet_created_idx
    ON ledger_entries (wallet_id, created_at DESC);
CREATE INDEX ledger_entries_group_idx       ON ledger_entries (entry_group_id);
CREATE INDEX ledger_entries_transaction_idx ON ledger_entries (transaction_id);

-- Financial history is immutable: corrections are new reversing entries.
CREATE TRIGGER ledger_entries_no_update
    BEFORE UPDATE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION forbid_mutation();
CREATE TRIGGER ledger_entries_no_delete
    BEFORE DELETE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION forbid_mutation();
