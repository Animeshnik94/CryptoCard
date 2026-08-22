-- ============================================================================
--  000004 — issued cards
--
--  PCI scope note: the full PAN, CVV and magnetic data are NEVER stored here.
--  The issuing provider holds them; we keep an opaque provider reference plus
--  the last four digits, which is all the app needs to render a card.
--  Full details are fetched on demand and proxied straight to the client.
-- ============================================================================

CREATE TABLE cards (
    id                 UUID          PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            UUID          NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    provider           TEXT          NOT NULL,
    -- Opaque handle at the issuer. Unique per provider.
    provider_card_id   TEXT          NOT NULL,
    -- Token used to request one-time full card details (PAN/CVV) from the issuer.
    provider_token     TEXT,
    last_four          CHAR(4)       NOT NULL,
    brand              TEXT          NOT NULL,
    exp_month          SMALLINT      NOT NULL,
    exp_year           SMALLINT      NOT NULL,
    cardholder_name    TEXT          NOT NULL,
    -- Currency the card is billed in; spending converts into this first.
    settlement_currency CHAR(3)      NOT NULL DEFAULT 'EUR'
                                     REFERENCES assets(code) ON DELETE RESTRICT,
    is_virtual         BOOLEAN       NOT NULL DEFAULT TRUE,
    status             TEXT          NOT NULL DEFAULT 'active',
    -- Freeze is a reversible user action; status='terminated' is permanent.
    frozen_at          TIMESTAMPTZ,
    apple_pay_provisioned_at TIMESTAMPTZ,

    -- Spend limits, NULL meaning "no limit at this tier".
    limit_per_transaction NUMERIC(20,4),
    limit_daily           NUMERIC(20,4),
    limit_monthly         NUMERIC(20,4),

    created_at         TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    terminated_at      TIMESTAMPTZ,

    CONSTRAINT cards_provider_check
        CHECK (provider IN ('mock', 'marqeta', 'stripe')),
    CONSTRAINT cards_brand_check
        CHECK (brand IN ('visa', 'mastercard')),
    CONSTRAINT cards_status_check
        CHECK (status IN ('pending', 'active', 'frozen', 'terminated')),
    CONSTRAINT cards_last_four_check
        CHECK (last_four ~ '^[0-9]{4}$'),
    CONSTRAINT cards_exp_month_check
        CHECK (exp_month BETWEEN 1 AND 12),
    CONSTRAINT cards_exp_year_check
        CHECK (exp_year BETWEEN 2024 AND 2099),
    CONSTRAINT cards_limits_positive_check
        CHECK (COALESCE(limit_per_transaction, 1) > 0
           AND COALESCE(limit_daily, 1)           > 0
           AND COALESCE(limit_monthly, 1)         > 0),
    -- A daily cap above the monthly cap is always a configuration mistake.
    CONSTRAINT cards_limit_hierarchy_check
        CHECK (limit_daily IS NULL OR limit_monthly IS NULL OR limit_daily <= limit_monthly),
    -- status and frozen_at must agree, so the app cannot render a stale state.
    CONSTRAINT cards_frozen_consistency_check
        CHECK ((status = 'frozen') = (frozen_at IS NOT NULL)),
    CONSTRAINT cards_terminated_consistency_check
        CHECK ((status = 'terminated') = (terminated_at IS NOT NULL))
);

CREATE UNIQUE INDEX cards_provider_card_key
    ON cards (provider, provider_card_id);
CREATE INDEX cards_user_idx
    ON cards (user_id, created_at DESC) WHERE status <> 'terminated';

CREATE TRIGGER cards_set_updated_at
    BEFORE UPDATE ON cards
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
