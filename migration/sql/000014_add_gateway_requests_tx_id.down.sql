DROP INDEX IF EXISTS idx_gateway_requests_tx_id;
ALTER TABLE gateway_requests DROP COLUMN IF EXISTS action;
ALTER TABLE gateway_requests DROP COLUMN IF EXISTS tx_id;
