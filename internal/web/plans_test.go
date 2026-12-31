package web

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"couple-diary/internal/store"
)

func (c *client) must(path string, form url.Values) {
	c.app.t.Helper()
	if status, body := c.post(path, form); status != 303 {
		c.app.t.Fatalf("POST %s: status %d: %s", path, status, body)
	}
}

func (c *client) want(status int, path string, form url.Values) {
	c.app.t.Helper()
	if got, _ := c.post(path, form); got != status {
		c.app.t.Errorf("POST %s: status %d, harusnya %d", path, got, status)
	}
}

func (c *client) balance(index int, want int64) {
	c.app.t.Helper()
	if got := c.balances()[index]; got.Balance != want {
		c.app.t.Errorf("saldo %s = %d, harusnya %d", got.Name, got.Balance, want)
	}
}

func (c *client) debt(want int64) {
	c.app.t.Helper()
	if got, err := c.app.store.SplitBalance(context.Background(), c.id); err != nil || got != want {
		c.app.t.Errorf("piutang %s = %d (%v), harusnya %d", c.cookie, got, err, want)
	}
}

func TestEditExpense(t *testing.T) {
	a := newApp(t, Config{})
	ana := a.user("ana")
	w := ana.wallet("Jajan", "100.000")
	ana.must("/entries/expenses", expense("30.000", w.ID, ""))
	ana.must("/entries/expenses/1", url.Values{"date": {"2026-12-29"}, "amount": {"25.000"}, "category": {"transport"}, "note": {"ojek"}, "wallet": {fmt.Sprint(w.ID)}})
	ana.balance(0, 75_000)
	day, _ := a.store.Day(context.Background(), ana.id, store.Mine, "2026-12-29")
	if len(day.Expenses) != 1 || day.Expenses[0].Note != "ojek" || day.Expenses[0].Category != "transport" {
		t.Errorf("hasil edit: %+v", day.Expenses)
	}
	ana.want(422, "/entries/expenses/1", url.Values{"date": {"kemarin"}, "amount": {"1"}, "category": {"makan"}})
	ana.want(422, "/entries/expenses/1", url.Values{"date": {testDate}, "amount": {"2.5"}, "category": {"makan"}})
	ana.want(404, "/entries/expenses/99", url.Values{"date": {testDate}, "amount": {"1"}, "category": {"makan"}})
}

func TestTransfer(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi := a.user("ana"), a.user("budi")
	jajan, tabungan, asing := ana.wallet("Jajan", ""), ana.wallet("Tabungan", "500.000"), budi.wallet("Asing", "9.000")
	form := func(from, to int64, amount string) url.Values {
		return url.Values{"from": {fmt.Sprint(from)}, "to": {fmt.Sprint(to)}, "amount": {amount}}
	}
	ana.must("/transfers", form(tabungan.ID, jajan.ID, "200.000"))
	ana.balance(0, 200_000)
	ana.balance(1, 300_000)
	if w := ana.balances()[0]; w.In != 0 || w.Out != 0 || w.Moved != 200_000 {
		t.Errorf("pindahan tidak boleh dihitung sebagai masuk atau keluar: %+v", w)
	}
	ana.want(422, "/transfers", form(jajan.ID, jajan.ID, "1"))
	ana.want(404, "/transfers", form(jajan.ID, asing.ID, "1"))
	ana.want(404, "/transfers", form(asing.ID, jajan.ID, "1"))
	budi.want(404, "/transfers/1/delete", nil)

	ana.must(fmt.Sprintf("/wallets/%d/delete", tabungan.ID), nil)
	ana.balance(0, 200_000) // uang yang sudah pindah tidak ikut hilang
	if !strings.Contains(ana.get("/wallets"), "Dari dompet yang dihapus") {
		t.Error("riwayat pindahan hilang")
	}
	ana.must("/transfers/1/delete", nil)
	ana.balance(0, 0)
}

