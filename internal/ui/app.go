// Package ui renders a K9s-style terminal dashboard.
package ui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"armpanel/internal/sys"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Config holds user-tunable behaviour.
type Config struct {
	Interval     time.Duration
	CPUThreshold float64 // per-process %, of one core
	MemThreshold float64 // per-process % of RAM
	TempWarn     float64
	TempCrit     float64
	ShowKernel   bool
	Version      string
}

type hint struct{ key, desc string }

// hideable views are left out of the tab strip while visible() is false.
type hideable interface{ visible() bool }

func (a *App) isVisible(i int) bool {
	h, ok := a.views[i].(hideable)
	return !ok || h.visible()
}

type view interface {
	name() string
	title() string
	aliases() []string
	primitive() tview.Primitive
	update()
	hints() []hint
}

// App is the dashboard.
type App struct {
	cfg  Config
	coll *sys.Collector
	app  *tview.Application

	snap *sys.Snapshot
	hist *History

	layers  *tview.Pages // "main" + overlays (dialogs, help)
	main    *tview.Flex
	body    *tview.Pages // one page per view
	header  *Canvas
	tabs    *tview.TextView
	crumbs  *tview.TextView
	flashTV *tview.TextView
	prompt  *tview.InputField

	views      []view
	cur        int
	promptMode string // "", "cmd", "filter", "exec"
	// promptTarget receives the text of an "exec" prompt.
	promptTarget func(string)
	paused       bool
	flashSeq     int
	mu           sync.Mutex
	refreshNow   chan struct{}
}

// New creates the dashboard.
func New(c *sys.Collector, cfg Config) *App {
	return &App{cfg: cfg, coll: c, hist: newHistory(), refreshNow: make(chan struct{}, 1)}
}

// Run starts the UI and blocks until the user quits.
func (a *App) Run(initial string) error {
	applyTheme()
	a.app = tview.NewApplication().EnableMouse(true)

	a.views = []view{
		newPulseView(a),
		newProcView(a),
		newCPUView(a),
		newGPUView(a),
		newMemView(a),
		newDiskView(a),
		newNetView(a),
		newThermalView(a),
		newCtrView(a),
	}

	a.header = newCanvas("", a.drawHeader)
	a.header.SetBorder(false)

	a.tabs = tview.NewTextView().SetDynamicColors(true).SetRegions(true).SetWrap(false)
	a.tabs.SetHighlightedFunc(func(added, _, _ []string) {
		if len(added) > 0 {
			if i, err := strconv.Atoi(added[0]); err == nil && i != a.cur {
				a.switchTo(i)
			}
		}
	})

	a.prompt = tview.NewInputField().
		SetFieldBackgroundColor(cBg).SetFieldTextColor(tcell.ColorWhite).
		SetLabelColor(tcell.ColorOrange)
	a.prompt.SetBorder(true).SetBorderColor(tcell.ColorOrange)
	a.prompt.SetAutocompleteFunc(a.autocomplete)
	a.prompt.SetAutocompletedFunc(a.autocompleted)
	a.prompt.SetAutocompleteStyles(cBg, tcell.StyleDefault.Foreground(cFg).Background(cBg),
		tcell.StyleDefault.Foreground(cBg).Background(cFg))
	a.prompt.SetChangedFunc(a.promptChanged)
	a.prompt.SetDoneFunc(a.promptDone)

	a.body = tview.NewPages()
	for i, v := range a.views {
		a.body.AddPage(strconv.Itoa(i), v.primitive(), true, i == 0)
	}

	a.crumbs = tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	a.flashTV = tview.NewTextView().SetDynamicColors(true).SetTextAlign(tview.AlignRight).SetWrap(false)
	footer := tview.NewFlex().AddItem(a.crumbs, 0, 1, false).AddItem(a.flashTV, 0, 1, false)

	a.main = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.header, 7, 0, false).
		AddItem(a.tabs, 1, 0, false).
		AddItem(a.prompt, 0, 0, false).
		AddItem(a.body, 0, 1, true).
		AddItem(footer, 1, 0, false)

	a.layers = tview.NewPages().AddPage("main", a.main, true, true)
	a.app.SetRoot(a.layers, true)
	a.app.SetInputCapture(a.globalKeys)

	start := 0
	for i, v := range a.views {
		if v.name() == initial || contains(v.aliases(), initial) {
			start = i
		}
	}
	a.switchTo(start)

	go a.loop()
	return a.app.Run()
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (a *App) loop() {
	a.coll.Collect() // prime counters so the first frame has real rates
	time.Sleep(500 * time.Millisecond)
	t := time.NewTicker(a.cfg.Interval)
	defer t.Stop()
	for {
		s := a.coll.Collect()
		a.app.QueueUpdateDraw(func() {
			if a.paused && a.snap != nil {
				return
			}
			a.snap = s
			a.hist.add(s)
			a.views[a.cur].update()
			a.renderTabs()
		})
		select {
		case <-t.C:
		case <-a.refreshNow:
		}
	}
}

