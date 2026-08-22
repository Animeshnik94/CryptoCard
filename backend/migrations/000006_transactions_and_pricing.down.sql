ALTER TABLE ledger_entries DROP CONSTRAINT IF EXISTS ledger_entries_transaction_fk;
DROP TABLE IF EXISTS fx_rates;
DROP TABLE IF EXISTS quotes;
DROP TABLE IF EXISTS transaction_fees;
DROP TABLE IF EXISTS transactions;
