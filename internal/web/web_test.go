package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"couple-diary/internal/store"
)

const testDate = "2026-12-30"

type app struct {
	t     *testing.T
	store *store.Store
	srv   *httptest.Server
}

type client struct {
	app    *app
	id     int64
	cookie string
}

func newApp(t *testing.T, cfg Config) *app {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "db", "diary.db"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Location = time.FixedZone("WIB", 7*3600)
	h, err := New(cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return &app{t, st, srv}
}

// user melewati form register supaya tes tidak membayar PBKDF2 berkali-kali.
func (a *app) user(name string) *client {
	a.t.Helper()
	id, err := a.store.CreateUser(context.Background(), name, strings.ToUpper(name), "x")
	if err != nil {
		a.t.Fatal(err)
	}
	token := "token-" + name
	if err := a.store.CreateSession(context.Background(), hashToken(token), id, time.Now().Add(time.Hour)); err != nil {
		a.t.Fatal(err)
	}
	return &client{a, id, "session=" + token}
}

func (a *app) pair(x, y *client) {
	a.t.Helper()
	_, body := x.post("/settings/invite", nil)
	code := regexp.MustCompile(`[A-Z2-7]{5}-[A-Z2-7]{5}`).FindString(strings.ReplaceAll(body, "ABCDE-FGHIJ", ""))
	if status, _ := y.post("/settings/pair", url.Values{"code": {strings.ToLower(code)}}); status != 303 {
		a.t.Fatalf("pair: status %d", status)
	}
}

func (c *client) do(method, path string, form url.Values, header ...string) (int, string) {
	c.app.t.Helper()
	req, _ := http.NewRequest(method, c.app.srv.URL+path, strings.NewReader(form.Encode()))
	if method == "POST" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Cookie", c.cookie)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		c.app.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (c *client) get(path string) string {
	c.app.t.Helper()
	status, body := c.do("GET", path, nil)
	if status != 200 {
		c.app.t.Fatalf("GET %s: status %d", path, status)
	}
	return body
}

func (c *client) post(path string, form url.Values) (int, string) {
	c.app.t.Helper()
	return c.do("POST", path, form)
}

func (c *client) write(label, private string) {
	c.app.t.Helper()
	for path, form := range map[string]url.Values{
		"/entries/journals": {"body": {label + "-jurnal"}},
		"/entries/tasks":    {"title": {label + "-task"}},
		"/entries/expenses": {"amount": {"25.000"}, "category": {"makan"}, "note": {label + "-belanja"}},
	} {
		form.Set("d", testDate)
		form.Set("private", private)
		if status, body := c.post(path, form); status != 303 {
			c.app.t.Fatalf("POST %s: status %d: %s", path, status, body)
		}
	}
}

func (c *client) pages() string {
	return c.get("/?d="+testDate) + c.get("/expenses?m=2026-12")
}

func TestVisibility(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi, luar, lain := a.user("ana"), a.user("budi"), a.user("luar"), a.user("lain")
	a.pair(ana, budi)
	a.pair(luar, lain)
	ana.write("terbuka", "")
	ana.write("rahasia", "1")

	sees := func(who string, c *client, label string, want bool) {
		t.Helper()
		body := c.pages()
		for _, suffix := range []string{"-jurnal", "-task", "-belanja"} {
			if got := strings.Contains(body, label+suffix); got != want {
				t.Errorf("%s melihat %s%s = %v, harusnya %v", who, label, suffix, got, want)
			}
		}
	}
	sees("pemilik", ana, "terbuka", true)
	sees("pemilik", ana, "rahasia", true)
	sees("pasangan", budi, "terbuka", true)
	sees("pasangan", budi, "rahasia", false)
	sees("pasangan orang lain", luar, "terbuka", false)

	if !strings.Contains(ana.get("/expenses?m=2026-12"), "Total berdua <strong>Rp25.000</strong>") ||
		!strings.Contains(budi.get("/expenses?m=2026-12"), "Total berdua <strong>Rp25.000</strong>") {
		t.Error("total berdua harus sama di kedua akun dan tanpa pengeluaran privat")
	}

	if status, _ := budi.post("/settings/unpair", nil); status != 303 {
		t.Fatalf("unpair: status %d", status)
	}
	sees("mantan pasangan", budi, "terbuka", false)
	sees("pemilik setelah unpair", ana, "terbuka", true)
}

func TestHideAll(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi := a.user("ana"), a.user("budi")
	a.pair(ana, budi)
	ana.write("lama", "")
	budi.write("milikbudi", "")
	ana.post("/settings/hide-all", nil)
	if strings.Contains(budi.pages(), "lama-") {
		t.Error("catatan masih terlihat setelah semua dijadikan privat")
	}
	if !strings.Contains(ana.pages(), "milikbudi-") {
		t.Error("hide-all ikut mengubah catatan pasangan")
	}
}

// Pasangan hanya boleh membaca. Semua aksi tulis ke id miliknya harus berakhir 404.
func TestPartnerCannotModify(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi := a.user("ana"), a.user("budi")
	a.pair(ana, budi)
	ana.write("asli", "")

	form := url.Values{"d": {testDate}, "body": {"diubah"}, "done": {"1"}, "private": {"1"}}
	paths := []string{"/entries/journals/1/body", "/entries/tasks/1/done", "/entries/users/1/delete", "/entries/journals/abc/delete"}
	for _, kind := range []string{"journals", "tasks", "expenses"} {
		paths = append(paths, "/entries/"+kind+"/1/private", "/entries/"+kind+"/1/delete")
	}
	for _, p := range paths {
		if status, _ := budi.post(p, form); status != 404 {
			t.Errorf("POST %s: status %d, harusnya 404", p, status)
		}
	}
	day, err := a.store.Day(context.Background(), ana.id, store.Mine, testDate)
	if err != nil || len(day.Journals) != 1 || len(day.Tasks) != 1 || len(day.Expenses) != 1 {
		t.Fatalf("data berubah: %+v, %v", day, err)
	}
	if day.Journals[0].Body != "asli-jurnal" || day.Tasks[0].Done || day.Journals[0].Private {
		t.Errorf("isi berubah: %+v", day)
	}
}

func TestPairCode(t *testing.T) {
	a := newApp(t, Config{})
	ctx := context.Background()
	ana, budi, cici := a.user("ana"), a.user("budi"), a.user("cici")
	hour := time.Now().Add(time.Hour)

	a.store.CreatePairCode(ctx, ana.id, hashToken("K"), time.Now().Add(-time.Second))
	if err := a.store.RedeemPairCode(ctx, budi.id, hashToken("K")); err != store.ErrInvalidCode {
		t.Errorf("kode kedaluwarsa: %v", err)
	}
	a.store.CreatePairCode(ctx, ana.id, hashToken("L"), hour)
	if err := a.store.RedeemPairCode(ctx, ana.id, hashToken("L")); err != store.ErrInvalidCode {
		t.Errorf("kode sendiri: %v", err)
	}

	// Dua orang menukar kode yang sama secara bersamaan: hanya satu yang boleh berhasil.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, c := range []*client{budi, cici} {
		wg.Go(func() { errs[i] = a.store.RedeemPairCode(ctx, c.id, hashToken("L")) })
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Errorf("harus tepat satu yang berhasil: %v", errs)
	}
	if err := a.store.CreatePairCode(ctx, ana.id, hashToken("M"), hour); err != store.ErrAlreadyPaired {
		t.Errorf("sudah berpasangan tapi bisa mengundang: %v", err)
	}
}

