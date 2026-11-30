package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// removals are the RemoveWorker calls recorded by poolRecorder.
func (h poolHarness) removals() []string {
	var out []string
	for _, c := range h.calls() {
		if strings.HasPrefix(c, "remove ") {
			out = append(out, c)
		}
	}
	return out
}

// withEmptyWorker adds pool-a-3, with no actor, to the demo cluster, starts
// it and polls, with the pools listed again.
func withEmptyWorker(t *testing.T, m appModel, h poolHarness) appModel {
	t.Helper()
	if err := h.c.ScalePool(context.Background(), "ate-system", "pool-a", 3, 4); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(5 * time.Second)
	return repoll(t, m)
}

// repoll polls at once, with the pools listed again.
func repoll(t *testing.T, m appModel) appModel {
	t.Helper()
	m.poller.RefreshPools()
	m, _ = update(t, m, pollMsg{gen: m.pollGen})
	return settle(t, m, m.pollCmd())
}

// onWorker opens the workers table with name selected.
func onWorker(t *testing.T, m appModel, name string) appModel {
	t.Helper()
	m = press(t, m, "w")
	if !m.table.Select(name) {
		t.Fatalf("no worker %s", name)
	}
	return m
}

func workerOf(t *testing.T, m appModel, name string) substrate.Worker {
	t.Helper()
	for _, w := range m.view.Workers.Items {
		if w.Name == name {
			return w
		}
	}
	t.Fatalf("no worker %s in the view", name)
	return substrate.Worker{}
}

// openDelete opens the delete dialog on the empty worker pool-a-3.
func openDelete(t *testing.T, readOnly bool, fail error, deny ...string) (appModel, poolHarness) {
	t.Helper()
	m, h := newPoolApp(t, readOnly, fail, deny...)
	m = withEmptyWorker(t, m, h)
	m = onWorker(t, m, "pool-a-3")
	m = press(t, m, "ctrl+d")
	if m.remove == nil {
		t.Fatalf("ctrl+d on an empty worker opened no dialog; notice %q", m.floor.notice)
	}
	return m, h
}

func removeText(m appModel) string {
	title, body := m.remove.Dialog()
	return title + "\n" + body
}

func TestDeleteWorkerOnlyOnWorkersTable(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = withEmptyWorker(t, m, h)
	check := func(where, notice string) {
		t.Helper()
		m = press(t, m, "ctrl+d")
		if m.remove != nil || m.confirm != nil || m.scale != nil {
			t.Errorf("ctrl+d on %s opened a worker dialog", where)
		}
		switch {
		case notice == "" && (m.del == nil || m.del.kind != substrate.KindActor):
			t.Errorf("ctrl+d on %s: want the delete-actor dialog, notice %q", where, m.floor.notice)
		case notice != "" && (m.del != nil || m.floor.notice != notice):
			t.Errorf("ctrl+d on %s: dialog %v notice %q, want %q", where, m.del != nil, m.floor.notice, notice)
		}
		m = press(t, m, "esc")
	}
	// On the Floor and the actors table ctrl+d deletes an actor.
	check("the Floor", "")
	m = press(t, m, "p")
	check("the Pulse", noticeTablesFirst)
	for _, k := range []struct{ key, notice string }{{"o", noticeDeleteWorkerWhere}, {"a", ""}} {
		m = press(t, m, k.key)
		check(m.table.res.String(), k.notice)
	}
	m = onWorker(t, m, "pool-a-3")
	m = press(t, m, "y", "ctrl+d")
	if m.remove != nil {
		t.Error("ctrl+d in the YAML view opened a dialog")
	}
	if got := h.removals(); len(got) != 0 {
		t.Errorf("removals = %v", got)
	}
}

func TestDeleteWorkerWithActorsRefused(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = onWorker(t, m, "pool-a-0")
	m = press(t, m, "ctrl+d")
	if want := "pool-a-0 has 4 actors; suspend or move them first (enter lists them)"; m.remove != nil || m.floor.notice != want {
		t.Errorf("dialog %v, notice %q, want %q", m.remove != nil, m.floor.notice, want)
	}
	if got := h.removals(); len(got) != 0 {
		t.Errorf("removals = %v", got)
	}
}

