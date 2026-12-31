package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type Journal struct {
	ID        int64
	Body      string
	Private   bool
	CreatedAt time.Time
}

type Task struct {
	ID      int64
	Title   string
	Done    bool
	Private bool
}

type Expense struct {
	ID       int64
	Date     string
	Amount   int64
	Category string
	Note     string
	Private  bool
	WalletID int64  // 0 berarti tanpa dompet
	Wallet   string // nama dompet; selalu kosong untuk pengeluaran pasangan
	Split    bool   // dibagi dua dengan pasangan saat ini
	Routine  bool   // dicatat otomatis oleh pengeluaran rutin
}

type Day struct {
	Journals []Journal
	Tasks    []Task
	Expenses []Expense
}

type Kind string

const (
	Journals Kind = "journals"
	Tasks    Kind = "tasks"
	Expenses Kind = "expenses"
)

// Valid wajib dicek sebelum Kind dipakai sebagai nama tabel.
func (k Kind) Valid() bool { return k == Journals || k == Tasks || k == Expenses }

// Scope menentukan baris siapa yang terbaca. Kedua varian menerima tepat satu parameter:
// id user yang sedang login. Tidak ada jalur yang menerima id pasangan dari luar.
type Scope string

const partnerID = `(SELECT p.user_id FROM couple_members me
	JOIN couple_members p ON p.couple_id = me.couple_id AND p.user_id <> me.user_id
	WHERE me.user_id = ?)`

const (
	Mine Scope = `user_id = ?`
	// MineShared adalah catatan sendiri yang juga terlihat pasangan.
	MineShared Scope = `is_private = 0 AND user_id = ?`
	Partner    Scope = `is_private = 0 AND user_id = ` + partnerID
)

func (s *Store) Day(ctx context.Context, viewer int64, scope Scope, date string) (Day, error) {
	var d Day
	var err error
	where := ` WHERE ` + string(scope) + ` AND entry_date = ? ORDER BY id`

	d.Journals, err = collect(ctx, s.db, `SELECT id, body, is_private, created_at FROM journals`+where,
		func(r *sql.Rows, j *Journal) error {
			var created int64
			err := r.Scan(&j.ID, &j.Body, &j.Private, &created)
			j.CreatedAt = time.Unix(created, 0)
			return err
		}, viewer, date)
	if err != nil {
		return d, err
	}
	d.Tasks, err = collect(ctx, s.db, `SELECT id, title, is_done, is_private FROM tasks`+where,
		func(r *sql.Rows, t *Task) error { return r.Scan(&t.ID, &t.Title, &t.Done, &t.Private) }, viewer, date)
	if err != nil {
		return d, err
	}
	d.Expenses, err = collect(ctx, s.db, selectExpenses+where, scanExpense, viewer, viewer, viewer, viewer, date)
	return d, err
}

// ExpensesBetween mengambil rentang [from, until).
func (s *Store) ExpensesBetween(ctx context.Context, viewer int64, scope Scope, from, until string) ([]Expense, error) {
	return collect(ctx, s.db, selectExpenses+` WHERE `+string(scope)+`
		AND entry_date >= ? AND entry_date < ? ORDER BY entry_date DESC, id DESC`, scanExpense, viewer, viewer, viewer, viewer, from, until)
}

// ActiveDates mengembalikan tanggal dalam [from, until) yang punya catatan apa pun.
func (s *Store) ActiveDates(ctx context.Context, viewer int64, scope Scope, from, until string) (map[string]bool, error) {
	where := ` WHERE ` + string(scope) + ` AND entry_date >= ? AND entry_date < ?`
	dates, err := collect(ctx, s.db,
		`SELECT entry_date FROM journals`+where+` UNION SELECT entry_date FROM tasks`+where+` UNION SELECT entry_date FROM expenses`+where,
		func(r *sql.Rows, d *string) error { return r.Scan(d) },
		viewer, from, until, viewer, from, until, viewer, from, until)
	if err != nil {
		return nil, err
	}
	active := make(map[string]bool, len(dates))
	for _, d := range dates {
		active[d] = true
	}
	return active, nil
}

func (s *Store) AddJournal(ctx context.Context, userID int64, date, body string, private bool) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO journals (user_id, entry_date, body, is_private) VALUES (?, ?, ?, ?)`, userID, date, body, private)
	return err
}

func (s *Store) UpdateJournal(ctx context.Context, userID, id int64, body string) error {
	return mustAffect(s.db.ExecContext(ctx,
		`UPDATE journals SET body = ?, updated_at = unixepoch() WHERE id = ? AND user_id = ?`, body, id, userID))
}

func (s *Store) AddTask(ctx context.Context, userID int64, date, title string, private bool) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO tasks (user_id, entry_date, title, is_private) VALUES (?, ?, ?, ?)`, userID, date, title, private)
	return err
}

