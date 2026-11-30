package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

func newTestTable(r resource, v substrate.View, filter, worker string) *tableModel {
	tb := newTable(r)
	tb.SetView(v, filter, worker)
	return &tb
}

// scopedView is a demo view polled as if scoped to space.
func scopedView(t *testing.T, space string) substrate.View {
	t.Helper()
	v := demoView(t)
	v.Atespace = space
	v.Actors.Items = slices.DeleteFunc(slices.Clone(v.Actors.Items), func(a substrate.Actor) bool { return a.Atespace != space })
	return v
}

// lineWith returns the first line of out containing s.
func lineWith(t *testing.T, out, s string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, s) {
			return l
		}
	}
	t.Fatalf("no line with %q in:\n%s", s, out)
	return ""
}

func uidOf(t *testing.T, c *demo.Cluster, name string) string {
	t.Helper()
	actors, err := c.ListActors(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actors {
		if a.Name == name {
			return a.UID
		}
	}
	t.Fatalf("no actor %q", name)
	return ""
}

func TestActorsTableColumns(t *testing.T) {
	out := newTestTable(resActors, demoView(t), "", "").Render(160, 30)
	header := lineWith(t, out, "TEMPLATE")
	for _, col := range []string{"ACTOR", "ATESPACE", "STATE", "WORKER", "TEMPLATE", "AGE"} {
		if !strings.Contains(header, col) {
			t.Errorf("scope all: header %q lacks %s", header, col)
		}
	}
	if !strings.Contains(lineWith(t, out, "builder-1"), "research") {
		t.Error("scope all: builder-1 row lacks its atespace")
	}
	out = newTestTable(resActors, scopedView(t, "support"), "", "").Render(160, 30)
	if header := lineWith(t, out, "TEMPLATE"); strings.Contains(header, "ATESPACE") {
		t.Errorf("scope support: header %q has ATESPACE", header)
	}
}

func TestWorkersTableShowsAllocation(t *testing.T) {
	v := demoView(t)
	out := newTestTable(resWorkers, v, "", "").Render(160, 30)
	header := lineWith(t, out, "USAGE")
	for _, col := range []string{"WORKER", "POOL", "NODE", "STATE", "ACTORS", "CPU", "MEM", "USAGE"} {
		if !strings.Contains(header, col) {
			t.Errorf("header %q lacks %s", header, col)
		}
	}
	w := v.Workers.Items[0]
	u, ok := v.Usage.Items[0][w.Namespace+"/"+w.Pod]
	if !ok {
		t.Fatal("demo view has no usage for the first worker")
	}
	row := lineWith(t, out, w.Name)
	for _, want := range []string{"/20", fmt.Sprintf("%d/20", w.Allocated.Actors), formatCPU(u.CPUMilli) + " " + formatMem(u.MemBytes)} {
		if !strings.Contains(row, want) {
			t.Errorf("row %q lacks %q", row, want)
		}
	}

	v.Usage = substrate.Part[map[string]substrate.Usage]{}
	row = lineWith(t, newTestTable(resWorkers, v, "", "").Render(160, 30), w.Name)
	if !strings.Contains(row, "—") {
		t.Errorf("row without usage %q lacks —", row)
	}
}

func TestTableFilter(t *testing.T) {
	tb := newTestTable(resActors, demoView(t), "research", "")
	if len(tb.rows) != 6 {
		t.Errorf("filter research kept %d rows, want 6", len(tb.rows))
	}
	for _, r := range tb.rows {
		if r.actor.Atespace != "research" {
			t.Errorf("filter research kept %v", r.actor.Ref)
		}
	}
	if out := tb.Render(160, 30); strings.Contains(out, "frontend") {
		t.Errorf("support rows rendered:\n%s", out)
	}

	tb = newTestTable(resActors, demoView(t), "", "pool-a-1")
	if len(tb.rows) != 4 {
		t.Errorf("worker pool-a-1 has %d rows, want 4", len(tb.rows))
	}
	for _, r := range tb.rows {
		if r.actor.Assignment == nil || r.actor.Assignment.Worker != "pool-a-1" {
			t.Errorf("worker filter kept %v", r.actor.Ref)
		}
	}

	if tb := newTestTable(resWorkers, demoView(t), "NODE-2", ""); len(tb.rows) != 1 {
		t.Errorf("workers filter node-2 kept %d rows, want 1", len(tb.rows))
	}
}

func TestTableRenderFitsWidth(t *testing.T) {
	v := demoView(t)
	for _, r := range []resource{resActors, resWorkers, resAtespaces, resTemplates} {
		tb := newTestTable(r, v, "", "")
		for _, w := range []int{60, 100, 160} {
			out := tb.Render(w, 20)
			lines := strings.Split(out, "\n")
			if len(lines) > 20 {
				t.Errorf("res %v width %d: %d lines, want at most 20", r, w, len(lines))
			}
			for i, line := range lines {
				if got := lipgloss.Width(line); got > w {
					t.Errorf("res %v width %d: line %d is %d wide: %q", r, w, i, got, line)
				}
			}
		}
	}
}

func TestAtespacesTable(t *testing.T) {
	out := newTestTable(resAtespaces, demoView(t), "", "").Render(100, 20)
	for _, want := range []string{"ATESPACE", "ACTORS", "AGE"} {
		if !strings.Contains(lineWith(t, out, "AGE"), want) {
			t.Errorf("header lacks %s", want)
		}
	}
	if row := lineWith(t, out, "support"); !strings.Contains(row, " 8 ") {
		t.Errorf("support row %q lacks 8 actors", row)
	}
	out = newTestTable(resAtespaces, scopedView(t, "research"), "", "").Render(100, 20)
	if row := lineWith(t, out, "support"); !strings.Contains(row, "—") {
		t.Errorf("scoped elsewhere, support row %q lacks —", row)
	}
	if row := lineWith(t, out, "research"); !strings.Contains(row, " 6 ") {
		t.Errorf("research row %q lacks 6 actors", row)
	}
}

func TestEnterFromFloorSelectsSameActor(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "builder-1")
	m = press(t, m, "enter")
	if m.screen != screenTable || m.table.res != resActors {
		t.Fatalf("screen %v res %v, want actors table", m.screen, m.table.res)
	}
	if a, ok := m.table.SelectedActor(); !ok || a.Name != "builder-1" {
		t.Errorf("selected %q (%v), want builder-1", a.Name, ok)
	}
	if m.table.workerKey != "" {
		t.Errorf("workerKey = %q, want none", m.table.workerKey)
	}
	out := m.render()
	if !strings.Contains(out, "TEMPLATE") || !strings.Contains(out, "builder-1") {
		t.Errorf("actors table not shown:\n%s", out)
	}
}

