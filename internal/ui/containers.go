package ui

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"armpanel/internal/sys"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

var ctrCols = []procCol{
	{"NAME", "name", false},
	{"IMAGE", "", false},
	{"STATUS", "", false},
	{"CPU%", "cpu", true},
	{"CPU LIM", "", true},
	{"MEM", "mem", true},
	{"MEM LIM", "", true},
	{"MEM%", "", true},
	{"PIDS", "", true},
	{"NET RX/s", "net", true},
	{"NET TX/s", "", true},
	{"BLK R/s", "io", true},
	{"BLK W/s", "", true},
	{"PORTS", "", false},
}

var ctrSortKeys = map[rune]string{'C': "cpu", 'M': "mem", 'N': "name", 'I': "io", 'T': "net"}

type ctrView struct {
	a       *App
	table   *tview.Table
	detail  *Canvas
	root    *tview.Flex
	sortBy  string
	desc    bool
	showAll bool // include stopped containers
	rows    []sys.Container
}

func newCtrView(a *App) *ctrView {
	v := &ctrView{a: a, sortBy: "cpu", desc: true}
	t := tview.NewTable().SetFixed(1, 0).SetSelectable(true, false).SetSeparator(' ')
	t.SetBorder(true).SetBorderColor(cBorder).SetTitleColor(cTitle).SetBorderPadding(0, 0, 1, 1)
	t.SetSelectedStyle(tcell.StyleDefault.Background(cFg).Foreground(cBg).Attributes(tcell.AttrBold))
	t.SetInputCapture(v.keys)
	t.SetSelectedFunc(func(int, int) { v.describe() })
	t.SetSelectionChangedFunc(func(int, int) { v.updateDetailTitle() })
	v.table = t
	v.detail = newCanvas("[aqua::b]Container usage", v.drawDetail)
	v.root = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(t, 0, 3, true).
		AddItem(v.detail, 0, 2, false)
	return v
}

func (v *ctrView) name() string               { return "containers" }
func (v *ctrView) title() string              { return "Containers" }
func (v *ctrView) aliases() []string          { return []string{"container", "ctr", "docker", "podman", "co"} }
func (v *ctrView) primitive() tview.Primitive { return v.root }

func (v *ctrView) hints() []hint {
	return []hint{
		{"l", "Logs"}, {"s", "Shell"}, {"e", "Exec cmd"}, {"u", "Start"}, {"x", "Stop"},
		{"r", "Restart"}, {"z", "Pause/Resume"}, {"ctrl-k", "Kill"}, {"ctrl-d", "Remove"},
		{"i", "Inspect"}, {"enter", "Describe"}, {"p", "Processes"}, {"a", "All/Running"},
		{"C M N T I", "Sort"},
	}
}

// visible hides the tab while there are no containers at all. Stopped
// containers keep it visible so they can be started again.
func (v *ctrView) visible() bool {
	s := v.a.snap
	return s != nil && len(s.Containers.List) > 0
}

// ctrLevel: 0 normal, 1 approaching, 2 over. A container close to its own
// CPU or memory limit counts as over, because it is about to be throttled or
// OOM-killed.
func (a *App) ctrLevel(ct sys.Container) int {
	cpuThr := a.cfg.CPUThreshold
	if ct.CPULimit > 0 {
		cpuThr = math.Min(cpuThr, ct.CPULimit*100*0.9)
	}
	memThr := a.cfg.MemThreshold
	if ct.MemLimit > 0 {
		memThr = 90
	}
	switch {
	case ct.CPU >= cpuThr || ct.MemPct >= memThr:
		return 2
	case ct.CPU >= cpuThr*0.6 || ct.MemPct >= memThr*0.6:
		return 1
	}
	return 0
}

func (v *ctrView) selected() (sys.Container, bool) {
	r, _ := v.table.GetSelection()
	if r < 1 || r-1 >= len(v.rows) {
		return sys.Container{}, false
	}
	return v.rows[r-1], true
}

func limitStr(v float64) string {
	if v <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.2g cpu", v)
}

func memLimStr(v uint64) string {
	if v == 0 {
		return "-"
	}
	return hBytes(v)
}