func TestDeleteWorkerActorCounts(t *testing.T) {
	for _, c := range []struct {
		name     string
		alloc    int32
		assigned int
		want     string
	}{
		{"allocation only", 2, 0, "pool-a-3 has 2 actors; suspend or move them first (enter lists them)"},
		{"assignment only", 0, 1, "pool-a-3 has 1 actor; suspend or move them first (enter lists them)"},
		{"more assigned", 1, 3, "pool-a-3 has 3 actors; suspend or move them first (enter lists them)"},
		{"more allocated", 5, 1, "pool-a-3 has 5 actors; suspend or move them first (enter lists them)"},
	} {
		m, h := newPoolApp(t, false, nil)
		m = withEmptyWorker(t, m, h)
		v := m.view
		v.Workers.Items = append([]substrate.Worker(nil), v.Workers.Items...)
		for i := range v.Workers.Items {
			if v.Workers.Items[i].Name == "pool-a-3" {
				v.Workers.Items[i].Allocated.Actors = c.alloc
			}
		}
		v.Actors.Items = append([]substrate.Actor(nil), v.Actors.Items...)
		for i := 0; i < c.assigned; i++ {
			v.Actors.Items = append(v.Actors.Items, substrate.Actor{
				Ref: substrate.Ref{Atespace: "support", Name: "extra-" + string(rune('a'+i))}, State: substrate.StateRunning,
				Assignment: &substrate.Assignment{Worker: "pool-a-3", Namespace: "ate-system", Pool: "pool-a"}})
		}
		m, _ = update(t, m, viewMsg{view: v})
		m = onWorker(t, m, "pool-a-3")
		m = press(t, m, "ctrl+d")
		if m.remove != nil || m.floor.notice != c.want {
			t.Errorf("%s: dialog %v, notice %q, want %q", c.name, m.remove != nil, m.floor.notice, c.want)
		}
		if got := h.removals(); len(got) != 0 {
			t.Errorf("%s: removals = %v", c.name, got)
		}
	}
}

func TestDeleteWorkerActorsUnavailable(t *testing.T) {
	const want = "cannot confirm pool-a-3 is empty: actors unavailable"
	// Denied.
	m, h := newPoolApp(t, false, nil, "can_list_actors")
	m = withEmptyWorker(t, m, h)
	m = onWorker(t, m, "pool-a-3")
	m = press(t, m, "ctrl+d")
	if m.remove != nil || m.floor.notice != want {
		t.Errorf("denied: dialog %v, notice %q", m.remove != nil, m.floor.notice)
	}
	// Stale, and disconnected.
	for _, mod := range []func(*substrate.View){
		func(v *substrate.View) {
			v.Actors.Err = &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "unavailable"}
		},
		func(v *substrate.View) { v.Down = true },
	} {
		m, h := newPoolApp(t, false, nil)
		m = withEmptyWorker(t, m, h)
		v := m.view
		mod(&v)
		m, _ = update(t, m, viewMsg{view: v})
		m = onWorker(t, m, "pool-a-3")
		m = press(t, m, "ctrl+d")
		if m.remove != nil || m.floor.notice != want {
			t.Errorf("dialog %v, notice %q, want %q", m.remove != nil, m.floor.notice, want)
		}
		if got := h.removals(); len(got) != 0 {
			t.Errorf("removals = %v", got)
		}
	}
	if got := h.removals(); len(got) != 0 {
		t.Errorf("removals = %v", got)
	}
}

