package web

import (
	"net/http"

	"couple-diary/internal/store"
)

// Tema disimpan di cookie per perangkat, bukan di akun: server langsung merender warna
// yang benar, jadi tidak ada kedipan dan tidak butuh JavaScript.
const themeCookie = "theme"

type theme struct{ Key, Label, Icon string }

// Yang pertama adalah bawaan.
var themes = []theme{
	{"light", "Terang", "sun"},
	{"dark", "Gelap", "moon"},
	{"auto", "Ikuti perangkat", "smartphone"},
}

func validTheme(key string) bool {
	for _, t := range themes {
		if t.Key == key {
			return true
		}
	}
	return false
}

func currentTheme(r *http.Request) string {
	if c, err := r.Cookie(themeCookie); err == nil && validTheme(c.Value) {
		return c.Value
	}
	return themes[0].Key
}

func (s *Server) updateTheme(w http.ResponseWriter, r *http.Request, _ store.User) {
	key := r.FormValue("theme")
	if !validTheme(key) {
		s.reject(w, r, http.StatusUnprocessableEntity, "Pilih tema yang tersedia.")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: themeCookie, Value: key, Path: "/", MaxAge: 365 * 24 * 3600,
		HttpOnly: true, Secure: s.cfg.SecureCookies, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/settings?ok=theme", http.StatusSeeOther)
}
