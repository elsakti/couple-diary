package web

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"couple-diary/internal/store"
)

const (
	maxJournal = 20_000
	maxLine    = 200
)

type dayData struct {
	Greeting, Add      string
	Date, Heading      string
	IsToday            bool
	PrevWeek           string
	NextWeek           string
	Week               []weekDay
	Mine, Theirs       store.Day
	DoneCount          int
	Partner            *store.User
	Categories         []category
	MySpent, TheySpent int64
	Wallets            []store.Wallet
	Wallet             int64    // dompet yang terpilih di form
	Budgets            []budget // yang hampir atau sudah habis bulan ini
}

type weekDay struct {
	Date, Label, Name      string
	Number                 int
	Selected, Today        bool
	MineActive, TheyActive bool
}

func (s *Server) day(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	now := time.Now().In(s.cfg.Location)
	today := now.Format(dateLayout)
	date, ok := parseDate(r.URL.Query().Get("d"), s.cfg.Location)
	if !ok {
		date, _ = parseDate(today, s.cfg.Location)
	}
	key := date.Format(dateLayout)

	partner, err := s.partner(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := dayData{Greeting: greeting(now), Add: r.URL.Query().Get("add"), Date: key, Heading: longDate(date), IsToday: key == today, Partner: partner, Categories: categories}

	if d.Mine, err = s.store.Day(ctx, u.ID, store.Mine, key); err != nil {
		s.fail(w, r, err)
		return
	}
	if d.Theirs, err = s.store.Day(ctx, u.ID, store.Partner, key); err != nil {
		s.fail(w, r, err)
		return
	}
	for _, t := range d.Mine.Tasks {
		if t.Done {
			d.DoneCount++
		}
	}
	if d.Wallets, err = s.store.Wallets(ctx, u.ID, key, key); err != nil {
		s.fail(w, r, err)
		return
	}
	if d.Wallet, err = s.store.LastWallet(ctx, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if month := today[:7]; key[:7] == month {
		all, err := s.budgets(r, u, month)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, b := range all {
			if b.Class != "" {
				d.Budgets = append(d.Budgets, b)
			}
		}
	}
	d.MySpent, d.TheySpent = sum(d.Mine.Expenses), sum(d.Theirs.Expenses)

	monday := date.AddDate(0, 0, -(int(date.Weekday())+6)%7)
	until := monday.AddDate(0, 0, 7)
	d.PrevWeek, d.NextWeek = date.AddDate(0, 0, -7).Format(dateLayout), date.AddDate(0, 0, 7).Format(dateLayout)
	mine, err := s.store.ActiveDates(ctx, u.ID, store.Mine, monday.Format(dateLayout), until.Format(dateLayout))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	theirs, err := s.store.ActiveDates(ctx, u.ID, store.Partner, monday.Format(dateLayout), until.Format(dateLayout))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for t := monday; t.Before(until); t = t.AddDate(0, 0, 1) {
		k := t.Format(dateLayout)
		d.Week = append(d.Week, weekDay{
			Date: k, Label: longDate(t), Name: dayNames[t.Weekday()][:3], Number: t.Day(),
			Selected: k == key, Today: k == today, MineActive: mine[k], TheyActive: theirs[k],
		})
	}
	s.render(w, r, http.StatusOK, "day", view{Title: d.Heading, Nav: "day", User: &u, Date: key, Data: d})
}

type monthData struct {
	Heading, Prev, Next  string
	Mine, Theirs         ledger
	Partner              *store.User
	Together, MineShared int64
	From, To             string // isian awal form laporan
	Month                string
	Budgets              []budget
	Limits               []budgetLimit
}

type ledger struct {
	Total, Private int64
	Categories     []categoryTotal
	Wallets        []categoryTotal // kosong bila tidak ada yang memakai dompet
	Items          []store.Expense
}

type categoryTotal struct {
	Label, Icon string
	Amount      int64
}

func (s *Server) month(w http.ResponseWriter, r *http.Request, u store.User) {
	from, err := time.ParseInLocation(monthLayout, r.URL.Query().Get("m"), s.cfg.Location)
	if err != nil || from.Year() < 2000 || from.Year() > 2100 {
		now := time.Now().In(s.cfg.Location)
		from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, s.cfg.Location)
	}
	until := from.AddDate(0, 1, 0)

	partner, err := s.partner(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	mine, err := s.store.ExpensesBetween(r.Context(), u.ID, store.Mine, from.Format(dateLayout), until.Format(dateLayout))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	theirs, err := s.store.ExpensesBetween(r.Context(), u.ID, store.Partner, from.Format(dateLayout), until.Format(dateLayout))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := monthData{
		Heading: monthTitle(from), Partner: partner,
		Prev: from.AddDate(0, -1, 0).Format(monthLayout), Next: until.Format(monthLayout),
		From: from.Format(dateLayout), To: until.AddDate(0, 0, -1).Format(dateLayout),
		Mine: newLedger(mine), Theirs: newLedger(theirs),
	}
	d.Month = from.Format(monthLayout)
	limits, err := s.store.Budgets(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Budgets = newBudgets(limits, mine, d.Month, time.Now().In(s.cfg.Location))
	for _, c := range categories {
		d.Limits = append(d.Limits, budgetLimit{c, limits[c.Key]})
	}
	// Catatan privat dikeluarkan supaya totalnya sama di kedua akun dan tidak membocorkan
	// jumlah yang disembunyikan.
	d.MineShared = d.Mine.Total - d.Mine.Private
	d.Together = d.MineShared + d.Theirs.Total
	s.render(w, r, http.StatusOK, "month", view{Title: "Pengeluaran " + d.Heading, Nav: "month", Tab: "month", User: &u, Data: d})
}

func newLedger(items []store.Expense) ledger {
	l := ledger{Items: items}
	totals, wallets := map[string]int64{}, map[string]int64{}
	for _, e := range items {
		l.Total += e.Amount
		if e.Private {
			l.Private += e.Amount
		}
		totals[e.Category] += e.Amount
		wallets[e.Wallet] += e.Amount
	}
	for key, amount := range totals {
		l.Categories = append(l.Categories, categoryTotal{categoryLabel(key), categoryIcon(key), amount})
	}
	sortTotals(l.Categories)
	if len(wallets) > 1 || len(wallets) == 1 && wallets[""] == 0 {
		for name, amount := range wallets {
			if name == "" {
				name = noWallet
			}
			l.Wallets = append(l.Wallets, categoryTotal{name, "wallet", amount})
		}
		sortTotals(l.Wallets)
	}
	return l
}

func sortTotals(items []categoryTotal) {
	sortBy(items, func(c categoryTotal) categoryTotal { return c })
}

// sortBy mengurutkan dari jumlah terbesar, lalu nama.
func sortBy[T any](items []T, key func(T) categoryTotal) {
	sort.Slice(items, func(i, j int) bool {
		a, b := key(items[i]), key(items[j])
		return a.Amount > b.Amount || a.Amount == b.Amount && a.Label < b.Label
	})
}

func sum(items []store.Expense) (total int64) {
	for _, e := range items {
		total += e.Amount
	}
	return total
}

func (s *Server) addJournal(w http.ResponseWriter, r *http.Request, u store.User) {
	body, ok := s.text(w, r, "body", maxJournal, "Jurnal")
	if !ok {
		return
	}
	s.withDate(w, r, "d", func(date string) error {
		return s.store.AddJournal(r.Context(), u.ID, date, body, r.FormValue("private") == "1")
	})
}

func (s *Server) updateJournal(w http.ResponseWriter, r *http.Request, u store.User) {
	body, ok := s.text(w, r, "body", maxJournal, "Jurnal")
	if !ok {
		return
	}
	s.withDate(w, r, "d", func(string) error { return s.store.UpdateJournal(r.Context(), u.ID, pathID(r), body) })
}

func (s *Server) addTask(w http.ResponseWriter, r *http.Request, u store.User) {
	title, ok := s.text(w, r, "title", maxLine, "Task")
	if !ok {
		return
	}
	s.withDate(w, r, "d", func(date string) error {
		return s.store.AddTask(r.Context(), u.ID, date, title, r.FormValue("private") == "1")
	})
}

func (s *Server) setTaskDone(w http.ResponseWriter, r *http.Request, u store.User) {
	s.withDate(w, r, "d", func(string) error {
		return s.store.SetTaskDone(r.Context(), u.ID, pathID(r), r.FormValue("done") == "1")
	})
}

// expenseForm membaca isian yang sama di form pengeluaran dan pengeluaran rutin.
func expenseForm(r *http.Request) (store.Expense, error) {
	amount, err := parseAmount(r.FormValue("amount"))
	e := store.Expense{
		Amount: amount, Category: r.FormValue("category"), Note: strings.TrimSpace(r.FormValue("note")),
		Private: r.FormValue("private") == "1", Split: r.FormValue("split") == "1", WalletID: walletID(r),
	}
	switch {
	case err != nil:
		return e, err
	case !validCategory(e.Category):
		return e, errors.New("Pilih kategori yang tersedia.")
	case utf8.RuneCountInString(e.Note) > maxLine:
		return e, errors.New("Keterangan maksimal 200 karakter.")
	case e.Private && e.Split:
		return e, errors.New("Pengeluaran privat tidak bisa dibagi dua, karena pasanganmu tidak bisa melihatnya.")
	}
	return e, nil
}

func (s *Server) addExpense(w http.ResponseWriter, r *http.Request, u store.User) {
	e, err := expenseForm(r)
	if err != nil {
		s.reject(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	s.withDate(w, r, "d", func(date string) error {
		e.Date = date
		return walletGone(s.store.AddExpense(r.Context(), u.ID, e))
	})
}

// updateExpense kembali ke tanggal yang baru, bukan tanggal asal catatannya.
func (s *Server) updateExpense(w http.ResponseWriter, r *http.Request, u store.User) {
	e, err := expenseForm(r)
	if err != nil {
		s.reject(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	s.withDate(w, r, "date", func(date string) error {
		e.ID, e.Date = pathID(r), date
		return walletGone(s.store.UpdateExpense(r.Context(), u.ID, e))
	})
}

var errWalletGone = fmt.Errorf("dompet atau pengeluaran: %w", store.ErrNotFound)

// walletGone membedakan pesan untuk dompet yang sudah dihapus di perangkat lain.
func walletGone(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return errWalletGone
	}
	return err
}

func (s *Server) setPrivate(w http.ResponseWriter, r *http.Request, u store.User) {
	s.withDate(w, r, "d", func(string) error {
		return s.store.SetPrivate(r.Context(), u.ID, store.Kind(r.PathValue("kind")), pathID(r), r.FormValue("private") == "1")
	})
}

func (s *Server) deleteEntry(w http.ResponseWriter, r *http.Request, u store.User) {
	s.withDate(w, r, "d", func(string) error {
		return s.store.Delete(r.Context(), u.ID, store.Kind(r.PathValue("kind")), pathID(r))
	})
}

// withDate memvalidasi tanggal form, menjalankan fn, lalu kembali ke halaman tanggal itu.
func (s *Server) withDate(w http.ResponseWriter, r *http.Request, field string, fn func(date string) error) {
	date := r.FormValue(field)
	if _, ok := parseDate(date, s.cfg.Location); !ok {
		s.reject(w, r, http.StatusUnprocessableEntity, "Tanggal tidak valid.")
		return
	}
	if err := fn(date); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/?d="+date, http.StatusSeeOther)
}

func (s *Server) text(w http.ResponseWriter, r *http.Request, field string, limit int, label string) (string, bool) {
	v := strings.TrimSpace(strings.ReplaceAll(r.FormValue(field), "\r\n", "\n"))
	if v == "" {
		s.reject(w, r, http.StatusUnprocessableEntity, label+" masih kosong.")
		return "", false
	}
	if utf8.RuneCountInString(v) > limit {
		s.reject(w, r, http.StatusUnprocessableEntity, label+" maksimal "+strconv.Itoa(limit)+" karakter.")
		return "", false
	}
	return v, true
}

// pathID mengembalikan 0 untuk id tidak valid; id 0 tidak pernah ada, jadi berakhir 404.
func pathID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}
