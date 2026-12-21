package ui

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"armpanel/internal/sys"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type procCol struct {
	name  string
	sort  string // sort key bound to this column, "" if none
	right bool
}

var procCols = []procCol{
	{"PID", "pid", true},
	{"USER", "user", false},
	{"S", "", false},
	{"NI", "", true},
	{"THR", "thr", true},
	{"CPU%", "cpu", true},
	{"MEM%", "mem", true},
	{"RSS", "mem", true},
	{"READ/s", "io", true},
	{"WRITE/s", "io", true},
	{"CORE", "", true},
	{"AGE", "age", true},
	{"NAME", "name", false},
	{"COMMAND", "", false},
}

var sortKeys = map[rune]string{
	'C': "cpu", 'M': "mem", 'P': "pid", 'N': "name", 'U': "user", 'T': "thr", 'A': "age", 'I': "io",
}

type procView struct {
	a             *App
	table         *tview.Table
	sortBy        string
	desc          bool
	filter        string
	showKernel    bool
	onlyOffenders bool
	rows          []sys.Proc
}

func newProcView(a *App) *procView {
	v := &procView{a: a, sortBy: "cpu", desc: true, showKernel: a.cfg.ShowKernel}
	t := tview.NewTable().SetFixed(1, 0).SetSelectable(true, false).SetSeparator(' ')
	t.SetBorder(true).SetBorderColor(cBorder).SetTitleColor(cTitle).SetBorderPadding(0, 0, 1, 1)
	t.SetSelectedStyle(tcell.StyleDefault.Background(cFg).Foreground(cBg).Attributes(tcell.AttrBold))
	t.SetInputCapture(v.keys)
	t.SetSelectedFunc(func(row, _ int) { v.describe() })
	v.table = t
	return v
}

func (v *procView) name() string               { return "processes" }
func (v *procView) title() string              { return "Processes" }
func (v *procView) aliases() []string          { return []string{"proc", "procs", "ps", "p", "top"} }
func (v *procView) primitive() tview.Primitive { return v.table }

func (v *procView) hints() []hint {
	return []hint{
		{"ctrl-k", "Kill"}, {"enter", "Describe"}, {"/", "Filter"}, {"o", "Offenders"},
		{"t", "Kernel thr"}, {"+/-", "Renice"}, {"shift-c", "Sort CPU"}, {"shift-m", "Sort MEM"},
		{"shift-p", "Sort PID"}, {"shift-n", "Sort Name"}, {"shift-i", "Sort IO"},
	}
}

func (v *procView) setFilter(f string) {
	v.filter = f
	v.update()
}

// procLevel: 0 normal, 1 approaching threshold, 2 over threshold.
func (a *App) procLevel(p sys.Proc) int {
	c := a.cfg
	switch {
	case p.CPU >= c.CPUThreshold || p.MemPct >= c.MemThreshold:
		return 2
	case p.CPU >= c.CPUThreshold*0.6 || p.MemPct >= c.MemThreshold*0.6:
		return 1
	}
	return 0
}

func (v *procView) selected() (sys.Proc, bool) {
	r, _ := v.table.GetSelection()
	if r < 1 || r-1 >= len(v.rows) {
		return sys.Proc{}, false
	}
	return v.rows[r-1], true
}

func ioSum(p sys.Proc) float64 {
	if p.ReadBps < 0 {
		return -1
	}
	return p.ReadBps + p.WriteBps
}