func TestEnterOnCountsWorkerFiltersActors(t *testing.T) {
	m, _ := newActionApp(t, false)
	v := m.view
	var w0 substrate.Assignment
	for _, a := range v.Actors.Items {
		if a.Assignment != nil && a.Assignment.Worker == "pool-a-0" {
			w0 = *a.Assignment
		}
	}
	for i := range 200 {
		as := w0
		v.Actors.Items = append(v.Actors.Items, substrate.Actor{
			Ref: substrate.Ref{Atespace: "support", Name: fmt.Sprintf("zz-%03d", i)}, State: substrate.StateRunning, Assignment: &as,
		})
	}
	m, _ = update(t, m, viewMsg{view: v})
	m, _ = update(t, m, size(60, 20))
	m.render()
	sel, _ := m.floor.Selected()
	if sel.Assignment == nil || sel.Assignment.Worker != "pool-a-0" {
		t.Fatalf("selected %v, want an actor on pool-a-0", sel.Ref)
	}
	if k, ok := m.floor.CountsWorker(); !ok || k != "pool-a-0" {
		t.Fatalf("CountsWorker = %q, %v; want pool-a-0 in counts density", k, ok)
	}
	m = press(t, m, "enter")
	if m.screen != screenTable || m.table.res != resActors || m.table.workerKey != "pool-a-0" {
		t.Fatalf("screen %v res %v worker %q", m.screen, m.table.res, m.table.workerKey)
	}
	if len(m.table.rows) != 204 {
		t.Errorf("%d rows, want the 204 actors on pool-a-0", len(m.table.rows))
	}
}

func TestEscReturnsToFloor(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "router-1")
	m = press(t, m, "enter", ":")
	m = typeText(t, m, "workers")
	m = press(t, m, "enter")
	if m.table.res != resWorkers {
		t.Fatalf("res %v, want workers", m.table.res)
	}
	m = press(t, m, "esc")
	if m.screen != screenTable || m.table.res != resActors {
		t.Fatalf("esc from workers: screen %v res %v, want actors table", m.screen, m.table.res)
	}
	if a, _ := m.table.SelectedActor(); a.Name != "router-1" {
		t.Errorf("actors table lost its selection: %q", a.Name)
	}
	m = press(t, m, "esc")
	if m.screen != screenFloor {
		t.Fatalf("screen %v, want floor", m.screen)
	}
	if a, _ := m.floor.Selected(); a.Name != "router-1" {
		t.Errorf("floor selection %q, want router-1", a.Name)
	}
	if out := m.render(); !strings.Contains(out, "parked") {
		t.Errorf("floor not shown:\n%s", out)
	}
}

