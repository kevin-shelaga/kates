package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// describeCall is one Describe call.
type describeCall struct {
	kind substrate.Kind
	ref  substrate.Ref
}

// countingDescribe records Describe calls.
type countingDescribe struct {
	*demo.Cluster
	calls *[]describeCall
}

func (c countingDescribe) Describe(ctx context.Context, k substrate.Kind, r substrate.Ref) (string, error) {
	*c.calls = append(*c.calls, describeCall{k, r})
	return c.Cluster.Describe(ctx, k, r)
}

// failingDescribe fails Describe with a message carrying escapes.
type failingDescribe struct{ *demo.Cluster }

func (failingDescribe) Describe(context.Context, substrate.Kind, substrate.Ref) (string, error) {
	return "", errors.New("boom\x1b[2J")
}

// longDescribe describes everything with a 100-line YAML.
type longDescribe struct{ *demo.Cluster }

func (longDescribe) Describe(context.Context, substrate.Kind, substrate.Ref) (string, error) {
	return longYAML(100), nil
}

func longYAML(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line-%03d: x\n", i)
	}
	return b.String()
}

func newDescribeApp(t *testing.T) (appModel, actionHarness, *[]describeCall) {
	t.Helper()
	calls := &[]describeCall{}
	m, h := newActionAppWith(t, func(c *demo.Cluster) substrate.Client { return countingDescribe{c, calls} }, false)
	return m, h, calls
}

func TestYAMLFromFloor(t *testing.T) {
	m, h, calls := newDescribeApp(t)
	m = selectName(t, m, "router-0")
	m = press(t, m, "y")
	if m.viewer == nil || m.viewer.mode != viewYAML || m.screen != screenFloor {
		t.Fatalf("y: viewer %+v screen %v", m.viewer, m.screen)
	}
	want := describeCall{substrate.KindActor, substrate.Ref{Atespace: "support", Name: "router-0"}}
	if len(*calls) != 1 || (*calls)[0] != want {
		t.Fatalf("calls %v, want one for router-0", *calls)
	}
	out := m.render()
	for _, w := range []string{"yaml(support/router-0)", uidOf(t, h.c, "router-0"), "<esc> Back", "<↑↓ pgup/pgdn> Scroll"} {
		if !strings.Contains(out, w) {
			t.Errorf("view lacks %q:\n%s", w, out)
		}
	}
	if strings.Contains(out, "WORKER  ") || strings.Contains(out, "pool-a-0 ") && strings.Contains(out, "▇") {
		t.Errorf("view is not full screen:\n%s", out)
	}
	if c := m.crumbs(); c[len(c)-1] != "yaml" {
		t.Errorf("crumbs %v", c)
	}
	m = press(t, m, "esc")
	if m.viewer != nil || m.screen != screenFloor {
		t.Fatalf("esc: viewer %v screen %v", m.viewer, m.screen)
	}
	if a, _ := m.floor.Selected(); a.Name != "router-0" {
		t.Errorf("selection after esc %q, want router-0", a.Name)
	}
}

func TestYAMLFromEachTable(t *testing.T) {
	for _, tc := range []struct {
		cmd, sel string
		want     describeCall
	}{
		{"actors", "research/linter-0", describeCall{substrate.KindActor, substrate.Ref{Atespace: "research", Name: "linter-0"}}},
		{"templates", "support/web-router", describeCall{substrate.KindTemplate, substrate.Ref{Atespace: "support", Name: "web-router"}}},
		{"workers", "pool-a-1", describeCall{substrate.KindWorker, substrate.Ref{Name: "pool-a-1"}}},
		{"atespaces", "research", describeCall{substrate.KindAtespace, substrate.Ref{Name: "research"}}},
	} {
		m, _, calls := newDescribeApp(t)
		m = press(t, m, ":")
		m = typeText(t, m, tc.cmd)
		m = press(t, m, "enter")
		if !m.table.Select(tc.sel) {
			t.Fatalf("%s: no row %s", tc.cmd, tc.sel)
		}
		if !slices.ContainsFunc(m.hints(), func(h hint) bool { return h.Key == "y" && h.Enabled }) {
			t.Errorf("%s: no enabled <y> hint", tc.cmd)
		}
		m = press(t, m, "y")
		if len(*calls) != 1 || (*calls)[0] != tc.want {
			t.Fatalf("%s: calls %v, want %v", tc.cmd, *calls, tc.want)
		}
		if !strings.Contains(m.render(), "yaml("+tc.want.ref.String()+")") {
			t.Errorf("%s: title:\n%s", tc.cmd, m.render())
		}
		res := m.table.res
		m = press(t, m, "esc")
		if m.viewer != nil || m.screen != screenTable || m.table.res != res {
			t.Fatalf("%s esc: viewer %v res %v", tc.cmd, m.viewer, m.table.res)
		}
		if r, _ := m.table.selectedRow(); r.key != tc.sel {
			t.Errorf("%s: selection after esc %q", tc.cmd, r.key)
		}
	}
}

func TestYAMLLoadingAndError(t *testing.T) {
	m, _ := newActionAppWith(t, func(c *demo.Cluster) substrate.Client { return failingDescribe{c} }, false)
	m, cmd := update(t, m, key("y"))
	if !strings.Contains(m.render(), "loading…") {
		t.Errorf("no loading state before the result:\n%s", m.render())
	}
	m = settle(t, m, cmd)
	out := m.render()
	if !strings.Contains(out, "describe failed: boom") || strings.Contains(out, "\x1b[2J") {
		t.Errorf("error not shown cleaned: %q", out)
	}
}

