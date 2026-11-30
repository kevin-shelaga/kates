package ui

import (
	"strings"
	"testing"
)

func TestResourceHotkeys(t *testing.T) {
	m, _ := newCrowdApp(t, 0, 0, 140, 40)
	m = press(t, m, "w")
	if m.screen != screenTable || m.table.res != resWorkers {
		t.Fatalf("w: screen %v res %v", m.screen, m.table.res)
	}
	m = press(t, m, "a")
	if !m.onActorsTable() || m.table.workerKey != "" {
		t.Fatalf("a: res %v worker %q", m.table.res, m.table.workerKey)
	}
	m = press(t, m, "t")
	if m.table.res != resTemplates {
		t.Fatalf("t: res %v", m.table.res)
	}
	m = press(t, m, "s")
	if m.table.res != resAtespaces || m.confirm != nil {
		t.Fatalf("s: res %v confirm %v", m.table.res, m.confirm)
	}
	m = press(t, m, "w", "w")
	if m.table.res != resWorkers {
		t.Fatalf("w twice: res %v", m.table.res)
	}

	// Inside the filter input the letters are text, not hotkeys.
	m = press(t, m, "/")
	m = typeText(t, m, "wat")
	if m.table.res != resWorkers || m.input == nil || m.input.text != "wat" {
		t.Fatalf("typing in the filter switched screens: res %v input %+v", m.table.res, m.input)
	}

	keys := map[string]bool{}
	for _, h := range m.hints() {
		keys[h.Key] = h.Enabled
	}
	for _, k := range []string{"a", "w", "t", "s"} {
		if !keys[k] {
			t.Errorf("<%s> missing from the hints or dimmed", k)
		}
	}
}

func TestResourceHotkeysOnTheFloorCountStop(t *testing.T) {
	m, _ := newCrowdApp(t, 400, 0, 140, 40)
	m = toParkedRow(t, m)
	m = press(t, m, "a")
	if !m.onActorsTable() {
		t.Fatalf("a on a count stop did not open the actors table")
	}
	for k, res := range map[string]resource{"w": resWorkers, "t": resTemplates, "s": resAtespaces} {
		n, _ := newCrowdApp(t, 400, 0, 140, 40)
		n = toParkedRow(t, n)
		n = press(t, n, k)
		if n.screen != screenTable || n.table.res != res || n.confirm != nil {
			t.Errorf("%s on a count stop: screen %v res %v confirm %v", k, n.screen, n.table.res, n.confirm)
		}
	}
}

func TestSNoLongerSuspends(t *testing.T) {
	m, cr := newCrowdApp(t, 0, 0, 140, 40)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "s")
	if m.confirm != nil || m.screen != screenTable || m.table.res != resAtespaces {
		t.Fatalf("s: confirm %v screen %v res %v; want the atespaces table", m.confirm, m.screen, m.table.res)
	}
	m = press(t, m, "y") // the YAML of the highlighted atespace, not a confirmation
	if len(*cr.calls) != 0 {
		t.Errorf("s, y reached the client: %v", *cr.calls)
	}
}

func TestCtrlSSuspendsTheSelectedActor(t *testing.T) {
	for _, onTable := range []bool{false, true} {
		m, cr := newCrowdApp(t, 0, 0, 140, 40)
		m = selectName(t, m, "router-1")
		if onTable {
			m = press(t, m, "enter")
		}
		m = press(t, m, "ctrl+s")
		if m.confirm == nil {
			t.Fatalf("table %v: ctrl+s opened no dialog", onTable)
		}
		m = press(t, m, "y")
		if want := []string{"suspend support/router-1"}; len(*cr.calls) != 1 || (*cr.calls)[0] != want[0] {
			t.Errorf("table %v: calls %v, want %v", onTable, *cr.calls, want)
		}
	}
}

func TestCtrlSBulkSuspendsMarked(t *testing.T) {
	m, cr := newCrowdApp(t, 0, 0, 140, 40)
	for _, n := range []string{"frontend-0", "builder-1"} {
		m = selectName(t, m, n)
		m = press(t, m, "space")
	}
	m = press(t, m, "ctrl+s")
	if m.confirm == nil || len(m.confirm.targets) != 2 {
		t.Fatalf("ctrl+s with marks: %+v", m.confirm)
	}
	m = press(t, m, "y")
	if len(*cr.calls) != 2 {
		t.Errorf("calls %v, want both marked actors", *cr.calls)
	}
}

func TestCtrlSHint(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	out := m.render()
	for _, want := range []string{"<ctrl+s> Suspend", "<t> Templates", "<s> Atespaces"} {
		if !strings.Contains(out, want) {
			t.Errorf("hints lack %q:\n%s", want, out)
		}
	}
}
