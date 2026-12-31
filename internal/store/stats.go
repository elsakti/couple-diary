package store

import (
	"context"
	"database/sql"
)

// TaskCount menghitung task selesai dan seluruh task dalam [from, until).
func (s *Store) TaskCount(ctx context.Context, viewer int64, scope Scope, from, until string) (done, total int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(is_done), 0), COUNT(*) FROM tasks WHERE `+string(scope)+`
		AND entry_date >= ? AND entry_date < ?`, viewer, from, until).Scan(&done, &total)
	return done, total, err
}

// JournalDates mengembalikan tanggal dalam [from, until) yang punya jurnal.
func (s *Store) JournalDates(ctx context.Context, viewer int64, scope Scope, from, until string) (map[string]bool, error) {
	dates, err := collect(ctx, s.db, `SELECT DISTINCT entry_date FROM journals WHERE `+string(scope)+`
		AND entry_date >= ? AND entry_date < ?`, func(r *sql.Rows, d *string) error { return r.Scan(d) }, viewer, from, until)
	written := make(map[string]bool, len(dates))
	for _, d := range dates {
		written[d] = true
	}
	return written, err
}
