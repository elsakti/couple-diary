package web

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"couple-diary/internal/store"
)

const dateLayout = "2006-01-02"
const monthLayout = "2006-01"

var (
	dayNames   = [...]string{"Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"}
	monthNames = [...]string{"", "Januari", "Februari", "Maret", "April", "Mei", "Juni", "Juli",
		"Agustus", "September", "Oktober", "November", "Desember"}
)

type category struct{ Key, Label, Icon string }

var categories = []category{
	{"makan", "Makan & minum", "utensils"},
	{"transport", "Transport", "bus"},
	{"belanja", "Belanja", "shopping-bag"},
	{"tagihan", "Tagihan", "receipt"},
	{"kencan", "Kencan", "heart"},
	{"kesehatan", "Kesehatan", "heart-pulse"},
	{"hiburan", "Hiburan", "clapperboard"},
	{"lainnya", "Lainnya", "shapes"},
}

func categoryLabel(key string) string {
	for _, c := range categories {
		if c.Key == key {
			return c.Label
		}
	}
	return key
}

func categoryIcon(key string) string {
	for _, c := range categories {
		if c.Key == key {
			return c.Icon
		}
	}
	return "shapes"
}

// expenseMeta adalah keterangan kecil di bawah judul pengeluaran.
func expenseMeta(e store.Expense) string {
	var parts []string
	if e.Note != "" { // tanpa catatan, kategori sudah menjadi judulnya
		parts = append(parts, categoryLabel(e.Category))
	}
	if e.Wallet != "" {
		parts = append(parts, e.Wallet)
	}
	if e.Split {
		parts = append(parts, "Dibagi dua")
	}
	if e.Routine {
		parts = append(parts, "Rutin")
	}
	return strings.Join(parts, ", ")
}

func initial(name string) string {
	for _, r := range name {
		return strings.ToUpper(string(r))
	}
	return ""
}

func greeting(t time.Time) string {
	switch h := t.Hour(); {
	case h < 4 || h >= 18:
		return "Selamat malam"
	case h < 11:
		return "Selamat pagi"
	case h < 15:
		return "Selamat siang"
	default:
		return "Selamat sore"
	}
}

func validCategory(key string) bool {
	for _, c := range categories {
		if c.Key == key {
			return true
		}
	}
	return false
}

// digits menulis nominal untuk isian form, tanpa "Rp". Nol menjadi kosong.
func digits(n int64) string {
	if n == 0 {
		return ""
	}
	return strings.TrimPrefix(rupiah(n), "Rp")
}

// signed menampilkan arah uangnya, juga saat bertambah.
func signed(n int64) string {
	if n > 0 {
		return "+" + rupiah(n)
	}
	return rupiah(n)
}

func rupiah(n int64) string {
	var b strings.Builder
	if n < 0 {
		b.WriteByte('-')
		n = -n
	}
	digits := strconv.FormatInt(n, 10)
	b.WriteString("Rp")
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(d)
	}
	return b.String()
}

// Titik hanya diterima sebagai pemisah ribuan yang benar. Kalau semua titik dibuang
// begitu saja, "25.5" akan diam-diam tercatat sebagai 255.
var amountPattern = regexp.MustCompile(`^(\d{1,3}(\.\d{3})+|\d+)$`)

const maxAmount = 10_000_000_000

var errAmount = errors.New("Nominal harus rupiah utuh, contoh 25000 atau 25.000.")

func parseAmount(s string) (int64, error) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "Rp"))
	if !amountPattern.MatchString(s) {
		return 0, errAmount
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(s, ".", ""), 10, 64)
	if err != nil || n <= 0 || n > maxAmount {
		return 0, errAmount
	}
	return n, nil
}

func parseDate(s string, loc *time.Location) (time.Time, bool) {
	t, err := time.ParseInLocation(dateLayout, s, loc)
	return t, err == nil && t.Year() >= 2000 && t.Year() <= 2100
}

func longDate(t time.Time) string {
	return dayNames[t.Weekday()] + ", " + shortDate(t) + " " + strconv.Itoa(t.Year())
}

func shortDate(t time.Time) string {
	return strconv.Itoa(t.Day()) + " " + monthNames[t.Month()]
}

func monthTitle(t time.Time) string {
	return monthNames[t.Month()] + " " + strconv.Itoa(t.Year())
}