func (a *App) triggerRefresh() {
	select {
	case a.refreshNow <- struct{}{}:
	default:
	}
}

func (a *App) switchTo(i int) {
	if i < 0 || i >= len(a.views) {
		return
	}
	if a.snap != nil && !a.isVisible(i) && i != a.cur {
		a.flash("no "+strings.ToLower(a.views[i].title())+" running", true)
		return
	}
	a.cur = i
	a.body.SwitchToPage(strconv.Itoa(i))
	a.views[i].update()
	a.renderTabs()
	a.renderCrumbs()
	if a.promptMode == "" {
		a.app.SetFocus(a.views[i].primitive())
	}
}

// cycle moves to the next visible view in direction dir.
func (a *App) cycle(dir int) {
	n := len(a.views)
	for i, j := 1, a.cur; i <= n; i++ {
		j = (a.cur + dir*i + n) % n
		if a.isVisible(j) {
			a.switchTo(j)
			return
		}
	}
}

func (a *App) renderTabs() {
	var b strings.Builder
	for i, v := range a.views {
		if i != a.cur && !a.isVisible(i) {
			continue
		}
		if i == a.cur {
			fmt.Fprintf(&b, `["%d"][black:aqua:b] %d %s [-:-:-][""] `, i, i, v.title())
		} else {
			fmt.Fprintf(&b, `["%d"][dodgerblue::b] %d[-::-] [white]%s [""] `, i, i, v.title())
		}
	}
	a.tabs.SetText(b.String())
}

func (a *App) renderCrumbs() {
	var b strings.Builder
	fmt.Fprintf(&b, "[black:orange:b] <%s> [-:-:-] ", a.views[a.cur].name())
	if pv, ok := a.views[a.cur].(*procView); ok && pv.filter != "" {
		fmt.Fprintf(&b, "[black:aqua:b] /%s [-:-:-] ", tview.Escape(pv.filter))
	}
	if a.paused {
		b.WriteString("[black:orangered:b] PAUSED [-:-:-] ")
	}
	a.crumbs.SetText(b.String())
}

// flash shows a transient message in the footer.
func (a *App) flash(msg string, isErr bool) {
	color := tOK
	if isErr {
		color = tCrit
	}
	a.flashSeq++
	seq := a.flashSeq
	a.flashTV.SetText("[" + color + "::b]" + tview.Escape(msg) + " ")
	time.AfterFunc(5*time.Second, func() {
		a.app.QueueUpdateDraw(func() {
			if a.flashSeq == seq {
				a.flashTV.SetText("")
			}
		})
	})
}

// overlayActive reports whether a dialog or prompt owns the keyboard.
func (a *App) overlayActive() bool {
	if name, _ := a.layers.GetFrontPage(); name != "main" {
		return true
	}
	return a.promptMode != ""
}

func (a *App) globalKeys(ev *tcell.EventKey) *tcell.EventKey {
	if ev.Key() == tcell.KeyCtrlC {
		a.app.Stop()
		return nil
	}
	if a.overlayActive() {
		return ev
	}
	switch ev.Key() {
	case tcell.KeyTab:
		a.cycle(1)
		return nil
	case tcell.KeyBacktab:
		a.cycle(-1)
		return nil
	case tcell.KeyCtrlR:
		a.triggerRefresh()
		a.flash("refreshing…", false)
		return nil
	case tcell.KeyRune:
		r := ev.Rune()
		switch {
		case r >= '0' && r <= '9':
			a.switchTo(int(r - '0'))
			return nil
		case r == ':':
			a.openPrompt("cmd", "")
			return nil
		case r == '?':
			a.showHelp()
			return nil
		case r == 'q':
			a.app.Stop()
			return nil
		case r == ' ':
			a.paused = !a.paused
			a.renderCrumbs()
			if !a.paused {
				a.triggerRefresh()
			}
			return nil
		}
	}
	return ev
}

