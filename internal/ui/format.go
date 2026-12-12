package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
)

func hBytes(b uint64) string {
	units := []string{"B", "K", "M", "G", "T", "P"}
	f := float64(b)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%dB", b)
	case f >= 100:
		return fmt.Sprintf("%.0f%s", f, units[i])
	case f >= 10:
		return fmt.Sprintf("%.1f%s", f, units[i])
	}
	return fmt.Sprintf("%.2f%s", f, units[i])
}

func hRate(f float64) string {
	if f < 0 {
		return "-"
	}
	return hBytes(uint64(f)) + "/s"
}

func hKHz(k int64) string {
	switch {
	case k <= 0:
		return "-"
	case k >= 1_000_000:
		return fmt.Sprintf("%.2fGHz", float64(k)/1e6)
	}
	return fmt.Sprintf("%dMHz", k/1000)
}

func hHz(h int64) string { return hKHz(h / 1000) }

func hDur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	days := int(d.Hours()) / 24
	h := int(d.Hours()) % 24
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd%dh", days, h)
	case h > 0:
		return fmt.Sprintf("%dh%dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm%ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

// fit truncates or right-pads a plain (untagged) string to width w.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) > w {
		return runewidth.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", w-runewidth.StringWidth(s))
}

// rfit right-aligns a plain string in width w.
func rfit(s string, w int) string {
	if runewidth.StringWidth(s) >= w {
		return runewidth.Truncate(s, w, "")
	}
	return strings.Repeat(" ", w-runewidth.StringWidth(s)) + s
}

func temp(c float64) string {
	if c == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f°C", c)
}
