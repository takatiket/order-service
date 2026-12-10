ALTER TABLE transactions DROP CONSTRAINT ck_transactions_status;
ALTER TABLE transactions ADD CONSTRAINT ck_transactions_status
    CHECK (status IN ('PENDING', 'SUCCESSFUL', 'CANCELLED', 'REFUNDED'));

ALTER TABLE transactions DROP COLUMN IF EXISTS payment_url;
ALTER TABLE transactions DROP COLUMN IF EXISTS payment_reference;