func TestScopeChangeRepolls(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "atespace research")
	m = press(t, m, "enter")
	if h := m.header(120); !strings.Contains(h, "▸ research ▸") {
		t.Errorf("header %q lacks research", h)
	}
	if m.view.Atespace != "research" || len(m.view.Actors.Items) != 6 {
		t.Fatalf("view scope %q with %d actors, want research with 6", m.view.Atespace, len(m.view.Actors.Items))
	}
	for _, a := range m.view.Actors.Items {
		if a.Atespace != "research" {
			t.Errorf("%v in research scope", a.Ref)
		}
	}
	m = press(t, m, "0")
	if h := m.header(120); !strings.Contains(h, "▸ all ▸") {
		t.Errorf("header %q lacks all", h)
	}
	if m.view.Atespace != "" || len(m.view.Actors.Items) != 14 {
		t.Errorf("view scope %q with %d actors, want all with 14", m.view.Atespace, len(m.view.Actors.Items))
	}
}

func TestEnterOnAtespaceScopes(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "ns")
	m = press(t, m, "enter")
	if m.table.res != resAtespaces {
		t.Fatalf("res %v, want atespaces", m.table.res)
	}
	for i := 0; i < 3; i++ {
		if r, _ := m.table.selectedRow(); r.key == "support" {
			break
		}
		m = press(t, m, "j")
	}
	m = press(t, m, "enter")
	if m.screen != screenFloor || m.cfg.Atespace != "support" {
		t.Fatalf("screen %v scope %q, want floor scoped to support", m.screen, m.cfg.Atespace)
	}
	if m.view.Atespace != "support" || len(m.view.Actors.Items) != 8 {
		t.Errorf("view scope %q with %d actors", m.view.Atespace, len(m.view.Actors.Items))
	}
	if m = press(t, m, "esc"); m.screen != screenFloor {
		t.Error("esc left the floor")
	}
}

func TestSuspendFromTable(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "enter", "ctrl+s")
	if m.confirm == nil {
		t.Fatal("no prompt after s in the table")
	}
	if out := m.render(); !strings.Contains(out, "Suspend support/frontend-0? [y/N]") {
		t.Errorf("prompt not shown:\n%s", out)
	}
	m = press(t, m, "y")
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateSuspending {
		t.Errorf("state = %v, want SUSPENDING", got)
	}
	if a, _ := m.table.SelectedActor(); a.Name != "frontend-0" || a.State != substrate.StateSuspending {
		t.Errorf("table selected %s %v, want frontend-0 SUSPENDING", a.Name, a.State)
	}
	if m.screen != screenTable {
		t.Error("action left the table")
	}
}

func TestMarksSharedWithTable(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "builder-0")
	m = press(t, m, "space", "enter")
	for {
		if a, _ := m.table.SelectedActor(); a.Name == "builder-2" {
			break
		}
		m = press(t, m, "j")
	}
	m = press(t, m, "space")
	if got := len(m.floor.Marked()); got != 2 {
		t.Fatalf("marked %d, want 2", got)
	}
	m = press(t, m, "ctrl+s")
	if m.confirm == nil || !strings.Contains(m.confirm.Render(120), "Suspend 2 actors? [y/N]") {
		t.Fatal("no bulk prompt in the table")
	}
	m = press(t, m, "y")
	for _, n := range []string{"builder-0", "builder-2"} {
		if got := stateOf(t, h.c, n); got != substrate.StateSuspending {
			t.Errorf("%s: state %v, want SUSPENDING", n, got)
		}
	}
}

func TestTableReadOnlyBlocks(t *testing.T) {
	m, h := newActionApp(t, true)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "enter", "ctrl+s")
	if m.confirm != nil {
		t.Error("prompt opened in read-only mode")
	}
	if !strings.Contains(m.render(), "read-only mode") {
		t.Error("no read-only notice in the table")
	}
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateRunning {
		t.Errorf("state = %v", got)
	}
}

// markNames marks each named actor from the Floor.
func markNames(t *testing.T, m appModel, names ...string) appModel {
	t.Helper()
	for _, n := range names {
		m = selectName(t, m, n)
		m = press(t, m, "space")
	}
	return m
}

