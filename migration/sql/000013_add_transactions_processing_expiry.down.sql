DROP INDEX IF EXISTS idx_transactions_status_expires_at;

ALTER TABLE transactions DROP COLUMN IF EXISTS status_reason;
ALTER TABLE transactions DROP COLUMN IF EXISTS payment_method;
ALTER TABLE transactions DROP COLUMN IF EXISTS expires_at;

-- transaksi PROCESSING yang menggantung dikembalikan ke PENDING supaya CHECK
-- lama bisa dipasang lagi.
UPDATE transactions SET status = 'PENDING' WHERE status = 'PROCESSING';
ALTER TABLE transactions DROP CONSTRAINT ck_transactions_status;
ALTER TABLE transactions ADD CONSTRAINT ck_transactions_status
    CHECK (status IN ('PENDING', 'SUCCESSFUL', 'CANCELLED', 'REFUNDED', 'REFUND_REQUIRED'));
