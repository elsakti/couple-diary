package web

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"couple-diary/internal/store"
)

const (
	sessionTTL  = 60 * 24 * time.Hour
	pairCodeTTL = 24 * time.Hour
	maxName     = 40
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9_.]{3,30}$`)

type authedHandler func(http.ResponseWriter, *http.Request, store.User)

func (s *Server) auth(next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, err := s.currentUser(r)
		if errors.Is(err, store.ErrNotFound) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		next(w, r, user)
	}
}

func (s *Server) currentUser(r *http.Request) (store.User, error) {
	c, err := r.Cookie(s.cookieName())
	if err != nil {
		return store.User{}, store.ErrNotFound
	}
	return s.store.UserBySession(r.Context(), hashToken(c.Value))
}

func (s *Server) cookieName() string {
	if s.cfg.SecureCookies {
		return "__Host-session"
	}
	return "session"
}

func (s *Server) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: s.cfg.SecureCookies, SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token := rand.Text()
	if err := s.store.CreateSession(r.Context(), hashToken(token), userID, time.Now().Add(sessionTTL)); err != nil {
		return err
	}
	s.setCookie(w, token, int(sessionTTL.Seconds()))
	return nil
}

type accountForm struct {
	Username, Name, Error string
	SignupOpen            bool
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	s.renderLogin(w, r, http.StatusOK, accountForm{})
}

func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request, status int, f accountForm) {
	f.SignupOpen = s.cfg.SignupCode != ""
	s.render(w, r, status, "login", view{Title: "Masuk", Data: f})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	f := accountForm{Username: strings.ToLower(strings.TrimSpace(r.FormValue("username")))}
	userKey := "login-user:" + f.Username
	if !s.limiter.allow("login-ip:"+s.clientIP(r), 20, 15*time.Minute) || !s.limiter.allow(userKey, 10, 15*time.Minute) {
		f.Error = "Terlalu banyak percobaan. Coba lagi dalam 15 menit."
		s.renderLogin(w, r, http.StatusTooManyRequests, f)
		return
	}
	user, err := s.store.UserByUsername(r.Context(), f.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	hash := user.PasswordHash
	if err != nil {
		hash = dummyHash()
	}
	if ok := checkPassword(hash, limitPassword(r.FormValue("password"))); !ok || err != nil {
		f.Error = "Username atau password salah."
		s.renderLogin(w, r, http.StatusUnauthorized, f)
		return
	}
	s.limiter.clear(userKey)
	if err := s.startSession(w, r, user.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// limitPassword mencegah hashing input raksasa; password sepanjang itu memang tidak sah.
func limitPassword(p string) string {
	if len(p) > maxPassword {
		return ""
	}
	return p
}

func (s *Server) registerForm(w http.ResponseWriter, r *http.Request) {
	s.renderRegister(w, r, http.StatusOK, accountForm{})
}

func (s *Server) renderRegister(w http.ResponseWriter, r *http.Request, status int, f accountForm) {
	f.SignupOpen = s.cfg.SignupCode != ""
	s.render(w, r, status, "register", view{Title: "Buat akun", Data: f})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	f := accountForm{
		Username: strings.ToLower(strings.TrimSpace(r.FormValue("username"))),
		Name:     strings.TrimSpace(r.FormValue("name")),
	}
	password := r.FormValue("password")
	code := strings.TrimSpace(r.FormValue("signup_code"))

	status := http.StatusUnprocessableEntity
	switch {
	case s.cfg.SignupCode == "":
		status, f.Error = http.StatusForbidden, "Pendaftaran sedang ditutup."
	case !s.limiter.allow("register:"+s.clientIP(r), 10, time.Hour):
		status, f.Error = http.StatusTooManyRequests, "Terlalu banyak percobaan. Coba lagi dalam satu jam."
	case subtle.ConstantTimeCompare([]byte(code), []byte(s.cfg.SignupCode)) != 1:
		f.Error = "Kode pendaftaran salah."
	case !usernamePattern.MatchString(f.Username):
		f.Error = "Username 3 sampai 30 karakter: huruf kecil, angka, titik, atau garis bawah."
	case !validName(f.Name):
		f.Error = "Nama harus 1 sampai 40 karakter."
	default:
		if err := ValidatePassword(password); err != nil {
			f.Error = err.Error()
		}
	}
	if f.Error != "" {
		s.renderRegister(w, r, status, f)
		return
	}

	hash, err := HashPassword(password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id, err := s.store.CreateUser(r.Context(), f.Username, f.Name, hash)
	if errors.Is(err, store.ErrUsernameTaken) {
		f.Error = "Username sudah dipakai. Pilih yang lain."
		s.renderRegister(w, r, http.StatusConflict, f)
		return
	}
	if err == nil {
		err = s.startSession(w, r, id)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

func validName(name string) bool {
	n := utf8.RuneCountInString(name)
	return n >= 1 && n <= maxName
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookieName()); err == nil {
		if err := s.store.DeleteSession(r.Context(), hashToken(c.Value)); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.setCookie(w, "", -1)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

type settingsData struct {
	Partner *store.User
	Code    string
	Error   string
	Notice  string
	Themes  []theme
	PushKey string
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request, u store.User) {
	notices := map[string]string{
		"name": "Nama disimpan.", "theme": "Tema disimpan.", "pair": "Kalian sudah terhubung.",
		"unpair": "Hubungan diputus. Catatanmu tetap utuh.", "hide": "Semua catatan lamamu sekarang privat.",
	}
	s.renderSettings(w, r, http.StatusOK, u, settingsData{Notice: notices[r.URL.Query().Get("ok")]})
}

func (s *Server) renderSettings(w http.ResponseWriter, r *http.Request, status int, u store.User, d settingsData) {
	partner, err := s.partner(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Partner, d.Themes, d.PushKey = partner, themes, s.push.publicKey()
	s.render(w, r, status, "settings", view{Title: "Pengaturan", Nav: "settings", User: &u, Data: d})
}

// partner mengembalikan nil bila belum terhubung.
func (s *Server) partner(r *http.Request, u store.User) (*store.User, error) {
	p, err := s.store.Partner(r.Context(), u.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Server) updateName(w http.ResponseWriter, r *http.Request, u store.User) {
	name := strings.TrimSpace(r.FormValue("name"))
	if !validName(name) {
		s.renderSettings(w, r, http.StatusUnprocessableEntity, u, settingsData{Error: "Nama harus 1 sampai 40 karakter."})
		return
	}
	s.settingsDone(w, r, s.store.UpdateName(r.Context(), u.ID, name), "name")
}

func (s *Server) updatePassword(w http.ResponseWriter, r *http.Request, u store.User) {
	d := settingsData{}
	status := http.StatusUnprocessableEntity
	if !s.limiter.allow("password:"+u.Username, 10, 15*time.Minute) {
		status, d.Error = http.StatusTooManyRequests, "Terlalu banyak percobaan. Coba lagi dalam 15 menit."
	} else if err := ValidatePassword(r.FormValue("new_password")); err != nil {
		d.Error = err.Error()
	} else if !checkPassword(u.PasswordHash, limitPassword(r.FormValue("current_password"))) {
		d.Error = "Password saat ini salah."
	}
	if d.Error != "" {
		s.renderSettings(w, r, status, u, d)
		return
	}
	hash, err := HashPassword(r.FormValue("new_password"))
	if err == nil {
		err = s.store.UpdatePassword(r.Context(), u.ID, hash)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setCookie(w, "", -1)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// createInvite langsung merender halaman karena kode asli tidak disimpan dan hanya
// bisa ditampilkan sekali ini.
func (s *Server) createInvite(w http.ResponseWriter, r *http.Request, u store.User) {
	code := newPairCode()
	err := s.store.CreatePairCode(r.Context(), u.ID, hashToken(code), time.Now().Add(pairCodeTTL))
	if errors.Is(err, store.ErrAlreadyPaired) {
		http.Redirect(w, r, "/settings", http.StatusSeeOther)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderSettings(w, r, http.StatusOK, u, settingsData{Code: code[:5] + "-" + code[5:]})
}

func (s *Server) pair(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.limiter.allow("pair:"+u.Username, 10, 15*time.Minute) {
		s.renderSettings(w, r, http.StatusTooManyRequests, u, settingsData{Error: "Terlalu banyak percobaan. Coba lagi dalam 15 menit."})
		return
	}
	err := s.store.RedeemPairCode(r.Context(), u.ID, hashToken(normalizePairCode(r.FormValue("code"))))
	switch {
	case errors.Is(err, store.ErrInvalidCode):
		s.renderSettings(w, r, http.StatusUnprocessableEntity, u, settingsData{Error: "Kode tidak berlaku. Minta pasanganmu membuat kode baru."})
	case errors.Is(err, store.ErrAlreadyPaired):
		s.renderSettings(w, r, http.StatusConflict, u, settingsData{Error: "Salah satu akun sudah terhubung dengan orang lain."})
	default:
		s.settingsDone(w, r, err, "pair")
	}
}

func (s *Server) unpair(w http.ResponseWriter, r *http.Request, u store.User) {
	s.settingsDone(w, r, s.store.Unpair(r.Context(), u.ID), "unpair")
}

func (s *Server) hideAll(w http.ResponseWriter, r *http.Request, u store.User) {
	s.settingsDone(w, r, s.store.HideAll(r.Context(), u.ID), "hide")
}

func (s *Server) settingsDone(w http.ResponseWriter, r *http.Request, err error, ok string) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings?ok="+ok, http.StatusSeeOther)
}