// openWorkerTable opens the actors table limited to the first worker (pool-a-0).
func openWorkerTable(t *testing.T, m appModel) appModel {
	t.Helper()
	m = press(t, m, ":")
	m = typeText(t, m, "workers")
	m = press(t, m, "enter", "enter")
	if !m.onActorsTable() || m.table.workerKey != "pool-a-0" {
		t.Fatalf("not on the pool-a-0 actors table: screen %v res %v worker %q", m.screen, m.table.res, m.table.workerKey)
	}
	return m
}

func TestBulkSuspendSkipsHiddenMarks(t *testing.T) {
	cases := []struct {
		name            string
		marks           []string
		narrow          func(*testing.T, appModel) appModel
		visible, hidden string
	}{
		{"floor filter", []string{"frontend-0", "frontend-1"}, func(t *testing.T, m appModel) appModel {
			m = press(t, m, "/")
			m = typeText(t, m, "frontend-0")
			return press(t, m, "enter")
		}, "frontend-0", "frontend-1"},
		{"worker table", []string{"builder-0", "builder-1"}, openWorkerTable, "builder-0", "builder-1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, h := newActionApp(t, false)
			m = markNames(t, m, c.marks...)
			m = c.narrow(t, m)
			if hd := m.header(160); !strings.Contains(hd, "2 marked") {
				t.Errorf("header %q lacks the mark count", hd)
			}
			m = press(t, m, "ctrl+s")
			if m.confirm == nil {
				t.Fatal("no prompt")
			}
			want := "Suspend " + refSpace(c.visible) + "/" + c.visible + "? (1 marked actor is hidden and not included) [y/N]"
			if got := m.confirm.Render(200); got != want {
				t.Errorf("prompt = %q, want %q", got, want)
			}
			m = press(t, m, "y")
			if got := stateOf(t, h.c, c.visible); got != substrate.StateSuspending {
				t.Errorf("%s: state %v, want SUSPENDING", c.visible, got)
			}
			if got := stateOf(t, h.c, c.hidden); got != substrate.StateRunning {
				t.Errorf("hidden %s: state %v, want RUNNING", c.hidden, got)
			}
			if !m.floor.IsMarked(substrate.Ref{Atespace: refSpace(c.hidden), Name: c.hidden}) {
				t.Errorf("hidden %s lost its mark", c.hidden)
			}
		})
	}
}

func TestBulkSuspendAllMarksHidden(t *testing.T) {
	cases := []struct {
		name   string
		mark   string
		narrow func(*testing.T, appModel) appModel
	}{
		{"floor filter", "frontend-1", func(t *testing.T, m appModel) appModel {
			m = press(t, m, "/")
			m = typeText(t, m, "frontend-0")
			return press(t, m, "enter")
		}},
		{"worker table", "builder-1", openWorkerTable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, h := newActionApp(t, false)
			m = markNames(t, m, c.mark)
			m = c.narrow(t, m)
			m = press(t, m, "ctrl+s")
			if m.confirm != nil {
				t.Fatalf("prompt opened: %q", m.confirm.Render(200))
			}
			if n := m.floor.notice; n != "marked actors are hidden; clear the filter or press esc to clear marks" {
				t.Errorf("notice = %q", n)
			}
			actors, _ := h.c.ListActors(context.Background(), "")
			for _, a := range actors {
				if a.State == substrate.StateSuspending {
					t.Errorf("%s suspended", a.Name)
				}
			}
		})
	}
}

func refSpace(name string) string {
	if strings.HasPrefix(name, "builder") {
		return "research"
	}
	return "support"
}

func TestMarkCountInHeader(t *testing.T) {
	m, _ := newActionApp(t, false)
	if strings.Contains(m.header(160), "marked") {
		t.Error("mark count shown with no marks")
	}
	m = markNames(t, m, "frontend-0", "builder-0", "router-1")
	if h := m.header(160); !strings.Contains(h, "3 marked") {
		t.Errorf("header %q lacks 3 marked", h)
	}
}

// scopeTo types ":atespace <s>" and presses enter without running the poll it starts.
func scopeTo(t *testing.T, m appModel, s string) (appModel, tea.Cmd) {
	t.Helper()
	m = press(t, m, ":")
	m = typeText(t, m, "atespace "+s)
	return update(t, m, key("enter"))
}

