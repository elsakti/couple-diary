package store

import (
	"context"
	"database/sql"
)

type Goal struct {
	ID       int64
	Name     string
	Amount   int64
	Due      string // kosong berarti tanpa tenggat
	Private  bool
	Done     bool
	Mine     bool // dibuat oleh user yang login; hanya pembuat yang bisa mengubah
	Deposits []Deposit
}

type Deposit struct {
	ID     int64
	GoalID int64
	Date   string
	Amount int64
	Mine   bool
	Name   string // penyetor
}

// visibleGoal meloloskan target sendiri dan target pasangan yang tidak privat. Parameter: user, user.
const visibleGoal = `(goals.user_id = ? OR goals.is_private = 0 AND goals.user_id = ` + partnerID + `)`

func (s *Store) Goals(ctx context.Context, viewer int64) ([]Goal, error) {
	goals, err := collect(ctx, s.db, `
		SELECT id, name, amount, due_date, is_private, is_done, user_id = ? FROM goals WHERE `+visibleGoal+` ORDER BY is_done, id`,
		func(r *sql.Rows, g *Goal) error {
			return r.Scan(&g.ID, &g.Name, &g.Amount, &g.Due, &g.Private, &g.Done, &g.Mine)
		}, viewer, viewer, viewer)
	if err != nil {
		return nil, err
	}
	deposits, err := collect(ctx, s.db, `
		SELECT d.id, d.goal_id, d.entry_date, d.amount, d.user_id = ?, u.name
		FROM deposits d JOIN goals ON goals.id = d.goal_id JOIN users u ON u.id = d.user_id
		WHERE `+visibleGoal+` ORDER BY d.entry_date DESC, d.id DESC`,
		func(r *sql.Rows, d *Deposit) error {
			return r.Scan(&d.ID, &d.GoalID, &d.Date, &d.Amount, &d.Mine, &d.Name)
		}, viewer, viewer, viewer)
	for i := range goals {
		for _, d := range deposits {
			if d.GoalID == goals[i].ID {
				goals[i].Deposits = append(goals[i].Deposits, d)
			}
		}
	}
	return goals, err
}

func (s *Store) AddGoal(ctx context.Context, userID int64, g Goal) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM goals WHERE user_id = ?`, userID).Scan(&count); err != nil {
			return err
		}
		if count >= MaxGoals {
			return ErrLimit
		}
		_, err := tx.Exec(`INSERT INTO goals (user_id, name, amount, due_date, is_private) VALUES (?, ?, ?, ?, ?)`,
			userID, g.Name, g.Amount, g.Due, g.Private)
		return err
	})
}

func (s *Store) UpdateGoal(ctx context.Context, userID int64, g Goal) error {
	return mustAffect(s.db.ExecContext(ctx, `UPDATE goals SET name = ?, amount = ?, due_date = ? WHERE id = ? AND user_id = ?`,
		g.Name, g.Amount, g.Due, g.ID, userID))
}

func (s *Store) SetGoalDone(ctx context.Context, userID, id int64, done bool) error {
	return mustAffect(s.db.ExecContext(ctx, `UPDATE goals SET is_done = ? WHERE id = ? AND user_id = ?`, done, id, userID))
}

// DeleteGoal ikut menghapus setorannya, jadi uangnya kembali ke dompet masing-masing.
func (s *Store) DeleteGoal(ctx context.Context, userID, id int64) error {
	return mustAffect(s.db.ExecContext(ctx, `DELETE FROM goals WHERE id = ? AND user_id = ?`, id, userID))
}

func (s *Store) AddDeposit(ctx context.Context, userID, goalID, walletID, amount int64, date string) error {
	return mustAffect(s.db.ExecContext(ctx, `
		INSERT INTO deposits (goal_id, user_id, wallet_id, entry_date, amount)
		SELECT goals.id, ?, NULLIF(?, 0), ?, ? FROM goals WHERE goals.id = ? AND goals.is_done = 0 AND `+visibleGoal+` AND `+ownWallet,
		userID, walletID, date, amount, goalID, userID, userID, walletID, walletID, userID))
}

func (s *Store) DeleteDeposit(ctx context.Context, userID, id int64) error {
	return mustAffect(s.db.ExecContext(ctx, `DELETE FROM deposits WHERE id = ? AND user_id = ?`, id, userID))
}
