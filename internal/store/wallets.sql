CREATE TABLE wallets (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT    NOT NULL COLLATE NOCASE,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE (user_id, name)
) STRICT;

-- Uang masuk, termasuk saldo awal. Saldo dompet selalu dihitung (masuk dikurangi
-- pengeluaran), tidak disimpan, jadi tidak bisa melenceng dari catatannya.
CREATE TABLE wallet_income (
    id         INTEGER PRIMARY KEY,
    wallet_id  INTEGER NOT NULL REFERENCES wallets(id) ON DELETE CASCADE,
    entry_date TEXT    NOT NULL,
    amount     INTEGER NOT NULL CHECK (amount > 0), -- rupiah utuh
    note       TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL DEFAULT (unixepoch())
) STRICT;
CREATE INDEX wallet_income_wallet ON wallet_income(wallet_id, entry_date);

-- NULL berarti tanpa dompet: semua catatan lama, dan catatan yang dompetnya dihapus.
ALTER TABLE expenses ADD COLUMN wallet_id INTEGER REFERENCES wallets(id) ON DELETE SET NULL;
CREATE INDEX expenses_wallet ON expenses(wallet_id, entry_date);
