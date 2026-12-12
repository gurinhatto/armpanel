package ui

import (
	"fmt"
	"sort"
	"strings"

	"armpanel/internal/sys"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// ---- CPU ----------------------------------------------------------------

func newCPUView(a *App) view {
	hist := newCanvas("[aqua::b]CPU history", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		chart(s, x, y, w, h, a.hist.CPU.values(), 100, tcell.ColorDodgerBlue, false)
		put(s, x, y, w, "[gray]100%")
		put(s, x, y+h-1, w, "[gray]0%")
		putRight(s, x, y, w, fmt.Sprintf("[%s::b]%.1f%%", pctColor(a.snap.CPU.Total), a.snap.CPU.Total))
	})
	brk := newCanvas("[aqua::b]Breakdown", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		c := a.snap.CPU
		items := []struct {
			n string
			v float64
			c string
		}{{"user", c.User, tOK}, {"nice", c.Nice, tOK}, {"system", c.System, tWarn}, {"iowait", c.IOWait, tCrit},
			{"irq", c.IRQ, tAccnt}, {"softirq", c.SoftIRQ, tAccnt}, {"steal", c.Steal, tDim}, {"idle", c.Idle, tKey}}
		row := 0
		for _, it := range items {
			if row >= h {
				return
			}
			gauge(s, x, y+row, w, 8, it.n, it.v, it.c, fmt.Sprintf("[white]%5.1f%%", it.v), 6)
			row++
		}
		hst := a.snap.Host
		lines := []string{
			"",
			kv("load avg", fmt.Sprintf("%.2f %.2f %.2f", hst.Load1, hst.Load5, hst.Load15)),
			kv("running ", fmt.Sprintf("%d   blocked %d   tasks %d", hst.Running, hst.Blocked, hst.Tasks)),
			kv("ctx sw/s", fmt.Sprintf("%.0f", c.CtxtPerSec)),
			kv("intr/s  ", fmt.Sprintf("%.0f", c.IntrPerSec)),
		}
		for _, l := range lines {
			if row >= h {
				return
			}
			put(s, x, y+row, w, l)
			row++
		}
	})
	cores := newCanvas("[aqua::b]Cores", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		cs := a.snap.CPU.Cores
		put(s, x, y, w, fmt.Sprintf("[white::b]%-6s %-5s %-8s %-24s %6s  %-20s %-17s %s", "CORE", "TYPE", "CLUSTER", "USAGE", "", "HISTORY", "FREQ cur/max", "GOVERNOR"))
		for i, c := range cs {
			if i+1 >= h {
				break
			}
			bw := 24
			sw := 20
			line := fmt.Sprintf("[white]%-6s [fuchsia]%-5s [gray]%-8s %s [%s::b]%5.1f%%[-::-]  %s [white]%-17s [gray]%s",
				fmt.Sprintf("cpu%d", c.ID), fit(c.Part, 5), fit(c.Policy, 8), bar(bw, c.Usage, pctColor(c.Usage)),
				pctColor(c.Usage), c.Usage, spark(a.hist.Cores[c.ID].values(), sw, 100, tKey),
				hKHz(c.CurFreq)+"/"+hKHz(c.HWMax), c.Governor)
			put(s, x, y+1+i, w, line)
		}
		// cluster summary
		row := len(cs) + 2
		if row >= h {
			return
		}
		type cl struct {
			ids        []string
			part, gov  string
			min, max   int64
			cur, usage float64
		}
		clusters := map[string]*cl{}
		var order []string
		for _, c := range cs {
			k := c.Policy
			if k == "" {
				k = "n/a"
			}
			if clusters[k] == nil {
				clusters[k] = &cl{part: c.Part, gov: c.Governor, min: c.MinFreq, max: c.MaxFreq}
				order = append(order, k)
			}
			clusters[k].ids = append(clusters[k].ids, fmt.Sprint(c.ID))
			clusters[k].usage += c.Usage
			clusters[k].cur = float64(c.CurFreq)
		}
		hline(s, x, y+row, w, "clusters (big.LITTLE)")
		row++
		for _, k := range order {
			if row >= h {
				return
			}
			c := clusters[k]
			avg := c.usage / float64(len(c.ids))
			put(s, x, y+row, w, fmt.Sprintf("[white]%-8s [fuchsia]%-5s [gray]cpus [white]%-12s [gray]avg [%s]%5.1f%%  [gray]freq [white]%s [gray](limits %s–%s)  [gray]gov [white]%s",
				k, fit(c.part, 5), strings.Join(c.ids, ","), pctColor(avg), avg, hKHz(int64(c.cur)), hKHz(c.min), hKHz(c.max), c.gov))
			row++
		}
	})
	top := tview.NewFlex().AddItem(hist, 0, 1, false).AddItem(brk, 40, 0, false)
	root := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(top, 0, 1, false).AddItem(cores, 0, 1, true)
	return &simpleView{n: "cpu", t: "CPU", al: []string{"cores", "c"}, root: root, hs: navHints}
}