func TestScopeChangeHidesOldActors(t *testing.T) {
	for _, onTable := range []bool{false, true} {
		m, h := newActionApp(t, false)
		m = selectName(t, m, "frontend-0")
		m = press(t, m, "space")
		if onTable {
			m = press(t, m, "enter")
		}
		m, poll := scopeTo(t, m, "research")
		out := m.render()
		for _, old := range []string{"frontend", "router", "archive", "summarizer"} {
			if strings.Contains(out, old) {
				t.Errorf("table=%v: old-scope actor %s shown while loading:\n%s", onTable, old, out)
			}
		}
		if !strings.Contains(out, "loading research…") {
			t.Errorf("table=%v: no loading state:\n%s", onTable, out)
		}
		if len(m.floor.Marked()) != 0 {
			t.Errorf("table=%v: marks kept across a scope change", onTable)
		}
		for _, k := range []string{"ctrl+s", "r", "v", "space"} {
			m, _ = update(t, m, key(k))
			if m.confirm != nil {
				t.Fatalf("table=%v: %s opened a prompt while loading", onTable, k)
			}
		}
		if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateRunning {
			t.Errorf("table=%v: frontend-0 %v", onTable, got)
		}
		m = settle(t, m, poll)
		if m.view.Atespace != "research" || strings.Contains(m.render(), "loading research…") {
			t.Errorf("table=%v: matching view not shown", onTable)
		}
	}
}

func TestOldScopeViewDropped(t *testing.T) {
	m, h := newActionApp(t, false)
	old := m.view
	_, tick := lastPollInterval(t, h)
	m, inflight := update(t, m, tick) // a poll is now running
	if inflight == nil {
		t.Fatal("tick started no poll")
	}
	m, cmd := scopeTo(t, m, "research")
	if cmd != nil {
		t.Fatal("scope change started a second poll while one was running")
	}
	// The in-flight poll returns the old scope.
	m, next := update(t, m, viewMsg{view: old})
	out := m.render()
	if strings.Contains(out, "frontend") || !strings.Contains(out, "loading research…") {
		t.Errorf("old-scope view applied:\n%s", out)
	}
	if next == nil {
		t.Fatal("no poll for the new scope after the old view")
	}
	m = settle(t, m, next)
	if m.view.Atespace != "research" {
		t.Fatalf("view scope %q, want research", m.view.Atespace)
	}
	for _, a := range m.view.Actors.Items {
		if a.Atespace != "research" {
			t.Errorf("%v shown in research scope", a.Ref)
		}
	}
	if out := m.render(); !strings.Contains(out, "builder-0") || strings.Contains(out, "frontend") {
		t.Errorf("research view not shown:\n%s", out)
	}
}

func TestBulkPromptHiddenPlural(t *testing.T) {
	a := substrate.Actor{Ref: substrate.Ref{Atespace: "support", Name: "a"}, State: substrate.StateRunning}
	c := newConfirm(ActSuspend, []substrate.Actor{a, a, a})
	if got := c.Render(200); got != "Suspend 3 actors? [y/N]" {
		t.Errorf("no hidden: %q", got)
	}
	c.hidden = 2
	if got := c.Render(200); got != "Suspend 3 actors? (2 marked actors are hidden and not included) [y/N]" {
		t.Errorf("2 hidden: %q", got)
	}
}

func TestWorkersTableShowsUnavailableState(t *testing.T) {
	v := demoView(t)
	v.Workers.Items = slices.Clone(v.Workers.Items)
	v.Workers.Items[0].State = substrate.WorkerUnavailable
	row := lineWith(t, newTestTable(resWorkers, v, "", "").Render(160, 30), v.Workers.Items[0].Name)
	if !strings.Contains(row, "UNAVAILABLE") {
		t.Errorf("row %q lacks UNAVAILABLE", row)
	}
}

func TestWorkersTableUsageDashWhenMetricsUnavailable(t *testing.T) {
	for _, kind := range []substrate.ErrKind{substrate.ErrNotFound, substrate.ErrPermission} {
		v := demoView(t)
		v.Usage = substrate.Part[map[string]substrate.Usage]{Err: &substrate.Error{Kind: kind, Msg: "metrics unavailable"}}
		out := newTestTable(resWorkers, v, "", "").Render(160, 30)
		for _, w := range v.Workers.Items {
			cells := strings.Fields(ansi.Strip(lineWith(t, out, w.Name)))
			if last := cells[len(cells)-1]; last != "—" {
				t.Errorf("kind %d: %s usage cell = %q, want —", kind, w.Name, last)
			}
		}
	}
}