func TestDeleteWorkerPoolsUnavailable(t *testing.T) {
	m, h := newPoolApp(t, false, nil, demo.DenyListPools)
	m = withEmptyWorker(t, m, h)
	m = onWorker(t, m, "pool-a-3")
	m = press(t, m, "ctrl+d")
	if want := "cannot delete pool-a-3: pools unavailable: permission denied (list workerpools.ate.dev)"; m.remove != nil || m.floor.notice != want {
		t.Errorf("denied pools: dialog %v, notice %q, want %q", m.remove != nil, m.floor.notice, want)
	}

	n, nh := newActionApp(t, false) // no pool source
	if err := nh.c.ScalePool(context.Background(), "ate-system", "pool-a", 3, 4); err != nil {
		t.Fatal(err)
	}
	nh.clock.Advance(5 * time.Second)
	n = repoll(t, n)
	n = onWorker(t, n, "pool-a-3")
	n = press(t, n, "ctrl+d")
	if want := "cannot delete pool-a-3: pools unavailable: no Kubernetes client"; n.remove != nil || n.floor.notice != want {
		t.Errorf("no pool source: dialog %v, notice %q, want %q", n.remove != nil, n.floor.notice, want)
	}

	// The worker's pool is not among those listed.
	o, oh := newPoolApp(t, false, nil)
	o = withEmptyWorker(t, o, oh)
	v := o.view
	v.Workers.Items = append([]substrate.Worker(nil), v.Workers.Items...)
	for i := range v.Workers.Items {
		if v.Workers.Items[i].Name == "pool-a-3" {
			v.Workers.Items[i].Pool = "other"
		}
	}
	o, _ = update(t, o, viewMsg{view: v})
	o = onWorker(t, o, "pool-a-3")
	o = press(t, o, "ctrl+d")
	if want := "cannot delete pool-a-3: no pool ate-system/other found"; o.remove != nil || o.floor.notice != want {
		t.Errorf("unknown pool: dialog %v, notice %q, want %q", o.remove != nil, o.floor.notice, want)
	}
	if got := append(h.removals(), oh.removals()...); len(got) != 0 {
		t.Errorf("removals = %v", got)
	}
}

func TestDeleteWorkerDialog(t *testing.T) {
	m, h := openDelete(t, false, nil)
	pod := workerOf(t, m, "pool-a-3").Pod
	d := removeText(m)
	for _, s := range []string{
		"<Delete worker>",
		"pod " + pod,
		"ate-system/pool-a",
		"4 → 3",
		"The pod is removed and the pool shrinks by one. This cannot be undone from kates.",
		"Type the pod name to confirm:",
	} {
		if !strings.Contains(d, s) {
			t.Errorf("dialog lacks %q:\n%s", s, d)
		}
	}
	if out := m.render(); !strings.Contains(out, "Delete worker") || !strings.Contains(out, "The pod is removed and the pool shrinks by one.") {
		t.Errorf("dialog not drawn:\n%s", out)
	}
	for _, wrong := range []string{pod[:len(pod)-1], strings.ToUpper(pod), pod + "0", "pool-a-0", "pool-a-3"} {
		m = typeText(t, m, wrong)
		m = press(t, m, "enter")
		if m.remove == nil {
			t.Fatalf("%q: enter closed the dialog", wrong)
		}
		if m.remove.input != "" {
			t.Errorf("%q: input kept after a mismatch: %q", wrong, m.remove.input)
		}
	}
	if got := h.removals(); len(got) != 0 {
		t.Errorf("a mismatched name removed: %v", got)
	}
	m = typeText(t, m, workerOf(t, m, "pool-a-3").Pod)
	m = press(t, m, "esc")
	if m.remove != nil {
		t.Fatal("esc did not close the dialog")
	}
	if got := h.removals(); len(got) != 0 {
		t.Errorf("esc removed: %v", got)
	}
}

func TestDeleteWorkerConfirm(t *testing.T) {
	m, h := openDelete(t, false, nil)
	pod := workerOf(t, m, "pool-a-3").Pod
	m = typeText(t, m, pod+"3")
	m = press(t, m, "backspace")
	m, cmd := update(t, m, key("enter"))
	if m.remove != nil {
		t.Fatal("enter with the name did not close the dialog")
	}
	if m.floor.notice != "deleting pool-a-3…" {
		t.Errorf("progress notice = %q", m.floor.notice)
	}
	if got := h.removals(); len(got) != 0 {
		t.Fatal("removed before the command ran")
	}
	m = settle(t, m, cmd)
	if got := h.removals(); len(got) != 1 || got[0] != "remove ate-system/pool-a "+pod+" from 4" {
		t.Fatalf("removals = %v, want exactly one of %s from 4", got, pod)
	}
	if want := "deleting pool-a-3; ate-system/pool-a 4 → 3"; m.floor.notice != want || m.floor.noticeErr {
		t.Errorf("notice = %q (err %v), want %q", m.floor.notice, m.floor.noticeErr, want)
	}
	if p := m.view.Pools.Items; len(p) != 1 || p[0].Desired != 3 {
		t.Errorf("pools after the removal = %+v, want listed again with 3 desired", p)
	}
	if w := workerOf(t, m, "pool-a-3"); w.State != substrate.WorkerDraining {
		t.Errorf("pool-a-3 = %v, want DRAINING", w.State)
	}
	h.clock.Advance(4 * time.Second)
	m = repoll(t, m)
	for _, w := range m.view.Workers.Items {
		if w.Name == "pool-a-3" {
			t.Error("pool-a-3 still listed after its pod stopped")
		}
	}
	for _, a := range m.view.Actors.Items {
		if a.State == substrate.StateCrashed && a.CrashMessage == "worker pod went away while hosting the actor" {
			t.Errorf("%s crashed: the worker was not empty", a.Ref)
		}
	}
}

