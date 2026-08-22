-- ============================================================================
--  000001 — extensions and shared helpers
-- ============================================================================

-- citext: case-insensitive email/handle comparison without LOWER() everywhere.
CREATE EXTENSION IF NOT EXISTS citext;

-- pgcrypto: gen_random_uuid() and digest() for token hashing.
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- ----------------------------------------------------------------------------
-- Keeps updated_at honest even when a write bypasses the ORM.
-- ----------------------------------------------------------------------------
CREATE OR REPLACE FUNCTION set_updated_at()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$;

-- ----------------------------------------------------------------------------
-- Blocks UPDATE/DELETE outright. Attached to append-only tables (ledger,
-- audit log) so a bug or a stray query can never rewrite financial history.
-- ----------------------------------------------------------------------------
CREATE OR REPLACE FUNCTION forbid_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'table % is append-only: % is not permitted',
        TG_TABLE_NAME, TG_OP
        USING ERRCODE = 'restrict_violation';
END;
$$;