// ---- prompt -------------------------------------------------------------

func (a *App) openPrompt(mode, initial string) {
	a.promptMode = mode
	if mode == "cmd" {
		a.prompt.SetLabel("[orange::b]⚡> [-::-]")
		a.prompt.SetTitle(" command: view name, q to quit ")
	} else if mode == "exec" {
		a.prompt.SetLabel("[orange::b]exec> [-::-]")
	} else {
		a.prompt.SetLabel("[aqua::b]/[-::-]")
		a.prompt.SetTitle(" filter processes (name, cmd, user, pid) ")
	}
	a.prompt.SetTitleColor(cDim)
	a.prompt.SetText(initial)
	a.main.ResizeItem(a.prompt, 3, 0)
	a.app.SetFocus(a.prompt)
}

func (a *App) closePrompt() {
	a.promptMode = ""
	a.main.ResizeItem(a.prompt, 0, 0)
	a.app.SetFocus(a.views[a.cur].primitive())
	a.renderCrumbs()
}

func (a *App) commands() []string {
	var out []string
	for _, v := range a.views {
		out = append(out, v.name())
		out = append(out, v.aliases()...)
	}
	out = append(out, "quit", "q", "pause", "help")
	sort.Strings(out)
	return out
}

func (a *App) autocomplete(text string) []string {
	if a.promptMode != "cmd" || text == "" {
		return nil
	}
	text = strings.ToLower(text)
	var out []string
	for _, c := range a.commands() {
		if c == text {
			return nil // exact command: let Enter run it instead of picking a suggestion
		}
		if strings.HasPrefix(c, text) {
			out = append(out, c)
		}
	}
	return out
}

// autocompleted runs the command when a suggestion is chosen with Enter or a
// click; Tab or arrow keys only fill it in.
func (a *App) autocompleted(text string, _ int, source int) bool {
	a.prompt.SetText(text)
	if source == tview.AutocompletedEnter || source == tview.AutocompletedClick {
		a.promptDone(tcell.KeyEnter)
	}
	return source != tview.AutocompletedNavigate
}

func (a *App) promptChanged(text string) {
	if a.promptMode == "filter" {
		if pv, ok := a.views[a.cur].(*procView); ok {
			pv.setFilter(text)
			a.renderCrumbs()
		}
	}
}

func (a *App) promptDone(key tcell.Key) {
	text := strings.TrimSpace(a.prompt.GetText())
	mode := a.promptMode
	if key == tcell.KeyEscape {
		if mode == "filter" {
			if pv, ok := a.views[a.cur].(*procView); ok {
				pv.setFilter("")
			}
		}
		a.closePrompt()
		return
	}
	if key != tcell.KeyEnter {
		return
	}
	a.closePrompt()
	if mode == "exec" {
		if fn := a.promptTarget; fn != nil && text != "" {
			a.promptTarget = nil
			fn(text)
		}
		return
	}
	if mode != "cmd" || text == "" {
		return
	}
	cmd := strings.ToLower(strings.TrimPrefix(text, ":"))
	switch cmd {
	case "q", "q!", "quit", "exit":
		a.app.Stop()
		return
	case "pause":
		a.paused = !a.paused
		a.renderCrumbs()
		return
	case "help", "?":
		a.showHelp()
		return
	}
	for i, v := range a.views {
		if v.name() == cmd || contains(v.aliases(), cmd) {
			a.switchTo(i)
			return
		}
	}
	a.flash("unknown command: "+cmd, true)
}

// ---- overlays -----------------------------------------------------------

// center shows p at most w×h, centered, shrinking to fit small terminals.
func center(p tview.Primitive, w, h int) tview.Primitive {
	return &centered{Box: tview.NewBox(), p: p, w: w, h: h}
}

type centered struct {
	*tview.Box
	p    tview.Primitive
	w, h int
}

