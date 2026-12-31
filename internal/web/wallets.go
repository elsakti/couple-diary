package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"couple-diary/internal/store"
)

const (
	maxWalletName = 30
	noWallet      = "Tanpa dompet"
	// Batas untuk "seluruh waktu"; tanggal ISO bisa dibandingkan sebagai teks.
	firstDate, lastDate = "0000-01-01", "9999-12-31"
)

type walletsData struct {
	Wallets       []store.Wallet
	Total         int64
	Error, Notice string
}

func (s *Server) wallets(w http.ResponseWriter, r *http.Request, u store.User) {
	notices := map[string]string{
		"add": "Dompet dibuat.", "name": "Nama dompet disimpan.", "delete": "Dompet dihapus. Pengeluarannya tetap tercatat.",
		"income": "Uang masuk dicatat.", "transfer": "Saldo dipindahkan.", "undo": "Catatan dihapus. Saldonya sudah disesuaikan.",
	}
	s.renderWallets(w, r, http.StatusOK, u, walletsData{Notice: notices[r.URL.Query().Get("ok")]})
}

func (s *Server) renderWallets(w http.ResponseWriter, r *http.Request, status int, u store.User, d walletsData) {
	var err error
	if d.Wallets, err = s.store.Wallets(r.Context(), u.ID, firstDate, lastDate); err != nil {
		s.fail(w, r, err)
		return
	}
	moves, err := s.store.Moves(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for i := range d.Wallets {
		d.Total += d.Wallets[i].Balance
		for _, m := range moves {
			if m.WalletID == d.Wallets[i].ID {
				d.Wallets[i].Moves = append(d.Wallets[i].Moves, m)
			}
		}
	}
	s.render(w, r, status, "wallets", view{Title: "Dompet", Nav: "wallets", Tab: "wallets", User: &u, Data: d})
}

func (s *Server) addWallet(w http.ResponseWriter, r *http.Request, u store.User) {
	name, ok := s.walletName(w, r, u)
	if !ok {
		return
	}
	var balance int64
	if v := strings.TrimSpace(r.FormValue("amount")); v != "" && v != "0" {
		var err error
		if balance, err = parseAmount(v); err != nil {
			s.renderWallets(w, r, http.StatusUnprocessableEntity, u, walletsData{Error: err.Error()})
			return
		}
	}
	s.walletsDone(w, r, u, s.store.AddWallet(r.Context(), u.ID, name, balance, s.today()), "add")
}

func (s *Server) renameWallet(w http.ResponseWriter, r *http.Request, u store.User) {
	if name, ok := s.walletName(w, r, u); ok {
		s.walletsDone(w, r, u, s.store.RenameWallet(r.Context(), u.ID, pathID(r), name), "name")
	}
}

func (s *Server) deleteWallet(w http.ResponseWriter, r *http.Request, u store.User) {
	s.walletsDone(w, r, u, s.store.DeleteWallet(r.Context(), u.ID, pathID(r)), "delete")
}

func (s *Server) addIncome(w http.ResponseWriter, r *http.Request, u store.User) {
	in := store.Income{WalletID: pathID(r), Date: s.today(), Note: strings.TrimSpace(r.FormValue("note"))}
	amount, err := parseAmount(r.FormValue("amount"))
	if err == nil && utf8.RuneCountInString(in.Note) > maxLine {
		err = errors.New("Keterangan maksimal 200 karakter.")
	}
	if err != nil {
		s.renderWallets(w, r, http.StatusUnprocessableEntity, u, walletsData{Error: err.Error()})
		return
	}
	in.Amount = amount
	s.walletsDone(w, r, u, s.store.AddIncome(r.Context(), u.ID, in), "income")
}

func (s *Server) deleteIncome(w http.ResponseWriter, r *http.Request, u store.User) {
	s.walletsDone(w, r, u, s.store.DeleteIncome(r.Context(), u.ID, pathID(r)), "undo")
}

func (s *Server) transfer(w http.ResponseWriter, r *http.Request, u store.User) {
	from, _ := strconv.ParseInt(r.FormValue("from"), 10, 64)
	to, _ := strconv.ParseInt(r.FormValue("to"), 10, 64)
	amount, err := parseAmount(r.FormValue("amount"))
	if err == nil && from == to {
		err = errors.New("Pilih dua dompet yang berbeda.")
	}
	if err != nil {
		s.renderWallets(w, r, http.StatusUnprocessableEntity, u, walletsData{Error: err.Error()})
		return
	}
	s.walletsDone(w, r, u, walletGone(s.store.Transfer(r.Context(), u.ID, from, to, amount, s.today())), "transfer")
}

func (s *Server) deleteTransfer(w http.ResponseWriter, r *http.Request, u store.User) {
	s.walletsDone(w, r, u, s.store.DeleteTransfer(r.Context(), u.ID, pathID(r)), "undo")
}

func (s *Server) walletName(w http.ResponseWriter, r *http.Request, u store.User) (string, bool) {
	name := strings.Join(strings.Fields(r.FormValue("name")), " ")
	if n := utf8.RuneCountInString(name); n < 1 || n > maxWalletName {
		s.renderWallets(w, r, http.StatusUnprocessableEntity, u, walletsData{Error: "Nama dompet harus 1 sampai 30 karakter."})
		return "", false
	}
	return name, true
}

func (s *Server) walletsDone(w http.ResponseWriter, r *http.Request, u store.User, err error, ok string) {
	switch {
	case errors.Is(err, store.ErrWalletName):
		s.renderWallets(w, r, http.StatusConflict, u, walletsData{Error: "Kamu sudah punya dompet dengan nama itu."})
	case errors.Is(err, store.ErrWalletLimit):
		s.renderWallets(w, r, http.StatusConflict, u, walletsData{Error: "Maksimal " + strconv.Itoa(store.MaxWallets) + " dompet."})
	case err != nil:
		s.fail(w, r, err)
	default:
		http.Redirect(w, r, "/wallets?ok="+ok, http.StatusSeeOther)
	}
}

func (s *Server) today() string { return time.Now().In(s.cfg.Location).Format(dateLayout) }

// walletID membaca pilihan dompet dari form; kosong atau 0 berarti tanpa dompet.
// Nilai yang bukan angka menjadi -1, yang tidak pernah ada, supaya ditolak dan bukan diam-diam diabaikan.
func walletID(r *http.Request) int64 {
	v := r.FormValue("wallet")
	if v == "" {
		return 0
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return -1
	}
	return id
}