// ---- GPU / accelerators -------------------------------------------------

func newGPUView(a *App) view {
	c := newCanvas("[aqua::b]GPU / NPU / devfreq devices", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		devs := a.snap.Accel
		if len(devs) == 0 {
			msg := []string{
				"[orange::b]No devfreq devices were found.",
				"",
				"[white]The GPU driver on this kernel does not register with /sys/class/devfreq.",
				"[white]If your BSP kernel exposes a GPU busy-percent file elsewhere, pass it with:",
				"",
				"[aqua]  armpanel --gpu-load /sys/devices/platform/<gpu>/utilization",
				"",
				"[gray]Tip: find candidates with  grep -rl . /sys/devices/platform/*gpu* 2>/dev/null | grep -i -e util -e load -e busy",
			}
			for i, m := range msg {
				put(s, x, y+i, w, m)
			}
			return
		}
		bh := h / len(devs)
		if bh < 5 {
			bh = 5
		}
		for i, d := range devs {
			by := y + i*bh
			if by+3 > y+h {
				break
			}
			end := by + bh
			if end > y+h {
				end = y + h
			}
			hline(s, x, by, w, fmt.Sprintf("[fuchsia]%s[white] %s", d.Kind, tview.Escape(d.Name)))
			put(s, x+w-30, by, 30, "[gray]governor [white]"+tview.Escape(fit(d.Governor, 20)))
			if d.Load >= 0 {
				gauge(s, x, by+1, w, 6, "load", d.Load, pctColor(d.Load), fmt.Sprintf("[%s::b]%5.1f%%", pctColor(d.Load), d.Load), 7)
			} else {
				put(s, x, by+1, w, "[white]load   [gray]not exposed by this driver (showing frequency instead; see --gpu-load)")
			}
			fp := d.FreqPct()
			top := d.HWMax
			if top == 0 {
				top = d.Max
			}
			gauge(s, x, by+2, w, 6, "freq", fp, tKey, fmt.Sprintf("[white]%s/%s", hHz(d.Cur), hHz(top)), 20)
			info := fmt.Sprintf("[gray]limits [white]%s–%s", hHz(d.Min), hHz(d.Max))
			if len(d.Available) > 0 {
				var steps []string
				for _, f := range d.Available {
					steps = append(steps, fmt.Sprint(f/1_000_000))
				}
				info += "  [gray]steps(MHz) [white]" + strings.Join(steps, " ")
			}
			if d.Model != "" {
				info += "  [gray]driver [white]" + tview.Escape(d.Model)
			}
			if d.LoadSrc != "" {
				info += "  [gray]src [white]" + tview.Escape(d.LoadSrc)
			}
			if by+3 < end {
				put(s, x, by+3, w, info)
			}
			if ch := end - (by + 4); ch >= 1 {
				col := tcell.ColorLawnGreen
				if d.Load < 0 {
					col = tcell.ColorDodgerBlue
				}
				chart(s, x, by+4, w, ch, a.hist.Accel[d.Name].values(), 100, col, false)
			}
		}
	})
	return &simpleView{n: "gpu", t: "GPU", al: []string{"npu", "accel", "devfreq", "g"}, root: c, hs: navHints}
}

// ---- Memory -------------------------------------------------------------

