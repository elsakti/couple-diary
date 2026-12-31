package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestNextDue(t *testing.T) {
	for _, c := range []struct {
		day             int
		from, last, due string
	}{
		{5, "2026-12-05", "", "2026-12-05"},         // hari ini langsung jatuh tempo
		{5, "2026-12-06", "", "2027-01-05"},         // sudah lewat
		{31, "2027-02-01", "", "2027-02-28"},        // bulan pendek
		{30, "2028-02-01", "", "2028-02-29"},        // kabisat
		{31, "2027-02-28", "2027-02", "2027-03-31"}, // kembali ke 31, tidak menetap di 28
		{20, "2026-12-10", "2026-12", "2027-01-20"}, // tanggal diundur setelah tercatat bulan ini
	} {
		if got := nextDue(c.day, c.from, c.last); got != c.due {
			t.Errorf("nextDue(%d, %s, %q) = %s, harusnya %s", c.day, c.from, c.last, got, c.due)
		}
	}
}

func TestPostRecurring(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "diary.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, _ := st.CreateUser(ctx, "ana", "Ana", "x")
	other, _ := st.CreateUser(ctx, "budi", "Budi", "x")
	if err := st.AddWallet(ctx, id, "Tabungan", 5_000_000, "2026-11-01"); err != nil {
		t.Fatal(err)
	}
	wallets, _ := st.Wallets(ctx, id, "0000", "9999")
	kos := Recurring{Expense: Expense{Amount: 1_000_000, Category: "tagihan", Note: "Kos", WalletID: wallets[0].ID, Split: true}, Day: 31}
	if err := st.SaveRecurring(ctx, id, kos, "2026-11-10"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRecurring(ctx, other, kos, "2026-11-10"); err != ErrNotFound {
		t.Errorf("dompet orang lain: %v", err)
	}
	post := func(day string, want int) {
		t.Helper()
		if n, err := st.PostRecurring(ctx, day); err != nil || n != want {
			t.Errorf("%s: tercatat %d (%v), harusnya %d", day, n, err, want)
		}
	}
	post("2026-11-29", 0)
	post("2026-11-30", 1)
	post("2026-11-30", 0)
	post("2027-02-28", 3) // server mati tiga bulan
	items, _ := st.ExpensesBetween(ctx, id, Mine, "2026-01-01", "2028-01-01")
	var dates []string
	for _, e := range items {
		dates = append(dates, e.Date)
		if !e.Routine || e.Note != "Kos" || e.Split {
			t.Errorf("isi catatan rutin salah: %+v", e)
		}
	}
	if len(dates) != 4 || dates[0] != "2027-02-28" || dates[1] != "2027-01-31" || dates[2] != "2026-12-31" || dates[3] != "2026-11-30" {
		t.Errorf("tanggal: %v", dates)
	}
	if w, _ := st.Wallets(ctx, id, "0000", "9999"); w[0].Balance != 1_000_000 {
		t.Errorf("saldo %d", w[0].Balance)
	}
	// Mengubah tanggal di bulan yang sudah tercatat tidak boleh mencatat lagi.
	list, _ := st.Recurring(ctx, id)
	kos.ID, kos.Day = list[0].ID, 28
	if err := st.SaveRecurring(ctx, id, kos, "2027-02-28"); err != nil {
		t.Fatal(err)
	}
	post("2027-02-28", 0)
	if err := st.DeleteRecurring(ctx, id, kos.ID); err != nil {
		t.Fatal(err)
	}
	if items, _ = st.ExpensesBetween(ctx, id, Mine, "2026-01-01", "2028-01-01"); len(items) != 4 {
		t.Errorf("menghentikan rutin menghapus catatannya: %d tersisa", len(items))
	}
}
