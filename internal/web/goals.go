package web

import (
	"net/http"
	"strconv"
	"time"

	"couple-diary/internal/store"
)

const maxGoalName = 60

type goalsData struct {
	Active, Done []goalView
	Partner      *store.User
	Wallets      []store.Wallet
	Today        string
}

type goalView struct {
	store.Goal
	Saved, Left  int64
	Me, Them     int64 // setoran sendiri dan setoran pasangan
	Bar, BarThem int   // lebar batang dalam persen
	Note         string
}

func (s *Server) goals(w http.ResponseWriter, r *http.Request, u store.User) {
	d := goalsData{Today: s.today()}
	var err error
	if d.Partner, err = s.partner(r, u); err == nil {
		d.Wallets, err = s.store.Wallets(r.Context(), u.ID, firstDate, lastDate)
	}
	var goals []store.Goal
	if err == nil {
		goals, err = s.store.Goals(r.Context(), u.ID)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	now := time.Now().In(s.cfg.Location)
	for _, g := range goals {
		v := newGoalView(g, now)
		if g.Done {
			d.Done = append(d.Done, v)
		} else {
			d.Active = append(d.Active, v)
		}
	}
	s.render(w, r, http.StatusOK, "goals", view{Title: "Target tabungan", Nav: "wallets", Tab: "goals", User: &u, Data: d})
}

func newGoalView(g store.Goal, now time.Time) goalView {
	v := goalView{Goal: g}
	for _, d := range g.Deposits {
		if d.Mine {
			v.Me += d.Amount
		} else {
			v.Them += d.Amount
		}
	}
	v.Saved = v.Me + v.Them
	v.Left = max(g.Amount-v.Saved, 0)
	whole := max(g.Amount, v.Saved)
	v.Bar, v.BarThem = int(v.Me*100/whole), int(v.Them*100/whole)

	due, hasDue := parseDate(g.Due, now.Location())
	switch {
	case v.Left == 0:
		v.Note = "Tercapai!"
	case !hasDue:
		v.Note = "Kurang " + rupiah(v.Left)
	case g.Due < now.Format(dateLayout):
		v.Note = "Kurang " + rupiah(v.Left) + ", tenggatnya sudah lewat"
	default:
		v.Note = "Kurang " + rupiah(v.Left) + " sampai " + shortDate(due) + " " + strconv.Itoa(due.Year())
		if months := int64((due.Year()-now.Year())*12 + int(due.Month()-now.Month())); months > 1 {
			v.Note += ", sekitar " + rupiah((v.Left+months-1)/months) + " per bulan"
		}
	}
	return v
}

func (s *Server) saveGoal(w http.ResponseWriter, r *http.Request, u store.User) {
	name, ok := s.text(w, r, "name", maxGoalName, "Nama target")
	if !ok {
		return
	}
	amount, err := parseAmount(r.FormValue("amount"))
	if err != nil {
		s.reject(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	due := r.FormValue("due")
	if _, ok := parseDate(due, s.cfg.Location); due != "" && !ok {
		s.reject(w, r, http.StatusUnprocessableEntity, "Tenggat tidak valid.")
		return
	}
	g := store.Goal{ID: pathID(r), Name: name, Amount: amount, Due: due, Private: r.FormValue("private") == "1"}
	if r.PathValue("id") == "" {
		err = s.store.AddGoal(r.Context(), u.ID, g)
	} else {
		err = s.store.UpdateGoal(r.Context(), u.ID, g)
	}
	s.done(w, r, err, "/goals")
}

func (s *Server) setGoalDone(w http.ResponseWriter, r *http.Request, u store.User) {
	s.done(w, r, s.store.SetGoalDone(r.Context(), u.ID, pathID(r), r.FormValue("done") == "1"), "/goals")
}

func (s *Server) deleteGoal(w http.ResponseWriter, r *http.Request, u store.User) {
	s.done(w, r, s.store.DeleteGoal(r.Context(), u.ID, pathID(r)), "/goals")
}

func (s *Server) addDeposit(w http.ResponseWriter, r *http.Request, u store.User) {
	amount, err := parseAmount(r.FormValue("amount"))
	if err != nil {
		s.reject(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	s.done(w, r, s.store.AddDeposit(r.Context(), u.ID, pathID(r), walletID(r), amount, s.today()), "/goals")
}

// deleteDeposit juga dipakai dari riwayat dompet, misalnya saat targetnya milik mantan pasangan.
func (s *Server) deleteDeposit(w http.ResponseWriter, r *http.Request, u store.User) {
	to := "/goals"
	if r.FormValue("from") == "wallets" {
		to = "/wallets?ok=undo"
	}
	s.done(w, r, s.store.DeleteDeposit(r.Context(), u.ID, pathID(r)), to)
}