func newMemView(a *App) view {
	left := newCanvas("[aqua::b]Usage", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		m := a.snap.Mem
		pc := func(v uint64) float64 {
			if m.Total == 0 {
				return 0
			}
			return float64(v) / float64(m.Total) * 100
		}
		rows := []struct {
			l   string
			v   uint64
			p   float64
			col string
		}{
			{"Used", m.Used, m.UsedPct, pctColor(m.UsedPct)},
			{"Cache", m.Cached, pc(m.Cached), tKey},
			{"Buffers", m.Buffers, pc(m.Buffers), tKey},
			{"Shmem", m.Shmem, pc(m.Shmem), tAccnt},
			{"Avail", m.Available, pc(m.Available), tOK},
		}
		row := 0
		for _, r := range rows {
			gauge(s, x, y+row, w, 8, r.l, r.p, r.col, fmt.Sprintf("[white]%8s %5.1f%%", hBytes(r.v), r.p), 15)
			row++
		}
		if m.SwapTotal > 0 {
			gauge(s, x, y+row, w, 8, "Swap", m.SwapPct, pctColor(m.SwapPct), fmt.Sprintf("[white]%8s %5.1f%%", hBytes(m.SwapUsed), m.SwapPct), 15)
			row++
		}
		for _, z := range m.Zram {
			ratio := 0.0
			if z.Compr > 0 {
				ratio = float64(z.Orig) / float64(z.Compr)
			}
			put(s, x, y+row, w, fmt.Sprintf("[white]%-8s [gray]size [white]%s  [gray]stored [white]%s  [gray]in RAM [white]%s  [gray]ratio [white]%.2fx  [gray]algo [white]%s",
				z.Name, hBytes(z.DiskSize), hBytes(z.Orig), hBytes(z.MemUsed), ratio, z.Algorithm))
			row++
		}
		row++
		if h-row >= 2 {
			chart(s, x, y+row, w, h-row, a.hist.Mem.values(), 100, tcell.ColorMediumPurple, false)
			put(s, x, y+row, w, fmt.Sprintf("[gray]used %% history · total %s", hBytes(m.Total)))
		}
	})
	raw := newCanvas("[aqua::b]/proc/meminfo", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		for i, kvp := range a.snap.Mem.Raw {
			col := i / h
			cx := x + col*30
			if cx+28 > x+w {
				break
			}
			put(s, cx, y+i%h, 28, fmt.Sprintf("[gray]%-17s[white]%10s", fit(kvp.Key, 17), hBytes(kvp.Value)))
		}
	})
	top := newCanvas("[aqua::b]Top memory consumers", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		ps := append([]sys.Proc(nil), a.snap.Procs...)
		sort.Slice(ps, func(i, j int) bool { return ps[i].RSS > ps[j].RSS })
		put(s, x, y, w, fmt.Sprintf("[white::b]%7s %-10s %8s %6s %-24s %s", "PID", "USER", "RSS", "MEM%", "", "COMMAND"))
		for i := 0; i < len(ps) && i+1 < h; i++ {
			p := ps[i]
			col := tVal
			if lv := a.procLevel(p); lv == 2 {
				col = tCrit
			} else if lv == 1 {
				col = tWarn
			}
			put(s, x, y+1+i, w, fmt.Sprintf("[%s]%7d %-10s %8s %6.1f %s [%s]%s", col, p.PID, fit(p.User, 10), hBytes(p.RSS), p.MemPct,
				bar(24, p.MemPct/a.cfg.MemThreshold*100, level(p.MemPct, a.cfg.MemThreshold*0.6, a.cfg.MemThreshold)), col, tview.Escape(truncate(p.Cmd, 200))))
		}
	})
	upper := tview.NewFlex().AddItem(left, 0, 3, false).AddItem(raw, 0, 2, false)
	root := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(upper, 0, 3, false).AddItem(top, 0, 2, true)
	return &simpleView{n: "memory", t: "Memory", al: []string{"mem", "ram", "swap", "m"}, root: root, hs: navHints}
}

// ---- Disks --------------------------------------------------------------

