package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// testNow is the fixed clock used by test helpers.
var testNow = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func fixedClock() time.Time { return testNow }

var namedKeys = map[string]rune{
	"enter":     tea.KeyEnter,
	"esc":       tea.KeyEscape,
	"tab":       tea.KeyTab,
	"backspace": tea.KeyBackspace,
	"space":     tea.KeySpace,
	"left":      tea.KeyLeft,
	"right":     tea.KeyRight,
	"up":        tea.KeyUp,
	"down":      tea.KeyDown,
	"pgup":      tea.KeyPgUp,
	"pgdown":    tea.KeyPgDown,
	"home":      tea.KeyHome,
	"end":       tea.KeyEnd,
}

// key builds a key press whose String() is s, e.g. "s", "enter", "esc", "ctrl+d", "left".
func key(s string) tea.Msg {
	var k tea.Key
	switch {
	case s == "shift+tab":
		k.Code, k.Mod = tea.KeyTab, tea.ModShift
	case namedKeys[s] != 0:
		k.Code = namedKeys[s]
	case strings.HasPrefix(s, "ctrl+") && len([]rune(s)) == len("ctrl+")+1:
		k.Code = []rune(s)[len("ctrl+")]
		k.Mod = tea.ModCtrl
	case len([]rune(s)) == 1:
		k.Code = []rune(s)[0]
		k.Text = s
	default:
		panic(fmt.Sprintf("key: unsupported %q", s))
	}
	msg := tea.KeyPressMsg(k)
	if msg.String() != s {
		panic(fmt.Sprintf("key(%q) builds %q", s, msg.String()))
	}
	return msg
}

// size builds a window size message.
func size(w, h int) tea.Msg { return tea.WindowSizeMsg{Width: w, Height: h} }

// demoView returns one poll of a seeded demo cluster with a fixed clock.
func demoView(t *testing.T) substrate.View {
	t.Helper()
	c := demo.New(demo.Options{Seed: 1, Now: fixedClock})
	p := substrate.NewPoller(c, c, substrate.PollerOptions{Now: fixedClock})
	return p.Poll(context.Background())
}
