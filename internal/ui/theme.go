package ui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/arthurdaquinosilva/parley/internal/explain"
	"github.com/arthurdaquinosilva/parley/internal/plumb"
	"github.com/arthurdaquinosilva/tuikit/chrome"
	"github.com/arthurdaquinosilva/tuikit/style"
)

// The logo: "parley" drawn two rows tall with half blocks, from purple
// to rose, in the theme's own soft colours like its siblings'.
var logo = chrome.Logo{
	Rows: [2][]string{
		{"█▀█", "▄▀█", "█▀█", "█  ", "█▀▀", "█▄█"},
		{"█▀▀", "█▀█", "█▀▄", "█▄▄", "██▄", " █ "},
	},
	Colors: func() []lipgloss.Color { return []lipgloss.Color{style.C.Purple, style.C.Red} },
}

// What colours mean in parley, in every theme. A status is green (2xx),
// yellow (3xx), orange (4xx) or red (5xx, or none). The phases of a request
// have a hue each, the same as in plumb. In a body, names are cyan, strings
// teal, numbers orange. Views use these names, which follow the theme.
var phaseColor map[string]lipgloss.Color

func init() {
	style.OnChange(func() {
		c := style.C
		phaseColor = map[string]lipgloss.Color{"DNS": c.Purple, "Connect": c.Cyan, "TLS": c.Blue, "Send": c.Pink, "Wait": c.Orange, "Download": c.Teal}
	})
}

// mark stands for how something is. Each is a shape of its own, for mono.
func mark(l explain.Level) string {
	switch l {
	case explain.Bad:
		return style.FG(style.C.Red).Render("◆")
	case explain.Note:
		return style.FG(style.C.Yellow).Render("▲")
	}
	return style.FG(style.C.Green).Render("●")
}

func layerMark(s plumb.Status) string {
	switch s {
	case plumb.Fine:
		return style.FG(style.C.Green).Render("●")
	case plumb.Warn:
		return style.FG(style.C.Yellow).Render("▲")
	case plumb.Broken:
		return style.FG(style.C.Red).Render("◆")
	case plumb.Unknown:
		return style.FG(style.C.Accent).Render("?")
	case plumb.NotReached:
		return style.S.Faint.Render("○")
	}
	return style.S.Faint.Render("–")
}

func cursor() string { return style.FG(style.C.Accent).Render("▏") }
