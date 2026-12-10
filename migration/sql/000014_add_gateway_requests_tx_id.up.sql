-- Korelasi log payment gateway ke transaksi: setiap inquiry, cek status, dan
-- callback Duitku tercatat dengan tx_id (merchantOrderId) dan jenis aksinya.
ALTER TABLE gateway_requests ADD COLUMN tx_id VARCHAR(255);
ALTER TABLE gateway_requests ADD COLUMN action VARCHAR(50);

CREATE INDEX idx_gateway_requests_tx_id ON gateway_requests (tx_id);