func TestBudgets(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	limits := map[string]int64{"makan": 1_500_000, "belanja": 100_000, "transport": 100_000}
	items := []store.Expense{{Category: "makan", Amount: 1_100_000}, {Category: "belanja", Amount: 150_000}, {Category: "transport", Amount: 80_000}, {Category: "kencan", Amount: 5}}
	got := newBudgets(limits, items, "2026-12", now)
	want := []string{"belanja over Lewat Rp50.000", "transport near Sisa Rp20.000 untuk 9 hari, Rp2.222 per hari", "makan  Sisa Rp400.000 untuk 9 hari, Rp44.444 per hari"}
	for i, b := range got {
		if s := b.Key + " " + b.Class + " " + b.Note; i >= len(want) || s != want[i] {
			t.Errorf("anggaran %d: %q", i, s)
		}
	}
	if b := newBudgets(limits, items, "2026-11", now)[2]; b.Note != "Sisa Rp400.000" {
		t.Errorf("bulan lampau: %q", b.Note)
	}

	a := newApp(t, Config{})
	ana, budi := a.user("ana"), a.user("budi")
	a.pair(ana, budi)
	today := time.Now().In(time.FixedZone("WIB", 7*3600)).Format(dateLayout)
	ana.must("/budgets", url.Values{"makan": {"123.000"}, "belanja": {""}})
	ana.must("/entries/expenses", url.Values{"d": {today}, "amount": {"120.000"}, "category": {"makan"}})
	if !strings.Contains(ana.get("/"), `class="alerts"`) || !strings.Contains(ana.get("/expenses"), "Rp123.000") {
		t.Error("anggaran yang hampir habis tidak ditampilkan")
	}
	if strings.Contains(budi.get("/")+budi.get("/expenses"), "123.000") {
		t.Error("anggaran terlihat pasangan")
	}
	ana.want(422, "/budgets", url.Values{"makan": {"seratus"}})
	ana.must("/budgets", nil)
	if strings.Contains(ana.get("/"), `class="alerts"`) {
		t.Error("anggaran tidak terhapus")
	}
}

func TestRecurringPage(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi := a.user("ana"), a.user("budi")
	a.pair(ana, budi)
	now := time.Now().In(time.FixedZone("WIB", 7*3600))
	form := url.Values{"amount": {"750.000"}, "category": {"tagihan"}, "note": {"KosAna"}, "day": {fmt.Sprint(now.Day())}, "split": {"1"}}
	ana.must("/recurring", form)
	if !strings.Contains(ana.get("/"), "KosAna") || !strings.Contains(ana.get("/recurring"), "Rp750.000") {
		t.Error("rutin yang jatuh tempo hari ini harus langsung tercatat")
	}
	ana.debt(375_000)
	if strings.Contains(budi.get("/recurring"), "KosAna") {
		t.Error("jadwal rutin terlihat pasangan")
	}
	budi.want(404, "/recurring/1", form)
	budi.want(404, "/recurring/1/delete", nil)
	ana.want(404, "/recurring/x", form)
	form.Set("day", "32")
	ana.want(422, "/recurring", form)
}

func TestGoals(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi, luar := a.user("ana"), a.user("budi"), a.user("luar")
	a.pair(ana, budi)
	wa, wb := ana.wallet("DompetAna", "1.000.000"), budi.wallet("DompetBudi", "1.000.000")
	ana.must("/goals", url.Values{"name": {"LiburanBali"}, "amount": {"5.000.000"}})
	ana.must("/goals", url.Values{"name": {"KadoKejutan"}, "amount": {"300.000"}, "private": {"1"}})
	deposit := func(amount string, wallet int64) url.Values {
		return url.Values{"amount": {amount}, "wallet": {fmt.Sprint(wallet)}}
	}
	ana.must("/goals/1/deposits", deposit("600.000", wa.ID))
	budi.must("/goals/1/deposits", deposit("400.000", wb.ID))
	ana.balance(0, 400_000)
	budi.balance(0, 600_000)
	for _, c := range []*client{ana, budi} {
		body := c.get("/goals")
		if !strings.Contains(body, "<strong>Rp1.000.000</strong> dari Rp5.000.000") || !strings.Contains(body, "Kurang Rp4.000.000") {
			t.Error("progres target harus sama di kedua akun")
		}
		if c == budi && (strings.Contains(body, "KadoKejutan") || strings.Contains(body, "DompetAna")) {
			t.Error("target privat atau dompet pasangan bocor")
		}
	}
	if strings.Contains(ana.pages(), "600.000") {
		t.Error("setoran tidak boleh dihitung sebagai pengeluaran")
	}

	budi.want(404, "/goals/2/deposits", deposit("1.000", 0))
	budi.want(404, "/goals/1/deposits", deposit("1.000", wa.ID))
	budi.want(404, "/goals/1", url.Values{"name": {"x"}, "amount": {"1"}})
	budi.want(404, "/goals/1/delete", nil)
	budi.want(404, "/deposits/1/delete", nil)
	luar.want(404, "/goals/1/deposits", deposit("1.000", 0))
	if strings.Contains(luar.get("/goals"), "LiburanBali") {
		t.Error("target terlihat orang luar")
	}

	ana.must("/goals/1/done", url.Values{"done": {"1"}})
	budi.want(404, "/goals/1/deposits", deposit("1.000", 0))
	ana.balance(0, 400_000)
	ana.must("/goals/1/delete", nil)
	ana.balance(0, 1_000_000)
	budi.balance(0, 1_000_000)
}