func (v *procView) update() {
	s := v.a.snap
	if s == nil {
		v.table.SetTitle(" Processes [gray](collecting…) ")
		return
	}
	prevSel, hadSel := v.selected()

	f := strings.ToLower(v.filter)
	rows := v.rows[:0]
	offenders := 0
	for _, p := range s.Procs {
		lvl := v.a.procLevel(p)
		if lvl == 2 {
			offenders++
		}
		if p.Kernel && !v.showKernel && lvl < 2 {
			continue
		}
		if v.onlyOffenders && lvl < 2 {
			continue
		}
		if f != "" && !strings.Contains(strings.ToLower(p.Name), f) &&
			!strings.Contains(strings.ToLower(p.Cmd), f) &&
			!strings.Contains(strings.ToLower(p.User), f) &&
			!strings.Contains(strings.ToLower(p.Container), f) &&
			strconv.Itoa(p.PID) != f {
			continue
		}
		rows = append(rows, p)
	}
	less := func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch v.sortBy {
		case "cpu":
			if a.CPU != b.CPU {
				return a.CPU < b.CPU
			}
		case "mem":
			if a.RSS != b.RSS {
				return a.RSS < b.RSS
			}
		case "name":
			if a.Name != b.Name {
				return strings.ToLower(a.Name) < strings.ToLower(b.Name)
			}
		case "user":
			if a.User != b.User {
				return a.User < b.User
			}
		case "thr":
			if a.Threads != b.Threads {
				return a.Threads < b.Threads
			}
		case "age":
			if !a.Start.Equal(b.Start) {
				return a.Start.After(b.Start)
			}
		case "io":
			if ioSum(a) != ioSum(b) {
				return ioSum(a) < ioSum(b)
			}
		}
		return a.PID < b.PID
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if v.desc {
			return less(j, i)
		}
		return less(i, j)
	})
	v.rows = rows

	scope := "all"
	if v.onlyOffenders {
		scope = "offenders"
	} else if !v.showKernel {
		scope = "user"
	}
	title := fmt.Sprintf(" [aqua::b]Processes[white](%s[white])[[aqua]%d[white]]", "[fuchsia]"+scope, len(rows))
	if v.filter != "" {
		title += fmt.Sprintf(" [white]</[fuchsia]%s[white]>", tview.Escape(v.filter))
	}
	if offenders > 0 {
		title += fmt.Sprintf(" [orangered::b]⚠ %d over threshold", offenders)
	}
	v.table.SetTitle(title + " ")

	t := v.table
	t.Clear()
	// The CONTAINER column only appears while containers are running.
	showCtr := len(s.Containers.Running()) > 0
	cols := procCols
	if showCtr {
		cols = withCtrCol(procCols)
	}
	for c, col := range cols {
		label := col.name
		if col.sort != "" && col.sort == v.sortBy && (col.name != "RSS" && col.name != "WRITE/s") {
			if v.desc {
				label += "↓"
			} else {
				label += "↑"
			}
		}
		cell := tview.NewTableCell(label).SetTextColor(tcell.ColorWhite).
			SetAttributes(tcell.AttrBold).SetSelectable(false).SetBackgroundColor(cBg)
		if col.right {
			cell.SetAlign(tview.AlignRight)
		}
		if col.name == "COMMAND" {
			cell.SetExpansion(1)
		}
		t.SetCell(0, c, cell)
	}

	now := time.Now()
	selRow := 1
	for i, p := range rows {
		color := cFg
		switch v.a.procLevel(p) {
		case 2:
			color = tcell.ColorOrangeRed
		case 1:
			color = tcell.ColorDarkOrange
		default:
			if p.State == "Z" || p.Kernel {
				color = cDim
			}
		}
		io := func(x float64) string {
			if x < 0 {
				return "n/a"
			}
			if x == 0 {
				return "0"
			}
			return hRate(x)
		}
		cmd := p.Cmd
		if len(cmd) > 160 {
			cmd = cmd[:160] + "…"
		}
		vals := []string{
			strconv.Itoa(p.PID),
			p.User,
			p.State,
			strconv.Itoa(p.Nice),
			strconv.Itoa(p.Threads),
			fmt.Sprintf("%.1f", p.CPU),
			fmt.Sprintf("%.1f", p.MemPct),
			hBytes(p.RSS),
			io(p.ReadBps),
			io(p.WriteBps),
			strconv.Itoa(p.LastCPU),
			hDur(now.Sub(p.Start)),
			p.Name,
			cmd,
		}
		if showCtr {
			vals = append(vals[:12], append([]string{p.Container}, vals[12:]...)...)
		}
		for c, val := range vals {
			cell := tview.NewTableCell(tview.Escape(val)).SetTextColor(color).SetBackgroundColor(cBg)
			if cols[c].right {
				cell.SetAlign(tview.AlignRight)
			}
			if cols[c].name == "COMMAND" {
				cell.SetExpansion(1)
			}
			t.SetCell(i+1, c, cell)
		}
		if hadSel && p.PID == prevSel.PID {
			selRow = i + 1
		}
	}
	if len(rows) > 0 {
		r, _ := t.GetSelection()
		if !hadSel && r > 0 && r <= len(rows) {
			selRow = r
		}
		t.Select(selRow, 0)
	}
}

func (v *procView) keys(ev *tcell.EventKey) *tcell.EventKey {
	switch ev.Key() {
	case tcell.KeyCtrlK:
		v.kill()
		return nil
	case tcell.KeyEscape:
		if v.filter != "" {
			v.setFilter("")
			v.a.renderCrumbs()
			return nil
		}
	case tcell.KeyRune:
		r := ev.Rune()
		if key, ok := sortKeys[r]; ok {
			if v.sortBy == key {
				v.desc = !v.desc
			} else {
				v.sortBy, v.desc = key, key != "name" && key != "user" && key != "pid"
			}
			v.update()
			return nil
		}
		switch r {
		case '/':
			v.a.openPrompt("filter", v.filter)
			return nil
		case 'o':
			v.onlyOffenders = !v.onlyOffenders
			v.update()
			return nil
		case 't':
			v.showKernel = !v.showKernel
			v.update()
			return nil
		case 'd':
			v.describe()
			return nil
		case '+':
			v.renice(+1)
			return nil
		case '-':
			v.renice(-1)
			return nil
		}
	}
	return ev
}

