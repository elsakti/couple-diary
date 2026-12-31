// Package web berisi server HTTP, template, dan aset statis.
package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"couple-diary/internal/store"
)

//go:embed templates static
var assets embed.FS

const maxFormBytes = 256 << 10

type Config struct {
	SignupCode     string // kosong berarti pendaftaran ditutup
	ClientIPHeader string // header IP asli dari reverse proxy, kosong berarti pakai RemoteAddr
	SecureCookies  bool
	Location       *time.Location
}

type Server struct {
	cfg       Config
	store     *store.Store
	limiter   *limiter
	templates map[string]*template.Template
	static    fs.FS
	version   string
	worker    []byte
	push      *pusher
	handler   http.Handler
}

func New(cfg Config, st *store.Store) (*Server, error) {
	static, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, store: st, limiter: newLimiter(), static: static, templates: map[string]*template.Template{}}

	if s.push, err = newPusher(st); err != nil {
		return nil, err
	}
	if s.version, err = hashFiles(assets); err != nil {
		return nil, err
	}
	worker, err := fs.ReadFile(static, "sw.js")
	if err != nil {
		return nil, err
	}
	s.worker = bytes.ReplaceAll(worker, []byte("__VERSION__"), []byte(s.version))

	funcs := template.FuncMap{
		"rupiah": rupiah,
		"digits": digits,
		"signed": signed,
		"abs":    func(n int64) int64 { return max(n, -n) },
		"fields": func(e store.Expense, wallets []store.Wallet) expenseFields {
			return expenseFields{e, wallets, categories}
		},
		"category": categoryLabel,
		"asset":    func(name string) string { return "/static/" + name + "?v=" + s.version },
		// Nama ikon selalu konstanta dari template atau daftar kategori, bukan input pengguna.
		"icon": func(name string) template.HTML {
			return template.HTML(`<svg class="i" aria-hidden="true"><use href="/static/icons.svg?v=` + s.version + `#` + name + `"/></svg>`)
		},
		"categoryIcon": categoryIcon,
		"expenseMeta":  expenseMeta,
		"initial":      initial,
		"clock":        func(t time.Time) string { return t.In(cfg.Location).Format("15:04") },
		"args": func(kind string, id int64, private, split bool, date string) entryArgs {
			return entryArgs{kind, id, private, split, date}
		},
		"dayOf": func(date string) string {
			t, _ := parseDate(date, cfg.Location)
			return strconv.Itoa(t.Day()) + " " + monthNames[t.Month()][:3]
		},
	}
	for _, name := range []string{"day", "month", "recurring", "split", "wallets", "goals", "dashboard", "settings", "login", "register", "message"} {
		t, err := template.New("").Funcs(funcs).ParseFS(assets, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, err
		}
		s.templates[name] = t
	}
	s.handler = s.routes()
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.health)
	mux.Handle("GET /static/", http.StripPrefix("/static/", s.serveStatic()))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/static/icon-192.png", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /sw.js", s.serviceWorker)
	mux.HandleFunc("GET /offline", s.offline)

	mux.HandleFunc("GET /login", s.loginForm)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /register", s.registerForm)
	mux.HandleFunc("POST /register", s.register)
	mux.HandleFunc("POST /logout", s.logout)

	mux.HandleFunc("GET /{$}", s.auth(s.day))
	mux.HandleFunc("GET /expenses", s.auth(s.month))
	mux.HandleFunc("GET /dashboard", s.auth(s.dashboard))
	mux.HandleFunc("GET /report.pdf", s.auth(s.report))
	mux.HandleFunc("POST /entries/journals", s.auth(s.addJournal))
	mux.HandleFunc("POST /entries/journals/{id}/body", s.auth(s.updateJournal))
	mux.HandleFunc("POST /entries/tasks", s.auth(s.addTask))
	mux.HandleFunc("POST /entries/tasks/{id}/done", s.auth(s.setTaskDone))
	mux.HandleFunc("POST /entries/expenses", s.auth(s.addExpense))
	mux.HandleFunc("POST /entries/expenses/{id}", s.auth(s.updateExpense))
	mux.HandleFunc("POST /entries/{kind}/{id}/private", s.auth(s.setPrivate))
	mux.HandleFunc("POST /entries/{kind}/{id}/delete", s.auth(s.deleteEntry))

	mux.HandleFunc("POST /budgets", s.auth(s.setBudgets))
	mux.HandleFunc("GET /recurring", s.auth(s.recurring))
	mux.HandleFunc("POST /recurring", s.auth(s.saveRecurring))
	mux.HandleFunc("POST /recurring/{id}", s.auth(s.saveRecurring))
	mux.HandleFunc("POST /recurring/{id}/delete", s.auth(s.deleteRecurring))

	mux.HandleFunc("GET /split", s.auth(s.split))
	mux.HandleFunc("POST /settlements", s.auth(s.settle))
	mux.HandleFunc("POST /settlements/{id}/wallet", s.auth(s.setSettlementWallet))
	mux.HandleFunc("POST /settlements/{id}/delete", s.auth(s.deleteSettlement))

	mux.HandleFunc("GET /goals", s.auth(s.goals))
	mux.HandleFunc("POST /goals", s.auth(s.saveGoal))
	mux.HandleFunc("POST /goals/{id}", s.auth(s.saveGoal))
	mux.HandleFunc("POST /goals/{id}/done", s.auth(s.setGoalDone))
	mux.HandleFunc("POST /goals/{id}/delete", s.auth(s.deleteGoal))
	mux.HandleFunc("POST /goals/{id}/deposits", s.auth(s.addDeposit))
	mux.HandleFunc("POST /deposits/{id}/delete", s.auth(s.deleteDeposit))

	mux.HandleFunc("GET /wallets", s.auth(s.wallets))
	mux.HandleFunc("POST /wallets", s.auth(s.addWallet))
	mux.HandleFunc("POST /wallets/{id}/name", s.auth(s.renameWallet))
	mux.HandleFunc("POST /wallets/{id}/delete", s.auth(s.deleteWallet))
	mux.HandleFunc("POST /wallets/{id}/income", s.auth(s.addIncome))
	mux.HandleFunc("POST /income/{id}/delete", s.auth(s.deleteIncome))
	mux.HandleFunc("POST /transfers", s.auth(s.transfer))
	mux.HandleFunc("POST /transfers/{id}/delete", s.auth(s.deleteTransfer))

	mux.HandleFunc("POST /push/subscribe", s.auth(s.subscribe))
	mux.HandleFunc("POST /push/unsubscribe", s.auth(s.unsubscribe))
	mux.HandleFunc("POST /push/test", s.auth(s.testPush))

	mux.HandleFunc("GET /settings", s.auth(s.settings))
	mux.HandleFunc("POST /settings/name", s.auth(s.updateName))
	mux.HandleFunc("POST /settings/theme", s.auth(s.updateTheme))
	mux.HandleFunc("POST /settings/password", s.auth(s.updatePassword))
	mux.HandleFunc("POST /settings/invite", s.auth(s.createInvite))
	mux.HandleFunc("POST /settings/pair", s.auth(s.pair))
	mux.HandleFunc("POST /settings/unpair", s.auth(s.unpair))
	mux.HandleFunc("POST /settings/hide-all", s.auth(s.hideAll))

	// CSRF: menolak request tulis lintas origin lewat Sec-Fetch-Site/Origin, tanpa token form.
	// Reverse proxy wajib meneruskan header Host asli.
	csrf := http.NewCrossOriginProtection()
	return s.guard(csrf.Handler(mux))
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				slog.Error("panic", "path", r.URL.Path, "value", v)
				http.Error(w, "Terjadi kesalahan di server.", http.StatusInternalServerError)
			}
		}()
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if s.cfg.SecureCookies {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		http.Error(w, "database", http.StatusServiceUnavailable)
		return
	}
	w.Write([]byte("ok"))
}