func newDiskView(a *App) view {
	mounts := newCanvas("[aqua::b]Filesystems", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		put(s, x, y, w, fmt.Sprintf("[white::b]%-20s %-18s %-6s %-30s %8s %8s %8s", "MOUNT", "DEVICE", "FS", "USED", "USED", "FREE", "SIZE"))
		for i, m := range a.snap.Mounts {
			if i+1 >= h {
				break
			}
			put(s, x, y+1+i, w, fmt.Sprintf("[white]%-20s [gray]%-18s %-6s %s [%s]%5.1f%% [white]%8s %8s %8s",
				tview.Escape(fit(m.Mountpoint, 20)), tview.Escape(fit(m.Device, 18)), fit(m.FSType, 6), bar(24, m.UsedPct, pctColor(m.UsedPct)),
				pctColor(m.UsedPct), m.UsedPct, hBytes(m.Used), hBytes(m.Avail), hBytes(m.Total)))
		}
	})
	blocks := newCanvas("[aqua::b]Block devices (IO)", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		put(s, x, y, w, fmt.Sprintf("[white::b]%-10s %-9s %8s %11s %11s %8s %8s %-22s %s", "DEVICE", "TYPE", "SIZE", "READ/s", "WRITE/s", "R IOPS", "W IOPS", "BUSY", "MODEL"))
		for i, b := range a.snap.Blocks {
			if i+1 >= h {
				break
			}
			put(s, x, y+1+i, w, fmt.Sprintf("[white]%-10s [fuchsia]%-9s [white]%8s [aqua]%11s %11s [white]%8.0f %8.0f %s [%s]%3.0f%% [gray]%s",
				fit(b.Name, 10), fit(b.Kind, 9), hBytes(b.Size), hRate(b.ReadBps), hRate(b.WriteBps), b.ReadIOPS, b.WriteIOPS,
				bar(16, b.Util, pctColor(b.Util)), pctColor(b.Util), b.Util, tview.Escape(b.Model)))
		}
	})
	io := newCanvas("[aqua::b]Disk throughput (read ▲ / write ▼)", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		mx := maxOf(a.hist.DiskR.max(), a.hist.DiskW.max())
		top := h / 2
		chart(s, x, y, w, top, a.hist.DiskR.values(), mx, tcell.ColorLawnGreen, false)
		chart(s, x, y+top, w, h-top, a.hist.DiskW.values(), mx, tcell.ColorOrange, true)
		put(s, x, y, w, "[gray]peak "+hRate(mx))
		putRight(s, x, y, w, fmt.Sprintf("[lawngreen]R %s  [orange]W %s", hRate(lastOf(a.hist.DiskR.values())), hRate(lastOf(a.hist.DiskW.values()))))
	})
	root := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(mounts, 0, 1, true).AddItem(blocks, 0, 1, false).AddItem(io, 0, 1, false)
	return &simpleView{n: "disks", t: "Disks", al: []string{"disk", "storage", "fs", "io", "d"}, root: root, hs: navHints}
}

func lastOf(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	return v[len(v)-1]
}

// ---- Network ------------------------------------------------------------

func newNetView(a *App) view {
	ifs := newCanvas("[aqua::b]Interfaces", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		put(s, x, y, w, fmt.Sprintf("[white::b]%-2s%-12s %-9s %11s %11s %9s %9s %-14s %s", "", "NAME", "TYPE", "RX/s", "TX/s", "RX tot", "TX tot", "RX history", "ADDRESSES"))
		for i, n := range a.snap.Net {
			if i+1 >= h {
				break
			}
			st := "[lawngreen]●"
			if !n.Up {
				st = "[gray]○"
			}
			kind := n.Kind
			if n.Speed > 0 {
				kind += fmt.Sprintf(" %dM", n.Speed)
			}
			sp := ""
			if r := a.hist.Ifaces[n.Name]; r != nil {
				sp = spark(r[0].values(), 14, 0, tOK)
			}
			put(s, x, y+1+i, w, fmt.Sprintf("%s [white]%-12s [fuchsia]%-9s [aqua]%11s %11s [white]%9s %9s %s [gray]%s",
				st, fit(n.Name, 12), fit(kind, 9), hRate(n.RxBps), hRate(n.TxBps), hBytes(n.RxTotal), hBytes(n.TxTotal), sp,
				tview.Escape(strings.Join(n.Addrs, " "))))
		}
	})
	ch := newCanvas("[aqua::b]Throughput (rx ▲ / tx ▼, excluding loopback)", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		mx := maxOf(a.hist.NetRx.max(), a.hist.NetTx.max())
		top := h / 2
		chart(s, x, y, w, top, a.hist.NetRx.values(), mx, tcell.ColorLawnGreen, false)
		chart(s, x, y+top, w, h-top, a.hist.NetTx.values(), mx, tcell.ColorDodgerBlue, true)
		put(s, x, y, w, "[gray]peak "+hRate(mx))
		putRight(s, x, y, w, fmt.Sprintf("[lawngreen]↓ %s  [dodgerblue]↑ %s", hRate(lastOf(a.hist.NetRx.values())), hRate(lastOf(a.hist.NetTx.values()))))
	})
	root := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(ifs, 0, 1, true).AddItem(ch, 0, 1, false)
	return &simpleView{n: "network", t: "Network", al: []string{"net", "nic", "eth", "wifi", "n"}, root: root, hs: navHints}
}

