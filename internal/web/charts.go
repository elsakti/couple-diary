package web

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Grafik digambar sebagai SVG di server: tanpa library, tetap tampil tanpa JavaScript, dan
// angkanya selalu tersedia sebagai tabel. app.js hanya menambahkan tooltip.
const (
	chartW, chartH             = 340.0, 184.0
	plotL, plotR, plotT, plotB = 46.0, 332.0, 16.0, 160.0
	maxBar                     = 24.0
)

type chart struct {
	Label  string // nama aksesibel
	Legend []series
	Ticks  []mark
	Names  []mark // label sumbu X
	Shapes []shape
	Dots   []mark
	Values []mark // label langsung, hanya untuk titik yang penting
	Hits   []hit
	Head   []string
	Rows   [][]string
}

type series struct{ Class, Name string }
type mark struct {
	X, Y        string
	Class, Text string
}
type shape struct{ Class, Path string }

// hit adalah area sentuh tak terlihat. Tip: baris pertama judul, lalu "kelas\tnilai\tnama".
type hit struct{ X, W, Mid, Tip string }

func num(f float64) string { return strconv.FormatFloat(f, 'f', 1, 64) }

func tip(title string, rows ...string) string { return title + "\n" + strings.Join(rows, "\n") }

// niceMax membulatkan ke atas supaya garis bantu jatuh di angka bulat; step adalah jaraknya.
func niceMax(top int64) (limit, step float64) {
	if top <= 0 {
		return 1, 1
	}
	raw := float64(top) / 3
	base := math.Pow(10, math.Floor(math.Log10(raw)))
	step = 10 * base
	for _, m := range []float64{1, 2, 2.5, 5} {
		if m*base >= raw {
			step = m * base
			break
		}
	}
	return math.Ceil(float64(top)/step) * step, step
}

func (c *chart) axis(top int64) func(int64) float64 {
	limit, step := niceMax(top)
	y := func(v float64) float64 { return plotB - v/limit*(plotB-plotT) }
	for v := 0.0; v <= limit+step/2; v += step {
		c.Ticks = append(c.Ticks, mark{Y: num(y(v)), Text: compact(int64(math.Round(v)))})
	}
	return func(v int64) float64 { return y(float64(v)) }
}

// compact menyingkat rupiah untuk sumbu dan label grafik: 1,2 jt.
func compact(n int64) string {
	for _, u := range []struct {
		size int64
		name string
	}{{1_000_000_000, " M"}, {1_000_000, " jt"}, {1_000, " rb"}} {
		if n >= u.size {
			precision := 100.0
			if u.size == 1_000 {
				precision = 1
				if n < 10_000 {
					precision = 10
				}
			}
			s := strconv.FormatFloat(math.Round(float64(n)/float64(u.size)*precision)/precision, 'f', -1, 64)
			return strings.Replace(s, ".", ",", 1) + u.name
		}
	}
	return strconv.FormatInt(n, 10)
}

// columnPath menggambar batang: atas membulat hanya bila menjadi ujung data.
func columnPath(x, top, bottom, width float64, rounded bool) string {
	r := 0.0
	if rounded {
		r = math.Min(4, bottom-top)
	}
	return fmt.Sprintf("M%.1f %.1fV%.1fq0 %.1f %.1f %.1fH%.1fq%.1f 0 %.1f %.1fV%.1fz",
		x, bottom, top+r, -r, r, -r, x+width-r, r, r, r, bottom)
}

type group struct {
	Name, Full string // label sumbu dan judul tooltip
	Values     []int64
}

