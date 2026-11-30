package ui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

func TestGlyphPerState(t *testing.T) {
	want := map[substrate.ActorState]string{
		substrate.StateRunning:     "●",
		substrate.StateResuming:    "◐",
		substrate.StateSuspending:  "◐",
		substrate.StateDeleting:    "◐",
		substrate.StateSuspended:   "○",
		substrate.StateReverting:   "↺",
		substrate.StateCrashed:     "✖",
		substrate.StateUnspecified: "?",
	}
	if len(want) != 8 {
		t.Fatalf("expected 8 states, got %d", len(want))
	}
	for s, g := range want {
		if got := Glyph(s); got != g {
			t.Errorf("Glyph(%v) = %q, want %q", s, got, g)
		}
	}
}

func TestThemeNoColor(t *testing.T) {
	if got := NewTheme(true).State(substrate.StateCrashed).Render("x"); got != "x" {
		t.Errorf("no-colour render = %q, want %q", got, "x")
	}
	if got := NewTheme(false).State(substrate.StateCrashed).Render("x"); !strings.Contains(got, "\x1b[") {
		t.Errorf("coloured render = %q, want ANSI sequences", got)
	}
}

func TestTruncate(t *testing.T) {
	if got := Truncate("task-41a", 5); got != "task…" {
		t.Errorf("got %q", got)
	}
	got := Truncate("日本語テスト", 5)
	if lipgloss.Width(got) > 5 || !strings.HasSuffix(got, "…") {
		t.Errorf("got %q (width %d)", got, lipgloss.Width(got))
	}
	if got := Truncate("ab", 5); got != "ab" {
		t.Errorf("got %q", got)
	}
	if got := Truncate("abc", 0); got != "" {
		t.Errorf("got %q", got)
	}
	if got := Truncate("abc", -1); got != "" {
		t.Errorf("got %q", got)
	}
	if got := Truncate("ééé", 2); lipgloss.Width(got) > 2 || strings.ContainsRune(got, '́') && strings.HasPrefix(got, "́") {
		t.Errorf("got %q", got)
	}
}

func TestBar(t *testing.T) {
	if got := Bar(62, 100, 5); got != "▇▇▇░░" {
		t.Errorf("got %q", got)
	}
	if got := Bar(0, 0, 5); got != "░░░░░" {
		t.Errorf("got %q", got)
	}
	if got := Bar(200, 100, 5); got != "▇▇▇▇▇" {
		t.Errorf("got %q", got)
	}
}

func TestClean(t *testing.T) {
	cases := map[string]string{
		"\x1b[31mred\x1b[0m": "red",
		"a\x1b[2Jb":          "ab",
		"a\x07b":             "ab",
		"日本語 é":              "日本語 é",
		"a\tb\nc\rd":         "a b cd",
	}
	for in, want := range cases {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
	for _, r := range Clean("a\u009bb\u0085c") {
		if r >= 0x80 && r <= 0x9f {
			t.Errorf("Clean left C1 rune %U", r)
		}
	}
}

func TestTruncateStripsEscapes(t *testing.T) {
	if got := Truncate("a\x1b[2Jb\x07c", 10); got != "abc" {
		t.Errorf("got %q", got)
	}
}

func TestBarLowAndHighUsage(t *testing.T) {
	for _, c := range []struct {
		used, total int64
		filled      int
	}{
		{12, 100, 1}, {0, 100, 0}, {100, 100, 5}, {99, 100, 4}, {1, 1 << 40, 1}, {150, 100, 5}, {5, 0, 0},
	} {
		got := Bar(c.used, c.total, 5)
		if n := strings.Count(got, "▇"); n != c.filled || strings.Count(got, "░") != 5-c.filled {
			t.Errorf("Bar(%d,%d,5) = %q: %d filled, want %d", c.used, c.total, got, n, c.filled)
		}
	}
}