func (s *Server) serveStatic() http.Handler {
	files := http.FileServerFS(s.static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("v") == s.version {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		if strings.HasSuffix(r.URL.Path, ".svg") {
			// Ilustrasi memakai <style> internal; skrip tetap diblokir.
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		}
		files.ServeHTTP(w, r)
	})
}

func (s *Server) serviceWorker(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(s.worker)
}

func (s *Server) offline(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "message", view{Title: "Tidak ada koneksi", Data: message{
		Text: "Diary butuh koneksi untuk dibuka. Sambungkan internet, lalu muat ulang halaman ini.",
	}})
}

type view struct {
	Title string
	Nav   string
	Tab   string // bagian yang aktif di halaman yang punya tab
	User  *store.User
	Theme string // diisi render
	Date  string // tanggal yang sedang dibuka, dipakai menu tambah
	Data  any
}

type message struct{ Text string }

// entryArgs adalah parameter template "actions".
type entryArgs struct {
	Kind    string
	ID      int64
	Private bool
	Split   bool
	Date    string
}

// expenseFields adalah parameter template "expense-fields".
type expenseFields struct {
	Expense    store.Expense
	Wallets    []store.Wallet
	Categories []category
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, v view) {
	v.Theme = currentTheme(r)
	var buf bytes.Buffer
	if err := s.templates[name].ExecuteTemplate(&buf, "layout", v); err != nil {
		slog.Error("render", "template", name, "err", err)
		http.Error(w, "Terjadi kesalahan di server.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}

// reject mengirim teks polos ke app.js (ditampilkan sebagai notifikasi) dan halaman
// penuh ke browser tanpa JavaScript.
func (s *Server) reject(w http.ResponseWriter, r *http.Request, status int, text string) {
	if r.Header.Get("X-Requested-With") == "fetch" {
		http.Error(w, text, status)
		return
	}
	s.render(w, r, status, "message", view{Title: "Belum tersimpan", Data: message{Text: text}})
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errWalletGone) {
		s.reject(w, r, http.StatusNotFound, "Dompet atau pengeluaran tidak ditemukan. Muat ulang halaman ini.")
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		s.reject(w, r, http.StatusNotFound, "Catatan tidak ditemukan. Mungkin sudah dihapus.")
		return
	}
	if r.Context().Err() == nil {
		slog.Error("request", "method", r.Method, "path", r.URL.Path, "err", err)
	}
	s.reject(w, r, http.StatusInternalServerError, "Terjadi kesalahan di server. Coba lagi.")
}

func hashFiles(fsys fs.FS) (string, error) {
	h := sha256.New()
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fsys, path)
		h.Write([]byte(path))
		h.Write(b)
		return err
	})
	return hex.EncodeToString(h.Sum(nil))[:12], err
}
