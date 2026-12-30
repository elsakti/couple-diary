package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type User struct {
	ID           int64
	Username     string
	Name         string
	PasswordHash string
}

func (s *Store) CreateUser(ctx context.Context, username, name, passwordHash string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users (username, name, password_hash) VALUES (?, ?, ?)`, username, name, passwordHash)
	if isUnique(err) {
		return 0, ErrUsernameTaken
	}
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UserByUsername(ctx context.Context, username string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx,
		`SELECT id, username, name, password_hash FROM users WHERE username = ?`, username))
}

func (s *Store) UpdateName(ctx context.Context, userID int64, name string) error {
	return mustAffect(s.db.ExecContext(ctx, `UPDATE users SET name = ? WHERE id = ?`, name, userID))
}

// UpdatePassword mengganti password dan mengeluarkan semua perangkat.
func (s *Store) UpdatePassword(ctx context.Context, userID int64, passwordHash string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := mustAffect(tx.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, userID)); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
		return err
	})
}

func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, userID int64, expires time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM sessions WHERE expires_at <= unixepoch()`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
			tokenHash, userID, expires.Unix())
		return err
	})
}

func (s *Store) UserBySession(ctx context.Context, tokenHash []byte) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.name, u.password_hash
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > unixepoch()`, tokenHash))
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// Partner mengembalikan ErrNotFound bila user belum punya pasangan.
func (s *Store) Partner(ctx context.Context, userID int64) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx,
		`SELECT id, username, name, password_hash FROM users WHERE id = `+partnerID, userID))
}

func (s *Store) CreatePairCode(ctx context.Context, userID int64, codeHash []byte, expires time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var paired bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM couple_members WHERE user_id = ?)`, userID).Scan(&paired); err != nil {
			return err
		}
		if paired {
			return ErrAlreadyPaired
		}
		_, err := tx.Exec(`
			INSERT INTO pair_codes (code_hash, user_id, expires_at) VALUES (?, ?, ?)
			ON CONFLICT (user_id) DO UPDATE SET code_hash = excluded.code_hash, expires_at = excluded.expires_at`,
			codeHash, userID, expires.Unix())
		return err
	})
}

func (s *Store) RedeemPairCode(ctx context.Context, userID int64, codeHash []byte) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var inviter int64
		err := tx.QueryRow(`
			SELECT user_id FROM pair_codes
			WHERE code_hash = ? AND expires_at > unixepoch() AND user_id <> ?`, codeHash, userID).Scan(&inviter)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalidCode
		}
		if err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO couples DEFAULT VALUES`)
		if err != nil {
			return err
		}
		coupleID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO couple_members (couple_id, slot, user_id) VALUES (?, 1, ?), (?, 2, ?)`,
			coupleID, inviter, coupleID, userID)
		if isUnique(err) {
			return ErrAlreadyPaired
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM pair_codes WHERE user_id IN (?, ?)`, inviter, userID)
		return err
	})
}

func (s *Store) Unpair(ctx context.Context, userID int64) error {
	return mustAffect(s.db.ExecContext(ctx,
		`DELETE FROM couples WHERE id = (SELECT couple_id FROM couple_members WHERE user_id = ?)`, userID))
}

func scanUser(row *sql.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.Name, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}
