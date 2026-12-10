-- Reference & payment URL dari Duitku (response inquiry). Disimpan supaya
-- tagihan yang sudah terbit bisa dilacak/direkonsiliasi dari sisi lokal.
ALTER TABLE transactions ADD COLUMN payment_reference VARCHAR(255);
ALTER TABLE transactions ADD COLUMN payment_url TEXT;

-- REFUND_REQUIRED: pembayaran sudah dikonfirmasi Duitku tapi tiket tidak
-- bisa diterbitkan (kuota habis / event hilang / transaksi sudah dibatalkan).
-- Status final; refund diproses manual lewat dashboard Duitku.
ALTER TABLE transactions DROP CONSTRAINT ck_transactions_status;
ALTER TABLE transactions ADD CONSTRAINT ck_transactions_status
    CHECK (status IN ('PENDING', 'SUCCESSFUL', 'CANCELLED', 'REFUNDED', 'REFUND_REQUIRED'));
