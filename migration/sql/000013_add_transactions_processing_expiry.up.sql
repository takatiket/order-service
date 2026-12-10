-- PROCESSING: callback sukses sedang diproses (kuota backoffice sedang
-- dikurangi & tiket diterbitkan). Diklaim lewat compare-and-set
-- PENDING -> PROCESSING sehingga dua callback paralel tidak sama-sama lolos.
ALTER TABLE transactions DROP CONSTRAINT ck_transactions_status;
ALTER TABLE transactions ADD CONSTRAINT ck_transactions_status
    CHECK (status IN ('PENDING', 'PROCESSING', 'SUCCESSFUL', 'CANCELLED', 'REFUNDED', 'REFUND_REQUIRED'));

-- expires_at: batas bayar (sama dengan expiryPeriod inquiry Duitku), dipakai
-- sweeper transaksi PENDING. payment_method: channel Duitku pilihan pembeli.
-- status_reason: alasan status CANCELLED / REFUND_REQUIRED untuk tindak lanjut
-- manual (mis. refund lewat dashboard Duitku).
ALTER TABLE transactions ADD COLUMN expires_at TIMESTAMPTZ;
ALTER TABLE transactions ADD COLUMN payment_method VARCHAR(50);
ALTER TABLE transactions ADD COLUMN status_reason TEXT;

-- sweeper mencari PENDING yang lewat expires_at.
CREATE INDEX idx_transactions_status_expires_at ON transactions (status, expires_at);
