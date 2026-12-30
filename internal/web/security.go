package web

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	pbkdf2Iterations = 600_000
	minPassword      = 10
	maxPassword      = 128
)

// hashSlots membatasi hashing paralel supaya banjir login tidak memakan seluruh CPU VPS.
var hashSlots = make(chan struct{}, 2)

// dummyHash membuat login dengan username tak dikenal sama lamanya dengan password salah.
var dummyHash = sync.OnceValue(func() string {
	h, err := HashPassword(rand.Text())
	if err != nil {
		panic(err)
	}
	return h
})

func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := derive(password, salt, pbkdf2Iterations)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

func checkPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	var iterations int
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	if _, err := fmt.Sscan(parts[1], &iterations); err != nil {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if errors.Join(err1, err2) != nil {
		return false
	}
	got, err := derive(password, salt, iterations)
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

func derive(password string, salt []byte, iterations int) ([]byte, error) {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return pbkdf2.Key(sha256.New, password, salt, iterations, 32)
}

func ValidatePassword(p string) error {
	if len(p) < minPassword || len(p) > maxPassword {
		return fmt.Errorf("Password harus %d sampai %d karakter.", minPassword, maxPassword)
	}
	return nil
}

// Token sesi dan kode undangan berentropi tinggi, jadi SHA-256 biasa cukup untuk
// menyimpannya; hashing lambat hanya diperlukan untuk password buatan manusia.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func newPairCode() string { return rand.Text()[:10] }

func normalizePairCode(s string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(s)))
}

// limiter adalah fixed-window counter di memori. Cukup untuk satu instance; bila nanti
// dijalankan lebih dari satu, pindahkan hitungannya ke penyimpanan bersama.
type limiter struct {
	mu   sync.Mutex
	hits map[string]*window
}

type window struct {
	count int
	reset time.Time
}

func newLimiter() *limiter { return &limiter{hits: map[string]*window{}} }

func (l *limiter) allow(key string, limit int, per time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.hits) > 10_000 {
		for k, w := range l.hits {
			if now.After(w.reset) {
				delete(l.hits, k)
			}
		}
	}
	w, ok := l.hits[key]
	if !ok || now.After(w.reset) {
		w = &window{reset: now.Add(per)}
		l.hits[key] = w
	}
	w.count++
	return w.count <= limit
}

func (l *limiter) clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

// clientIP hanya mempercayai header proxy yang disebut di konfigurasi. Nilai terakhir
// dipakai karena itulah yang ditambahkan proxy kita; sisanya bisa dipalsukan klien.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.ClientIPHeader != "" {
		values := strings.Split(r.Header.Get(s.cfg.ClientIPHeader), ",")
		if ip, err := netip.ParseAddr(strings.TrimSpace(values[len(values)-1])); err == nil {
			return ip.String()
		}
	}
	if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return ap.Addr().String()
	}
	return r.RemoteAddr
}
