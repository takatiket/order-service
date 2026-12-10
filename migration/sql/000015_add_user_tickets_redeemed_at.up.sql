-- Waktu check-in. Diisi oleh UPDATE bersyarat redeem (status ACTIVE -> REDEEMED).
ALTER TABLE user_tickets ADD COLUMN redeemed_at TIMESTAMPTZ;
