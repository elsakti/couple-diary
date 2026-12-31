package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrLimit = errors.New("store: too many items")

const (
	MaxRecurring = 50
	MaxGoals     = 50
)

// Budgets mengembalikan batas bulanan per kategori. Hanya dibaca oleh pemiliknya.
func (s *Store) Budgets(ctx context.Context, userID int64) (map[string]int64, error) {
	type row struct {
		category string
		amount   int64
	}
	rows, err := collect(ctx, s.db, `SELECT category, amount FROM budgets WHERE user_id = ?`,
		func(r *sql.Rows, b *row) error { return r.Scan(&b.category, &b.amount) }, userID)
	budgets := make(map[string]int64, len(rows))
	for _, b := range rows {
		budgets[b.category] = b.amount
	}
	return budgets, err
}

// SetBudgets mengganti seluruh anggaran.
func (s *Store) SetBudgets(ctx context.Context, userID int64, budgets map[string]int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM budgets WHERE user_id = ?`, userID); err != nil {
			return err
		}
		for category, amount := range budgets {
			if _, err := tx.Exec(`INSERT INTO budgets (user_id, category, amount) VALUES (?, ?, ?)`, userID, category, amount); err != nil {
				return err
			}
		}
		return nil
	})
}

// Recurring adalah pengeluaran yang dicatat otomatis tiap bulan. Date pada Expense berisi
// tanggal pencatatan berikutnya.
type Recurring struct {
	Expense
	Day int // 29 sampai 31 menjadi hari terakhir di bulan yang lebih pendek
}

func (s *Store) Recurring(ctx context.Context, userID int64) ([]Recurring, error) {
	return collect(ctx, s.db, `
		SELECT r.id, r.day, r.next_date, r.amount, r.category, r.note, r.is_private, r.is_split,
			COALESCE(r.wallet_id, 0), COALESCE((SELECT name FROM wallets WHERE id = r.wallet_id), '')
		FROM recurring r WHERE r.user_id = ? ORDER BY r.next_date, r.id`,
		func(r *sql.Rows, v *Recurring) error {
			return r.Scan(&v.ID, &v.Day, &v.Date, &v.Amount, &v.Category, &v.Note, &v.Private, &v.Split, &v.WalletID, &v.Wallet)
		}, userID)
}

// SaveRecurring membuat pengeluaran rutin, atau mengubahnya bila ID terisi.
func (s *Store) SaveRecurring(ctx context.Context, userID int64, v Recurring, today string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if v.ID == 0 {
			var count int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM recurring WHERE user_id = ?`, userID).Scan(&count); err != nil {
				return err
			}
			if count >= MaxRecurring {
				return ErrLimit
			}
			return mustAffect(tx.Exec(`
				INSERT INTO recurring (user_id, day, next_date, amount, category, note, is_private, is_split, wallet_id)
				SELECT ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, 0) WHERE `+ownWallet,
				userID, v.Day, nextDue(v.Day, today, ""), v.Amount, v.Category, v.Note, v.Private, v.Split, v.WalletID,
				v.WalletID, v.WalletID, userID))
		}
		var lastMonth string
		err := tx.QueryRow(`SELECT last_month FROM recurring WHERE id = ? AND user_id = ?`, v.ID, userID).Scan(&lastMonth)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return mustAffect(tx.Exec(`
			UPDATE recurring SET day = ?, next_date = ?, amount = ?, category = ?, note = ?, is_private = ?, is_split = ?,
				wallet_id = NULLIF(?, 0) WHERE id = ? AND user_id = ? AND `+ownWallet,
			v.Day, nextDue(v.Day, today, lastMonth), v.Amount, v.Category, v.Note, v.Private, v.Split, v.WalletID,
			v.ID, userID, v.WalletID, v.WalletID, userID))
	})
}

func (s *Store) DeleteRecurring(ctx context.Context, userID, id int64) error {
	return mustAffect(s.db.ExecContext(ctx, `DELETE FROM recurring WHERE id = ? AND user_id = ?`, id, userID))
}

// PostRecurring mencatat semua pengeluaran rutin yang jatuh tempo sampai today, termasuk yang
// terlewat saat server mati. Catatan dan tanggal berikutnya disimpan dalam satu transaksi,
// jadi restart kapan pun tidak mencatat dua kali.
func (s *Store) PostRecurring(ctx context.Context, today string) (posted int, err error) {
	type due struct {
		id   int64
		day  int
		next string
	}
	const query = `SELECT id, day, next_date FROM recurring WHERE next_date <= ?`
	scan := func(r *sql.Rows, d *due) error { return r.Scan(&d.id, &d.day, &d.next) }
	// Dicek tanpa transaksi tulis dulu, karena hampir selalu tidak ada yang jatuh tempo.
	if waiting, err := collect(ctx, s.db, query, scan, today); err != nil || len(waiting) == 0 {
		return 0, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		posted = 0
		items, err := collect(ctx, tx, query, scan, today)
		if err != nil {
			return err
		}
		for _, d := range items {
			for d.next <= today {
				if _, err := tx.Exec(`
					INSERT INTO expenses (user_id, entry_date, amount, category, note, is_private, wallet_id, recurring_id, split_with)
					SELECT user_id, ?, amount, category, note, is_private, wallet_id, id, CASE WHEN is_split AND is_private = 0 THEN
						(SELECT p.user_id FROM couple_members me JOIN couple_members p
							ON p.couple_id = me.couple_id AND p.user_id <> me.user_id WHERE me.user_id = recurring.user_id) END
					FROM recurring WHERE id = ?`, d.next, d.id); err != nil {
					return err
				}
				posted++
				month := d.next[:7]
				d.next = nextDue(d.day, d.next, month)
				if _, err := tx.Exec(`UPDATE recurring SET next_date = ?, last_month = ? WHERE id = ?`, d.next, month, d.id); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return posted, err
}

// nextDue adalah tanggal pertama dengan hari itu, mulai dari from, di bulan setelah lastMonth.
func nextDue(day int, from, lastMonth string) string {
	start, _ := time.Parse("2006-01-02", from)
	for m := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC); ; m = m.AddDate(0, 1, 0) {
		last := m.AddDate(0, 1, -1).Day()
		due := m.AddDate(0, 0, min(day, last)-1).Format("2006-01-02")
		if due >= from && due[:7] > lastMonth {
			return due
		}
	}
}
