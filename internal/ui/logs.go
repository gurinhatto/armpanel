package ui

import (
	"context"
	"fmt"
	"sync"
	"time"

	"armpanel/internal/sys"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const logMaxLines = 10000

// logView streams a container's logs into a full-screen overlay, like the
// K9s log view.
type logView struct {
	a      *App
	ct     sys.Container
	tv     *tview.TextView
	footer *tview.TextView

	follow bool
	wrap   bool
	ts     bool
	tail   int

	gen    int // increments on every (re)start; stale writers are ignored
	count  int
	state  string
	cancel context.CancelFunc
}

func (a *App) showLogs(ct sys.Container) {
	l := &logView{a: a, ct: ct, follow: true, tail: 500}
	l.tv = tview.NewTextView().SetDynamicColors(true).SetWrap(false).SetMaxLines(logMaxLines)
	l.tv.SetBorder(true).SetBorderColor(tcell.ColorOrange).SetTitleColor(tcell.ColorOrange)
	l.tv.SetInputCapture(l.keys)
	l.footer = tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	root := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(l.tv, 0, 1, true).
		AddItem(l.footer, 1, 0, false)
	a.showOverlay("logs", root)
	l.renderFooter()
	l.start()
}

func (l *logView) renderFooter() {
	on := func(b bool) string {
		if b {
			return "[lawngreen]on[white]"
		}
		return "[gray]off[white]"
	}
	tail := fmt.Sprint(l.tail)
	if l.tail == 0 {
		tail = "all"
	}
	l.footer.SetText(fmt.Sprintf(" [black:orange:b] <logs> [-:-:-]  [dodgerblue::b]f[white::-] follow %s  [dodgerblue::b]w[white::-] wrap %s  [dodgerblue::b]t[white::-] timestamps %s  [dodgerblue::b]0[white::-] all history (now %s)  [dodgerblue::b]c[white::-] clear  [dodgerblue::b]esc[white::-] close   [gray]stderr in [orange]orange",
		on(l.follow), on(l.wrap), on(l.ts), tail))
}

func (l *logView) setTitle() {
	mode := "[lawngreen]following"
	if !l.follow {
		mode = "[gray]scroll"
	}
	st := ""
	if l.state != "" {
		st = " · " + l.state
	}
	l.tv.SetTitle(fmt.Sprintf(" [orange::b]logs[white::-]: [aqua]%s[white] %s[white] · %d lines%s ", tview.Escape(l.ct.Name), mode, l.count, st))
}

func (l *logView) start() {
	if l.cancel != nil {
		l.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	l.gen++
	gen := l.gen
	l.count, l.state = 0, "connecting…"
	l.tv.Clear()
	l.setTitle()

	var mu sync.Mutex
	var pending []string
	emit := func(isErr bool, line string) {
		s := "[white]" + tview.Escape(line)
		if isErr {
			s = "[orange]" + tview.Escape(line)
		}
		mu.Lock()
		pending = append(pending, s)
		mu.Unlock()
	}
	// flush hands batched lines to the UI goroutine; per-line redraws would
	// swamp a small board on a chatty container.
	flush := func(final string) {
		mu.Lock()
		lines := pending
		pending = nil
		mu.Unlock()
		if len(lines) == 0 && final == "" {
			return
		}
		l.a.app.QueueUpdateDraw(func() {
			if gen != l.gen {
				return
			}
			if len(lines) > 0 {
				w := l.tv.BatchWriter()
				for _, s := range lines {
					fmt.Fprintln(w, s)
				}
				w.Close()
				l.count += len(lines)
				if l.state == "connecting…" {
					l.state = ""
				}
			}
			if final != "" {
				l.state = final
			}
			if l.follow {
				l.tv.ScrollToEnd()
			}
			l.setTitle()
		})
	}

	opts := sys.LogOptions{Tail: l.tail, Follow: true, Timestamps: l.ts}
	done := make(chan error, 1)
	go func() { done <- l.a.coll.ContainerLogs(ctx, l.ct.ID, opts, emit) }()
	go func() {
		t := time.NewTicker(150 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				flush("")
			case err := <-done:
				switch {
				case ctx.Err() != nil:
					flush("")
				case err != nil:
					flush("[orangered]" + tview.Escape(err.Error()))
				default:
					flush("[gray]stream ended (container stopped)")
				}
				return
			}
		}
	}()
}

func (l *logView) close() {
	if l.cancel != nil {
		l.cancel()
	}
	l.gen++
	l.a.closeOverlay("logs")
}

func (l *logView) keys(ev *tcell.EventKey) *tcell.EventKey {
	switch ev.Key() {
	case tcell.KeyEscape:
		l.close()
		return nil
	case tcell.KeyUp, tcell.KeyPgUp, tcell.KeyHome:
		l.follow = false // reading back: stop jumping to the end
		l.renderFooter()
		l.setTitle()
		return ev
	case tcell.KeyEnd:
		l.follow = true
		l.renderFooter()
		l.setTitle()
		return ev
	case tcell.KeyRune:
		switch ev.Rune() {
		case 'q':
			l.close()
		case 'f':
			l.follow = !l.follow
			if l.follow {
				l.tv.ScrollToEnd()
			}
		case 'w':
			l.wrap = !l.wrap
			l.tv.SetWrap(l.wrap)
		case 't':
			l.ts = !l.ts
			l.start()
		case '0':
			l.tail = 0
			l.start()
		case 'c':
			l.tv.Clear()
			l.count = 0
		case 'k', 'g':
			l.follow = false
			l.renderFooter()
			l.setTitle()
			return ev
		case 'G':
			l.follow = true
			l.renderFooter()
			l.setTitle()
			return ev
		default:
			return ev
		}
		l.renderFooter()
		l.setTitle()
		return nil
	}
	return ev
}