func (s *Store) SetTaskDone(ctx context.Context, userID, id int64, done bool) error {
	return mustAffect(s.db.ExecContext(ctx,
		`UPDATE tasks SET is_done = ? WHERE id = ? AND user_id = ?`, done, id, userID))
}

// AddExpense mengembalikan ErrNotFound bila dompetnya bukan milik user.
func (s *Store) AddExpense(ctx context.Context, userID int64, e Expense) error {
	return mustAffect(s.db.ExecContext(ctx, `
		INSERT INTO expenses (user_id, entry_date, amount, category, note, is_private, wallet_id, split_with)
		SELECT ?, ?, ?, ?, ?, ?, NULLIF(?, 0), CASE WHEN ? THEN `+partnerID+` END WHERE `+ownWallet,
		userID, e.Date, e.Amount, e.Category, e.Note, e.Private, e.WalletID, e.Split && !e.Private, userID,
		e.WalletID, e.WalletID, userID))
}

// UpdateExpense mengganti semua isi kecuali status privat, yang punya tombolnya sendiri.
func (s *Store) UpdateExpense(ctx context.Context, userID int64, e Expense) error {
	return mustAffect(s.db.ExecContext(ctx, `
		UPDATE expenses SET entry_date = ?, amount = ?, category = ?, note = ?, wallet_id = NULLIF(?, 0),
			split_with = CASE WHEN ? AND is_private = 0 THEN `+partnerID+` END
		WHERE id = ? AND user_id = ? AND `+ownWallet,
		e.Date, e.Amount, e.Category, e.Note, e.WalletID, e.Split, userID, e.ID, userID, e.WalletID, e.WalletID, userID))
}

func (s *Store) SetPrivate(ctx context.Context, userID int64, kind Kind, id int64, private bool) error {
	if !kind.Valid() {
		return ErrNotFound
	}
	return mustAffect(s.db.ExecContext(ctx, setPrivate(kind)+` WHERE id = ? AND user_id = ?`, private, id, userID))
}

// setPrivate menerima satu parameter: privat atau tidak. Pengeluaran yang dijadikan privat lepas
// dari patungan, karena pasangan tidak bisa lagi melihat asal hutangnya.
func setPrivate(kind Kind) string {
	if kind == Expenses {
		return `UPDATE expenses SET is_private = ?1, split_with = CASE WHEN ?1 THEN NULL ELSE split_with END`
	}
	return fmt.Sprintf(`UPDATE %s SET is_private = ?1`, kind)
}

func (s *Store) Delete(ctx context.Context, userID int64, kind Kind, id int64) error {
	if !kind.Valid() {
		return ErrNotFound
	}
	return mustAffect(s.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM %s WHERE id = ? AND user_id = ?`, kind), id, userID))
}

func (s *Store) HideAll(ctx context.Context, userID int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, kind := range []Kind{Journals, Tasks, Expenses} {
			if _, err := tx.Exec(setPrivate(kind)+` WHERE user_id = ?`, true, userID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Tiga parameter pertama adalah id user yang login: dompet hanya terisi untuk pemiliknya,
// jadi pengeluaran pasangan tidak pernah membawa id atau nama dompetnya.
const selectExpenses = `SELECT id, entry_date, amount, category, note, is_private,
	COALESCE((SELECT w.id FROM wallets w WHERE w.id = expenses.wallet_id AND w.user_id = ?), 0),
	COALESCE((SELECT w.name FROM wallets w WHERE w.id = expenses.wallet_id AND w.user_id = ?), ''),
	COALESCE(split_with IN (SELECT user_id FROM couple_members
		WHERE couple_id = (SELECT couple_id FROM couple_members WHERE user_id = ?)), 0),
	recurring_id IS NOT NULL
	FROM expenses`

func scanExpense(r *sql.Rows, e *Expense) error {
	return r.Scan(&e.ID, &e.Date, &e.Amount, &e.Category, &e.Note, &e.Private, &e.WalletID, &e.Wallet, &e.Split, &e.Routine)
}

// querier dipenuhi *sql.DB dan *sql.Tx.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func collect[T any](ctx context.Context, db querier, query string, scan func(*sql.Rows, *T) error, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