func TestAccessControl(t *testing.T) {
	a := newApp(t, Config{})
	ana := a.user("ana")
	anon := &client{app: a}
	for _, p := range []string{"/", "/expenses", "/settings"} {
		if status, _ := anon.do("GET", p, nil); status != 303 {
			t.Errorf("GET %s tanpa login: status %d", p, status)
		}
	}
	form := url.Values{"d": {testDate}, "title": {"csrf"}}
	if status, _ := ana.do("POST", "/entries/tasks", form, "Sec-Fetch-Site", "cross-site"); status != 403 {
		t.Errorf("request lintas origin: status %d", status)
	}
	if status, _ := ana.do("POST", "/entries/tasks", form, "Origin", "https://jahat.example"); status != 403 {
		t.Errorf("Origin asing: status %d", status)
	}
	if status, _ := anon.do("POST", "/register", url.Values{"signup_code": {""}}); status != 403 {
		t.Errorf("pendaftaran tanpa SIGNUP_CODE harus tertutup: status %d", status)
	}
	ana.post("/entries/journals", url.Values{"d": {testDate}, "body": {`<script>alert(1)</script>`}})
	if strings.Contains(ana.get("/?d="+testDate), "<script>alert") {
		t.Error("isi jurnal tidak di-escape")
	}
}

func TestRegisterLoginLimit(t *testing.T) {
	a := newApp(t, Config{SignupCode: "rahasia"})
	anon := &client{app: a}
	reg := url.Values{"signup_code": {"rahasia"}, "username": {"Ana"}, "name": {"Ana"}, "password": {"password-panjang"}}
	if status, body := anon.post("/register", reg); status != 303 {
		t.Fatalf("register: %d %s", status, body)
	}
	if status, _ := anon.post("/login", url.Values{"username": {"ANA"}, "password": {"password-panjang"}}); status != 303 {
		t.Errorf("login benar: status %d", status)
	}
	bad := url.Values{"username": {"ana"}, "password": {"salah-salah-salah"}}
	for i := range 11 {
		want := 401
		if i == 10 {
			want = 429
		}
		if status, _ := anon.post("/login", bad); status != want {
			t.Fatalf("percobaan %d: status %d, harusnya %d", i+1, status, want)
		}
	}
}

func TestParseAmount(t *testing.T) {
	for in, want := range map[string]int64{"25000": 25000, "25.000": 25000, "Rp 1.250.000": 1250000, " 500 ": 500} {
		if got, err := parseAmount(in); err != nil || got != want {
			t.Errorf("parseAmount(%q) = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "0", "-5", "25.5", "25,5", "25.00", "1e9", "99999999999999999999"} {
		if got, err := parseAmount(in); err == nil {
			t.Errorf("parseAmount(%q) = %d, harusnya ditolak", in, got)
		}
	}
}

func TestBackupWhileWriting(t *testing.T) {
	a := newApp(t, Config{})
	ana := a.user("ana")
	ctx := context.Background()
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 50 {
			if err := a.store.AddTask(ctx, ana.id, testDate, fmt.Sprint(i), false); err != nil {
				t.Error(err)
			}
		}
	})
	dest := filepath.Join(t.TempDir(), "salinan.db")
	if err := a.store.Backup(ctx, dest); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	restored, err := store.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if _, err := restored.UserByUsername(ctx, "ana"); err != nil {
		t.Errorf("user hilang dari backup: %v", err)
	}
}