func TestSplit(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi, citra := a.user("ana"), a.user("budi"), a.user("citra")
	a.pair(ana, budi)
	wa, wb := ana.wallet("DompetAna", "1.000.000"), budi.wallet("DompetBudi", "1.000.000")
	shared := func(amount string, wallet int64) url.Values {
		f := expense(amount, wallet, "")
		f.Set("split", "1")
		return f
	}
	ana.must("/entries/expenses", shared("100.001", wa.ID))
	budi.must("/entries/expenses", shared("30.000", 0))
	ana.must("/entries/expenses", expense("77.000", 0, "")) // tidak dibagi
	ana.debt(35_000)
	budi.debt(-35_000)
	if !strings.Contains(ana.get("/split"), "BUDI berhutang ke kamu <strong>Rp35.000") || !strings.Contains(budi.get("/split"), "Kamu berhutang ke ANA <strong>Rp35.000") {
		t.Error("arah hutang salah")
	}

	both := shared("5.000", 0)
	both.Set("private", "1")
	ana.want(422, "/entries/expenses", both)

	settle := func(amount string, wallet int64) url.Values {
		return url.Values{"amount": {amount}, "wallet": {fmt.Sprint(wallet)}}
	}
	budi.want(409, "/settlements", settle("35.001", wb.ID))
	budi.want(404, "/settlements", settle("1.000", wa.ID))
	budi.must("/settlements", settle("20.000", wb.ID))
	ana.debt(15_000)
	budi.balance(0, 980_000)
	ana.balance(0, 899_999)
	ana.want(404, "/settlements/1/delete", nil) // dicatat budi
	ana.want(404, "/settlements/1/wallet", settle("", wb.ID))
	ana.must("/settlements/1/wallet", url.Values{"wallet": {fmt.Sprint(wa.ID)}})
	ana.balance(0, 919_999)
	budi.balance(0, 980_000)
	if strings.Contains(ana.get("/split"), "DompetBudi") || strings.Contains(budi.get("/split"), "DompetAna") {
		t.Error("nama dompet pasangan bocor di patungan")
	}
	ana.must("/settlements", settle("15.000", 0)) // yang menalangi juga bisa mencatat
	ana.debt(0)
	budi.want(409, "/settlements", settle("1", 0))
	ana.must("/settlements/2/delete", nil)
	budi.must("/settlements/1/delete", nil)
	budi.balance(0, 1_000_000)
	ana.debt(35_000)

	// Menyembunyikan catatan melepasnya dari patungan, dan membukanya lagi tidak diam-diam menagih.
	ana.must("/entries/expenses/1/private", url.Values{"d": {testDate}, "private": {"1"}})
	ana.must("/entries/expenses/1/private", url.Values{"d": {testDate}, "private": {"0"}})
	ana.debt(-15_000)

	// Hutang dengan pasangan lama tidak pindah ke pasangan baru.
	ana.must("/settings/unpair", nil)
	ana.debt(0)
	a.pair(ana, citra)
	ana.debt(0)
	citra.debt(0)
	if strings.Contains(ana.get("/split"), "bayar Rp") {
		t.Error("patungan lama muncul di pasangan baru")
	}
}
