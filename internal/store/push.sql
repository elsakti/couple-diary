-- Alamat push per perangkat. Alamat ini rahasia: siapa pun yang memegangnya beserta
-- kunci VAPID bisa mengirim notifikasi ke perangkat itu.
CREATE TABLE push_subscriptions (
    endpoint   TEXT    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    site       TEXT    NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch())
) STRICT, WITHOUT ROWID;
CREATE INDEX push_subscriptions_user ON push_subscriptions(user_id, created_at);

-- Nilai tunggal milik aplikasi: kunci VAPID dan tanggal pengingat terakhir.
CREATE TABLE app_state (
    key   TEXT PRIMARY KEY,
    value BLOB NOT NULL
) STRICT, WITHOUT ROWID;
