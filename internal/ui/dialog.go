package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	maxDialogWidth = 80 // widest a dialog gets
	minDialogWidth = 30 // narrowest a dialog gets when the screen allows
)

// dialogBox draws a rounded box titled title around body, no wider than
// width-2 and no taller than height. Body lines are cleaned and wrapped to
// the box; lines that do not fit its height are cut.
func dialogBox(t Theme, title, body string, width, height int) []string {
	maxW := min(maxDialogWidth, width-2)
	if maxW < 6 || height < 3 {
		return nil
	}
	var paras []string
	for _, l := range strings.Split(body, "\n") {
		paras = append(paras, Clean(l))
	}
	title = Truncate(title, maxW-6)
	w := max(lipgloss.Width(title)+6, min(minDialogWidth, maxW))
	for _, p := range paras {
		w = max(w, lipgloss.Width(p)+4)
	}
	w = min(w, maxW)
	inner := w - 4
	var rows []string
	for _, p := range paras {
		rows = append(rows, strings.Split(ansi.Wrap(p, inner, ""), "\n")...)
	}
	rows = rows[:min(len(rows), height-2)]

	seg := " " + title + " "
	left := (w - 2 - lipgloss.Width(seg)) / 2
	right := w - 2 - lipgloss.Width(seg) - left
	lines := []string{t.border.Render("╭"+strings.Repeat("─", left)) + t.title.Render(seg) + t.border.Render(strings.Repeat("─", right)+"╮")}
	side := t.border.Render("│")
	for _, r := range rows {
		r = fit(r, inner)
		lines = append(lines, side+" "+r+strings.Repeat(" ", max(inner-lipgloss.Width(r), 0))+" "+side)
	}
	return append(lines, t.border.Render("╰"+strings.Repeat("─", w-2)+"╯"))
}

// dialogOrigin is where a box of w×h cells sits centred in a width×height area.
func dialogOrigin(w, h, width, height int) (x, y int) {
	return max((width-w)/2, 0), max((height-h)/2, 0)
}

// renderDialog draws the dialog centred in a blank width×height area.
func renderDialog(t Theme, title, body string, width, height int) string {
	blank := make([]string, max(height, 0))
	for i := range blank {
		blank[i] = strings.Repeat(" ", max(width, 0))
	}
	return strings.Join(overlayDialog(t, blank, title, body, width, height), "\n")
}

// overlayDialog draws the dialog centred over the screen lines base, which
// are width cells wide and height lines tall.
func overlayDialog(t Theme, base []string, title, body string, width, height int) []string {
	box := dialogBox(t, title, body, width, height)
	if len(box) == 0 {
		return base
	}
	w := lipgloss.Width(box[0])
	x, y := dialogOrigin(w, len(box), width, height)
	out := append([]string(nil), base...)
	for i, b := range box {
		row := y + i
		if row >= len(out) {
			break
		}
		l := out[row]
		left := ansi.Cut(l, 0, x)
		left += strings.Repeat(" ", max(x-lipgloss.Width(left), 0))
		rest := ansi.Cut(l, x+w, width)
		if strings.Contains(left, "\x1b") {
			left += ansi.ResetStyle // keep the screen's styles out of the box
		}
		out[row] = left + b + rest
	}
	return out
}