func TestDeleteWorkerFailure(t *testing.T) {
	fail := &substrate.Error{Kind: substrate.ErrPermission, Msg: "patching pods in ate-system is forbidden \x1b[31m"}
	m, h := openDelete(t, false, fail)
	m = typeText(t, m, workerOf(t, m, "pool-a-3").Pod)
	m = press(t, m, "enter")
	if len(h.removals()) != 1 {
		t.Errorf("removals = %v", h.removals())
	}
	if want := "pool-a-3: patching pods in ate-system is forbidden"; m.floor.notice != want || !m.floor.noticeErr {
		t.Errorf("notice = %q (err %v), want %q as an error", m.floor.notice, m.floor.noticeErr, want)
	}
	m = press(t, m, "w")
	if w := workerOf(t, m, "pool-a-3"); w.State != substrate.WorkerActive {
		t.Errorf("pool-a-3 = %v after a failed removal", w.State)
	}
}

func TestDeleteWorkerRecheckRefusesNewActor(t *testing.T) {
	m, h := openDelete(t, false, nil)
	// While the dialog is open an actor is placed on the empty worker: the
	// least loaded one.
	if err := h.c.ResumeActor(context.Background(), substrate.Ref{Atespace: "support", Name: "summarizer-1"}); err != nil {
		t.Fatal(err)
	}
	m = typeText(t, m, workerOf(t, m, "pool-a-3").Pod)
	m = press(t, m, "enter")
	if got := h.removals(); len(got) != 0 {
		t.Fatalf("removed a worker that has an actor: %v", got)
	}
	if want := "pool-a-3 has 1 actor; suspend or move them first (enter lists them)"; m.floor.notice != want || !m.floor.noticeErr {
		t.Errorf("notice = %q (err %v), want %q as an error", m.floor.notice, m.floor.noticeErr, want)
	}
	if got := stateOf(t, h.c, "summarizer-1"); got == substrate.StateCrashed {
		t.Error("the actor crashed")
	}
}

// switchableActors fails ListActors while *fail is set.
type switchableActors struct {
	*demo.Cluster
	fail *bool
}

func (s switchableActors) ListActors(ctx context.Context, atespace string) ([]substrate.Actor, error) {
	if *s.fail {
		return nil, &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_list_actors"}
	}
	return s.Cluster.ListActors(ctx, atespace)
}

func TestDeleteWorkerRecheckNeedsActors(t *testing.T) {
	fail := false
	h := poolHarness{mu: &sync.Mutex{}, scales: &[]string{}}
	m, ah := newActionAppConfig(t, func(c *demo.Cluster) substrate.Client {
		return switchableActors{Cluster: c, fail: &fail}
	}, func(cfg *Config, c *demo.Cluster) {
		cfg.Pools = poolRecorder{Cluster: c, mu: h.mu, scales: h.scales}
	}, false)
	h.actionHarness = ah
	m = withEmptyWorker(t, m, h)
	m = onWorker(t, m, "pool-a-3")
	m = press(t, m, "ctrl+d")
	if m.remove == nil {
		t.Fatalf("no dialog: %q", m.floor.notice)
	}
	fail = true
	m = typeText(t, m, workerOf(t, m, "pool-a-3").Pod)
	m = press(t, m, "enter")
	if got := h.removals(); len(got) != 0 {
		t.Fatalf("removed without a fresh actor list: %v", got)
	}
	if want := "cannot confirm pool-a-3 is empty: actors unavailable"; m.floor.notice != want || !m.floor.noticeErr {
		t.Errorf("notice = %q (err %v), want %q", m.floor.notice, m.floor.noticeErr, want)
	}
}

