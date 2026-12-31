package store

import (
	"context"
	"database/sql"
)

const maxDevices = 10

type Subscription struct {
	Endpoint string
	Site     string // origin aplikasi saat perangkat didaftarkan
}

// SaveSubscription mendaftarkan perangkat ke user. Perangkat yang sama pindah ke user
// terakhir yang mengaktifkannya; di atas batas, pendaftaran tertua dibuang.
func (s *Store) SaveSubscription(ctx context.Context, userID int64, sub Subscription) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`
			INSERT INTO push_subscriptions (endpoint, user_id, site) VALUES (?, ?, ?)
			ON CONFLICT (endpoint) DO UPDATE SET user_id = excluded.user_id, site = excluded.site`,
			sub.Endpoint, userID, sub.Site); err != nil {
			return err
		}
		_, err := tx.Exec(`
			DELETE FROM push_subscriptions WHERE user_id = ? AND endpoint <> ? AND endpoint NOT IN (
				SELECT endpoint FROM push_subscriptions WHERE user_id = ? AND endpoint <> ? ORDER BY created_at DESC LIMIT ?)`,
			userID, sub.Endpoint, userID, sub.Endpoint, maxDevices-1)
		return err
	})
}

// Subscriptions mengembalikan perangkat milik satu user, atau semua bila userID 0.
func (s *Store) Subscriptions(ctx context.Context, userID int64) ([]Subscription, error) {
	return collect(ctx, s.db, `SELECT endpoint, site FROM push_subscriptions WHERE ? = 0 OR user_id = ?`,
		func(r *sql.Rows, p *Subscription) error { return r.Scan(&p.Endpoint, &p.Site) }, userID, userID)
}

func (s *Store) DeleteSubscription(ctx context.Context, userID int64, endpoint string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE endpoint = ? AND user_id = ?`, endpoint, userID)
	return err
}

// DropSubscription membuang alamat yang dinyatakan mati oleh layanan push.
func (s *Store) DropSubscription(ctx context.Context, endpoint string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE endpoint = ?`, endpoint)
	return err
}

// StateOrCreate membaca nilai aplikasi, atau menyimpan initial bila belum ada.
func (s *Store) StateOrCreate(ctx context.Context, key string, initial []byte) (value []byte, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO app_state (key, value) VALUES (?, ?) ON CONFLICT DO NOTHING`, key, initial); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT value FROM app_state WHERE key = ?`, key).Scan(&value)
	})
	return value, err
}

// ClaimState mengganti nilai dan melaporkan apakah memang berubah, sehingga tugas harian hanya jalan sekali.
func (s *Store) ClaimState(ctx context.Context, key, value string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO app_state (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value WHERE value <> excluded.value`, key, []byte(value))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
