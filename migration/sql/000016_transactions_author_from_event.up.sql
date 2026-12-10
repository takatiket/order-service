-- author_id = akun pemilik event di identity-service, bukan baris tabel users
-- (pembeli), jadi FK lama menunjuk tabel yang salah. NULL = event belum ada pemilik.
-- Baris lama berisi nilai hardcode 1; dibiarkan, tidak dipakai untuk otorisasi.
ALTER TABLE transactions DROP CONSTRAINT IF EXISTS fk_transactions_author;
ALTER TABLE transactions ALTER COLUMN author_id DROP NOT NULL;
