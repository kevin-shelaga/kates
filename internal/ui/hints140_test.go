package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// globalHints are the navigation keys every screen offers; ? help lists
// them, so they are the ones a crowded header may leave out.
var globalHints = map[string]bool{"a": true, "w": true, "t": true, "s": true, "o": true, "g": true, "/": true, ":": true, "p": true, "q": true}

// TestHeaderKeepsScreenHintsAt140 checks that at 140 columns no screen's own
// hints are dropped from the header, and that what is dropped is only
// global navigation, which ? help lists.
func TestHeaderKeepsScreenHintsAt140(t *testing.T) {
	for _, w := range []int{140, 100} {
		checkHeaderHints(t, w, w == 140)
	}
}

// checkHeaderHints checks the hints the header drops at width are global
// ones; with all, that it drops none but global navigation at all.
func checkHeaderHints(t *testing.T, width int, all bool) {
	t.Helper()
	m, _ := newOpsApp(t, false)
	m, _ = update(t, m, size(width, 40))
	type scr struct {
		name string
		keys []string
	}
	for _, s := range []scr{
		{"floor", nil}, {"pulse", []string{"p"}}, {"actors", []string{"a"}}, {"workers", []string{"w"}},
		{"templates", []string{"t"}}, {"atespaces", []string{"s"}}, {"pools", []string{"o"}}, {"tags", []string{"g"}},
		{"yaml", []string{"a", "y"}},
	} {
		n := press(t, m, s.keys...)
		head := ansi.Strip(strings.Join(headerLines(t, n), "\n"))
		for _, h := range n.hints() {
			if strings.Contains(head, "<"+h.Key+"> "+h.Label) {
				continue
			}
			// The Pulse's actor keys are dimmed: they do nothing there.
			if !globalHints[h.Key] && (s.name != "pulse" || h.Enabled) {
				t.Errorf("%s: <%s> %s dropped at %d columns:\n%s", s.name, h.Key, h.Label, width, head)
			}
			if all {
				t.Errorf("%s: <%s> %s dropped at %d columns:\n%s", s.name, h.Key, h.Label, width, head)
			}
		}
		if !strings.Contains(head, "<?> Help") {
			t.Errorf("%s: no help hint", s.name)
		}
	}
}