func (v *procView) guard(p sys.Proc) bool {
	switch {
	case p.PID == 1:
		v.a.flash("refusing to signal PID 1 (init)", true)
		return false
	case p.Kernel:
		v.a.flash("refusing to signal a kernel thread", true)
		return false
	case p.PID == os.Getpid():
		v.a.flash("that is armpanel itself — press q to quit", true)
		return false
	}
	return true
}

func permHint(err error) string {
	if err == syscall.EPERM {
		return err.Error() + " — run armpanel with sudo to manage other users' processes"
	}
	return err.Error()
}

func (v *procView) kill() {
	p, ok := v.selected()
	if !ok || !v.guard(p) {
		return
	}
	text := fmt.Sprintf("Kill process %d (%s)?\n\nuser %s   cpu %.1f%%   mem %.1f%% (%s)\n\n%s",
		p.PID, tview.Escape(p.Name), tview.Escape(p.User), p.CPU, p.MemPct, hBytes(p.RSS), tview.Escape(truncate(p.Cmd, 70)))
	v.a.confirm(text, []string{"SIGTERM", "SIGKILL", "Cancel"}, func(label string) {
		var sig syscall.Signal
		switch label {
		case "SIGTERM":
			sig = syscall.SIGTERM
		case "SIGKILL":
			sig = syscall.SIGKILL
		default:
			return
		}
		if err := sys.Signal(p.PID, sig); err != nil {
			v.a.flash(fmt.Sprintf("kill %d: %s", p.PID, permHint(err)), true)
			return
		}
		v.a.flash(fmt.Sprintf("sent %s to %d (%s)", label, p.PID, p.Name), false)
		v.a.triggerRefresh()
	})
}

func (v *procView) renice(delta int) {
	p, ok := v.selected()
	if !ok || !v.guard(p) {
		return
	}
	n := p.Nice + delta
	if n < -20 {
		n = -20
	}
	if n > 19 {
		n = 19
	}
	if err := sys.Renice(p.PID, n); err != nil {
		v.a.flash(fmt.Sprintf("renice %d: %s", p.PID, permHint(err)), true)
		return
	}
	v.a.flash(fmt.Sprintf("%d (%s) nice %d → %d", p.PID, p.Name, p.Nice, n), false)
	v.a.triggerRefresh()
}

func (v *procView) describe() {
	p, ok := v.selected()
	if !ok {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[orange::b]%-14s[-::-] [white]%d   [orange::b]PPID[-::-] [white]%d   [orange::b]USER[-::-] [white]%s\n",
		"PID", p.PID, p.PPID, tview.Escape(p.User))
	fmt.Fprintf(&b, "[orange::b]%-14s[-::-] [%s]%.1f%%[white] of one core   [orange::b]MEM[-::-] [%s]%.1f%%[white] (%s RSS, %s virt)\n",
		"CPU", level(p.CPU, v.a.cfg.CPUThreshold*0.6, v.a.cfg.CPUThreshold), p.CPU,
		level(p.MemPct, v.a.cfg.MemThreshold*0.6, v.a.cfg.MemThreshold), p.MemPct, hBytes(p.RSS), hBytes(p.VSZ))
	fmt.Fprintf(&b, "[orange::b]%-14s[-::-] [white]%s (%s ago)\n\n", "Started", p.Start.Format("2006-01-02 15:04:05"), hDur(time.Since(p.Start)))
	for _, kv := range sys.ProcDetail(p.PID) {
		fmt.Fprintf(&b, "[orange::b]%-14s[-::-] [white]%s\n", kv.Key, tview.Escape(kv.Value))
	}
	b.WriteString("\n[gray]esc to close · ctrl-k on the table to kill")
	v.a.showText("describe", fmt.Sprintf("describe: %s (%d)", tview.Escape(p.Name), p.PID), b.String(), 100, 30)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// withCtrCol returns the process columns with CONTAINER inserted before NAME.
func withCtrCol(cols []procCol) []procCol {
	out := make([]procCol, 0, len(cols)+1)
	for _, c := range cols {
		if c.name == "NAME" {
			out = append(out, procCol{"CONTAINER", "", false})
		}
		out = append(out, c)
	}
	return out
}