func TestDeleteWorkerReadOnly(t *testing.T) {
	m, h := newPoolApp(t, true, nil)
	m = withEmptyWorker(t, m, h)
	m = onWorker(t, m, "pool-a-3")
	for _, hn := range m.hints() {
		if hn.Key == "ctrl+d" && hn.Enabled {
			t.Error("<ctrl+d> enabled in read-only mode")
		}
	}
	m = press(t, m, "ctrl+d")
	if m.remove != nil || m.floor.notice != "read-only mode" {
		t.Errorf("dialog %v, notice %q", m.remove != nil, m.floor.notice)
	}
	if got := h.removals(); len(got) != 0 {
		t.Errorf("removals = %v", got)
	}

	rw, rh := newPoolApp(t, false, nil)
	rw = withEmptyWorker(t, rw, rh)
	rw = onWorker(t, rw, "pool-a-3")
	found := false
	for _, hn := range rw.hints() {
		found = found || (hn.Key == "ctrl+d" && hn.Label == "Delete" && hn.Enabled)
	}
	if !found || !strings.Contains(rw.render(), "<ctrl+d> Delete") {
		t.Errorf("<ctrl+d> Delete not offered on the workers table:\n%s", rw.render())
	}
}

func TestDeleteWorkerDialogCapturesKeys(t *testing.T) {
	m, h := openDelete(t, false, nil)
	keys := []string{"q", "a", "w", "o", "p", "y", "e", "l", "+", "/", ":", "?", "s", "t", "r", "v", "0", "1", "ctrl+s", "ctrl+d", "space", "tab", "left", "up", "down"}
	for _, k := range keys {
		var cmd tea.Cmd
		m, cmd = update(t, m, key(k))
		if cmd != nil {
			if _, quit := cmd().(tea.QuitMsg); quit {
				t.Fatalf("%s quit with the dialog open", k)
			}
		}
		if m.remove == nil || m.input != nil || m.help || m.viewer != nil || m.scale != nil || m.confirm != nil ||
			m.screen != screenTable || m.table.res != resWorkers || m.cfg.Atespace != "" {
			t.Fatalf("%s acted with the dialog open", k)
		}
	}
	if got := h.calls(); len(got) != 0 {
		t.Errorf("calls = %v", got)
	}
	if !strings.HasPrefix(m.remove.input, "qawopyel+/:?strv01") {
		t.Errorf("typed text = %q", m.remove.input)
	}
}

func TestDeleteWorkerTooSmall(t *testing.T) {
	m, h := openDelete(t, false, nil)
	m = typeText(t, m, workerOf(t, m, "pool-a-3").Pod)
	m, _ = update(t, m, size(50, 10))
	m = press(t, m, "enter", "q")
	if m.remove == nil || len(h.removals()) != 0 {
		t.Errorf("a key acted on a dialog that cannot be seen: open %v, removals %v", m.remove != nil, h.removals())
	}
	m = press(t, m, "esc")
	if m.remove != nil {
		t.Error("esc did not close the dialog on a small screen")
	}
}

func TestDeleteWorkerDialogClosesWhenWorkerGone(t *testing.T) {
	m, h := openDelete(t, false, nil)
	pod := workerOf(t, m, "pool-a-3").Pod
	if err := h.c.RemoveWorker(context.Background(), "ate-system", "pool-a", pod, 4); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(4 * time.Second)
	m = repoll(t, m)
	if m.remove != nil {
		t.Error("the dialog stayed open for a worker that is gone")
	}
	if m.floor.notice != "pool-a-3 is gone" {
		t.Errorf("notice = %q", m.floor.notice)
	}
}

func TestHelpNamesDeleteWorker(t *testing.T) {
	if !strings.Contains(helpBody(), "ctrl+d") || !strings.Contains(helpBody(), "delete an empty worker (type the name)") {
		t.Errorf("help lacks ctrl+d:\n%s", helpBody())
	}
	m, _ := newPoolApp(t, false, nil)
	m, _ = update(t, m, size(140, 40))
	m = press(t, m, "?")
	if out := m.render(); !strings.Contains(out, "delete an empty worker") {
		t.Errorf("help dialog does not show ctrl+d:\n%s", out)
	}
}
