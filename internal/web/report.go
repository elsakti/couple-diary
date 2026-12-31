package web

import (
	"bytes"
	_ "embed"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"codeberg.org/go-pdf/fpdf"

	"couple-diary/internal/store"
)

const maxReportDays = 366

type report struct {
	Name     string // pemilik laporan, atau "A & B"
	Period   string
	Privacy  string
	Printed  string
	Days     int // hari yang sudah berjalan dalam periode, untuk rata-rata
	Ledger   ledger
	People   []categoryTotal
	Wallets  []store.Wallet
	Items    []reportItem
	Detailed bool
}

type reportItem struct {
	store.Expense
	Person string
}

// report membuat laporan PDF. Laporan pribadi memuat semua catatan sendiri termasuk yang
// privat; laporan berdua hanya memuat yang memang bisa dilihat kedua pihak.
func (s *Server) report(w http.ResponseWriter, r *http.Request, u store.User) {
	q := r.URL.Query()
	from, ok1 := parseDate(q.Get("from"), s.cfg.Location)
	to, ok2 := parseDate(q.Get("to"), s.cfg.Location)
	problem := ""
	switch {
	case !ok1 || !ok2:
		problem = "Tanggal tidak valid."
	case to.Before(from):
		problem = "Tanggal akhir harus sama dengan atau setelah tanggal awal."
	case daysBetween(from, to) > maxReportDays:
		problem = "Rentang laporan maksimal satu tahun."
	}
	if problem != "" {
		if r.Header.Get("X-Requested-With") == "fetch" {
			http.Error(w, problem, http.StatusUnprocessableEntity)
			return
		}
		s.render(w, r, http.StatusUnprocessableEntity, "message", view{Title: "Laporan belum bisa dibuat", User: &u, Data: message{Text: problem}})
		return
	}

	partner, err := s.partner(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	start, until := from.Format(dateLayout), to.AddDate(0, 0, 1).Format(dateLayout)
	mine, err := s.store.ExpensesBetween(r.Context(), u.ID, store.Mine, start, until)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	now := time.Now().In(s.cfg.Location)
	d := report{Name: u.Name, Period: period(from, to), Detailed: q.Get("detail") == "1",
		Printed: shortDate(now) + " " + now.Format("2006, 15:04"), Days: daysBetween(from, to)}
	if now.Before(to) {
		d.Days = daysBetween(from, now)
	}

	var items []store.Expense
	if q.Get("scope") == "both" && partner != nil {
		theirs, err := s.store.ExpensesBetween(r.Context(), u.ID, store.Partner, start, until)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		d.Name = u.Name + " & " + partner.Name
		d.Privacy = "Pengeluaran privat tidak dihitung di laporan berdua."
		var shared []store.Expense
		for _, e := range mine {
			if !e.Private {
				shared = append(shared, e)
				d.Items = append(d.Items, reportItem{e, u.Name})
			}
		}
		for _, e := range theirs {
			d.Items = append(d.Items, reportItem{e, partner.Name})
		}
		items = append(shared, theirs...)
		d.People = []categoryTotal{{Label: u.Name, Amount: sum(shared)}, {Label: partner.Name, Amount: sum(theirs)}}
	} else {
		items = mine
		for _, e := range mine {
			d.Items = append(d.Items, reportItem{Expense: e})
		}
		if d.Wallets, err = s.store.Wallets(r.Context(), u.ID, start, until); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	d.Ledger = newLedger(items)
	if d.Ledger.Private > 0 {
		d.Privacy = "Termasuk pengeluaran privat " + rupiah(d.Ledger.Private) + "."
	}
	slices.SortStableFunc(d.Items, func(a, b reportItem) int {
		if c := strings.Compare(a.Date, b.Date); c != 0 {
			return c
		}
		return int(a.ID - b.ID)
	})

	var buf bytes.Buffer
	if err := d.write(&buf, s.cfg.Location); err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="laporan-%s-sd-%s.pdf"`, start, to.Format(dateLayout)))
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	buf.WriteTo(w)
}

// daysBetween menghitung hari kalender, termasuk hari pertama dan terakhir.
func daysBetween(from, to time.Time) int {
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	return int(day(to).Sub(day(from)).Hours()/24) + 1
}

func period(from, to time.Time) string {
	switch {
	case from.Equal(to):
		return longDate(from)
	case from.Day() == 1 && to.Equal(from.AddDate(0, 1, -1)):
		return monthTitle(from)
	case from.Year() == to.Year():
		return shortDate(from) + " - " + shortDate(to) + " " + strconv.Itoa(to.Year())
	}
	return shortDate(from) + " " + strconv.Itoa(from.Year()) + " - " + shortDate(to) + " " + strconv.Itoa(to.Year())
}

//go:embed fonts/gantari-400.ttf
var fontRegular []byte

//go:embed fonts/gantari-700.ttf
var fontBold []byte

const (
	pageMargin = 18.0
	pageWidth  = 210 - 2*pageMargin
)

type rgb [3]int

var (
	inkText  = rgb{23, 51, 42}
	inkSoft  = rgb{86, 112, 102}
	inkGreen = rgb{15, 122, 85}
	inkLeaf  = rgb{63, 174, 130}
	inkMint  = rgb{217, 239, 228}
	inkLine  = rgb{223, 235, 228}
)

type sheet struct{ *fpdf.Fpdf }

func (p sheet) style(weight string, size float64, c rgb) {
	p.SetFont("Gantari", weight, size)
	p.SetTextColor(c[0], c[1], c[2])
}

// fit membuang karakter yang tidak ada di font (misalnya emoji) dan memotong teks yang kepanjangan.
func (p sheet) fit(text string, width float64) string {
	text = printable(text)
	if p.GetStringWidth(text) <= width {
		return text
	}
	runes := []rune(text)
	for len(runes) > 0 && p.GetStringWidth(string(runes)+"…") > width {
		runes = runes[:len(runes)-1]
	}
	return strings.TrimSpace(string(runes)) + "…"
}

func printable(text string) string {
	kept := strings.Map(func(r rune) rune {
		if r >= 0x20 && r <= 0x7e || r >= 0xa0 && r <= 0xff || strings.ContainsRune("–—‘’‚“”„•…‹›€™", r) {
			return r
		}
		if r == '\t' || r == '\n' {
			return ' '
		}
		return -1
	}, text)
	return strings.Join(strings.Fields(kept), " ")
}

// need pindah halaman lebih dulu bila blok setinggi h tidak muat lagi.
func (p sheet) need(h float64) bool {
	_, height := p.GetPageSize()
	if p.GetY()+h <= height-22 {
		return false
	}
	p.AddPage()
	return true
}

func (p sheet) heading(text string) {
	p.need(24)
	p.Ln(7)
	p.style("B", 12, inkText)
	p.CellFormat(pageWidth, 8, text, "", 1, "L", false, 0, "")
}

type column struct {
	Label string
	Width float64
	Align string
}

func (p sheet) tableHead(cols []column) {
	p.style("B", 8.5, inkGreen)
	p.SetFillColor(inkMint[0], inkMint[1], inkMint[2])
	for _, c := range cols {
		p.CellFormat(c.Width, 7, c.Label, "", 0, c.Align, true, 0, "")
	}
	p.Ln(7)
}

func (p sheet) tableRow(cols []column, cells ...string) {
	if p.need(7) {
		p.tableHead(cols)
	}
	p.style("", 9, inkText)
	p.SetDrawColor(inkLine[0], inkLine[1], inkLine[2])
	for i, c := range cols {
		p.CellFormat(c.Width, 7, p.fit(cells[i], c.Width-3), "B", 0, c.Align, false, 0, "")
	}
	p.Ln(7)
}

func (p sheet) shares(items []categoryTotal, total int64) {
	for _, c := range items {
		p.need(8)
		p.style("", 9.5, inkText)
		y := p.GetY()
		p.CellFormat(48, 8, p.fit(c.Label, 46), "", 0, "L", false, 0, "")
		const bar = 72.0
		share := 0.0
		if total > 0 {
			share = float64(c.Amount) / float64(total)
		}
		p.SetFillColor(inkMint[0], inkMint[1], inkMint[2])
		p.Rect(p.GetX(), y+2.75, bar, 2.5, "F")
		p.SetFillColor(inkLeaf[0], inkLeaf[1], inkLeaf[2])
		p.Rect(p.GetX(), y+2.75, bar*share, 2.5, "F")
		p.SetX(p.GetX() + bar)
		p.style("", 9, inkSoft)
		p.CellFormat(16, 8, fmt.Sprintf("%.0f%%", share*100), "", 0, "R", false, 0, "")
		p.style("B", 9.5, inkText)
		p.CellFormat(pageWidth-48-bar-16, 8, rupiah(c.Amount), "", 1, "R", false, 0, "")
	}
}

func (d report) write(out *bytes.Buffer, loc *time.Location) error {
	p := sheet{fpdf.New("P", "mm", "A4", "")}
	p.AddUTF8FontFromBytes("Gantari", "", fontRegular)
	p.AddUTF8FontFromBytes("Gantari", "B", fontBold)
	p.SetTitle("Laporan pengeluaran "+d.Period, true)
	p.SetCreator("Diary Berdua", true)
	p.SetMargins(pageMargin, pageMargin, pageMargin)
	p.SetCellMargin(1.5)
	p.SetAutoPageBreak(false, 0)
	p.AliasNbPages("")
	p.SetFooterFunc(func() {
		p.SetY(-15)
		p.style("", 8, inkSoft)
		p.CellFormat(pageWidth/2, 5, "Diary Berdua, dibuat "+d.Printed, "", 0, "L", false, 0, "")
		p.CellFormat(pageWidth/2, 5, fmt.Sprintf("Halaman %d dari {nb}", p.PageNo()), "", 0, "R", false, 0, "")
	})
	p.AddPage()

	p.style("B", 18, inkText)
	p.CellFormat(pageWidth, 9, "Laporan pengeluaran", "", 1, "L", false, 0, "")
	p.style("", 10.5, inkSoft)
	p.CellFormat(pageWidth, 6, p.fit(d.Period+", "+d.Name, pageWidth-3), "", 1, "L", false, 0, "")
	p.Ln(5)

	p.style("", 9.5, inkSoft)
	p.CellFormat(pageWidth, 5, "Total", "", 1, "L", false, 0, "")
	p.style("B", 24, inkGreen)
	p.CellFormat(pageWidth, 11, rupiah(d.Ledger.Total), "", 1, "L", false, 0, "")
	p.style("", 9.5, inkSoft)
	facts := strconv.Itoa(len(d.Items)) + " catatan"
	if d.Days > 0 && len(d.Items) > 0 {
		facts += ", rata-rata " + rupiah(d.Ledger.Total/int64(d.Days)) + " per hari"
	}
	p.CellFormat(pageWidth, 6, facts, "", 1, "L", false, 0, "")
	if d.Privacy != "" {
		p.CellFormat(pageWidth, 5, d.Privacy, "", 1, "L", false, 0, "")
	}

	if len(d.Items) == 0 {
		p.Ln(6)
		p.style("", 11, inkText)
		p.CellFormat(pageWidth, 8, "Belum ada pengeluaran di periode ini.", "", 1, "L", false, 0, "")
	} else {
		if d.People != nil {
			p.heading("Per orang")
			p.shares(d.People, d.Ledger.Total)
		}
		p.heading("Per kategori")
		p.shares(d.Ledger.Categories, d.Ledger.Total)
	}

	if len(d.Wallets) > 0 {
		p.heading("Dompet")
		cols := []column{{"Dompet", 46, "L"}, {"Masuk", 32, "R"}, {"Keluar", 32, "R"}, {"Pindahan", 32, "R"}, {"Saldo saat ini", 32, "R"}}
		p.tableHead(cols)
		loose := d.Ledger.Total
		for _, w := range d.Wallets {
			loose -= w.Out
			p.tableRow(cols, w.Name, rupiah(w.In), rupiah(w.Out), signed(w.Moved), rupiah(w.Balance))
		}
		if loose > 0 {
			p.tableRow(cols, noWallet, "", rupiah(loose), "", "")
		}
	}

	if d.Detailed && len(d.Items) > 0 {
		p.heading("Rincian")
		cols := []column{{"Tanggal", 24, "L"}, {"Keterangan", 58, "L"}, {"Kategori", 32, "L"}, {"Dompet", 28, "L"}, {"Nominal", 32, "R"}}
		if d.People != nil {
			cols[3].Label = "Oleh"
		} else if len(d.Wallets) == 0 {
			cols = []column{{"Tanggal", 24, "L"}, {"Keterangan", 80, "L"}, {"Kategori", 38, "L"}, {"Nominal", 32, "R"}}
		}
		p.tableHead(cols)
		for _, e := range d.Items {
			t, _ := parseDate(e.Date, loc)
			note := printable(e.Note)
			if note == "" {
				note = "-"
			}
			cells := []string{strconv.Itoa(t.Day()) + " " + monthNames[t.Month()][:3] + " " + strconv.Itoa(t.Year()), note, categoryLabel(e.Category)}
			if d.People != nil {
				cells = append(cells, e.Person)
			} else if len(d.Wallets) > 0 {
				cells = append(cells, e.Wallet)
			}
			p.tableRow(cols, append(cells, rupiah(e.Amount))...)
		}
	}
	return p.Output(out)
}
