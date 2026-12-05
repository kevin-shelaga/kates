// Package ui holds kates's theme, layout and screens.
package ui

import (
	"image/color"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// Glyph returns the single-cell glyph for an actor state.
func Glyph(s substrate.ActorState) string {
	switch s {
	case substrate.StateRunning:
		return "●"
	case substrate.StateResuming, substrate.StateSuspending, substrate.StateDeleting:
		return "◐"
	case substrate.StateSuspended:
		return "○"
	case substrate.StateReverting:
		return "↺"
	case substrate.StateCrashed:
		return "✖"
	}
	return "?"
}

// Theme holds the styles used across screens. With noColor set every style is
// plain, except the selection, which is reverse video so it stays visible.
type Theme struct {
	noColor bool
	green   lipgloss.Style
	cyan    lipgloss.Style
	yellow  lipgloss.Style
	dim     lipgloss.Style
	magenta lipgloss.Style
	red     lipgloss.Style
	crashed lipgloss.Style

	// The k9s-like frame palette.
	label    lipgloss.Style // header fact labels: orange
	value    lipgloss.Style // header fact values: bold white
	key      lipgloss.Style // hint keys: blue
	digit    lipgloss.Style // atespace digits: magenta
	current  lipgloss.Style // the current atespace in the header
	logo     lipgloss.Style // the header logo: orange
	border   lipgloss.Style // panel and dialog borders: cyan
	title    lipgloss.Style // panel and dialog titles: bold cyan
	text     lipgloss.Style // table rows: light sky blue
	header   lipgloss.Style // table header row: bold white
	selected lipgloss.Style // the selection: black on cyan, or reverse video
	crumb    lipgloss.Style // breadcrumb chips
	crumbEnd lipgloss.Style // the last breadcrumb chip

	// The logs view.
	logLabel     lipgloss.Style   // indicator labels: blue
	logOn        lipgloss.Style   // an indicator that is on: green
	logTime      lipgloss.Style   // the time column: slate
	logBody      lipgloss.Style   // a line's text: light sky blue, as k9s's
	logErrLine   lipgloss.Style   // an error or fatal line's text: light red
	logWarnLine  lipgloss.Style   // a warning line's text: light yellow
	logDebugLine lipgloss.Style   // a debug or trace line's text: grey
	logKey       lipgloss.Style   // JSON and logfmt keys: lavender
	logString    lipgloss.Style   // strings: pale green
	logNumber    lipgloss.Style   // numbers: light orange
	logLiteral   lipgloss.Style   // true, false, null: pink
	logPunct     lipgloss.Style   // JSON punctuation, logfmt's =: grey
	logMark      lipgloss.Style   // a mark's rule: orange
	lvlTrace     lipgloss.Style   // level tokens, by level
	lvlDebug     lipgloss.Style   //
	lvlInfo      lipgloss.Style   //
	lvlWarn      lipgloss.Style   //
	lvlError     lipgloss.Style   //
	lvlFatal     lipgloss.Style   //
	containers   []lipgloss.Style // container names, picked by name; none without colour
}

// NewTheme builds a theme for a dark background; noColor yields styles that
// add no colour, and no attribute but the selection's reverse video.
func NewTheme(noColor bool) Theme { return newTheme(noColor, true) }

// newTheme builds a theme for a dark or a light background. The light one
// keeps each colour's hue but uses a darker shade, so text drawn in the
// palette's pale colours stays readable on white.
func newTheme(noColor, dark bool) Theme {
	t := Theme{noColor: noColor, selected: lipgloss.NewStyle().Reverse(true)}
	if noColor {
		return t
	}
	ld := lipgloss.LightDark(dark)
	// c is a 256-colour index: dk on a dark background, lt on a light one.
	c := func(lt, dk string) color.Color { return ld(lipgloss.Color(lt), lipgloss.Color(dk)) }
	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	t.green = fg(lipgloss.Green)
	t.cyan = fg(lipgloss.Cyan)
	t.yellow = fg(lipgloss.Yellow)
	// A fixed grey, not ANSI bright black: some themes, Solarized among
	// them, make bright black the background colour.
	t.dim = fg(c("243", "245"))
	t.magenta = fg(lipgloss.Magenta)
	t.red = fg(lipgloss.Red)
	t.crashed = fg(lipgloss.Red).Bold(true)

	orange, white, blue, aqua := c("166", "214"), c("235", "15"), c("26", "33"), c("30", "51")
	// Chip backgrounds keep the bright shades: black text reads on them on
	// either background.
	chipOrange, chipBlue, chipAqua := lipgloss.Color("214"), lipgloss.Color("33"), lipgloss.Color("51")
	t.label = fg(orange)
	t.value = fg(white).Bold(true)
	t.key = fg(blue)
	t.digit = fg(c("127", "13"))
	t.current = fg(white).Bold(true).Underline(true)
	t.logo = fg(orange)
	t.border = fg(aqua)
	t.title = fg(aqua).Bold(true)
	t.text = fg(c("24", "117"))
	t.header = fg(white).Bold(true)
	t.selected = lipgloss.NewStyle().Foreground(lipgloss.Black).Background(chipAqua)
	t.crumb = lipgloss.NewStyle().Foreground(lipgloss.Black).Background(chipBlue)
	t.crumbEnd = lipgloss.NewStyle().Foreground(lipgloss.Black).Background(chipOrange)

	t.logLabel = fg(blue)
	t.logOn = fg(c("28", "119")).Bold(true)
	t.logTime = fg(c("66", "109"))
	t.logBody = t.text
	t.logErrLine = fg(c("124", "210"))
	t.logWarnLine = fg(c("130", "222"))
	t.logDebugLine = fg(c("243", "246"))
	t.logKey = fg(c("61", "147"))
	t.logString = fg(c("64", "150"))
	t.logNumber = fg(c("166", "215"))
	t.logLiteral = fg(c("132", "176"))
	t.logPunct = fg(c("244", "244"))
	t.logMark = fg(orange).Bold(true)
	t.lvlTrace = fg(c("244", "244")).Bold(true)
	t.lvlDebug = fg(c("25", "75")).Bold(true)
	t.lvlInfo = fg(c("28", "42")).Bold(true)
	t.lvlWarn = fg(c("136", "220")).Bold(true)
	t.lvlError = fg(c("160", "196")).Bold(true)
	t.lvlFatal = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Background(lipgloss.Color("160")).Bold(true)
	light := []string{"163", "92", "31", "28", "97", "30", "130", "25"}
	for i, n := range []string{"213", "141", "81", "120", "183", "45", "179", "69"} {
		t.containers = append(t.containers, fg(c(light[i], n)).Bold(true))
	}
	return t
}

// State returns the style for an actor state.
func (t Theme) State(s substrate.ActorState) lipgloss.Style {
	switch s {
	case substrate.StateRunning:
		return t.green
	case substrate.StateResuming:
		return t.cyan
	case substrate.StateSuspending:
		return t.yellow
	case substrate.StateReverting:
		return t.magenta
	case substrate.StateDeleting:
		return t.red
	case substrate.StateCrashed:
		return t.crashed
	}
	return t.dim
}

// Clean makes text from the server safe to draw: it removes ANSI escape
// sequences and control characters, turning tabs and newlines into spaces.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, ansi.Strip(s))
}

// Truncate cleans s (see Clean) and cuts it to at most width display cells,
// never splitting a grapheme, ending with "…" when it cuts. Style the result
// afterwards: any styling already in s is removed.
func Truncate(s string, width int) string {
	return fit(Clean(s), width)
}

// fit cuts an already styled line to width, keeping its ANSI styling. Every
// piece of server text in s must have been cleaned.
func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

// Bar renders used/total as a cells-wide bar of ▇ and ░. Any use fills at
// least one cell, and only full use fills them all.
func Bar(used, total int64, cells int) string {
	if cells <= 0 {
		return ""
	}
	filled := 0
	switch {
	case total <= 0 || used <= 0:
	case used >= total:
		filled = cells
	default:
		filled = max(int(used*int64(cells)/total), 1)
		if filled == cells && cells > 1 {
			filled = cells - 1
		}
	}
	return strings.Repeat("▇", filled) + strings.Repeat("░", cells-filled)
}