func (c *centered) Draw(s tcell.Screen) {
	x, y, w, h := c.GetRect()
	cw, ch := min(c.w, w-2), min(c.h, h-2)
	c.p.SetRect(x+(w-cw)/2, y+(h-ch)/2, cw, ch)
	c.p.Draw(s)
}

func (c *centered) Focus(delegate func(p tview.Primitive)) { delegate(c.p) }
func (c *centered) HasFocus() bool                         { return c.p.HasFocus() }
func (c *centered) InputHandler() func(*tcell.EventKey, func(tview.Primitive)) {
	return c.p.InputHandler()
}
func (c *centered) MouseHandler() func(tview.MouseAction, *tcell.EventMouse, func(tview.Primitive)) (bool, tview.Primitive) {
	return c.p.MouseHandler()
}

func (a *App) showOverlay(name string, p tview.Primitive) {
	a.layers.AddPage(name, p, true, true)
	a.app.SetFocus(p)
}

func (a *App) closeOverlay(name string) {
	a.layers.RemovePage(name)
	a.app.SetFocus(a.views[a.cur].primitive())
}

func (a *App) showText(name, title, text string, w, h int) {
	tv := tview.NewTextView().SetDynamicColors(true).SetWrap(true).SetText(text)
	tv.SetBorder(true).SetTitle(" " + title + " ").SetBorderColor(tcell.ColorOrange).SetTitleColor(tcell.ColorOrange)
	tv.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEscape || ev.Key() == tcell.KeyEnter || ev.Rune() == 'q' {
			a.closeOverlay(name)
			return nil
		}
		return ev
	})
	a.showOverlay(name, center(tv, w, h))
}

func (a *App) confirm(text string, buttons []string, done func(label string)) {
	m := tview.NewModal().SetText(text).AddButtons(buttons).
		SetDoneFunc(func(_ int, label string) {
			a.closeOverlay("dialog")
			if label != "" {
				done(label)
			}
		})
	m.SetBackgroundColor(cBg).SetBorderColor(tcell.ColorOrangeRed)
	m.SetTextColor(tcell.ColorWhite)
	m.SetButtonBackgroundColor(tcell.ColorDodgerBlue).SetButtonTextColor(tcell.ColorBlack)
	m.SetTitle(" <confirm> ").SetTitleColor(tcell.ColorOrangeRed)
	a.showOverlay("dialog", m)
}

func (a *App) showHelp() {
	var b strings.Builder
	section := func(t string) { fmt.Fprintf(&b, "\n[orange::b]%s[-::-]\n", t) }
	row := func(k, d string) { fmt.Fprintf(&b, "  [dodgerblue::b]%-14s[-::-] [white]%s\n", tview.Escape(k), d) }
	section("GENERAL")
	row("0-8 / Tab", "switch view (Shift-Tab goes back); 8 = Containers, shown while any run")
	row(":", "command prompt (:proc :cpu :gpu :mem :disk :net :temp :ctr :q)")
	row("space", "pause / resume refresh")
	row("ctrl-r", "refresh now")
	row("?", "this help")
	row("q / ctrl-c", "quit")
	section("PROCESSES")
	row("/", "filter (Esc clears)")
	row("ctrl-k", "kill selected process (SIGTERM / SIGKILL)")
	row("enter / d", "describe process")
	row("+ / -", "renice (lower / raise priority)")
	row("o", "show only processes over thresholds")
	row("t", "show / hide kernel threads")
	row("C M P N U T A I", "sort by CPU, MEM, PID, NAME, USER, THREADS, AGE, IO")
	row("j k g G", "move (vim style), also arrows/PgUp/PgDn")
	section("CONTAINERS")
	row("l", "logs (live; f follow, w wrap, t timestamps, 0 all history)")
	row("s", "shell inside the container (bash, else sh); exit to return")
	row("e", "exec a one-off command inside the container")
	row("u / x / r", "start / stop / restart")
	row("z", "pause or resume")
	row("ctrl-k", "kill (SIGKILL)")
	row("ctrl-d", "remove (forced if running)")
	row("i", "inspect: raw engine JSON")
	row("enter / d", "describe (limits, ports, mounts, processes)")
	row("p", "open its processes in the Processes tab")
	row("a", "show stopped containers too")
	row("C M N T I", "sort by CPU, MEM, NAME, NET traffic, DISK IO")
	section("THRESHOLDS")
	fmt.Fprintf(&b, "  [white]Process CPU ≥ [orangered]%.0f%%[white] of one core or MEM ≥ [orangered]%.0f%%[white] of RAM is flagged.\n",
		a.cfg.CPUThreshold, a.cfg.MemThreshold)
	fmt.Fprintf(&b, "  [white]Temperature warn [darkorange]%.0f°C[white], critical [orangered]%.0f°C[white].\n", a.cfg.TempWarn, a.cfg.TempCrit)
	b.WriteString("  [gray]Change with --cpu-threshold, --mem-threshold, --temp-warn, --temp-crit.\n")
	a.showText("help", "Help", b.String(), 86, 44)
}

