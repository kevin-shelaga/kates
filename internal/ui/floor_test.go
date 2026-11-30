package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func newTestFloor(v substrate.View) *floorModel {
	m := newFloorModel(NewTheme(true))
	m.SetView(v, "")
	return m
}

func TestFloorRenderShowsWorkersAndShelf(t *testing.T) {
	v := demoView(t)
	m := newTestFloor(v)
	out := m.Render(120, 30)
	for _, w := range v.Workers.Items {
		if !strings.Contains(out, w.Pod) {
			t.Errorf("missing worker pod %q in:\n%s", w.Pod, out)
		}
	}
	for _, s := range []string{"crashed", "parked"} {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q in:\n%s", s, out)
		}
	}
	sel, ok := m.Selected()
	if !ok {
		t.Fatal("nothing selected")
	}
	found := false
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "▸ ") && strings.Contains(line, sel.Name) {
			found = true
		}
	}
	if !found {
		t.Errorf("no summary line for %q in:\n%s", sel.Name, out)
	}
}

func TestFloorRenderFitsWidth(t *testing.T) {
	m := newTestFloor(demoView(t))
	for _, w := range []int{60, 80, 120, 200} {
		out := m.Render(w, 30)
		for i, line := range strings.Split(out, "\n") {
			if got := lipgloss.Width(line); got > w {
				t.Errorf("width %d: line %d is %d wide: %q", w, i, got, line)
			}
		}
	}
}

func TestFloorMoveWrapsAndSkipsEmpty(t *testing.T) {
	v := demoView(t)
	v.Workers.Items = append(v.Workers.Items, substrate.Worker{
		Name: "pool-a-9", Namespace: "ate-system", Pool: "pool-a", Pod: "pool-a-9-empty",
		State: substrate.WorkerActive, Capacity: substrate.Resources{Actors: 20},
	})
	m := newTestFloor(v)
	m.Render(120, 30)
	order := Order(BuildFloor(v, ""))
	start, ok := m.Selected()
	if !ok {
		t.Fatal("nothing selected")
	}
	for i := 0; i < len(order); i++ {
		m.Move(1, 0)
		a, ok := m.Selected()
		if !ok {
			t.Fatalf("step %d: nothing selected", i)
		}
		if !slices.Contains(order, a.Ref) {
			t.Fatalf("step %d: %v not in order", i, a.Ref)
		}
		if a.Assignment != nil && a.Assignment.Worker == "pool-a-9" {
			t.Fatalf("step %d: landed on empty box", i)
		}
	}
	if end, _ := m.Selected(); end.Ref != start.Ref {
		t.Errorf("after full cycle selected %v, want %v", end.Ref, start.Ref)
	}

	m.Move(0, 1)
	down, _ := m.Selected()
	if down.Ref == start.Ref {
		t.Errorf("Move(0,1) did not move from %v", start.Ref)
	}
	m.Move(0, -1)
	if up, _ := m.Selected(); up.Ref != start.Ref {
		t.Errorf("Move(0,-1) selected %v, want %v", up.Ref, start.Ref)
	}
}

func TestFloorSelectionSurvivesRefresh(t *testing.T) {
	v := demoView(t)
	m := newTestFloor(v)
	m.Move(1, 0)
	m.Move(1, 0)
	third, _ := m.Selected()
	if want := Order(BuildFloor(v, ""))[2]; third.Ref != want {
		t.Fatalf("third = %v, want %v", third.Ref, want)
	}
	v2 := v
	v2.Actors.Items = slices.Clone(v.Actors.Items)
	slices.Reverse(v2.Actors.Items)
	m.SetView(v2, "")
	if got, ok := m.Selected(); !ok || got.Ref != third.Ref {
		t.Errorf("after refresh selected %v (%v), want %v", got.Ref, ok, third.Ref)
	}
}

func TestFloorSelectionMovesWhenActorVanishes(t *testing.T) {
	v := demoView(t)
	order := Order(BuildFloor(v, ""))
	m := newTestFloor(v)
	m.Move(1, 0)
	m.Move(1, 0)
	third, _ := m.Selected()
	v2 := v
	v2.Actors.Items = slices.DeleteFunc(slices.Clone(v.Actors.Items), func(a substrate.Actor) bool { return a.Ref == third.Ref })
	m.SetView(v2, "")
	got, ok := m.Selected()
	if !ok || got.Ref != order[3] {
		t.Errorf("selected %v (%v), want %v", got.Ref, ok, order[3])
	}
}

