package web

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"couple-diary/internal/store"
)

type budget struct {
	category
	Spent, Limit int64
	Class        string // kosong, "near" mulai 80%, atau "over"
	Note         string
}

type budgetLimit struct {
	category
	Limit int64
}

// newBudgets membandingkan pengeluaran sendiri di satu bulan dengan batasnya, yang paling
// terpakai lebih dulu. now menentukan sisa hari bila bulannya sedang berjalan.
func newBudgets(limits map[string]int64, items []store.Expense, month string, now time.Time) []budget {
	spent := map[string]int64{}
	for _, e := range items {
		spent[e.Category] += e.Amount
	}
	days := 0
	if now.Format(monthLayout) == month {
		days = time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, now.Location()).Day() - now.Day() + 1
	}
	var out []budget
	for _, c := range categories {
		limit := limits[c.Key]
		if limit == 0 {
			continue
		}
		b := budget{category: c, Spent: spent[c.Key], Limit: limit}
		left := limit - b.Spent
		switch {
		case left < 0:
			b.Class, b.Note = "over", "Lewat "+rupiah(-left)
		case left == 0:
			b.Class, b.Note = "over", "Sudah habis"
		default:
			if b.Spent*10 >= limit*8 {
				b.Class = "near"
			}
			b.Note = "Sisa " + rupiah(left)
			if days > 1 {
				b.Note += " untuk " + strconv.Itoa(days) + " hari, " + rupiah(left/int64(days)) + " per hari"
			}
		}
		out = append(out, b)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return float64(out[i].Spent)/float64(out[i].Limit) > float64(out[j].Spent)/float64(out[j].Limit)
	})
	return out
}

func (s *Server) budgets(r *http.Request, u store.User, month string) ([]budget, error) {
	limits, err := s.store.Budgets(r.Context(), u.ID)
	if err != nil || len(limits) == 0 {
		return nil, err
	}
	// Tanggal disimpan sebagai teks ISO, jadi "-32" berada tepat setelah hari terakhir.
	items, err := s.store.ExpensesBetween(r.Context(), u.ID, store.Mine, month+"-01", month+"-32")
	return newBudgets(limits, items, month, time.Now().In(s.cfg.Location)), err
}

func (s *Server) setBudgets(w http.ResponseWriter, r *http.Request, u store.User) {
	limits := map[string]int64{}
	for _, c := range categories {
		v := strings.TrimSpace(r.FormValue(c.Key))
		if v == "" || v == "0" {
			continue
		}
		amount, err := parseAmount(v)
		if err != nil {
			s.reject(w, r, http.StatusUnprocessableEntity, c.Label+": "+err.Error())
			return
		}
		limits[c.Key] = amount
	}
	month := r.FormValue("m")
	if _, err := time.Parse(monthLayout, month); err != nil {
		month = s.today()[:7]
	}
	s.done(w, r, s.store.SetBudgets(r.Context(), u.ID, limits), "/expenses?m="+month)
}

// done kembali ke halaman asal, atau menampilkan pesan gagalnya.
func (s *Server) done(w http.ResponseWriter, r *http.Request, err error, to string) {
	switch {
	case errors.Is(err, store.ErrLimit):
		s.reject(w, r, http.StatusConflict, "Sudah mencapai batas 50. Hapus yang tidak dipakai dulu.")
	case errors.Is(err, store.ErrOverpaid):
		s.reject(w, r, http.StatusConflict, "Nominalnya melebihi sisa hutang. Muat ulang untuk melihat angka terbaru.")
	case err != nil:
		s.fail(w, r, err)
	default:
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

type recurringData struct {
	Items   []store.Recurring
	Total   int64
	Partner *store.User
	Wallets []store.Wallet
	Day     int
	Blank   store.Expense
}

func (s *Server) recurring(w http.ResponseWriter, r *http.Request, u store.User) {
	d := recurringData{Day: time.Now().In(s.cfg.Location).Day()}
	var err error
	if d.Partner, err = s.partner(r, u); err == nil {
		d.Items, err = s.store.Recurring(r.Context(), u.ID)
	}
	if err == nil {
		d.Wallets, err = s.store.Wallets(r.Context(), u.ID, firstDate, lastDate)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, i := range d.Items {
		d.Total += i.Amount
	}
	s.render(w, r, http.StatusOK, "recurring", view{Title: "Pengeluaran rutin", Nav: "month", Tab: "recurring", User: &u, Data: d})
}

func (s *Server) saveRecurring(w http.ResponseWriter, r *http.Request, u store.User) {
	e, err := expenseForm(r)
	day, dayErr := strconv.Atoi(r.FormValue("day"))
	switch {
	case err != nil:
	case e.Note == "":
		err = errors.New("Isi keterangannya, misalnya Kos atau Listrik.")
	case dayErr != nil || day < 1 || day > 31:
		err = errors.New("Tanggal harus 1 sampai 31.")
	}
	if err != nil {
		s.reject(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	e.ID = pathID(r) // 0 berarti baru
	if r.PathValue("id") != "" && e.ID == 0 {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	today := s.today()
	if err = walletGone(s.store.SaveRecurring(r.Context(), u.ID, store.Recurring{Expense: e, Day: day}, today)); err == nil {
		// Yang jatuh tempo hari ini langsung tercatat, tidak menunggu jadwal berikutnya.
		_, err = s.store.PostRecurring(r.Context(), today)
	}
	s.done(w, r, err, "/recurring")
}

func (s *Server) deleteRecurring(w http.ResponseWriter, r *http.Request, u store.User) {
	s.done(w, r, s.store.DeleteRecurring(r.Context(), u.ID, pathID(r)), "/recurring")
}

type splitData struct {
	Balance int64
	Items   []store.SplitItem
	Partner *store.User
	Wallets []store.Wallet
}

func (s *Server) split(w http.ResponseWriter, r *http.Request, u store.User) {
	var d splitData
	var err error
	if d.Partner, err = s.partner(r, u); err == nil {
		d.Balance, err = s.store.SplitBalance(r.Context(), u.ID)
	}
	if err == nil {
		d.Items, err = s.store.SplitItems(r.Context(), u.ID)
	}
	if err == nil {
		d.Wallets, err = s.store.Wallets(r.Context(), u.ID, firstDate, lastDate)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "split", view{Title: "Patungan", Nav: "month", Tab: "split", User: &u, Data: d})
}

func (s *Server) settle(w http.ResponseWriter, r *http.Request, u store.User) {
	amount, err := parseAmount(r.FormValue("amount"))
	if err != nil {
		s.reject(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	s.done(w, r, walletGone(s.store.Settle(r.Context(), u.ID, walletID(r), amount, s.today())), "/split")
}

func (s *Server) setSettlementWallet(w http.ResponseWriter, r *http.Request, u store.User) {
	s.done(w, r, walletGone(s.store.SetSettlementWallet(r.Context(), u.ID, pathID(r), walletID(r))), "/split")
}

func (s *Server) deleteSettlement(w http.ResponseWriter, r *http.Request, u store.User) {
	s.done(w, r, s.store.DeleteSettlement(r.Context(), u.ID, pathID(r)), "/split")
}
