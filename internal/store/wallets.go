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
	In, Out int64 // uang masuk dan pengeluaran, hanya dalam rentang yang diminta
	Moved   int64 // selisih pindahan, setoran target, dan pelunasan dalam rentang itu
	Moves   []Move
}

// Move adalah perubahan saldo selain pengeluaran.
type Move struct {
	ID       int64
	Kind     string // income, transfer, deposit, settlement
	WalletID int64
	Date     string
	Amount   int64 // negatif berarti keluar
	Title    string
}

type Income struct {
	WalletID int64
	Date     string
	Amount   int64
	Note     string
}

// Wallets mengembalikan dompet milik user, dengan In, Out, dan Moved untuk rentang [from, until).
func (s *Store) Wallets(ctx context.Context, userID int64, from, until string) ([]Wallet, error) {
	return collect(ctx, s.db, `
		SELECT w.id, w.name, COALESCE(SUM(m.amount), 0),
			COALESCE(SUM(m.amount) FILTER (WHERE m.kind = 'income' AND m.entry_date >= ?1 AND m.entry_date < ?2), 0),
			COALESCE(-SUM(m.amount) FILTER (WHERE m.kind = 'expense' AND m.entry_date >= ?1 AND m.entry_date < ?2), 0),
			COALESCE(SUM(m.amount) FILTER (WHERE m.kind NOT IN ('income', 'expense') AND m.entry_date >= ?1 AND m.entry_date < ?2), 0)
		FROM wallets w LEFT JOIN wallet_moves m ON m.wallet_id = w.id
		WHERE w.user_id = ?3 GROUP BY w.id ORDER BY w.id`,
		func(r *sql.Rows, w *Wallet) error {
			return r.Scan(&w.ID, &w.Name, &w.Balance, &w.In, &w.Out, &w.Moved)
		}, from, until, userID)
}

// Moves mengembalikan perubahan saldo semua dompet milik user selain pengeluaran, terbaru dulu.
func (s *Store) Moves(ctx context.Context, userID int64) ([]Move, error) {
	return collect(ctx, s.db, `
		SELECT m.id, m.kind, m.wallet_id, m.entry_date, m.amount, m.title
		FROM wallet_moves m JOIN wallets w ON w.id = m.wallet_id
		WHERE w.user_id = ? AND m.kind <> 'expense' ORDER BY m.entry_date DESC, m.id DESC`,
		func(r *sql.Rows, m *Move) error {
			return r.Scan(&m.ID, &m.Kind, &m.WalletID, &m.Date, &m.Amount, &m.Title)
		}, userID)
}

// LastWallet adalah dompet pada pengeluaran yang terakhir dicatat sendiri, 0 bila tanpa dompet.
func (s *Store) LastWallet(ctx context.Context, userID int64) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(wallet_id, 0) FROM expenses WHERE user_id = ? AND recurring_id IS NULL ORDER BY id DESC LIMIT 1`, userID).Scan(&id)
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

// DeleteWallet menghapus dompet dan catatan uang masuknya. Pengeluarannya tetap ada, tanpa
// dompet, dan pindahan ke dompet lain tetap dihitung di sana.
func (s *Store) DeleteWallet(ctx context.Context, userID, id int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := mustAffect(tx.Exec(`DELETE FROM wallets WHERE id = ? AND user_id = ?`, id, userID)); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM transfers WHERE user_id = ? AND from_id IS NULL AND to_id IS NULL`, userID)
		return err
	})
}

// Transfer memindahkan saldo antara dua dompet milik user yang sama.
func (s *Store) Transfer(ctx context.Context, userID, from, to, amount int64, date string) error {
	return mustAffect(s.db.ExecContext(ctx, `
		INSERT INTO transfers (user_id, from_id, to_id, entry_date, amount)
		SELECT a.user_id, a.id, b.id, ?, ? FROM wallets a JOIN wallets b ON b.user_id = a.user_id AND b.id <> a.id
		WHERE a.id = ? AND b.id = ? AND a.user_id = ?`, date, amount, from, to, userID))
}

func (s *Store) DeleteTransfer(ctx context.Context, userID, id int64) error {
	return mustAffect(s.db.ExecContext(ctx, `DELETE FROM transfers WHERE id = ? AND user_id = ?`, id, userID))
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