func TestFloorEmpty(t *testing.T) {
	m := newTestFloor(substrate.View{Atespace: "support"})
	if out := m.Render(80, 24); !strings.Contains(out, "no actors in support") {
		t.Errorf("render:\n%s", out)
	}
	if _, ok := m.Selected(); ok {
		t.Error("Selected() ok on empty view")
	}
}

func TestFloorBoxTiesSortByKey(t *testing.T) {
	var v substrate.View
	for _, n := range []string{"w2", "w1"} {
		v.Workers.Items = append(v.Workers.Items, substrate.Worker{Name: n, Pool: "pool", Pod: "same"})
		v.Actors.Items = append(v.Actors.Items, actor("a-"+n, substrate.StateRunning, n))
	}
	m := newTestFloor(v)
	if a, _ := m.Selected(); a.Name != "a-w1" {
		t.Errorf("first selected %q, want a-w1 (boxes with equal titles sort by key)", a.Name)
	}
}

func TestRenderBoxLinesMatchWidth(t *testing.T) {
	v := demoView(t)
	m := newTestFloor(v)
	f := BuildFloor(v, "")
	long := f.Boxes[0]
	long.Title = strings.Repeat("very-long-title-", 6)
	cases := []struct {
		name     string
		box      Box
		maxInner int
	}{
		{"wide", f.Boxes[0], 196},
		{"narrow", f.Boxes[0], 40},
		{"long title", long, 50},
	}
	for _, c := range cases {
		rb := m.renderBox(c.box, c.maxInner, 3)
		for i, line := range rb.lines {
			if w := lipgloss.Width(line); w != rb.width {
				t.Errorf("%s: line %d is %d wide, box is %d: %q", c.name, i, w, rb.width, line)
			}
		}
	}
}

func TestFloorBoxTopCornerSurvivesWidth60(t *testing.T) {
	v := demoView(t)
	out := newTestFloor(v).Render(60, 30)
	tops := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "┌") {
			tops++
			if !strings.HasSuffix(line, "┐") {
				t.Errorf("top line lost its corner: %q", line)
			}
		}
	}
	if tops != len(v.Workers.Items) {
		t.Errorf("found %d box tops, want %d:\n%s", tops, len(v.Workers.Items), out)
	}
}

func TestFloorBoxShowsUnavailableWorker(t *testing.T) {
	v := demoView(t)
	v.Workers.Items = slices.Clone(v.Workers.Items)
	v.Workers.Items[0].State = substrate.WorkerUnavailable
	out := newTestFloor(v).Render(120, 30)
	top := lineWith(t, out, v.Workers.Items[0].Pod)
	if !strings.HasPrefix(top, "┌") || !strings.Contains(top, "· UNAVAILABLE") {
		t.Errorf("box title %q lacks · UNAVAILABLE", top)
	}
}

func TestFloorShowsNoUsageWhenMetricsUnavailable(t *testing.T) {
	v := demoView(t)
	u := v.Usage.Items[0]
	w := v.Workers.Items[0]
	live := formatCPU(u[w.Namespace+"/"+w.Pod].CPUMilli) + " " + formatMem(u[w.Namespace+"/"+w.Pod].MemBytes)
	for _, kind := range []substrate.ErrKind{substrate.ErrNotFound, substrate.ErrPermission} {
		v.Usage = substrate.Part[map[string]substrate.Usage]{Err: &substrate.Error{Kind: kind, Msg: "metrics unavailable"}}
		out := newTestFloor(v).Render(120, 30)
		if strings.Contains(out, live) || strings.Contains(out, "metrics unavailable") {
			t.Errorf("kind %d: floor shows usage or the metrics error:\n%s", kind, out)
		}
		if !strings.Contains(out, "actors ") {
			t.Errorf("kind %d: floor lost the allocation line:\n%s", kind, out)
		}
	}
}

// withParked is the demo view plus n suspended actors with no worker.
func withParked(t *testing.T, n int) substrate.View {
	t.Helper()
	v := demoView(t)
	v.Actors.Items = slices.Clone(v.Actors.Items)
	for i := range n {
		v.Actors.Items = append(v.Actors.Items, substrate.Actor{
			Ref: substrate.Ref{Atespace: "support", Name: fmt.Sprintf("park-%03d", i)}, State: substrate.StateSuspended,
		})
	}
	return v
}

