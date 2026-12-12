package ui

import (
	"math"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Canvas is a bordered box whose content is drawn by a callback that knows
// the exact inner rectangle, so gauges and charts adapt to terminal size.
type Canvas struct {
	*tview.Box
	fn func(s tcell.Screen, x, y, w, h int)
}

func newCanvas(title string, fn func(s tcell.Screen, x, y, w, h int)) *Canvas {
	c := &Canvas{Box: tview.NewBox(), fn: fn}
	c.SetBorder(true).SetBorderColor(cBorder).SetTitleColor(cTitle)
	c.setTitle(title)
	return c
}

func (c *Canvas) setTitle(t string) {
	c.SetTitle(" " + t + " ")
}

// Draw implements tview.Primitive.
func (c *Canvas) Draw(s tcell.Screen) {
	c.Box.DrawForSubclass(s, c)
	x, y, w, h := c.GetInnerRect()
	if w <= 2 || h <= 0 || c.fn == nil {
		return
	}
	c.fn(s, x+1, y, w-2, h)
}

// put prints tagged text at (x,y) clipped to w and returns its visible width.
func put(s tcell.Screen, x, y, w int, text string) int {
	if w <= 0 {
		return 0
	}
	tview.Print(s, text, x, y, w, tview.AlignLeft, cFg)
	n := tview.TaggedStringWidth(text)
	if n > w {
		n = w
	}
	return n
}

func putRight(s tcell.Screen, x, y, w int, text string) {
	tview.Print(s, text, x, y, w, tview.AlignRight, cFg)
}

func putCenter(s tcell.Screen, x, y, w int, text string) {
	tview.Print(s, text, x, y, w, tview.AlignCenter, cFg)
}

var hEighths = []rune(" ▏▎▍▌▋▊▉")

// bar renders a horizontal gauge of the given width as tagged text.
func bar(width int, pct float64, color string) string {
	if width <= 0 {
		return ""
	}
	if math.IsNaN(pct) || pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	cells := pct / 100 * float64(width)
	full := int(cells)
	frac := int((cells - float64(full)) * 8)
	var b strings.Builder
	b.WriteString("[" + color + "]")
	b.WriteString(strings.Repeat("█", full))
	used := full
	if used < width && frac > 0 {
		b.WriteRune(hEighths[frac])
		used++
	}
	if used < width {
		b.WriteString("[" + tTrack + "]")
		b.WriteString(strings.Repeat("━", width-used))
	}
	b.WriteString("[-]")
	return b.String()
}

var sparks = []rune("▁▂▃▄▅▆▇█")

// spark renders the last `width` values as a one-line sparkline.
func spark(data []float64, width int, max float64, color string) string {
	if width <= 0 {
		return ""
	}
	if len(data) > width {
		data = data[len(data)-width:]
	}
	if max <= 0 {
		for _, v := range data {
			if v > max {
				max = v
			}
		}
		if max <= 0 {
			max = 1
		}
	}
	var b strings.Builder
	b.WriteString("[" + color + "]")
	b.WriteString(strings.Repeat(" ", width-len(data)))
	for _, v := range data {
		i := int(v / max * float64(len(sparks)-1))
		if i < 0 {
			i = 0
		}
		if i >= len(sparks) {
			i = len(sparks) - 1
		}
		b.WriteRune(sparks[i])
	}
	b.WriteString("[-]")
	return b.String()
}

var vEighths = []rune(" ▁▂▃▄▅▆▇█")

// chart draws a filled area chart of the last w values. If down is true the
// bars hang from the top edge (used for mirrored TX/write charts).
func chart(s tcell.Screen, x, y, w, h int, data []float64, max float64, color tcell.Color, down bool) {
	if w <= 0 || h <= 0 {
		return
	}
	if len(data) > w {
		data = data[len(data)-w:]
	}
	if max <= 0 {
		for _, v := range data {
			if v > max {
				max = v
			}
		}
		if max <= 0 {
			max = 1
		}
	}
	style := tcell.StyleDefault.Background(cBg).Foreground(color)
	grid := tcell.StyleDefault.Background(cBg).Foreground(tcell.NewRGBColor(40, 40, 40))
	// faint baseline grid
	for row := 0; row < h; row++ {
		if row%2 == 1 {
			continue
		}
		for col := 0; col < w; col++ {
			s.SetContent(x+col, y+row, '·', nil, grid)
		}
	}
	off := w - len(data)
	for i, v := range data {
		units := int(math.Round(v / max * float64(h*8)))
		if units > h*8 {
			units = h * 8
		}
		for r := 0; r < h && units > 0; r++ {
			cu := units - r*8
			if cu <= 0 {
				break
			}
			ch := '█'
			if cu < 8 {
				ch = vEighths[cu]
			}
			row := y + h - 1 - r
			st := style
			if down {
				row = y + r
				if cu < 8 { // upper partial blocks need inverse rendering
					ch = vEighths[8-cu]
					st = tcell.StyleDefault.Background(color).Foreground(cBg)
				}
			}
			s.SetContent(x+off+i, row, ch, nil, st)
		}
	}
}

// kv renders "label value" with standard colors.
func kv(label, value string) string {
	return "[" + tLabel + "]" + label + " [" + tVal + "]" + value + "[-]"
}

func hline(s tcell.Screen, x, y, w int, title string) {
	st := tcell.StyleDefault.Background(cBg).Foreground(tcell.NewRGBColor(60, 60, 60))
	for i := 0; i < w; i++ {
		s.SetContent(x+i, y, '─', nil, st)
	}
	if title != "" {
		put(s, x+1, y, w-2, "[white::b] "+title+" [-::-]")
	}
}
