DROP INDEX IF EXISTS transactions_receipt_id_idx;
ALTER TABLE transactions DROP CONSTRAINT IF EXISTS transactions_receipt_id_fkey;
DROP TABLE IF EXISTS merchant_rules;
DROP TABLE IF EXISTS receipts;
