package web

import (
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
	s.render(w, http.StatusOK, "day", view{Title: d.Heading, Nav: "day", User: &u, Date: key, Data: d})
}

type monthData struct {
	Heading, Prev, Next  string
	Mine, Theirs         ledger
	Partner              *store.User
	Together, MineShared int64
}

type ledger struct {
	Total, Private int64
	Categories     []categoryTotal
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
		Mine: newLedger(mine), Theirs: newLedger(theirs),
	}
	// Catatan privat dikeluarkan supaya totalnya sama di kedua akun dan tidak membocorkan
	// jumlah yang disembunyikan.
	d.MineShared = d.Mine.Total - d.Mine.Private
	d.Together = d.MineShared + d.Theirs.Total
	s.render(w, http.StatusOK, "month", view{Title: "Pengeluaran " + d.Heading, Nav: "month", User: &u, Data: d})
}

func newLedger(items []store.Expense) ledger {
	l := ledger{Items: items}
	totals := map[string]int64{}
	for _, e := range items {
		l.Total += e.Amount
		if e.Private {
			l.Private += e.Amount
		}
		totals[e.Category] += e.Amount
	}
	for key, amount := range totals {
		l.Categories = append(l.Categories, categoryTotal{categoryLabel(key), categoryIcon(key), amount})
	}
	sort.Slice(l.Categories, func(i, j int) bool {
		a, b := l.Categories[i], l.Categories[j]
		return a.Amount > b.Amount || a.Amount == b.Amount && a.Label < b.Label
	})
	return l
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
	s.withDate(w, r, func(date string) error {
		return s.store.AddJournal(r.Context(), u.ID, date, body, r.FormValue("private") == "1")
	})
}

func (s *Server) updateJournal(w http.ResponseWriter, r *http.Request, u store.User) {
	body, ok := s.text(w, r, "body", maxJournal, "Jurnal")
	if !ok {
		return
	}
	s.withDate(w, r, func(string) error { return s.store.UpdateJournal(r.Context(), u.ID, pathID(r), body) })
}

func (s *Server) addTask(w http.ResponseWriter, r *http.Request, u store.User) {
	title, ok := s.text(w, r, "title", maxLine, "Task")
	if !ok {
		return
	}
	s.withDate(w, r, func(date string) error {
		return s.store.AddTask(r.Context(), u.ID, date, title, r.FormValue("private") == "1")
	})
}

func (s *Server) setTaskDone(w http.ResponseWriter, r *http.Request, u store.User) {
	s.withDate(w, r, func(string) error {
		return s.store.SetTaskDone(r.Context(), u.ID, pathID(r), r.FormValue("done") == "1")
	})
}

func (s *Server) addExpense(w http.ResponseWriter, r *http.Request, u store.User) {
	amount, err := parseAmount(r.FormValue("amount"))
	if err != nil {
		s.reject(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	e := store.Expense{
		Amount: amount, Category: r.FormValue("category"),
		Note: strings.TrimSpace(r.FormValue("note")), Private: r.FormValue("private") == "1",
	}
	if !validCategory(e.Category) {
		s.reject(w, r, http.StatusUnprocessableEntity, "Pilih kategori yang tersedia.")
		return
	}
	if utf8.RuneCountInString(e.Note) > maxLine {
		s.reject(w, r, http.StatusUnprocessableEntity, "Keterangan maksimal 200 karakter.")
		return
	}
	s.withDate(w, r, func(date string) error {
		e.Date = date
		return s.store.AddExpense(r.Context(), u.ID, e)
	})
}

func (s *Server) setPrivate(w http.ResponseWriter, r *http.Request, u store.User) {
	s.withDate(w, r, func(string) error {
		return s.store.SetPrivate(r.Context(), u.ID, store.Kind(r.PathValue("kind")), pathID(r), r.FormValue("private") == "1")
	})
}

func (s *Server) deleteEntry(w http.ResponseWriter, r *http.Request, u store.User) {
	s.withDate(w, r, func(string) error {
		return s.store.Delete(r.Context(), u.ID, store.Kind(r.PathValue("kind")), pathID(r))
	})
}

// withDate memvalidasi tanggal form, menjalankan fn, lalu kembali ke halaman tanggal itu.
func (s *Server) withDate(w http.ResponseWriter, r *http.Request, fn func(date string) error) {
	date := r.FormValue("d")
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
