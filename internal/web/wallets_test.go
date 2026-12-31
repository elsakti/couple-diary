package web

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"couple-diary/internal/store"
)

func (c *client) wallet(name, balance string) store.Wallet {
	c.app.t.Helper()
	if status, body := c.post("/wallets", url.Values{"name": {name}, "amount": {balance}}); status != 303 {
		c.app.t.Fatalf("buat dompet: status %d: %s", status, body)
	}
	all := c.balances()
	return all[len(all)-1]
}

func (c *client) balances() []store.Wallet {
	c.app.t.Helper()
	all, err := c.app.store.Wallets(context.Background(), c.id, firstDate, lastDate)
	if err != nil {
		c.app.t.Fatal(err)
	}
	return all
}

func expense(amount string, wallet int64, private string) url.Values {
	return url.Values{"d": {testDate}, "amount": {amount}, "category": {"makan"}, "note": {"kopi"},
		"wallet": {fmt.Sprint(wallet)}, "private": {private}}
}

func TestWalletBalance(t *testing.T) {
	a := newApp(t, Config{})
	ana := a.user("ana")
	jajan, tabungan := ana.wallet("Jajan", "100.000"), ana.wallet("Tabungan", "")

	want := func(step string, j, s int64) {
		t.Helper()
		if all := ana.balances(); all[0].Balance != j || all[1].Balance != s {
			t.Errorf("%s: saldo %d dan %d, harusnya %d dan %d", step, all[0].Balance, all[1].Balance, j, s)
		}
	}
	must := func(path string, form url.Values) {
		t.Helper()
		if status, body := ana.post(path, form); status != 303 {
			t.Fatalf("POST %s: status %d: %s", path, status, body)
		}
	}
	want("awal", 100_000, 0)
	must("/entries/expenses", expense("30.000", jajan.ID, "1"))
	want("setelah belanja", 70_000, 0)
	must(fmt.Sprintf("/wallets/%d/income", tabungan.ID), url.Values{"amount": {"50.000"}})
	moved := expense("30.000", tabungan.ID, "")
	moved.Set("date", testDate)
	must("/entries/expenses/1", moved)
	want("setelah dipindah", 100_000, 20_000)
	must("/income/2/delete", nil)
	want("saldo boleh minus", 100_000, -30_000)
	if !strings.Contains(ana.get("/wallets"), "-Rp30.000") {
		t.Error("saldo minus tidak ditampilkan")
	}
	must(fmt.Sprintf("/wallets/%d/delete", tabungan.ID), nil)
	day, _ := a.store.Day(context.Background(), ana.id, store.Mine, testDate)
	if len(day.Expenses) != 1 || day.Expenses[0].WalletID != 0 || len(ana.balances()) != 1 {
		t.Errorf("menghapus dompet harus menyisakan pengeluarannya: %+v", day.Expenses)
	}
	if status, _ := ana.post("/wallets", url.Values{"name": {" jajan "}}); status != 409 {
		t.Errorf("nama dompet ganda: status %d", status)
	}
	if status, _ := ana.post("/wallets", url.Values{"name": {"X"}, "amount": {"-5"}}); status != 422 {
		t.Errorf("saldo awal tidak valid: status %d", status)
	}
}

