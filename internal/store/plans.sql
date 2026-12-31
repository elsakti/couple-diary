-- Batas pengeluaran per bulan, berlaku untuk setiap bulan.
CREATE TABLE budgets (
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    category TEXT    NOT NULL,
    amount   INTEGER NOT NULL CHECK (amount > 0),
    PRIMARY KEY (user_id, category)
) STRICT, WITHOUT ROWID;

-- Kalau salah satu dompet dihapus, sisi lainnya harus tetap ada supaya saldonya tidak berubah.
CREATE TABLE transfers (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    from_id    INTEGER REFERENCES wallets(id) ON DELETE SET NULL,
    to_id      INTEGER REFERENCES wallets(id) ON DELETE SET NULL,
    entry_date TEXT    NOT NULL,
    amount     INTEGER NOT NULL CHECK (amount > 0)
) STRICT;

-- next_date adalah tanggal pencatatan berikutnya; last_month mencegah dua kali dalam sebulan
-- saat tanggalnya diubah.
CREATE TABLE recurring (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    day        INTEGER NOT NULL CHECK (day BETWEEN 1 AND 31),
    amount     INTEGER NOT NULL CHECK (amount > 0),
    category   TEXT    NOT NULL,
    note       TEXT    NOT NULL,
    is_private INTEGER NOT NULL DEFAULT 0 CHECK (is_private IN (0, 1)),
    is_split   INTEGER NOT NULL DEFAULT 0 CHECK (is_split IN (0, 1)),
    wallet_id  INTEGER REFERENCES wallets(id) ON DELETE SET NULL,
    next_date  TEXT    NOT NULL,
    last_month TEXT    NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX recurring_next ON recurring(next_date);

-- Target milik pembuatnya. Yang tidak privat terlihat dan bisa diisi pasangan.
CREATE TABLE goals (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT    NOT NULL,
    amount     INTEGER NOT NULL CHECK (amount > 0),
    due_date   TEXT    NOT NULL DEFAULT '', -- kosong berarti tanpa tenggat
    is_private INTEGER NOT NULL DEFAULT 0 CHECK (is_private IN (0, 1)),
    is_done    INTEGER NOT NULL DEFAULT 0 CHECK (is_done IN (0, 1))
) STRICT;

CREATE TABLE deposits (
    id         INTEGER PRIMARY KEY,
    goal_id    INTEGER NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    wallet_id  INTEGER REFERENCES wallets(id) ON DELETE SET NULL,
    entry_date TEXT    NOT NULL,
    amount     INTEGER NOT NULL CHECK (amount > 0)
) STRICT;
CREATE INDEX deposits_goal ON deposits(goal_id);

-- Pelunasan patungan. Tiap orang hanya mengisi dompetnya sendiri.
CREATE TABLE settlements (
    id          INTEGER PRIMARY KEY,
    from_user   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    to_user     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    from_wallet INTEGER REFERENCES wallets(id) ON DELETE SET NULL,
    to_wallet   INTEGER REFERENCES wallets(id) ON DELETE SET NULL,
    created_by  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    entry_date  TEXT    NOT NULL,
    amount      INTEGER NOT NULL CHECK (amount > 0)
) STRICT;

-- Dibagi dua dengan siapa, bukan sekadar "ya", supaya hutang tidak pindah ke pasangan lain.
ALTER TABLE expenses ADD COLUMN split_with INTEGER REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE expenses ADD COLUMN recurring_id INTEGER REFERENCES recurring(id) ON DELETE SET NULL;

-- Semua yang mengubah saldo dompet. Jumlah negatif berarti keluar.
CREATE VIEW wallet_moves AS
    SELECT wallet_id, 'income' AS kind, id, entry_date, amount, note AS title FROM wallet_income
    UNION ALL
    SELECT wallet_id, 'expense', id, entry_date, -amount, note FROM expenses WHERE wallet_id IS NOT NULL
    UNION ALL
    SELECT to_id, 'transfer', id, entry_date, amount,
        'Dari ' || COALESCE((SELECT name FROM wallets WHERE id = from_id), 'dompet yang dihapus')
        FROM transfers WHERE to_id IS NOT NULL
    UNION ALL
    SELECT from_id, 'transfer', id, entry_date, -amount,
        'Ke ' || COALESCE((SELECT name FROM wallets WHERE id = to_id), 'dompet yang dihapus')
        FROM transfers WHERE from_id IS NOT NULL
    UNION ALL
    SELECT wallet_id, 'deposit', id, entry_date, -amount, 'Target ' || (SELECT name FROM goals WHERE id = goal_id)
        FROM deposits WHERE wallet_id IS NOT NULL
    UNION ALL
    SELECT to_wallet, 'settlement', id, entry_date, amount, 'Pelunasan dari ' || (SELECT name FROM users WHERE id = from_user)
        FROM settlements WHERE to_wallet IS NOT NULL
    UNION ALL
    SELECT from_wallet, 'settlement', id, entry_date, -amount, 'Pelunasan ke ' || (SELECT name FROM users WHERE id = to_user)
        FROM settlements WHERE from_wallet IS NOT NULL;