// columns membuat grafik kolom, bertumpuk bila lebih dari satu seri. Hanya nilai tertinggi yang dilabeli.
func columns(label, first string, who []series, groups []group) chart {
	c := chart{Label: label, Head: []string{first}}
	if len(who) > 1 {
		c.Legend = who
	}
	var top int64
	peak := -1
	total := func(g group) (t int64) {
		for _, v := range g.Values {
			t += v
		}
		return t
	}
	for i, g := range groups {
		if t := total(g); t > top {
			top, peak = t, i
		}
	}
	y := c.axis(top)
	slot := (plotR - plotL) / float64(len(groups))
	width := math.Min(maxBar, slot*.6)
	for _, s := range who {
		c.Head = append(c.Head, s.Name)
	}
	if len(who) > 1 {
		c.Head = append(c.Head, "Total")
	}
	for i, g := range groups {
		mid := plotL + slot*(float64(i)+.5)
		row, tips := []string{g.Full}, []string{}
		last := -1
		for j, v := range g.Values {
			if v > 0 {
				last = j
			}
		}
		var stacked int64
		for j, v := range g.Values {
			bottom, height := y(stacked), y(stacked+v)
			if stacked > 0 && bottom-height > 3 {
				bottom -= 2 // celah antar tumpukan
			}
			if v > 0 {
				c.Shapes = append(c.Shapes, shape{"fill " + who[j].Class, columnPath(mid-width/2, height, bottom, width, j == last)})
			}
			stacked += v
			row = append(row, rupiah(v))
			tips = append(tips, who[j].Class+"\t"+rupiah(v)+"\t"+who[j].Name)
		}
		if len(who) > 1 {
			row = append(row, rupiah(stacked))
			tips = append([]string{"\t" + rupiah(stacked) + "\tTotal"}, tips...)
		}
		if i == peak {
			c.Values = append(c.Values, mark{X: num(mid), Y: num(y(stacked) - 5), Class: "middle", Text: compact(stacked)})
		}
		c.Names = append(c.Names, mark{X: num(mid), Text: g.Name})
		c.Hits = append(c.Hits, hit{num(mid - slot/2), num(slot), num(mid), tip(g.Full, tips...)})
		c.Rows = append(c.Rows, row)
	}
	return c
}

// pace membandingkan pengeluaran kumulatif per tanggal. now berhenti di hari terakhir yang sudah lewat.
func pace(now, before []int64, nowName, beforeName string) chart {
	c := chart{Label: "Pengeluaran kumulatif " + nowName + " dibanding " + beforeName,
		Legend: []series{{"me", nowName}, {"past", beforeName}}, Head: []string{"Tanggal", nowName, beforeName}}
	var top int64
	for _, line := range [][]int64{now, before} {
		if len(line) > 0 {
			top = max(top, line[len(line)-1])
		}
	}
	y := c.axis(top)
	slot := (plotR - plotL) / 31
	x := func(i int) float64 { return plotL + slot*(float64(i)+.5) }
	draw := func(class string, line []int64) {
		var b strings.Builder
		for i, v := range line {
			fmt.Fprintf(&b, "%c%.1f %.1f", "ML"[min(i, 1)], x(i), y(v))
		}
		if len(line) > 0 {
			c.Shapes = append(c.Shapes, shape{"line " + class, b.String()})
		}
	}
	draw("past", before)
	draw("me", now)
	if n := len(now); n > 0 {
		c.Dots = []mark{{X: num(x(n - 1)), Y: num(y(now[n-1])), Class: "me"}}
		m := mark{X: num(x(n - 1)), Y: num(y(now[n-1]) - 8), Class: "middle", Text: compact(now[n-1])}
		if n > 27 {
			m.X, m.Class = num(plotR), "end"
		} else if n < 4 {
			m.Class = "start"
		}
		c.Values = append(c.Values, m)
	}
	for _, d := range []int{1, 8, 15, 22, 29} {
		c.Names = append(c.Names, mark{X: num(x(d - 1)), Text: strconv.Itoa(d)})
	}
	for i := range max(len(now), len(before)) {
		day := strconv.Itoa(i + 1)
		row := []string{day, "-", "-"}
		var tips []string
		if i < len(now) {
			row[1] = rupiah(now[i])
			tips = append(tips, "me\t"+row[1]+"\t"+nowName)
		}
		if i < len(before) {
			row[2] = rupiah(before[i])
			tips = append(tips, "past\t"+row[2]+"\t"+beforeName)
		}
		c.Rows = append(c.Rows, row)
		c.Hits = append(c.Hits, hit{num(x(i) - slot/2), num(slot), num(x(i)), tip("Sampai tanggal "+day, tips...)})
	}
	return c
}
