package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Database versi lama yang sudah berisi data harus naik versi tanpa kehilangan catatan.
func TestMigrateFromV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diary.db")
	latest := migrations
	migrations = latest[:1]
	old, err := Open(path)
	migrations = latest
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.Exec(`
		INSERT INTO users (id, username, name, password_hash) VALUES (1, 'ana', 'Ana', 'x');
		INSERT INTO expenses (user_id, entry_date, amount, category, note) VALUES (1, '2026-12-01', 25000, 'makan', 'lama')`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	for range 2 { // buka kedua kali memastikan migrasi tidak terulang
		st, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		items, err := st.ExpensesBetween(context.Background(), 1, Mine, "2026-12-01", "2027-01-01")
		if err != nil || len(items) != 1 || items[0].Note != "lama" || items[0].Amount != 25000 || items[0].WalletID != 0 {
			t.Errorf("setelah migrasi: %+v, %v", items, err)
		}
		st.Close()
	}
}