// Dompet sepenuhnya milik pemiliknya: pasangan tidak melihat nama atau saldonya dan tidak bisa menyentuhnya.
func TestWalletIsolation(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi := a.user("ana"), a.user("budi")
	a.pair(ana, budi)
	w := ana.wallet("DompetRahasia", "777.000")
	ana.post("/entries/expenses", expense("10.000", w.ID, ""))

	if seen := budi.pages() + budi.get("/wallets"); strings.Contains(seen, "DompetRahasia") || !strings.Contains(seen, "kopi") {
		t.Error("pasangan harus melihat pengeluarannya tanpa nama dompet")
	}
	for path, form := range map[string]url.Values{
		"/entries/expenses":                     expense("5.000", w.ID, ""),
		"/entries/expenses/1":                   {"date": {testDate}, "amount": {"1"}, "category": {"makan"}},
		fmt.Sprintf("/wallets/%d/name", w.ID):   {"name": {"diubah"}},
		fmt.Sprintf("/wallets/%d/income", w.ID): {"amount": {"1.000"}},
		fmt.Sprintf("/wallets/%d/delete", w.ID): nil,
		"/income/1/delete":                      nil,
	} {
		if status, _ := budi.post(path, form); status != 404 {
			t.Errorf("POST %s oleh pasangan: status %d, harusnya 404", path, status)
		}
	}
	if status, _ := ana.post("/entries/expenses", url.Values{"d": {testDate}, "amount": {"1"}, "category": {"makan"}, "wallet": {"abc"}}); status != 404 {
		t.Errorf("dompet tidak valid: status %d", status)
	}
	if got := ana.balances(); len(got) != 1 || got[0].Name != "DompetRahasia" || got[0].Balance != 767_000 {
		t.Errorf("dompet berubah: %+v", got)
	}
}

func TestReport(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi := a.user("ana"), a.user("budi")
	a.pair(ana, budi)
	w := ana.wallet("Jajan 🍜", "100.000")
	for i := range 80 { // cukup untuk beberapa halaman
		form := expense("1.000", w.ID, []string{"", "1"}[i%2])
		form.Set("note", strings.Repeat("catatan panjang 🍜 ", 10))
		ana.post("/entries/expenses", form)
	}
	for _, q := range []string{
		"from=2026-12-01&to=2026-12-31&detail=1",
		"from=2026-12-01&to=2026-12-31&detail=1&scope=both",
		"from=2026-12-30&to=2026-12-30",
		"from=2020-01-01&to=2020-01-31&detail=1", // kosong
	} {
		if body := ana.get("/report.pdf?" + q); !strings.HasPrefix(body, "%PDF-") || !bytes.Contains([]byte(body), []byte("%%EOF")) {
			t.Errorf("%s: bukan PDF utuh", q)
		}
	}
	for _, q := range []string{"", "from=2026-12-31&to=2026-12-01", "from=2020-01-01&to=2026-12-31", "from=x&to=y"} {
		if status, _ := ana.do("GET", "/report.pdf?"+q, nil); status != 422 {
			t.Errorf("rentang %q: status %d, harusnya 422", q, status)
		}
	}
	if status, body := ana.do("GET", "/report.pdf?from=2026-12-31&to=2026-12-01", nil, "X-Requested-With", "fetch"); status != 422 || strings.Contains(body, "<") {
		t.Errorf("rentang salah lewat fetch: %d %q", status, body)
	}
	if status, _ := (&client{app: a}).do("GET", "/report.pdf?from=2026-12-01&to=2026-12-31", nil); status != 303 {
		t.Errorf("laporan tanpa login: status %d", status)
	}
}

func TestTheme(t *testing.T) {
	a := newApp(t, Config{})
	ana := a.user("ana")
	session := ana.cookie
	const media = `media="(prefers-color-scheme: dark)"`
	for _, tc := range []struct {
		theme       string
		dark, media bool
	}{{"", false, false}, {"light", false, false}, {"dark", true, false}, {"auto", true, true}, {"ngawur", false, false}} {
		ana.cookie = session + "; theme=" + tc.theme
		body := ana.get("/")
		if strings.Contains(body, "/static/dark.css") != tc.dark || strings.Contains(body, media) != tc.media {
			t.Errorf("tema %q salah dirender", tc.theme)
		}
	}
	if status, _ := ana.post("/settings/theme", url.Values{"theme": {"ngawur"}}); status != 422 {
		t.Errorf("tema tidak dikenal: status %d", status)
	}
	if status, _ := ana.post("/settings/theme", url.Values{"theme": {"dark"}}); status != 303 {
		t.Errorf("ganti tema: status %d", status)
	}
}