// ---- Thermal ------------------------------------------------------------

func newThermalView(a *App) view {
	zones := newCanvas("[aqua::b]Thermal zones", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		t := a.snap.Thermal
		if len(t.Zones) == 0 {
			put(s, x, y, w, "[gray]No thermal zones or hwmon sensors are exposed by this kernel.")
			return
		}
		put(s, x, y, w, fmt.Sprintf("[white::b]%-14s %-20s %-30s %8s %8s %8s %8s  %s", "ZONE", "SENSOR", "", "TEMP", "PASSIVE", "HOT", "CRIT", "HISTORY"))
		for i, z := range t.Zones {
			if i+1 >= h {
				break
			}
			col := level(z.Temp, a.cfg.TempWarn, a.cfg.TempCrit)
			put(s, x, y+1+i, w, fmt.Sprintf("[white]%-14s [fuchsia]%-20s %s [%s::b]%8s[-::-] [gray]%8s %8s %8s  %s",
				fit(z.Name, 14), tview.Escape(fit(z.Type, 20)), bar(30, z.Temp/a.tempScale(z)*100, col), col, temp(z.Temp),
				temp(z.Passive), temp(z.Hot), temp(z.Crit), spark(a.hist.Temps[z.Name].values(), 24, a.tempScale(z), col)))
		}
	})
	cool := newCanvas("[aqua::b]Cooling devices & fans", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		t := a.snap.Thermal
		row := 0
		for _, f := range t.Fans {
			if row >= h {
				return
			}
			put(s, x, y+row, w, fmt.Sprintf("[white]%-30s [aqua]%d rpm", tview.Escape(fit(f.Name, 30)), f.RPM))
			row++
		}
		if len(t.Cooling) == 0 && len(t.Fans) == 0 {
			put(s, x, y, w, "[gray]none exposed")
			return
		}
		cw := 60
		cols := w / cw
		if cols < 1 {
			cols = 1
		}
		for i, c := range t.Cooling {
			r, col := row+i/cols, i%cols
			if r >= h {
				return
			}
			pct := 0.0
			if c.Max > 0 {
				pct = float64(c.Cur) / float64(c.Max) * 100
			}
			color := tOK
			if c.Cur > 0 {
				color = tWarn // throttling or fan active
			}
			put(s, x+col*cw, y+r, cw-2, fmt.Sprintf("[white]%-18s [gray]%-14s %s [%s]%d/%d",
				fit(c.Name, 18), tview.Escape(fit(c.Type, 14)), bar(12, pct, color), color, c.Cur, c.Max))
		}
	})
	ch := newCanvas("[aqua::b]Hottest sensor history", func(s tcell.Screen, x, y, w, h int) {
		if a.snap == nil {
			waiting(s, x, y, w)
			return
		}
		scale := a.tempScale(sys.ThermalZone{})
		chart(s, x, y, w, h, a.hist.MaxTemp.values(), scale, tcell.ColorOrange, false)
		// warn/crit guide lines
		for _, th := range []struct {
			v   float64
			tag string
			l   string
		}{{a.cfg.TempWarn, tWarn, "warn"}, {a.cfg.TempCrit, tCrit, "crit"}} {
			if th.v <= 0 || th.v >= scale {
				continue
			}
			ry := y + h - 1 - int(th.v/scale*float64(h))
			if ry < y || ry >= y+h {
				continue
			}
			st := tcell.StyleDefault.Foreground(tagColor(th.tag)).Background(cBg)
			for i := 0; i < w; i++ {
				if r, _, _, _ := s.GetContent(x+i, ry); r == '·' || r == ' ' {
					s.SetContent(x+i, ry, '╌', nil, st)
				}
			}
			put(s, x+w-12, ry, 12, fmt.Sprintf("[%s]%s %.0f°C", th.tag, th.l, th.v))
		}
		label := fmt.Sprintf("[gray]scale 0–%.0f°C · now [white]%s", scale, temp(a.snap.Thermal.Max))
		if a.snap.Thermal.MaxName != "" {
			label += " [gray](" + tview.Escape(a.snap.Thermal.MaxName) + ")"
		}
		put(s, x, y, w, label)
	})
	root := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(zones, 0, 2, true).AddItem(cool, 0, 1, false).AddItem(ch, 0, 2, false)
	return &simpleView{n: "thermal", t: "Thermal", al: []string{"temp", "temps", "sensors", "t"}, root: root, hs: navHints}
}