func TestYAMLScroll(t *testing.T) {
	m, _ := newActionAppWith(t, func(c *demo.Cluster) substrate.Client { return longDescribe{c} }, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "y")
	out := m.render()
	if !strings.Contains(out, "line-000") || !strings.Contains(out, "more lines") || strings.Contains(out, "line-060") {
		t.Fatalf("view not cut:\n%s", out)
	}
	m = press(t, m, "down", "j")
	if out := m.render(); strings.Contains(out, "line-001") || !strings.Contains(out, "line-002") {
		t.Errorf("down, j did not scroll two lines:\n%s", out)
	}
	m = press(t, m, "k", "up")
	if !strings.Contains(m.render(), "line-000") {
		t.Errorf("k, up did not scroll back:\n%s", m.render())
	}
	m = press(t, m, "pgdown")
	if out := m.render(); strings.Contains(out, "line-000") || !strings.Contains(out, "more lines") {
		t.Errorf("pgdown did not scroll a page:\n%s", out)
	}
	m = press(t, m, "pgdown", "pgdown", "pgdown")
	if out := m.render(); !strings.Contains(out, "line-099") || strings.Contains(out, "more lines") {
		t.Errorf("pgdown did not reach the end:\n%s", out)
	}
	m = press(t, m, "pgup", "pgup", "pgup", "pgup")
	if !strings.Contains(m.render(), "line-000") {
		t.Errorf("pgup did not scroll back:\n%s", m.render())
	}
	// Action keys do nothing in the view.
	m = press(t, m, "ctrl+s", "space", "a")
	if m.confirm != nil || m.viewer == nil || len(m.floor.Marked()) != 0 {
		t.Errorf("a key acted from the YAML view: confirm %v viewer %v", m.confirm, m.viewer)
	}
}

func TestYAMLCutMarker(t *testing.T) {
	v := newViewer(viewYAML, substrate.KindActor, substrate.Ref{Name: "a"}, NewTheme(true))
	v.SetDescribe(0, longYAML(100), nil)
	lines := strings.Split(v.Render(50, 20), "\n")
	if len(lines) != 20 || ansi.Strip(lines[19]) != "… 81 more lines" || !strings.Contains(lines[18], "line-018") {
		t.Errorf("cut view:\n%s", strings.Join(lines, "\n"))
	}
	v.SetDescribe(0, longYAML(5), nil)
	if strings.Contains(v.Render(50, 20), "more lines") {
		t.Error("marker on a YAML that fits")
	}
	v.SetDescribe(0, "a: \x1b[2Jb\tc\n", nil)
	if out := v.Render(50, 20); strings.Contains(out, "\x1b") {
		t.Errorf("YAML not cleaned: %q", out)
	}
}

func TestYAMLRefetchedAfterStateChangeKeepsScroll(t *testing.T) {
	m, h, calls := newDescribeApp(t)
	m, _ = update(t, m, size(120, 24)) // the YAML is longer than the view
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "y")
	if len(*calls) != 1 || !strings.Contains(m.viewer.text, "ACTOR_STATE_RUNNING") {
		t.Fatalf("first describe: %d calls\n%s", len(*calls), m.viewer.text)
	}
	m = press(t, m, "down")
	off := m.viewer.off
	if off != 1 {
		t.Fatalf("offset %d after down", off)
	}
	// Suspend it behind the view's back, then poll.
	if err := h.c.SuspendActor(context.Background(), substrate.Ref{Atespace: "support", Name: "frontend-0"}, substrate.SuspendAsync); err != nil {
		t.Fatal(err)
	}
	_, pm := lastPollInterval(t, h)
	m, cmd := update(t, m, pm)
	m = settle(t, m, cmd)
	if len(*calls) != 2 || !strings.Contains(m.viewer.text, "ACTOR_STATE_SUSPENDING") {
		t.Errorf("after the change: %d calls\n%s", len(*calls), m.viewer.text)
	}
	if m.viewer.off != off {
		t.Errorf("offset %d after the refetch, want %d", m.viewer.off, off)
	}
	// A poll with nothing changed does not refetch.
	h.clock.Advance(100 * time.Millisecond)
	_, pm = lastPollInterval(t, h)
	m, cmd = update(t, m, pm)
	m = settle(t, m, cmd)
	if len(*calls) != 2 {
		t.Errorf("an unchanged actor was refetched: %d calls", len(*calls))
	}
}

func TestYAMLRefetchDropsInFlightResult(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m, fetch := update(t, m, key("y"))
	old := fetch() // describe of the RUNNING actor, delivered late
	m.viewer.Invalidate()
	m, refetch := update(t, m, size(120, 40))
	if refetch == nil {
		t.Fatal("no refetch after the YAML went out of date")
	}
	m, _ = update(t, m, old)
	if m.viewer.loaded {
		t.Error("a describe asked for before the change was shown as current")
	}
	m = settle(t, m, refetch)
	if !m.viewer.loaded || m.viewer.stale {
		t.Error("the refetch was not shown")
	}
}

func TestYAMLNotOnNothing(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "workers")
	m = press(t, m, "enter", "/")
	m = typeText(t, m, "zzz")
	m = press(t, m, "enter", "y")
	if m.viewer != nil {
		t.Error("y opened a view with no row selected")
	}
}
