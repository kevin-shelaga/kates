package ui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// boxRows returns the rows of out from the dialog's top border to its bottom
// border, unstyled, and the top border's row index.
func boxRows(t *testing.T, out, title string) ([]string, int) {
	t.Helper()
	lines := strings.Split(ansi.Strip(out), "\n")
	top := -1
	for i, l := range lines {
		if strings.Contains(l, "╭") && strings.Contains(l, title) {
			top = i
			break
		}
	}
	if top < 0 {
		t.Fatalf("no dialog titled %q in:\n%s", title, out)
	}
	for i := top; i < len(lines); i++ {
		if strings.Contains(lines[i], "╰") {
			return lines[top : i+1], top
		}
	}
	t.Fatalf("dialog %q has no bottom border:\n%s", title, out)
	return nil, 0
}

// margins returns the cells left of open and right of close in line.
func margins(line, open, close string) (int, int) {
	i := strings.Index(line, open)
	j := strings.LastIndex(line, close)
	return lipgloss.Width(line[:i]), lipgloss.Width(line) - lipgloss.Width(line[:j]) - lipgloss.Width(close)
}

func TestDialogCentred(t *testing.T) {
	m, _ := newActionApp(t, false)
	m, _ = update(t, m, size(120, 40))
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s")
	out := m.render()
	rows, top := boxRows(t, out, "<Suspend>")
	if !strings.Contains(strings.Join(rows, "\n"), "Suspend support/frontend-0? [y/N]") {
		t.Errorf("dialog lacks the prompt:\n%s", strings.Join(rows, "\n"))
	}
	l, r := margins(rows[0], "╭", "╮")
	if d := l - r; d < -1 || d > 1 {
		t.Errorf("dialog not centred: %d cells left, %d right", l, r)
	}
	bl, br := margins(rows[len(rows)-1], "╰", "╯")
	if bl != l || br != r {
		t.Errorf("bottom border at %d/%d, top at %d/%d", bl, br, l, r)
	}
	mid := top + len(rows)/2
	if d := mid - 20; d < -1 || d > 1 {
		t.Errorf("dialog centred on row %d of 40", mid)
	}
	// The dialog sits over the screen: the frame around it is still drawn.
	if !strings.Contains(out, "Context:") || !strings.Contains(out, "<floor>") {
		t.Errorf("frame lost under the dialog:\n%s", out)
	}
	if lines := strings.Split(out, "\n"); len(lines) != 40 {
		t.Errorf("%d lines", len(lines))
	}
}

func TestRevertDialogShowsInput(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "v")
	m = typeText(t, m, "front")
	rows, _ := boxRows(t, m.render(), "<Revert>")
	box := strings.Join(rows, "\n")
	for _, want := range []string{"Revert support/frontend-0 to its latest snapshot?", "Type the actor name to confirm:"} {
		if !strings.Contains(box, want) {
			t.Errorf("dialog lacks %q:\n%s", want, box)
		}
	}
	var input string
	for _, r := range rows {
		if strings.Contains(r, "> front") {
			input = r
		}
	}
	if input == "" || strings.Contains(input, "confirm") {
		t.Errorf("typed text not on its own line:\n%s", box)
	}
}

func TestRenderDialogGeometry(t *testing.T) {
	long := strings.Repeat("word ", 80) + "\x1b[2J\x07end"
	for _, sz := range [][2]int{{60, 12}, {80, 24}, {200, 60}} {
		w, h := sz[0], sz[1]
		out := renderDialog(NewTheme(false), "<Help>", long, w, h)
		lines := strings.Split(out, "\n")
		if len(lines) != h {
			t.Errorf("%dx%d: %d lines", w, h, len(lines))
		}
		for i, l := range lines {
			if got := lipgloss.Width(l); got != w {
				t.Errorf("%dx%d: line %d is %d wide", w, h, i, got)
			}
		}
		if strings.Contains(out, "\x1b[2J") || strings.Contains(out, "\x07") {
			t.Errorf("%dx%d: dialog text not cleaned", w, h)
		}
		rows, _ := boxRows(t, out, "<Help>")
		for _, r := range rows[1 : len(rows)-1] {
			if !strings.Contains(r, "│") {
				t.Errorf("%dx%d: body row outside the box: %q", w, h, r)
			}
		}
	}
}

func TestHelpIsDialog(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, "?")
	rows, _ := boxRows(t, m.render(), "<Help>")
	box := strings.Join(rows, "\n")
	for _, want := range []string{"suspend actor or the marked ones (y/n; m: async or sync)", "1-9", "toggle this help"} {
		if !strings.Contains(box, want) {
			t.Errorf("help dialog lacks %q:\n%s", want, box)
		}
	}
}
