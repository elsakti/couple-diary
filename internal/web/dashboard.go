package web

import (
	"net/http"
	"strconv"
	"time"

	"couple-diary/internal/store"
)

const (
	trendMonths    = 6
	weekdayMonths  = 3
	minWeekdaySpan = 14 // hari data sebelum rata-rata per hari cukup berarti
)

type dashboardData struct {
	Heading, Month, Prev, Next string
	Partner                    *store.User
	Both                       bool
	Total, Average             int64
	TotalNote                  string
	Journaled, Days            int
	Done, Tasks                int
	People                     []personStats
	Pace, Trend, Weekday       *chart
	Categories                 []categoryChange
	Blanks                     []struct{} // sel kosong sebelum tanggal 1
	Calendar                   []weekDay
}

type personStats struct {
	Class, Name        string
	Done, Tasks, Wrote int
}

type categoryChange struct {
	categoryTotal
	Note string
}

// dashboard merangkum satu bulan. Tampilan "berdua" hanya memakai catatan yang tidak privat,
// jadi angkanya sama di kedua akun; tampilan sendiri memuat semua catatan milik sendiri.
func (s *Server) dashboard(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	now := time.Now().In(s.cfg.Location)
	from, err := time.ParseInLocation(monthLayout, r.URL.Query().Get("m"), s.cfg.Location)
	if err != nil || from.Year() < 2000 || from.Year() > 2100 {
		from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, s.cfg.Location)
	}
	until := from.AddDate(0, 1, 0)
	prev := from.AddDate(0, -1, 0)
	start, end := from.Format(dateLayout), until.Format(dateLayout)

	partner, err := s.partner(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := dashboardData{Heading: monthTitle(from), Month: from.Format(monthLayout), Prev: prev.Format(monthLayout),
		Next: until.Format(monthLayout), Partner: partner, Both: partner != nil && r.URL.Query().Get("who") != "mine"}

	type source struct {
		series
		scope store.Scope
	}
	people := []source{{series{"me", u.Name}, store.Mine}}
	if d.Both {
		people = []source{{series{"me", u.Name}, store.MineShared}, {series{"them", partner.Name}, store.Partner}}
	}

	// Hari yang sudah lewat di bulan ini; bulan lampau dihitung penuh, bulan depan nol.
	d.Days = min(max(daysBetween(from, now), 0), daysBetween(from, until)-1)
	current := d.Days < daysBetween(from, until)-1

	who := make([]series, len(people))
	spent := make([]map[string]int64, len(people)) // total per tanggal
	written := make([]map[string]bool, len(people))
	category, categoryBefore := map[string]int64{}, map[string]int64{}
	history := from.AddDate(0, 1-trendMonths, 0)
	firstDay := ""
	for i, p := range people {
		who[i], spent[i] = p.series, map[string]int64{}
		items, err := s.store.ExpensesBetween(ctx, u.ID, p.scope, history.Format(dateLayout), end)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, e := range items {
			spent[i][e.Date] += e.Amount
			if firstDay == "" || e.Date < firstDay {
				firstDay = e.Date
			}
			if e.Date >= start {
				category[e.Category] += e.Amount
			} else if t, _ := parseDate(e.Date, s.cfg.Location); e.Date >= prev.Format(dateLayout) && (!current || t.Day() <= d.Days) {
				categoryBefore[e.Category] += e.Amount
			}
		}
		stats := personStats{Class: p.Class, Name: p.Name}
		if stats.Done, stats.Tasks, err = s.store.TaskCount(ctx, u.ID, p.scope, start, end); err == nil {
			written[i], err = s.store.JournalDates(ctx, u.ID, p.scope, start, end)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		stats.Wrote = len(written[i])
		d.Done, d.Tasks = d.Done+stats.Done, d.Tasks+stats.Tasks
		d.People = append(d.People, stats)
	}

	totalOn := func(t time.Time) (sum int64) {
		for _, m := range spent {
			sum += m[t.Format(dateLayout)]
		}
		return sum
	}
	running := func(from time.Time, days int) (line []int64) {
		var sum int64
		for i := range days {
			sum += totalOn(from.AddDate(0, 0, i))
			line = append(line, sum)
		}
		return line
	}

	for _, v := range category {
		d.Total += v
	}
	var before int64 // sampai tanggal yang sama di bulan sebelumnya
	for _, v := range categoryBefore {
		before += v
	}
	if d.Days > 0 {
		d.Average = d.Total / int64(d.Days)
	}
	past := monthNames[prev.Month()]
	if current && d.Days > 0 {
		past = "1-" + strconv.Itoa(min(d.Days, daysBetween(prev, from)-1)) + " " + past
	}
	if before > 0 && d.Days > 0 {
		d.TotalNote = change(d.Total, before) + " dari " + past
	}

	line, lineBefore := running(from, d.Days), running(prev, daysBetween(prev, from)-1)
	if len(line) > 0 && line[len(line)-1] > 0 || lineBefore[len(lineBefore)-1] > 0 {
		c := pace(line, lineBefore, monthNames[from.Month()], monthNames[prev.Month()])
		d.Pace = &c
	}

	if firstDay != "" {
		var groups []group
		for m := history; m.Before(until); m = m.AddDate(0, 1, 0) {
			g := group{Name: monthNames[m.Month()][:3], Full: monthTitle(m), Values: make([]int64, len(people))}
			for i := range people {
				for t := m; t.Before(m.AddDate(0, 1, 0)); t = t.AddDate(0, 0, 1) {
					g.Values[i] += spent[i][t.Format(dateLayout)]
				}
			}
			groups = append(groups, g)
		}
		c := columns("Total pengeluaran per bulan", "Bulan", who, groups)
		d.Trend = &c
	}

	// Mulai dari catatan pertama supaya hari sebelum aplikasi dipakai tidak menurunkan rata-rata.
	open := from.AddDate(0, 1-weekdayMonths, 0)
	if t, ok := parseDate(firstDay, s.cfg.Location); ok && t.After(open) {
		open = t
	}
	if last := from.AddDate(0, 0, d.Days); firstDay != "" && daysBetween(open, last)-1 >= minWeekdaySpan {
		var sums, counts [7]int64
		var all int64
		for t := open; t.Before(last); t = t.AddDate(0, 0, 1) {
			sums[t.Weekday()] += totalOn(t)
			counts[t.Weekday()]++
			all += totalOn(t)
		}
		var groups []group
		for i := range 7 {
			day := (i + 1) % 7 // Senin dulu
			groups = append(groups, group{dayNames[day][:3], dayNames[day], []int64{sums[day] / counts[day]}})
		}
		if all > 0 {
			c := columns("Rata-rata pengeluaran per hari dalam seminggu", "Hari", []series{{"me", "Rata-rata"}}, groups)
			d.Weekday = &c
		}
	}

	for key, amount := range category {
		c := categoryChange{categoryTotal: categoryTotal{categoryLabel(key), categoryIcon(key), amount}}
		if b := categoryBefore[key]; b > 0 {
			c.Note = change(amount, b)
		} else if before > 0 {
			c.Note = "Baru muncul"
		}
		d.Categories = append(d.Categories, c)
	}
	sortBy(d.Categories, func(c categoryChange) categoryTotal { return c.categoryTotal })

	d.Blanks = make([]struct{}, (int(from.Weekday())+6)%7)
	today := now.Format(dateLayout)
	for t := from; t.Before(until); t = t.AddDate(0, 0, 1) {
		k := t.Format(dateLayout)
		c := weekDay{Date: k, Label: longDate(t), Number: t.Day(), Today: k == today, MineActive: written[0][k]}
		c.TheyActive = d.Both && written[1][k]
		if c.MineActive || c.TheyActive {
			d.Journaled++
		}
		d.Calendar = append(d.Calendar, c)
	}
	s.render(w, r, http.StatusOK, "dashboard", view{Title: "Dasbor " + d.Heading, Nav: "dashboard", User: &u, Data: d})
}

func change(now, before int64) string {
	switch {
	case now > before:
		return "Naik " + rupiah(now-before)
	case now < before:
		return "Turun " + rupiah(before-now)
	}
	return "Sama"
}
