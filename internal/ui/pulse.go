package ui

import (
	"fmt"
	"sort"
	"strings"

	"armpanel/internal/sys"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// simpleView adapts a primitive + callbacks to the view interface.
type simpleView struct {
	n, t string
	al   []string
	root tview.Primitive
	upd  func()
	hs   []hint
}

func (v *simpleView) name() string               { return v.n }
func (v *simpleView) title() string              { return v.t }
func (v *simpleView) aliases() []string          { return v.al }
func (v *simpleView) primitive() tview.Primitive { return v.root }
func (v *simpleView) hints() []hint              { return v.hs }
func (v *simpleView) update() {
	if v.upd != nil {
		v.upd()
	}
}

var navHints = []hint{{"0", "Pulse"}, {"1", "Processes"}, {"2", "CPU"}, {"3", "GPU"}, {"4", "Memory"}, {"5", "Disks"}, {"6", "Network"}, {"7", "Thermal"}}

// gauge draws "label [bar] right" across width w.
func gauge(s tcell.Screen, x, y, w, lw int, label string, pct float64, color, right string, rw int) {
	put(s, x, y, lw, "[white]"+tview.Escape(fit(label, lw)))
	bw := w - lw - rw - 2
	if bw < 3 {
		bw = 3
	}
	put(s, x+lw+1, y, bw, bar(bw, pct, color))
	put(s, x+lw+1+bw+1, y, rw, right)
}

func waiting(s tcell.Screen, x, y, w int) {
	put(s, x, y, w, "[gray]collecting…")
}

func newPulseView(a *App) view {
	cpu := newCanvas("CPU", a.pulseCPU)
	mem := newCanvas("Memory", a.pulseMem)
	acc := newCanvas("GPU / Accelerators", a.pulseAccel)
	thm := newCanvas("Thermal", a.pulseThermal)
	dsk := newCanvas("Disks", a.pulseDisks)
	net := newCanvas("Network", a.pulseNet)
	top := newCanvas("Top processes", a.pulseTop)
	ctr := newCanvas("Containers", a.pulseContainers)

	g := tview.NewGrid().SetRows(0, 0, 0).SetColumns(0, 0, 0)
	// layout puts a Containers panel on the bottom row while any are running.
	hasCtr := false
	layout := func() {
		g.Clear().
			AddItem(cpu, 0, 0, 1, 2, 0, 0, true).
			AddItem(thm, 0, 2, 1, 1, 0, 0, false).
			AddItem(mem, 1, 0, 1, 1, 0, 0, false).
			AddItem(acc, 1, 1, 1, 1, 0, 0, false).
			AddItem(dsk, 1, 2, 1, 1, 0, 0, false).
			AddItem(net, 2, 0, 1, 1, 0, 0, false)
		if hasCtr {
			g.AddItem(top, 2, 1, 1, 1, 0, 0, false).AddItem(ctr, 2, 2, 1, 1, 0, 0, false)
		} else {
			g.AddItem(top, 2, 1, 1, 2, 0, 0, false)
		}
	}
	layout()
	// Narrow terminals: stack vertically.
	g.SetMinSize(4, 30)

	return &simpleView{
		n: "pulse", t: "Pulse", al: []string{"overview", "all", "dash", "home"}, root: g,
		hs: navHints,
		upd: func() {
			s := a.snap
			if s == nil {
				return
			}
			if has := len(s.Containers.Running()) > 0; has != hasCtr {
				hasCtr = has
				layout()
			}
			if hasCtr {
				near := 0
				running := s.Containers.Running()
				for _, ct := range running {
					if a.ctrLevel(ct) == 2 {
						near++
					}
				}
				t := fmt.Sprintf("[aqua::b]Containers[white] [aqua]%d [gray::-](press 8)", len(running))
				if near > 0 {
					t = fmt.Sprintf("[aqua::b]Containers[white] [aqua]%d [orangered::b]⚠ %d hot", len(running), near)
				}
				ctr.setTitle(t)
			}
			cpu.setTitle(fmt.Sprintf("[aqua::b]CPU[white] [%s]%.0f%%", pctColor(s.CPU.Total), s.CPU.Total))
			mem.setTitle(fmt.Sprintf("[aqua::b]Memory[white] [%s]%.0f%%", pctColor(s.Mem.UsedPct), s.Mem.UsedPct))
			thm.setTitle(fmt.Sprintf("[aqua::b]Thermal[white] [%s]%s", level(s.Thermal.Max, a.cfg.TempWarn, a.cfg.TempCrit), temp(s.Thermal.Max)))
			worst := 0.0
			for _, m := range s.Mounts {
				if m.UsedPct > worst {
					worst = m.UsedPct
				}
			}
			dsk.setTitle(fmt.Sprintf("[aqua::b]Disks[white] [%s]%.0f%% max", pctColor(worst), worst))
			off := 0
			for _, p := range s.Procs {
				if a.procLevel(p) == 2 {
					off++
				}
			}
			if off > 0 {
				top.setTitle(fmt.Sprintf("[aqua::b]Top processes [orangered::b]⚠ %d over threshold [gray::-](press 1, ctrl-k to kill)", off))
			} else {
				top.setTitle("[aqua::b]Top processes [gray::-](all within thresholds)")
			}
		},
	}
}

func (a *App) pulseCPU(s tcell.Screen, x, y, w, h int) {
	snap := a.snap
	if snap == nil {
		waiting(s, x, y, w)
		return
	}
	c := snap.CPU
	gauge(s, x, y, w, 9, "Total", c.Total, pctColor(c.Total), fmt.Sprintf("[%s::b]%5.1f%%", pctColor(c.Total), c.Total), 7)
	if h < 2 {
		return
	}
	put(s, x, y+1, w, fmt.Sprintf("[gray]usr [white]%.1f%%  [gray]sys [white]%.1f%%  [gray]iowait [white]%.1f%%  [gray]irq [white]%.1f%%  [gray]load [white]%.2f %.2f %.2f",
		c.User+c.Nice, c.System, c.IOWait, c.IRQ+c.SoftIRQ, snap.Host.Load1, snap.Host.Load5, snap.Host.Load15))

	cols := 1
	if w >= 70 {
		cols = 2
	}
	per := (len(c.Cores) + cols - 1) / cols
	avail := h - 3
	if per > avail {
		per = avail
	}
	cw := (w - (cols-1)*2) / cols
	for i, core := range c.Cores {
		col, row := i/per, i%per
		if per <= 0 || col >= cols {
			break
		}
		label := fmt.Sprintf("cpu%d %s", core.ID, core.Part)
		right := fmt.Sprintf("[%s]%3.0f%% [gray]%s", pctColor(core.Usage), core.Usage, fit(hKHz(core.CurFreq), 7))
		gauge(s, x+col*(cw+2), y+2+row, cw, 9, label, core.Usage, pctColor(core.Usage), right, 13)
	}
	ch := h - 3 - per
	if ch >= 2 {
		cy := y + 3 + per
		chart(s, x, cy, w, ch, a.hist.CPU.values(), 100, tcell.ColorDodgerBlue, false)
		put(s, x, cy, 20, "[gray]history 100%")
	}
}

func (a *App) pulseMem(s tcell.Screen, x, y, w, h int) {
	snap := a.snap
	if snap == nil {
		waiting(s, x, y, w)
		return
	}
	m := snap.Mem
	row := 0
	line := func(t string) {
		if row < h {
			put(s, x, y+row, w, t)
		}
		row++
	}
	gauge(s, x, y, w, 5, "RAM", m.UsedPct, pctColor(m.UsedPct), fmt.Sprintf("[white]%s/%s", hBytes(m.Used), hBytes(m.Total)), 13)
	row++
	if m.SwapTotal > 0 && row < h {
		gauge(s, x, y+row, w, 5, "Swap", m.SwapPct, pctColor(m.SwapPct), fmt.Sprintf("[white]%s/%s", hBytes(m.SwapUsed), hBytes(m.SwapTotal)), 13)
		row++
	}
	line(fmt.Sprintf("[gray]avail [white]%s [gray]cache [white]%s [gray]buf [white]%s", hBytes(m.Available), hBytes(m.Cached), hBytes(m.Buffers)))
	for _, z := range m.Zram {
		ratio := 0.0
		if z.Compr > 0 {
			ratio = float64(z.Orig) / float64(z.Compr)
		}
		line(fmt.Sprintf("[gray]%s [white]%s→%s [gray](%.1fx %s)", z.Name, hBytes(z.Orig), hBytes(z.MemUsed), ratio, z.Algorithm))
	}
	if h-row >= 2 {
		chart(s, x, y+row, w, h-row, a.hist.Mem.values(), 100, tcell.ColorMediumPurple, false)
	}
}

func (a *App) pulseAccel(s tcell.Screen, x, y, w, h int) {
	snap := a.snap
	if snap == nil {
		waiting(s, x, y, w)
		return
	}
	if len(snap.Accel) == 0 {
		put(s, x, y, w, "[gray]no devfreq devices found")
		put(s, x, y+1, w, "[gray]see the GPU tab (3) for details")
		return
	}
	row := 0
	for _, d := range snap.Accel {
		if row >= h {
			break
		}
		pct, right := accelPct(d)
		gauge(s, x, y+row, w, 9, d.Kind+" "+shortName(d.Name), pct, pctColor(pct), right, 15)
		row++
		if h >= len(snap.Accel)*2 && row < h {
			put(s, x, y+row, w, "  "+spark(a.hist.Accel[d.Name].values(), w-2, 100, tKey))
			row++
		}
	}
}

// accelPct returns the gauge value and right-hand label for a device.
func accelPct(d sys.Accel) (float64, string) {
	if d.Load >= 0 {
		return d.Load, fmt.Sprintf("[%s]%3.0f%% [gray]%s", pctColor(d.Load), d.Load, hHz(d.Cur))
	}
	return d.FreqPct(), fmt.Sprintf("[gray]f [white]%s", hHz(d.Cur))
}

func shortName(n string) string {
	if i := strings.IndexByte(n, '.'); i >= 0 && i+1 < len(n) {
		return n[i+1:]
	}
	return n
}

func (a *App) tempScale(z sys.ThermalZone) float64 {
	if z.Crit > 0 {
		return z.Crit
	}
	if a.cfg.TempCrit > 0 {
		return a.cfg.TempCrit + 15
	}
	return 100
}

func (a *App) pulseThermal(s tcell.Screen, x, y, w, h int) {
	snap := a.snap
	if snap == nil {
		waiting(s, x, y, w)
		return
	}
	t := snap.Thermal
	if len(t.Zones) == 0 {
		put(s, x, y, w, "[gray]no thermal sensors exposed")
		return
	}
	row := 0
	for _, z := range t.Zones {
		if row >= h {
			break
		}
		col := level(z.Temp, a.cfg.TempWarn, a.cfg.TempCrit)
		gauge(s, x, y+row, w, 11, strings.TrimSuffix(z.Type, "-thermal"), z.Temp/a.tempScale(z)*100, col,
			fmt.Sprintf("[%s::b]%s", col, temp(z.Temp)), 7)
		row++
	}
	for _, f := range t.Fans {
		if row >= h {
			break
		}
		put(s, x, y+row, w, fmt.Sprintf("[gray]fan %s [white]%d rpm", f.Name, f.RPM))
		row++
	}
	if h-row >= 2 {
		chart(s, x, y+row, w, h-row, a.hist.MaxTemp.values(), a.tempScale(sys.ThermalZone{}), tcell.ColorOrange, false)
		put(s, x, y+row, w, "[gray]max temp history")
	}
}

func (a *App) pulseDisks(s tcell.Screen, x, y, w, h int) {
	snap := a.snap
	if snap == nil {
		waiting(s, x, y, w)
		return
	}
	row := 0
	for _, m := range snap.Mounts {
		if row >= h {
			break
		}
		gauge(s, x, y+row, w, 10, m.Mountpoint, m.UsedPct, pctColor(m.UsedPct),
			fmt.Sprintf("[%s]%3.0f%% [gray]%s", pctColor(m.UsedPct), m.UsedPct, hBytes(m.Total)), 10)
		row++
	}
	for _, b := range snap.Blocks {
		if row >= h {
			break
		}
		if b.Kind == "zram" {
			continue
		}
		put(s, x, y+row, w, fmt.Sprintf("[white]%-8s [gray]R [aqua]%-9s [gray]W [aqua]%-9s [gray]busy [%s]%.0f%%",
			fit(b.Name, 8), hRate(b.ReadBps), hRate(b.WriteBps), pctColor(b.Util), b.Util))
		row++
	}
}

func (a *App) pulseNet(s tcell.Screen, x, y, w, h int) {
	snap := a.snap
	if snap == nil {
		waiting(s, x, y, w)
		return
	}
	row := 0
	for _, n := range snap.Net {
		if row >= h || n.Kind == "loopback" || n.Kind == "virtual" {
			continue
		}
		state := "[lawngreen]●"
		if !n.Up {
			state = "[gray]○"
		}
		put(s, x, y+row, w, fmt.Sprintf("%s [white]%-8s [lawngreen]↓[white]%-10s [dodgerblue]↑[white]%s",
			state, fit(n.Name, 8), hRate(n.RxBps), hRate(n.TxBps)))
		row++
	}
	if row == 0 && h > 0 {
		put(s, x, y, w, "[gray]no physical interfaces")
		row++
	}
	left := h - row
	if left >= 2 {
		top := left / 2
		mx := maxOf(a.hist.NetRx.max(), a.hist.NetTx.max())
		chart(s, x, y+row, w, top, a.hist.NetRx.values(), mx, tcell.ColorLawnGreen, false)
		chart(s, x, y+row+top, w, left-top, a.hist.NetTx.values(), mx, tcell.ColorDodgerBlue, true)
		put(s, x, y+row, w, "[gray]rx/tx peak "+hRate(mx))
	}
}

func maxOf(v ...float64) float64 {
	m := 0.0
	for _, x := range v {
		if x > m {
			m = x
		}
	}
	return m
}

func (a *App) pulseTop(s tcell.Screen, x, y, w, h int) {
	snap := a.snap
	if snap == nil {
		waiting(s, x, y, w)
		return
	}
	procs := append([]sys.Proc(nil), snap.Procs...)
	sort.Slice(procs, func(i, j int) bool {
		li, lj := a.procLevel(procs[i]), a.procLevel(procs[j])
		if li != lj {
			return li > lj
		}
		return procs[i].CPU > procs[j].CPU
	})
	put(s, x, y, w, fmt.Sprintf("[white::b]%7s %-10s %6s %6s %8s  %s", "PID", "USER", "CPU%", "MEM%", "RSS", "NAME"))
	for i := 0; i < len(procs) && i+1 < h; i++ {
		p := procs[i]
		col := tVal
		switch a.procLevel(p) {
		case 2:
			col = tCrit
		case 1:
			col = tWarn
		}
		put(s, x, y+1+i, w, fmt.Sprintf("[%s]%7d %-10s %6.1f %6.1f %8s  %s", col, p.PID, fit(p.User, 10), p.CPU, p.MemPct, hBytes(p.RSS),
			tview.Escape(truncate(p.Cmd, 200))))
	}
}