func (v *ctrView) update() {
	s := v.a.snap
	if s == nil {
		v.table.SetTitle(" Containers [gray](collecting…) ")
		return
	}
	prev, hadSel := v.selected()
	rows := v.rows[:0]
	stopped := 0
	for _, ct := range s.Containers.List {
		if !ct.Live() {
			stopped++
			if !v.showAll {
				continue
			}
		}
		rows = append(rows, ct)
	}
	less := func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch v.sortBy {
		case "cpu":
			if a.CPU != b.CPU {
				return a.CPU < b.CPU
			}
		case "mem":
			if a.MemUsage != b.MemUsage {
				return a.MemUsage < b.MemUsage
			}
		case "net":
			if a.NetRxBps+a.NetTxBps != b.NetRxBps+b.NetTxBps {
				return a.NetRxBps+a.NetTxBps < b.NetRxBps+b.NetTxBps
			}
		case "io":
			if a.BlkRBps+a.BlkWBps != b.BlkRBps+b.BlkWBps {
				return a.BlkRBps+a.BlkWBps < b.BlkRBps+b.BlkWBps
			}
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if v.desc {
			return less(j, i)
		}
		return less(i, j)
	})
	v.rows = rows

	over := 0
	for _, ct := range rows {
		if v.a.ctrLevel(ct) == 2 {
			over++
		}
	}
	src := "none"
	if len(rows) > 0 {
		src = rows[0].Runtime
	}
	scope := src + " running"
	if v.showAll {
		scope = src + " all"
	}
	title := fmt.Sprintf(" [aqua::b]Containers[white]([fuchsia]%s[white])[[aqua]%d[white]]", scope, len(rows))
	if stopped > 0 && !v.showAll {
		title += fmt.Sprintf(" [gray]+%d stopped (a)", stopped)
	}
	if over > 0 {
		title += fmt.Sprintf(" [orangered::b]⚠ %d near limit / over threshold", over)
	}
	v.table.SetTitle(title + " ")

	t := v.table
	t.Clear()
	marked := false
	for c, col := range ctrCols {
		label := col.name
		if col.sort != "" && col.sort == v.sortBy && !marked {
			marked = true
			label += map[bool]string{true: "↓", false: "↑"}[v.desc]
		}
		cell := tview.NewTableCell(label).SetTextColor(tcell.ColorWhite).
			SetAttributes(tcell.AttrBold).SetSelectable(false).SetBackgroundColor(cBg)
		if col.right {
			cell.SetAlign(tview.AlignRight)
		}
		if col.name == "PORTS" {
			cell.SetExpansion(1)
		}
		t.SetCell(0, c, cell)
	}
	selRow := 1
	for i, ct := range rows {
		color := cFg
		switch v.a.ctrLevel(ct) {
		case 2:
			color = tcell.ColorOrangeRed
		case 1:
			color = tcell.ColorDarkOrange
		}
		switch ct.State {
		case "running":
		case "paused":
			color = tcell.ColorFuchsia
		default:
			color = cDim
		}
		rx, tx := hRate(ct.NetRxBps), hRate(ct.NetTxBps)
		if ct.HostNet {
			rx, tx = "host", "host"
		}
		vals := []string{
			ct.Name, truncate(ct.Image, 30), truncate(ct.Status, 22),
			fmt.Sprintf("%.1f", ct.CPU), limitStr(ct.CPULimit),
			hBytes(ct.MemUsage), memLimStr(ct.MemLimit), fmt.Sprintf("%.1f", ct.MemPct),
			fmt.Sprint(ct.PIDs), rx, tx, hRate(ct.BlkRBps), hRate(ct.BlkWBps),
			strings.Join(ct.Ports, " "),
		}
		for c, val := range vals {
			cell := tview.NewTableCell(tview.Escape(val)).SetTextColor(color).SetBackgroundColor(cBg)
			if ctrCols[c].right {
				cell.SetAlign(tview.AlignRight)
			}
			if ctrCols[c].name == "PORTS" {
				cell.SetExpansion(1)
			}
			t.SetCell(i+1, c, cell)
		}
		if hadSel && ct.ID == prev.ID {
			selRow = i + 1
		}
	}
	if len(rows) > 0 {
		t.Select(selRow, 0)
	}
	v.updateDetailTitle()
}

