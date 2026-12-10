-- NOT VALID: baris yang dibuat setelah migration up tidak menunjuk users, jadi
-- hanya baris baru yang diperiksa. NOT NULL sengaja tidak dikembalikan karena
-- akan menuntut pengisian data palsu.
ALTER TABLE transactions
    ADD CONSTRAINT fk_transactions_author FOREIGN KEY (author_id) REFERENCES users (id) ON DELETE RESTRICT NOT VALID;
