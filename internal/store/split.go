package store

import (
	"context"
	"database/sql"
	"errors"
)

var ErrOverpaid = errors.New("store: settlement exceeds debt")

const maxSplitItems = 100

// SplitItem adalah satu baris riwayat patungan dilihat dari user yang login.
type SplitItem struct {
	ID       int64
	Settled  bool // pelunasan, bukan pengeluaran
	Date     string
	Amount   int64
	Effect   int64 // menambah (positif) atau mengurangi piutang user ke pasangan
	Category string
	Note     string
	Mine     bool   // user yang membayar
	Editable bool   // pelunasan yang dicatat user sendiri
	WalletID int64  // dompet user sendiri pada pelunasan ini
	Wallet   string // tidak pernah berisi dompet pasangan
}

// Parameter pertama setiap query di bawah adalah id user yang login. Hanya pengeluaran yang
// dibagi dengan pasangan saat ini yang dihitung; pecahan rupiah ditanggung yang membayar.
const splitItems = `WITH me(id) AS (SELECT ?1), them(id) AS (SELECT p.user_id FROM couple_members a
		JOIN couple_members p ON p.couple_id = a.couple_id AND p.user_id <> a.user_id WHERE a.user_id = ?1),
	items AS (
		SELECT e.id, 0 AS settled, e.entry_date, e.amount,
			CASE WHEN e.user_id = me.id THEN e.amount / 2 ELSE -(e.amount / 2) END AS effect,
			e.category, e.note, e.user_id = me.id AS mine, 0 AS editable, 0 AS wallet_id
		FROM expenses e, me, them WHERE e.is_private = 0
			AND (e.user_id = me.id AND e.split_with = them.id OR e.user_id = them.id AND e.split_with = me.id)
		UNION ALL
		SELECT t.id, 1, t.entry_date, t.amount, CASE WHEN t.from_user = me.id THEN t.amount ELSE -t.amount END,
			'', '', t.from_user = me.id, t.created_by = me.id,
			COALESCE(CASE WHEN t.from_user = me.id THEN t.from_wallet ELSE t.to_wallet END, 0)
		FROM settlements t, me, them
		WHERE t.from_user = me.id AND t.to_user = them.id OR t.from_user = them.id AND t.to_user = me.id
	) `

// SplitBalance positif berarti pasangan berhutang ke user, negatif berarti sebaliknya.
func (s *Store) SplitBalance(ctx context.Context, userID int64) (int64, error) {
	return splitBalance(ctx, s.db, userID)
}

func splitBalance(ctx context.Context, q querier, userID int64) (balance int64, err error) {
	err = q.QueryRowContext(ctx, splitItems+`SELECT COALESCE(SUM(effect), 0) FROM items`, userID).Scan(&balance)
	return balance, err
}

func (s *Store) SplitItems(ctx context.Context, userID int64) ([]SplitItem, error) {
	return collect(ctx, s.db, splitItems+`
		SELECT id, settled, entry_date, amount, effect, category, note, mine, editable, wallet_id,
			COALESCE((SELECT name FROM wallets WHERE id = wallet_id), '')
		FROM items ORDER BY entry_date DESC, settled DESC, id DESC LIMIT ?2`,
		func(r *sql.Rows, i *SplitItem) error {
			return r.Scan(&i.ID, &i.Settled, &i.Date, &i.Amount, &i.Effect, &i.Category, &i.Note, &i.Mine, &i.Editable, &i.WalletID, &i.Wallet)
		}, userID, maxSplitItems)
}

// Settle mencatat pelunasan dari yang berhutang ke yang menalangi. walletID adalah dompet milik
// user yang mencatat; sisi pasangan diisi sendiri oleh pasangan lewat SetSettlementWallet.
func (s *Store) Settle(ctx context.Context, userID, walletID, amount int64, date string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		balance, err := splitBalance(ctx, tx, userID)
		if err != nil {
			return err
		}
		if amount > max(balance, -balance) {
			return ErrOverpaid
		}
		return mustAffect(tx.Exec(`
			INSERT INTO settlements (from_user, to_user, from_wallet, to_wallet, created_by, entry_date, amount)
			SELECT CASE WHEN ?1 THEN ?2 ELSE p.user_id END, CASE WHEN ?1 THEN p.user_id ELSE ?2 END,
				CASE WHEN ?1 THEN NULLIF(?3, 0) END, CASE WHEN ?1 THEN NULL ELSE NULLIF(?3, 0) END, ?2, ?4, ?5
			FROM couple_members a JOIN couple_members p ON p.couple_id = a.couple_id AND p.user_id <> a.user_id
			WHERE a.user_id = ?2 AND (?3 = 0 OR EXISTS (SELECT 1 FROM wallets WHERE id = ?3 AND user_id = ?2))`,
			balance < 0, userID, walletID, date, amount))
	})
}

func (s *Store) SetSettlementWallet(ctx context.Context, userID, id, walletID int64) error {
	return mustAffect(s.db.ExecContext(ctx, `
		UPDATE settlements SET
			from_wallet = CASE WHEN from_user = ?1 THEN NULLIF(?2, 0) ELSE from_wallet END,
			to_wallet = CASE WHEN to_user = ?1 THEN NULLIF(?2, 0) ELSE to_wallet END
		WHERE id = ?3 AND ?1 IN (from_user, to_user) AND (?2 = 0 OR EXISTS (SELECT 1 FROM wallets WHERE id = ?2 AND user_id = ?1))`,
		userID, walletID, id))
}

func (s *Store) DeleteSettlement(ctx context.Context, userID, id int64) error {
	return mustAffect(s.db.ExecContext(ctx, `DELETE FROM settlements WHERE id = ? AND created_by = ?`, id, userID))
}
