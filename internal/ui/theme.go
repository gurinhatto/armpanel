package ui

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// K9s-inspired palette.
var (
	cBg     = tcell.ColorBlack
	cBorder = tcell.ColorDodgerBlue
	cTitle  = tcell.ColorAqua
	cFg     = tcell.ColorAqua
	cLogo   = tcell.ColorOrange
	cDim    = tcell.ColorGray
)

// Color tag names used inside tview strings.
const (
	tOK    = "lawngreen"
	tWarn  = "darkorange"
	tCrit  = "orangered"
	tKey   = "dodgerblue"
	tLabel = "white"
	tVal   = "aqua"
	tDim   = "gray"
	tAccnt = "fuchsia"
	tLogo  = "orange"
	tTrack = "#303030"
)

func applyTheme() {
	tview.Styles.PrimitiveBackgroundColor = cBg
	tview.Styles.ContrastBackgroundColor = tcell.ColorDarkSlateGray
	tview.Styles.MoreContrastBackgroundColor = cBorder
	tview.Styles.BorderColor = cBorder
	tview.Styles.TitleColor = cTitle
	tview.Styles.GraphicsColor = cBorder
	tview.Styles.PrimaryTextColor = cFg
	tview.Styles.SecondaryTextColor = tcell.ColorWhite
	tview.Styles.TertiaryTextColor = tcell.ColorLawnGreen
	tview.Styles.InverseTextColor = cBg
	tview.Styles.ContrastSecondaryTextColor = tcell.ColorWhite
}

// level returns a color tag for a percentage against warn/crit thresholds.
func level(v, warn, crit float64) string {
	switch {
	case v >= crit:
		return tCrit
	case v >= warn:
		return tWarn
	}
	return tOK
}

func pctColor(p float64) string { return level(p, 70, 90) }

func tagColor(tag string) tcell.Color {
	return tcell.GetColor(tag)
}