func (v *ctrView) updateDetailTitle() {
	ct, ok := v.selected()
	if !ok {
		v.detail.setTitle("[aqua::b]Container usage")
		return
	}
	up := ""
	if !ct.Started.IsZero() {
		up = " · up " + hDur(time.Since(ct.Started))
	}
	v.detail.setTitle(fmt.Sprintf("[aqua::b]%s [gray]%s · pid %d%s", tview.Escape(ct.Name), shortID(ct.ID), ct.PID, up))
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func (v *ctrView) drawDetail(s tcell.Screen, x, y, w, h int) {
	snap := v.a.snap
	if snap == nil {
		waiting(s, x, y, w)
		return
	}
	ci := snap.Containers
	if ci.Note != "" {
		h--
		put(s, x, y+h, w, "[gray]"+tview.Escape(ci.Note))
	}
	ct, ok := v.selected()
	if !ok {
		if len(ci.List) > 0 {
			put(s, x, y, w, fmt.Sprintf("[orange::b]No running containers.[-::-] [white]%d stopped — press [dodgerblue::b]a[white::-] to list them, then [dodgerblue::b]u[white::-] to start one.", len(ci.List)))
			return
		}
		put(s, x, y, w, "[orange::b]No containers detected.")
		put(s, x, y+2, w, "[white]Looked at: [aqua]"+tview.Escape(firstNonEmptyStr(ci.Source, "docker/podman sockets, cgroup tree")))
		put(s, x, y+3, w, "[gray]This tab hides itself while nothing is running and reappears when a container starts.")
		return
	}
	if !ct.Live() {
		put(s, x, y, w, fmt.Sprintf("[gray]%s is [white]%s[gray] (%s).", tview.Escape(ct.Name), ct.State, tview.Escape(ct.Status)))
		put(s, x, y+2, w, "[dodgerblue::b]u[white::-] start   [dodgerblue::b]l[white::-] logs   [dodgerblue::b]i[white::-] inspect   [dodgerblue::b]ctrl-d[white::-] remove")
		return
	}
	hist := v.a.hist.Ctr[ct.ID]
	if hist == nil {
		hist = &ctrHist{}
	}
	pw := (w - 3) / 4
	if pw < 10 {
		pw = w
	}
	panel := func(i int, label string, draw func(px, py, pw, ph int)) {
		px := x + i*(pw+1)
		if px+pw > x+w {
			return
		}
		put(s, px, y, pw, label)
		if h > 1 {
			draw(px, y+1, pw, h-1)
		}
	}
	// CPU
	cpuMax := math.Max(100, ct.CPULimit*100)
	cpuMax = math.Max(cpuMax, hist.CPU.max())
	cpuLbl := fmt.Sprintf("[white::b]CPU [%s]%.1f%%", level(ct.CPU, cpuMax*0.6, cpuMax*0.9), ct.CPU)
	if ct.CPULimit > 0 {
		cpuLbl += fmt.Sprintf(" [gray]/ %.2g cores", ct.CPULimit)
	}
	panel(0, cpuLbl, func(px, py, pw, ph int) {
		chart(s, px, py, pw, ph, hist.CPU.values(), cpuMax, tcell.ColorDodgerBlue, false)
	})
	// Memory
	memMax := float64(ct.MemLimit)
	if memMax == 0 {
		memMax = float64(snap.Mem.Total)
	}
	memLbl := fmt.Sprintf("[white::b]MEM [%s]%s", pctColor(ct.MemPct), hBytes(ct.MemUsage))
	if ct.MemLimit > 0 {
		memLbl += " [gray]/ " + hBytes(ct.MemLimit)
	} else {
		memLbl += fmt.Sprintf(" [gray](%.1f%% of RAM)", ct.MemPct)
	}
	panel(1, memLbl, func(px, py, pw, ph int) {
		chart(s, px, py, pw, ph, hist.Mem.values(), memMax, tcell.ColorMediumPurple, false)
	})
	// Network
	if ct.HostNet {
		panel(2, "[white::b]NET [gray]host network (shared with the board)", func(px, py, pw, ph int) {})
	} else {
		panel(2, fmt.Sprintf("[white::b]NET [lawngreen]↓%s [dodgerblue]↑%s", hRate(ct.NetRxBps), hRate(ct.NetTxBps)), func(px, py, pw, ph int) {
			mx := maxOf(hist.Rx.max(), hist.Tx.max())
			top := ph / 2
			chart(s, px, py, pw, top, hist.Rx.values(), mx, tcell.ColorLawnGreen, false)
			chart(s, px, py+top, pw, ph-top, hist.Tx.values(), mx, tcell.ColorDodgerBlue, true)
		})
	}
	// Block IO
	panel(3, fmt.Sprintf("[white::b]DISK [lawngreen]R %s [orange]W %s", hRate(ct.BlkRBps), hRate(ct.BlkWBps)), func(px, py, pw, ph int) {
		mx := maxOf(hist.Rd.max(), hist.Wr.max())
		top := ph / 2
		chart(s, px, py, pw, top, hist.Rd.values(), mx, tcell.ColorLawnGreen, false)
		chart(s, px, py+top, pw, ph-top, hist.Wr.values(), mx, tcell.ColorOrange, true)
	})
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func (v *ctrView) keys(ev *tcell.EventKey) *tcell.EventKey {
	switch ev.Key() {
	case tcell.KeyCtrlK:
		v.confirmAction("kill")
		return nil
	case tcell.KeyCtrlD:
		v.confirmAction("remove")
		return nil
	case tcell.KeyRune:
		r := ev.Rune()
		if key, ok := ctrSortKeys[r]; ok {
			if v.sortBy == key {
				v.desc = !v.desc
			} else {
				v.sortBy, v.desc = key, key != "name"
			}
			v.update()
			return nil
		}
		switch r {
		case 'l':
			v.logs()
		case 's':
			v.exec("")
		case 'e':
			if ct, ok := v.selected(); ok && v.needLive(ct, "exec") {
				v.a.openPrompt("exec", "")
				v.a.prompt.SetTitle(" command to run in " + tview.Escape(ct.Name) + " (Enter runs, Esc cancels) ")
				v.a.promptTarget = func(cmd string) { v.exec(cmd) }
			}
		case 'u':
			v.runAction("start")
		case 'x':
			v.confirmAction("stop")
		case 'r':
			v.confirmAction("restart")
		case 'z':
			if ct, ok := v.selected(); ok {
				if ct.State == "paused" {
					v.runAction("unpause")
				} else {
					v.runAction("pause")
				}
			}
		case 'i':
			v.inspect()
		case 'a':
			v.showAll = !v.showAll
			v.update()
			if v.showAll {
				v.a.flash("showing all containers, including stopped", false)
			} else {
				v.a.flash("showing running containers", false)
			}
		case 'd':
			v.describe()
		case 'p':
			ct, ok := v.selected()
			if !ok || !v.needLive(ct, "processes") {
				return nil
			}
			for i, vw := range v.a.views {
				if pv, ok := vw.(*procView); ok {
					pv.filter = ct.Name
					v.a.switchTo(i)
					v.a.flash("processes in container "+ct.Name+" (Esc clears the filter)", false)
				}
			}
		default:
			return ev
		}
		return nil
	}
	return ev
}

// needLive reports whether ct has processes, flashing why not otherwise.
func (v *ctrView) needLive(ct sys.Container, what string) bool {
	if ct.State == "running" || (ct.State == "paused" && what == "processes") {
		return true
	}
	v.a.flash(fmt.Sprintf("%s: %s is %s — press u to start it", what, ct.Name, ct.State), true)
	return false
}

var actionHelp = map[string]string{
	"stop":    "Stop sends SIGTERM, waits up to 10s, then SIGKILL.",
	"restart": "Restart stops the container (up to 10s), then starts it again.",
	"kill":    "Kill sends SIGKILL immediately; the app gets no chance to clean up.",
	"remove":  "Remove deletes the container (forced if running). Named volumes are kept.",
}

// confirmAction asks before a disruptive action.
func (v *ctrView) confirmAction(act string) {
	ct, ok := v.selected()
	if !ok {
		return
	}
	if act != "remove" && !ct.Live() {
		v.a.flash(fmt.Sprintf("%s: %s is already %s", act, ct.Name, ct.State), true)
		return
	}
	how := actionHelp[act]
	if v.a.snap != nil && !v.a.snap.Containers.API {
		how = fmt.Sprintf("No engine API: %s sends a signal to the container's init process %d.", act, ct.PID)
	}
	label := strings.ToUpper(act[:1]) + act[1:]
	text := fmt.Sprintf("%s container %s (%s)?\nimage %s · %s\n\ncpu %.1f%%   mem %s   pids %d\n\n%s",
		label, tview.Escape(ct.Name), shortID(ct.ID), tview.Escape(ct.Image), tview.Escape(ct.Status),
		ct.CPU, hBytes(ct.MemUsage), ct.PIDs, how)
	v.a.confirm(text, []string{label, "Cancel"}, func(choice string) {
		if choice == label {
			v.runAction(act)
		}
	})
}

// runAction performs a lifecycle action in the background.
func (v *ctrView) runAction(act string) {
	ct, ok := v.selected()
	if !ok {
		return
	}
	switch {
	case act == "start" && ct.Live():
		v.a.flash(ct.Name+" is already "+ct.State, true)
		return
	case act == "pause" && ct.State != "running":
		v.a.flash("pause: "+ct.Name+" is "+ct.State, true)
		return
	}
	v.a.flash(fmt.Sprintf("%s %s…", act, ct.Name), false)
	go func() {
		err := v.a.coll.ContainerAction(ct, act)
		v.a.app.QueueUpdateDraw(func() {
			if err != nil {
				v.a.flash(fmt.Sprintf("%s %s: %s", act, ct.Name, permHint(err)), true)
				return
			}
			v.a.flash(fmt.Sprintf("%s %s: done", act, ct.Name), false)
			v.a.triggerRefresh()
		})
	}()
}

// exec suspends the dashboard and attaches the terminal to a shell (or a
// one-off command) inside the container.
func (v *ctrView) exec(command string) {
	ct, ok := v.selected()
	if !ok || !v.needLive(ct, "exec") {
		return
	}
	cmd, err := v.a.coll.ExecCommand(ct, command)
	if err != nil {
		v.a.flash(err.Error(), true)
		return
	}
	v.a.app.Suspend(func() {
		fmt.Print("\033[2J\033[H")
		what := "shell"
		if command != "" {
			what = command
		}
		fmt.Printf("\033[1;33marmpanel ▸ %s ▸ %s\033[0m  (exit to return)\n\n", ct.Name, what)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		err := cmd.Run()
		if command != "" || err != nil {
			if err != nil {
				fmt.Printf("\n\033[31m%v\033[0m", err)
			}
			fmt.Print("\n\033[1;33m[press Enter to return to armpanel]\033[0m")
			bufio.NewReader(os.Stdin).ReadString('\n')
		}
	})
	v.a.triggerRefresh()
}

func (v *ctrView) inspect() {
	ct, ok := v.selected()
	if !ok {
		return
	}
	raw, err := v.a.coll.InspectRaw(ct.ID)
	if err != nil {
		v.a.flash("inspect: "+err.Error(), true)
		return
	}
	text := jsonKey.ReplaceAllString(tview.Escape(raw), `$1[aqua]"$2"[white]:`)
	v.a.showText("inspect", "inspect: "+tview.Escape(ct.Name)+" [gray](esc to close, arrows/PgDn to scroll)", "[white]"+text, 130, 44)
}

var jsonKey = regexp.MustCompile(`(?m)^(\s*)"([^"\n]+)":`)

func (v *ctrView) logs() {
	ct, ok := v.selected()
	if !ok {
		return
	}
	if v.a.snap != nil && !v.a.snap.Containers.API {
		v.a.flash("logs "+sys.ErrNoEngine.Error(), true)
		return
	}
	v.a.showLogs(ct)
}

func (v *ctrView) describe() {
	ct, ok := v.selected()
	if !ok {
		return
	}
	var b strings.Builder
	row := func(k, val string) {
		if val != "" {
			fmt.Fprintf(&b, "[orange::b]%-12s[-::-] [white]%s\n", k, tview.Escape(val))
		}
	}
	row("Name", ct.Name)
	row("ID", ct.ID)
	row("Image", ct.Image)
	row("Runtime", ct.Runtime)
	row("Status", ct.Status)
	if !ct.Started.IsZero() {
		row("Started", ct.Started.Local().Format("2006-01-02 15:04:05")+" ("+hDur(time.Since(ct.Started))+" ago)")
	}
	row("Init PID", fmt.Sprint(ct.PID))
	row("Command", ct.Cmd)
	row("Restart", ct.Restart)
	row("CPU", fmt.Sprintf("%.1f%% of one core, limit %s", ct.CPU, limitStr(ct.CPULimit)))
	row("Memory", fmt.Sprintf("%s, limit %s (%.1f%%)", hBytes(ct.MemUsage), memLimStr(ct.MemLimit), ct.MemPct))
	row("PIDs", fmt.Sprint(ct.PIDs))
	if ct.HostNet {
		row("Network", "host network")
	} else {
		row("Network", fmt.Sprintf("rx %s (%s total)  tx %s (%s total)", hRate(ct.NetRxBps), hBytes(ct.NetRxTotal), hRate(ct.NetTxBps), hBytes(ct.NetTxTotal)))
	}
	row("Disk IO", fmt.Sprintf("read %s (%s total)  write %s (%s total)", hRate(ct.BlkRBps), hBytes(ct.BlkRead), hRate(ct.BlkWBps), hBytes(ct.BlkWrite)))
	row("IPs", strings.Join(ct.IPs, ", "))
	row("Ports", strings.Join(ct.Ports, ", "))
	for i, m := range ct.Mounts {
		k := ""
		if i == 0 {
			k = "Mounts"
		}
		fmt.Fprintf(&b, "[orange::b]%-12s[-::-] [white]%s\n", k, tview.Escape(m))
	}
	row("Cgroup", ct.Cgroup)

	var procs []sys.Proc
	if s := v.a.snap; s != nil {
		for _, p := range s.Procs {
			if p.Container == ct.Name {
				procs = append(procs, p)
			}
		}
	}
	sort.Slice(procs, func(i, j int) bool { return procs[i].CPU > procs[j].CPU })
	fmt.Fprintf(&b, "\n[orange::b]Processes (%d)[-::-]  [gray]press p on the table to manage them in the Processes tab\n", len(procs))
	fmt.Fprintf(&b, "[white::b]%7s %-10s %6s %6s %8s  %s[-::-]\n", "PID", "USER", "CPU%", "MEM%", "RSS", "COMMAND")
	for i, p := range procs {
		if i >= 15 {
			fmt.Fprintf(&b, "[gray]… %d more\n", len(procs)-i)
			break
		}
		fmt.Fprintf(&b, "[aqua]%7d %-10s %6.1f %6.1f %8s  %s\n", p.PID, tview.Escape(fit(p.User, 10)), p.CPU, p.MemPct, hBytes(p.RSS), tview.Escape(truncate(p.Cmd, 60)))
	}
	b.WriteString("\n[gray]esc to close · ctrl-k on the table to stop/restart/kill")
	v.a.showText("describe", "container: "+tview.Escape(ct.Name), b.String(), 110, 36)
}

// pulseContainers is the compact containers panel on the Pulse view.
func (a *App) pulseContainers(s tcell.Screen, x, y, w, h int) {
	snap := a.snap
	if snap == nil {
		waiting(s, x, y, w)
		return
	}
	list := snap.Containers.Running()
	sort.Slice(list, func(i, j int) bool {
		li, lj := a.ctrLevel(list[i]), a.ctrLevel(list[j])
		if li != lj {
			return li > lj
		}
		return list[i].CPU > list[j].CPU
	})
	nameW := w - 6 - 8 - 10 - 10 - 4
	if nameW > 20 {
		nameW = 20
	}
	if nameW < 8 {
		nameW = 8
	}
	put(s, x, y, w, fmt.Sprintf("[white::b]%-*s %6s %8s %10s %10s", nameW, "NAME", "CPU%", "MEM", "NET↓", "NET↑"))
	for i, ct := range list {
		if i+1 >= h {
			break
		}
		col := tVal
		switch a.ctrLevel(ct) {
		case 2:
			col = tCrit
		case 1:
			col = tWarn
		}
		rx, tx := hRate(ct.NetRxBps), hRate(ct.NetTxBps)
		if ct.HostNet {
			rx, tx = "host", "host"
		}
		put(s, x, y+1+i, w, fmt.Sprintf("[%s]%s %6.1f %8s %10s %10s", col, tview.Escape(fit(ct.Name, nameW)), ct.CPU, hBytes(ct.MemUsage), rx, tx))
	}
}