// ---- header -------------------------------------------------------------

var logo = []string{
	`   _   ___ __  __   ___               _ `,
	`  /_\ | _ \  \/  | | _ \__ _ _ _  ___| |`,
	` / _ \|   / |\/| | |  _/ _' | ' \/ -_) |`,
	`/_/ \_\_|_\_|  |_| |_| \__,_|_||_\___|_|`,
}

func (a *App) drawHeader(s tcell.Screen, x, y, w, h int) {
	// Logo on the right, like K9s.
	logoW := 41
	if w >= 150 { // narrower terminals give the space to key hints
		for i, l := range logo {
			put(s, x+w-logoW, y+i, logoW, "[orange::b]"+tview.Escape(l))
		}
		putRight(s, x+w-logoW, y+len(logo)+1, logoW-1, "[gray]v"+a.cfg.Version)
		w -= logoW + 1
	}
	infoW := 44
	if w < 80 {
		infoW = w
	}
	snap := a.snap
	line := func(i int, k, v string) {
		put(s, x, y+i, infoW, fmt.Sprintf("[orange::b]%-8s[-::-] [white::b]%s", k+":", v))
	}
	if snap == nil {
		line(0, "Status", "collecting…")
		return
	}
	hst := snap.Host
	line(0, "Board", tview.Escape(hst.Model))
	line(1, "SoC", tview.Escape(fmt.Sprintf("%s (%s, %d cores)", hst.SoC, hst.Arch, len(snap.CPU.Cores))))
	line(2, "OS", tview.Escape(hst.OS))
	line(3, "Kernel", tview.Escape(hst.Kernel))
	line(4, "Uptime", fmt.Sprintf("%s   [orange::b]Load:[white::b] %.2f %.2f %.2f", hDur(hst.Uptime), hst.Load1, hst.Load5, hst.Load15))
	line(5, "Host", tview.Escape(hst.Hostname)+fmt.Sprintf("   [orange::b]Tasks:[white::b] %d", hst.Tasks))
	line(6, "Usage", fmt.Sprintf("CPU [%s]%.0f%%[white]  MEM [%s]%.0f%%[white]  TEMP [%s]%s",
		pctColor(snap.CPU.Total), snap.CPU.Total,
		pctColor(snap.Mem.UsedPct), snap.Mem.UsedPct,
		level(snap.Thermal.Max, a.cfg.TempWarn, a.cfg.TempCrit), temp(snap.Thermal.Max)))

	if w < 80 {
		return
	}
	// Key hints in columns, K9s style.
	hs := append([]hint{}, a.views[a.cur].hints()...)
	if _, ok := a.views[a.cur].(*simpleView); ok {
		for i, v := range a.views {
			if _, hid := v.(hideable); hid && a.isVisible(i) {
				hs = append(hs, hint{fmt.Sprint(i), v.title()})
			}
		}
	}
	hs = append(hs, hint{":", "Command"}, hint{"?", "Help"}, hint{"space", "Pause"}, hint{"q", "Quit"})
	colW := 22
	hx := x + infoW + 2
	for i, hn := range hs {
		col, row := i/h, i%h
		cx := hx + col*colW
		if cx+colW > x+w {
			break
		}
		put(s, cx, y+row, colW, fmt.Sprintf("[dodgerblue::b]<%s>[-::-] [gray]%s", tview.Escape(hn.key), hn.desc))
	}
}
