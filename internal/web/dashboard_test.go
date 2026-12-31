package web

import (
	"net/url"
	"strings"
	"testing"
)

func TestDashboard(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi := a.user("ana"), a.user("budi")
	if body := ana.get("/dashboard?m=2020-01"); !strings.Contains(body, "Belum ada pengeluaran") {
		t.Error("dasbor kosong tidak menampilkan keterangan")
	}
	a.pair(ana, budi)
	spend := func(c *client, date, amount, private string) {
		c.post("/entries/expenses", url.Values{"d": {date}, "amount": {amount}, "category": {"makan"}, "private": {private}})
	}
	spend(ana, "2024-02-05", "100.000", "")
	spend(ana, "2024-03-05", "150.000", "")
	spend(ana, "2024-03-31", "7.000", "1")
	spend(budi, "2024-03-10", "50.000", "")

	for _, c := range []*client{ana, budi} {
		body := c.get("/dashboard?m=2024-03")
		if !strings.Contains(body, "<strong>Rp200.000</strong>") || !strings.Contains(body, "Naik Rp100.000 dari Februari") {
			t.Error("dasbor berdua harus sama di kedua akun")
		}
		if strings.Contains(body, "Rp207.000") || strings.Contains(body, "ZgotmplZ") {
			t.Error("dasbor berdua memuat catatan privat atau markup rusak")
		}
	}
	if body := ana.get("/dashboard?m=2024-03&who=mine"); !strings.Contains(body, "<strong>Rp157.000</strong>") {
		t.Error("dasbor sendiri harus memuat catatan privat")
	}
	if body := budi.get("/dashboard?m=2024-03&who=mine"); !strings.Contains(body, "<strong>Rp50.000</strong>") {
		t.Error("dasbor sendiri tidak boleh memuat catatan pasangan")
	}
	ana.get("/dashboard?m=2099-01")
}

func TestCompact(t *testing.T) {
	for in, want := range map[int64]string{0: "0", 950: "950", 25_000: "25 rb", 2_500: "2,5 rb", 1_250_000: "1,25 jt", 2_000_000_000: "2 M"} {
		if got := compact(in); got != want {
			t.Errorf("compact(%d) = %q, harusnya %q", in, got, want)
		}
	}
}
