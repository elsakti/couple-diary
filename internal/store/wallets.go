package store

import (
	"context"
	"database/sql"
	"errors"
)

var (
	ErrWalletName  = errors.New("store: wallet name taken")
	ErrWalletLimit = errors.New("store: too many wallets")
)

const MaxWallets = 20

// Wallet hanya pernah dibaca oleh pemiliknya. Pasangan tidak melihat nama maupun saldonya.
type Wallet struct {
	ID      int64
	Name    string
	Balance int64 // seluruh waktu, bisa minus
	In, Out int64 // hanya dalam rentang yang diminta
	Income  []Income
}

type Income struct {
	ID       int64
	WalletID int64
	Date     string
	Amount   int64
	Note     string
}

// Wallets mengembalikan dompet milik user, dengan In dan Out untuk rentang [from, until).
func (s *Store) Wallets(ctx context.Context, userID int64, from, until string) ([]Wallet, error) {
	return collect(ctx, s.db, `
		SELECT w.id, w.name,
			COALESCE((SELECT SUM(amount) FROM wallet_income WHERE wallet_id = w.id), 0)
				- COALESCE((SELECT SUM(amount) FROM expenses WHERE wallet_id = w.id), 0),
			COALESCE((SELECT SUM(amount) FROM wallet_income WHERE wallet_id = w.id AND entry_date >= ? AND entry_date < ?), 0),
			COALESCE((SELECT SUM(amount) FROM expenses WHERE wallet_id = w.id AND entry_date >= ? AND entry_date < ?), 0)
		FROM wallets w WHERE w.user_id = ? ORDER BY w.id`,
		func(r *sql.Rows, w *Wallet) error { return r.Scan(&w.ID, &w.Name, &w.Balance, &w.In, &w.Out) },
		from, until, from, until, userID)
}

// Income mengembalikan uang masuk ke semua dompet milik user, terbaru dulu.
func (s *Store) Income(ctx context.Context, userID int64) ([]Income, error) {
	return collect(ctx, s.db, `
		SELECT i.id, i.wallet_id, i.entry_date, i.amount, i.note
		FROM wallet_income i JOIN wallets w ON w.id = i.wallet_id
		WHERE w.user_id = ? ORDER BY i.entry_date DESC, i.id DESC`,
		func(r *sql.Rows, i *Income) error { return r.Scan(&i.ID, &i.WalletID, &i.Date, &i.Amount, &i.Note) }, userID)
}

// LastWallet adalah dompet pada pengeluaran yang terakhir dicatat, 0 bila tanpa dompet.
func (s *Store) LastWallet(ctx context.Context, userID int64) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(wallet_id, 0) FROM expenses WHERE user_id = ? ORDER BY id DESC LIMIT 1`, userID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// AddWallet membuat dompet; balance 0 berarti tanpa saldo awal.
func (s *Store) AddWallet(ctx context.Context, userID int64, name string, balance int64, date string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM wallets WHERE user_id = ?`, userID).Scan(&count); err != nil {
			return err
		}
		if count >= MaxWallets {
			return ErrWalletLimit
		}
		res, err := tx.Exec(`INSERT INTO wallets (user_id, name) VALUES (?, ?)`, userID, name)
		if isUnique(err) {
			return ErrWalletName
		}
		if err != nil || balance == 0 {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO wallet_income (wallet_id, entry_date, amount, note) VALUES (?, ?, ?, 'Saldo awal')`, id, date, balance)
		return err
	})
}

func (s *Store) RenameWallet(ctx context.Context, userID, id int64, name string) error {
	err := mustAffect(s.db.ExecContext(ctx, `UPDATE wallets SET name = ? WHERE id = ? AND user_id = ?`, name, id, userID))
	if isUnique(err) {
		return ErrWalletName
	}
	return err
}

// DeleteWallet menghapus dompet dan catatan uang masuknya. Pengeluarannya tetap ada, tanpa dompet.
func (s *Store) DeleteWallet(ctx context.Context, userID, id int64) error {
	return mustAffect(s.db.ExecContext(ctx, `DELETE FROM wallets WHERE id = ? AND user_id = ?`, id, userID))
}

func (s *Store) AddIncome(ctx context.Context, userID int64, i Income) error {
	return mustAffect(s.db.ExecContext(ctx, `
		INSERT INTO wallet_income (wallet_id, entry_date, amount, note)
		SELECT id, ?, ?, ? FROM wallets WHERE id = ? AND user_id = ?`, i.Date, i.Amount, i.Note, i.WalletID, userID))
}

func (s *Store) DeleteIncome(ctx context.Context, userID, id int64) error {
	return mustAffect(s.db.ExecContext(ctx, `
		DELETE FROM wallet_income WHERE id = ? AND wallet_id IN (SELECT id FROM wallets WHERE user_id = ?)`, id, userID))
}

// ownWallet meloloskan "tanpa dompet" atau dompet milik user sendiri. Parameter: id, id, user_id.
const ownWallet = `(? = 0 OR EXISTS (SELECT 1 FROM wallets WHERE id = ? AND user_id = ?))`

// SetExpenseWallet memindahkan pengeluaran ke dompet lain; walletID 0 berarti tanpa dompet.
func (s *Store) SetExpenseWallet(ctx context.Context, userID, id, walletID int64) error {
	return mustAffect(s.db.ExecContext(ctx,
		`UPDATE expenses SET wallet_id = NULLIF(?, 0) WHERE id = ? AND user_id = ? AND `+ownWallet,
		walletID, id, userID, walletID, walletID, userID))
}