func TestFloorShelfIsBounded(t *testing.T) {
	for _, sz := range [][2]int{{140, 40}, {80, 24}} {
		w, h := sz[0], sz[1]
		m := newTestApp(t, nil)
		v := withParked(t, 400)
		m, _ = update(t, m, viewMsg{view: v})
		m, _ = update(t, m, size(w, h))
		m = toFloor(t, m)
		check := func(step string) {
			t.Helper()
			out := m.render()
			lines := strings.Split(out, "\n")
			if len(lines) != h {
				t.Errorf("%dx%d %s: %d lines", w, h, step, len(lines))
			}
			for i, l := range lines {
				if lw := lipgloss.Width(l); lw > w {
					t.Errorf("%dx%d %s: line %d is %d wide", w, h, step, i, lw)
				}
			}
			for _, wk := range v.Workers.Items {
				if !strings.Contains(out, wk.Pod) {
					t.Errorf("%dx%d %s: worker box %s missing:\n%s", w, h, step, wk.Pod, out)
				}
			}
			if !strings.Contains(out, "│▸ ") {
				t.Errorf("%dx%d %s: no summary line:\n%s", w, h, step, out)
			}
			if !strings.Contains(ansi.Strip(lineWith(t, out, "parked")), "parked   ○ 403 — enter to list") {
				t.Errorf("%dx%d %s: no parked count:\n%s", w, h, step, out)
			}
			sel, ok := m.floor.Selected()
			if !ok {
				t.Fatalf("%dx%d %s: nothing selected", w, h, step)
			}
			if _, drawn := m.floor.cells[sel.Ref]; !drawn {
				t.Errorf("%dx%d %s: selection %v is not drawn:\n%s", w, h, step, sel.Ref, out)
			}
		}
		check("start")
		for i, k := range []string{"down", "down", "down", "down", "down", "right", "right", "left", "up", "up", "left", "left", "left", "down", "down", "down"} {
			m, _ = update(t, m, key(k))
			check(fmt.Sprintf("key %d (%s)", i, k))
		}
	}
}

func TestFloorCollapsedShelfIsOneStop(t *testing.T) {
	m := newTestApp(t, nil)
	m, _ = update(t, m, viewMsg{view: withParked(t, 400)})
	m, _ = update(t, m, size(140, 40))
	m = toFloor(t, m)
	// Walk right through the whole order: the 403 parked actors are one stop.
	seen := map[string]bool{}
	for range len(m.floor.order) {
		a, _ := m.floor.Selected()
		seen[a.Name] = true
		m, _ = update(t, m, key("right"))
	}
	parked := 0
	for n := range seen {
		if strings.HasPrefix(n, "park-") || n == "scanner-0" || n == "archive-0" || n == "summarizer-1" {
			parked++
		}
	}
	if parked != 1 {
		t.Errorf("right stopped on %d parked actors, want 1 (the collapsed row)", parked)
	}
	// The collapsed row is highlighted while selected, and enter lists actors.
	for i := 0; i < len(m.floor.order); i++ {
		if a, _ := m.floor.Selected(); a.State == substrate.StateSuspended {
			break
		}
		m, _ = update(t, m, key("right"))
	}
	if row := lineWith(t, m.render(), "○ 403"); !strings.Contains(row, "\x1b[7m") {
		t.Errorf("collapsed row not highlighted while selected: %q", row)
	}
	m = press(t, m, "enter")
	if m.screen != screenTable || m.table.res != resActors {
		t.Fatalf("enter on the collapsed row: screen %v res %v", m.screen, m.table.res)
	}
	if a, ok := m.table.SelectedActor(); !ok || a.State != substrate.StateSuspended {
		t.Errorf("table selects %v, want the parked actor", a.Ref)
	}
}

func TestFloorSelectionMovesToDrawnActor(t *testing.T) {
	m := newTestApp(t, nil)
	v := demoView(t)
	for i := range 12 {
		name := fmt.Sprintf("pool-b-%02d", i)
		v.Workers.Items = append(v.Workers.Items, substrate.Worker{Name: name, Pool: "pool-b", Pod: name, State: substrate.WorkerActive})
		v.Actors.Items = append(v.Actors.Items, actor("zz-"+name, substrate.StateRunning, name))
	}
	m, _ = update(t, m, viewMsg{view: v})
	m, _ = update(t, m, size(140, 40))
	m = toFloor(t, m)
	last := m.floor.order[len(m.floor.order)-1]
	for _, r := range m.floor.order {
		if strings.HasPrefix(r.Name, "zz-pool-b-11") {
			last = r
		}
	}
	m.floor.sel = last
	m, _ = update(t, m, size(60, 12)) // too small for every box
	out := m.render()
	if !strings.Contains(out, "more workers below") {
		t.Fatalf("expected the boxes to be cut at 60x12:\n%s", out)
	}
	sel, _ := m.floor.Selected()
	if _, drawn := m.floor.cells[sel.Ref]; !drawn {
		t.Errorf("selection %v rests on an actor that is not drawn:\n%s", sel.Ref, out)
	}
}
