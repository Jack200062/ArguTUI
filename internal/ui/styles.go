package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
)

// Palette loosely follows the default k9s skin.
var (
	colorFg        = tcell.ColorLightSkyBlue
	colorBorder    = tcell.ColorDodgerBlue
	colorFocus     = tcell.ColorAqua
	colorTitle     = tcell.ColorAqua
	colorCounter   = tcell.ColorFuchsia
	colorHeader    = tcell.ColorWhite
	colorKey       = tcell.ColorDodgerBlue
	colorNumKey    = tcell.ColorFuchsia
	colorInfoKey   = tcell.ColorOrange
	colorInfoVal   = tcell.ColorWhite
	colorLogo      = tcell.ColorOrange
	colorError     = tcell.ColorOrangeRed
	colorWarn      = tcell.ColorDarkOrange
	colorPending   = tcell.ColorDarkOrange
	colorOutOfSync = tcell.ColorKhaki
	colorDim       = tcell.ColorSlateGray
	colorOK        = tcell.ColorLightSkyBlue
	colorMark      = tcell.ColorAqua
	colorCrumbBg   = tcell.ColorAqua
	colorCrumbLast = tcell.ColorOrange
	colorPromptBdr = tcell.ColorAqua
)

func hex(c tcell.Color) string { return fmt.Sprintf("#%06x", c.Hex()) }

func applyTheme() {
	tview.Styles.PrimitiveBackgroundColor = tcell.ColorDefault
	tview.Styles.ContrastBackgroundColor = tcell.ColorDodgerBlue
	tview.Styles.MoreContrastBackgroundColor = tcell.ColorDarkBlue
	tview.Styles.BorderColor = colorBorder
	tview.Styles.TitleColor = colorTitle
	tview.Styles.GraphicsColor = colorBorder
	tview.Styles.PrimaryTextColor = colorFg
	tview.Styles.SecondaryTextColor = colorInfoKey
	tview.Styles.TertiaryTextColor = colorCounter
	tview.Styles.InverseTextColor = tcell.ColorBlack
	tview.Styles.ContrastSecondaryTextColor = colorInfoKey
	b := &tview.Borders
	b.HorizontalFocus, b.VerticalFocus = b.Horizontal, b.Vertical
	b.TopLeftFocus, b.TopRightFocus = b.TopLeft, b.TopRight
	b.BottomLeftFocus, b.BottomRightFocus = b.BottomLeft, b.BottomRight
}

// healthColor returns the row colour for an app/resource state.
func stateColor(health, sync, phase string) tcell.Color {
	switch {
	case health == argocd.HealthDegraded || health == argocd.HealthMissing || phase == "Failed" || phase == "Error":
		return colorError
	case health == argocd.HealthProgressing || phase == "Running" || phase == "Terminating":
		return colorPending
	case sync == argocd.SyncOutOfSync:
		return colorOutOfSync
	case health == argocd.HealthSuspended || health == argocd.HealthUnknown || sync == argocd.SyncUnknown:
		return colorDim
	}
	return colorOK
}

func healthIcon(h string) string {
	switch h {
	case argocd.HealthHealthy:
		return "♥ " + h
	case argocd.HealthDegraded:
		return "✖ " + h
	case argocd.HealthProgressing:
		return "◌ " + h
	case argocd.HealthMissing:
		return "? " + h
	case argocd.HealthSuspended:
		return "⏸ " + h
	case "":
		return ""
	}
	return "· " + h
}

func syncIcon(s string) string {
	switch s {
	case argocd.SyncSynced:
		return "✔ " + s
	case argocd.SyncOutOfSync:
		return "↻ " + s
	case "":
		return ""
	}
	return "· " + s
}

// age renders a duration like kubectl ("5m", "3h", "12d").
func age(t time.Time) string {
	if t.IsZero() {
		return "n/a"
	}
	d := time.Since(t)
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		h := int(d.Hours())
		if m := int(d.Minutes()) % 60; h < 10 && m > 0 {
			return fmt.Sprintf("%dh%dm", h, m)
		}
		return fmt.Sprintf("%dh", h)
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	return fmt.Sprintf("%dy", int(d.Hours()/24/365))
}

func agePtr(t *time.Time) string {
	if t == nil {
		return "n/a"
	}
	return age(*t)
}

func truncate(s string, n int) string {
	if n <= 0 || len([]rune(s)) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

func shortRepo(r string) string {
	r = strings.TrimSuffix(r, ".git")
	r = strings.TrimPrefix(strings.TrimPrefix(r, "https://"), "http://")
	r = strings.TrimPrefix(r, "git@")
	return r
}
