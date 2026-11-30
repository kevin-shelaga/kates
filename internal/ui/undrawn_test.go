package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// onWorkersOnly returns m's view with every actor on a worker, so the shelf
// is empty; research/builder-0 is SUSPENDED on its worker.
func onWorkersOnly(m appModel) substrate.View {
	v := m.view
	items := slices.DeleteFunc(slices.Clone(v.Actors.Items), func(a substrate.Actor) bool {
		return a.Assignment == nil || a.State == substrate.StateCrashed
	})
	for i := range items {
		if items[i].Ref == (substrate.Ref{Atespace: "research", Name: "builder-0"}) {
			items[i].State = substrate.StateSuspended
		}
	}
	v.Actors.Items = items
	return v
}

// assertNothingActs presses every action key and checks that none of them
// reaches the client, opens a dialog or marks anything.
func assertNothingActs(t *testing.T, m appModel, cr crowd) {
	t.Helper()
	if a, ok := m.floor.Selected(); ok {
		t.Errorf("selection rests on %v, which has no drawn cell:\n%s", a.Ref, m.render())
	}
	for _, h := range m.hints() {
		switch h.Key {
		case "ctrl+s", "r", "v", "space", "l", "y", "e", "enter", "ctrl+d":
			if h.Enabled {
				t.Errorf("<%s> enabled with no actor drawn", h.Key)
			}
		}
	}
	for _, k := range []string{"r", "space", "v", "l", "y", "e", "right", "r", "left", "down", "ctrl+s", "ctrl+d", "n", "y", "enter"} {
		m = press(t, m, k)
		if m.confirm != nil || m.remove != nil || m.del != nil || m.form != nil {
			t.Fatalf("%s opened a dialog", k)
		}
		if m.screen != screenFloor || m.viewer != nil {
			t.Fatalf("%s left the Floor", k)
		}
	}
	if len(*cr.calls) != 0 || len(m.floor.Marked()) != 0 {
		t.Errorf("calls %v marks %d", *cr.calls, len(m.floor.Marked()))
	}
	if out := m.render(); !strings.Contains(out, "no actor fits here") {
		t.Errorf("summary does not say that nothing is drawn:\n%s", out)
	}
}

func TestNothingDrawnRefusesActions(t *testing.T) {
	m, cr := newCrowdApp(t, 0, 0, 140, 40)
	m, _ = update(t, m, viewMsg{view: onWorkersOnly(m)})
	m, _ = update(t, m, size(60, 12))
	if len(m.floor.cells) != 0 {
		t.Fatalf("setup: %d actors are drawn at 60x12:\n%s", len(m.floor.cells), m.render())
	}
	assertNothingActs(t, m, cr)

	// A refresh must not put the selection back on an undrawn actor.
	m, _ = update(t, m, viewMsg{view: onWorkersOnly(m)})
	assertNothingActs(t, m, cr)

	// With room again, the selection returns on a drawn actor.
	m, _ = update(t, m, size(140, 40))
	a, ok := m.floor.Selected()
	if _, drawn := m.floor.cells[a.Ref]; !ok || !drawn {
		t.Errorf("no drawn selection after enlarging (%v %v)", a.Ref, ok)
	}
}

func TestFilterMatchingOnlyCutOffBoxRefusesActions(t *testing.T) {
	m, cr := newCrowdApp(t, 0, 0, 100, 30)
	v := m.view
	w0 := v.Workers.Items[0]
	for i := range 60 {
		w := w0
		w.Name = fmt.Sprintf("zpool-%02d", i)
		w.Pool, w.Pod = "zpool", fmt.Sprintf("zpod-%02d", i)
		v.Workers.Items = append(v.Workers.Items, w)
	}
	v.Actors.Items = append(slices.Clone(v.Actors.Items), substrate.Actor{
		Ref: substrate.Ref{Atespace: "support", Name: "target-x"}, State: substrate.StateRunning,
		Assignment: &substrate.Assignment{Worker: "zpool-59", Pool: "zpool", Pod: "zpod-59"}})
	m, _ = update(t, m, viewMsg{view: v})
	m = press(t, m, "/")
	m = typeText(t, m, "target-x")
	m = press(t, m, "enter")
	if len(m.floor.cells) != 0 {
		t.Fatalf("setup: target-x is drawn:\n%s", m.render())
	}
	assertNothingActs(t, m, cr)
}
