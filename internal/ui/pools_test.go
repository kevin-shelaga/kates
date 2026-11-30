package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// poolRecorder is the demo cluster's pool source, recording every scale and
// every removal.
type poolRecorder struct {
	*demo.Cluster
	mu     *sync.Mutex
	scales *[]string
	fail   error // returned by ScalePool and RemoveWorker instead, when set
}

func (p poolRecorder) RemoveWorker(ctx context.Context, ns, name, pod string, from int32) error {
	p.mu.Lock()
	*p.scales = append(*p.scales, fmt.Sprintf("remove %s/%s %s from %d", ns, name, pod, from))
	p.mu.Unlock()
	if p.fail != nil {
		return p.fail
	}
	return p.Cluster.RemoveWorker(ctx, ns, name, pod, from)
}

func (p poolRecorder) ScaleDownPool(ctx context.Context, ns, name string, from int32, pods []string) error {
	p.mu.Lock()
	*p.scales = append(*p.scales, fmt.Sprintf("down %s/%s from %d %v", ns, name, from, pods))
	p.mu.Unlock()
	if p.fail != nil {
		return p.fail
	}
	return p.Cluster.ScaleDownPool(ctx, ns, name, from, pods)
}

func (p poolRecorder) ScalePool(ctx context.Context, ns, name string, from, to int32) error {
	p.mu.Lock()
	*p.scales = append(*p.scales, fmt.Sprintf("%s/%s %d→%d", ns, name, from, to))
	p.mu.Unlock()
	if p.fail != nil {
		return p.fail
	}
	return p.Cluster.ScalePool(ctx, ns, name, from, to)
}

type poolHarness struct {
	actionHarness
	mu     *sync.Mutex
	scales *[]string
}

func (h poolHarness) calls() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), *h.scales...)
}

// newPoolApp is newActionApp with the demo cluster as the pool source too,
// recording every scale. It opens on the Floor.
func newPoolApp(t *testing.T, readOnly bool, fail error, deny ...string) (appModel, poolHarness) {
	t.Helper()
	h := poolHarness{mu: &sync.Mutex{}, scales: &[]string{}}
	m, ah := newActionAppConfig(t, nil, func(cfg *Config, c *demo.Cluster) {
		cfg.Pools = poolRecorder{Cluster: c, mu: h.mu, scales: h.scales, fail: fail}
	}, readOnly, deny...)
	h.actionHarness = ah
	return m, h
}

func TestPoolsOpen(t *testing.T) {
	for _, keys := range [][]string{{"o"}, {":", "p", "o", "o", "l", "s", "enter"}} {
		m, _ := newPoolApp(t, false, nil)
		m = press(t, m, keys...)
		if m.screen != screenTable || m.table.res != resPools {
			t.Errorf("%v: screen %v res %v", keys, m.screen, m.table.res)
		}
	}
	for _, alias := range []string{"pool", "workerpools", "workerpool", "wp", "po", "POOLS"} {
		m, _ := newPoolApp(t, false, nil)
		m = press(t, m, ":")
		m = typeText(t, m, alias)
		m = press(t, m, "enter")
		if m.screen != screenTable || m.table.res != resPools {
			t.Errorf(":%s: screen %v res %v", alias, m.screen, m.table.res)
		}
	}
	m, _ := newPoolApp(t, false, nil)
	m = press(t, m, ":")
	m = typeText(t, m, "pools support")
	m = press(t, m, "enter")
	if m.floor.notice != "pools takes no atespace" || m.screen != screenFloor {
		t.Errorf("pools support: notice %q screen %v", m.floor.notice, m.screen)
	}
}

func TestPoolsCommandSuggestion(t *testing.T) {
	for in, want := range map[string]string{"poo": "pools", "workerp": "workerpools", "wp": "", "p": "pulse", "wo": "workers"} {
		if got := completion(in, nil); got != want {
			t.Errorf("completion(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"poo": "pools", "workerp": "pools", "wo": "workers", "work": "workers", "p": "pulse", "pu": "pulse"} {
		got, err := parseCommand(in)
		if err != nil || got.cmd != want {
			t.Errorf("parseCommand(%q) = %+v, %v; want %s", in, got, err, want)
		}
	}
}

func TestPoolsRows(t *testing.T) {
	m, _ := newPoolApp(t, false, nil)
	m = press(t, m, "o")
	want := []string{"POOL", "NAMESPACE", "DESIRED", "READY", "WORKERS", "ACTORS", "CPU", "MEM", "SANDBOX", "IMAGE", "AGE"}
	if strings.Join(m.table.columns, " ") != strings.Join(want, " ") {
		t.Fatalf("columns = %v", m.table.columns)
	}
	if len(m.table.rows) != 1 {
		t.Fatalf("rows = %+v", m.table.rows)
	}
	actors := 0
	for _, a := range m.view.Actors.Items {
		if a.Assignment != nil && a.Assignment.Namespace == "ate-system" && a.Assignment.Pool == "pool-a" {
			actors++
		}
	}
	got := m.table.rows[0].cells
	// The pool is 30 days older than the demo's clock; the view is taken on
	// the wall clock, so its age is measured from the view's time.
	created := testNow.Add(-30 * 24 * time.Hour)
	if p := m.view.Pools.Items[0]; !p.Created.Equal(created) {
		t.Errorf("pool created %v, want %v", p.Created, created)
	}
	wantCells := []string{"pool-a", "ate-system", "3", "3/3", "2/3", fmt.Sprint(actors), "4/8", "16Gi/32Gi", "gvisor", "registry.example/ate-worker:v1.0.0", age(m.view.Taken, created)}
	if strings.Join(got, "|") != strings.Join(wantCells, "|") {
		t.Errorf("row = %q, want %q", got, wantCells)
	}
	out := m.render()
	for _, s := range []string{"pools[1]", "pool-a", "<enter> Workers", "<o> Pools"} {
		if !strings.Contains(out, s) {
			t.Errorf("render lacks %q:\n%s", s, out)
		}
	}
	m = press(t, m, "/")
	m = typeText(t, m, "nomatch")
	m = press(t, m, "enter")
	if len(m.table.rows) != 0 || !strings.Contains(m.render(), "no matching pools") {
		t.Errorf("filter: %d rows", len(m.table.rows))
	}
}

func TestPoolsWorkersColumnCountsPerPool(t *testing.T) {
	v := substrate.View{
		Pools: substrate.Part[substrate.Pool]{Items: []substrate.Pool{
			{Namespace: "a", Name: "p", Desired: 2, Ready: 1, Image: "img@sha256:0123456789abcdef0123456789abcdef",
				Compute: substrate.Compute{CPURequest: "500m", MemLimit: "8Gi\x1b[31m"}},
			{Namespace: "b", Name: "p", Desired: 1},
		}},
		Workers: substrate.Part[substrate.Worker]{Items: []substrate.Worker{
			{Name: "w1", Namespace: "a", Pool: "p", State: substrate.WorkerActive},
			{Name: "w2", Namespace: "a", Pool: "p", State: substrate.WorkerUnavailable},
			{Name: "w3", Namespace: "b", Pool: "p", State: substrate.WorkerActive},
			{Name: "w4", Namespace: "a", Pool: "other", State: substrate.WorkerActive},
		}},
		Actors: substrate.Part[substrate.Actor]{Items: []substrate.Actor{
			{Ref: substrate.Ref{Atespace: "x", Name: "1"}, Assignment: &substrate.Assignment{Worker: "w1", Namespace: "a", Pool: "p"}},
			{Ref: substrate.Ref{Atespace: "x", Name: "2"}, Assignment: &substrate.Assignment{Worker: "w3", Namespace: "b", Pool: "p"}},
			{Ref: substrate.Ref{Atespace: "x", Name: "3"}, Assignment: &substrate.Assignment{Worker: "w3", Namespace: "b", Pool: "p"}},
			{Ref: substrate.Ref{Atespace: "x", Name: "4"}},
		}},
	}
	tb := newTable(resPools)
	tb.SetView(v, "", "")
	if len(tb.rows) != 2 {
		t.Fatalf("rows = %+v", tb.rows)
	}
	a, b := tb.rows[0].cells, tb.rows[1].cells
	if a[4] != "1/2" || a[5] != "1" || a[3] != "1/2" || a[6] != "500m/—" || a[7] != "—/8Gi" || a[8] != "—" || a[9] != "img@sha256:0123456789ab" || a[10] != "—" {
		t.Errorf("a/p = %q", a)
	}
	if b[4] != "1/1" || b[5] != "2" || b[6] != "—" || b[7] != "—" {
		t.Errorf("b/p = %q", b)
	}
}

func TestPoolsEnterOpensItsWorkers(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	// Another pool's worker must not be listed.
	if err := h.c.ScalePool(context.Background(), "ate-system", "pool-a", 3, 4); err != nil {
		t.Fatal(err)
	}
	m, _ = update(t, m, pollMsg{gen: m.pollGen})
	m = settle(t, m, m.pollCmd())
	m = press(t, m, "o", "enter")
	if m.screen != screenTable || m.table.res != resWorkers || m.table.pool != "ate-system/pool-a" {
		t.Fatalf("enter: res %v pool %q", m.table.res, m.table.pool)
	}
	if len(m.table.rows) != 4 {
		t.Errorf("%d workers, want the pool's 4", len(m.table.rows))
	}
	if c := m.crumbs(); c[len(c)-1] != "workers ate-system/pool-a" {
		t.Errorf("crumbs = %v", c)
	}
	m = press(t, m, "esc")
	if m.table.res != resPools {
		t.Errorf("esc went to %v", m.table.res)
	}
	m = press(t, m, "w")
	if m.table.pool != "" {
		t.Error("w kept the pool limit")
	}
}

func TestWorkerRowsLimitedToPool(t *testing.T) {
	v := substrate.View{Workers: substrate.Part[substrate.Worker]{Items: []substrate.Worker{
		{Name: "w1", Namespace: "a", Pool: "p"},
		{Name: "w2", Namespace: "b", Pool: "p"},
		{Name: "w3", Namespace: "a", Pool: "q"},
	}}}
	tb := newTable(resWorkers)
	tb.pool = "a/p"
	tb.SetView(v, "", "")
	if len(tb.rows) != 1 || tb.rows[0].key != "w1" {
		t.Errorf("rows = %+v", tb.rows)
	}
}

func TestPoolsYAML(t *testing.T) {
	m, _ := newPoolApp(t, false, nil)
	m = press(t, m, "o", "y")
	if m.viewer == nil || m.viewer.kind != substrate.KindPool || !m.viewer.loaded {
		t.Fatalf("viewer = %+v", m.viewer)
	}
	out := m.render()
	for _, s := range []string{"yaml(ate-system/pool-a)", "kind: WorkerPool", "apiVersion: ate.dev/v1", "<e> Resources"} {
		if !strings.Contains(out, s) {
			t.Errorf("YAML view lacks %q:\n%s", s, out)
		}
	}
}

func TestPoolsUnavailable(t *testing.T) {
	m, _ := newPoolApp(t, false, nil, demo.DenyListPools)
	m = press(t, m, "o")
	if out := m.render(); !strings.Contains(out, "pools unavailable: permission denied (list workerpools.ate.dev)") {
		t.Errorf("denied pools:\n%s", out)
	}
	if m.view.Actors.Err != nil || m.view.Workers.Err != nil || len(m.view.Actors.Items) == 0 {
		t.Error("a denied pool listing affected actors or workers")
	}
	if s := m.status(); strings.Contains(s, "stale") {
		t.Errorf("status = %q: a pool listing that fails is not a stale view", s)
	}

	n, _ := newActionApp(t, false) // no pool source
	n = press(t, n, "o")
	if out := n.render(); !strings.Contains(out, "pools unavailable: no Kubernetes client") {
		t.Errorf("no pool source:\n%s", out)
	}
}

func TestPulseShowsPools(t *testing.T) {
	m, _ := newPoolApp(t, false, nil)
	m = press(t, m, "p")
	if out := m.render(); !strings.Contains(out, "pools 1 · 3/3 ready") {
		t.Errorf("Pulse lacks the pools figure:\n%s", out)
	}
	// The figure is not a row to select: enter on the panel opens workers.
	for m.pulse.focus != panelWorkers {
		m = press(t, m, "tab")
	}
	m = press(t, m, "enter")
	if m.screen != screenTable || m.table.res != resWorkers || m.table.pool != "" {
		t.Errorf("enter on the workers panel: %v %v %q", m.screen, m.table.res, m.table.pool)
	}

	n, _ := newActionApp(t, false) // no pool source
	n = press(t, n, "p")
	if out := n.render(); strings.Contains(out, "pools ") {
		t.Errorf("Pulse shows pools without a pool source:\n%s", out)
	}
}

// openScale opens the scale dialog on the first pool with key k.
func openScale(t *testing.T, m appModel, k string) appModel {
	t.Helper()
	m = press(t, m, "o", k)
	if m.scale == nil {
		t.Fatalf("%s on a pool opened no dialog; notice %q", k, m.floor.notice)
	}
	return m
}

func dialogText(m appModel) string {
	title, body := m.scale.Dialog()
	return title + "\n" + body
}

// scaleUps are the ScalePool calls recorded by poolRecorder.
func (h poolHarness) scaleUps() []string {
	var out []string
	for _, c := range h.calls() {
		if !strings.HasPrefix(c, "remove ") && !strings.HasPrefix(c, "down ") && !strings.HasPrefix(c, "resources ") {
			out = append(out, c)
		}
	}
	return out
}

// withEmptyWorkers scales pool-a from 3 up to 3+n in the demo cluster,
// starts the new workers, which have no actor, and polls.
func withEmptyWorkers(t *testing.T, m appModel, h poolHarness, n int32) appModel {
	t.Helper()
	if err := h.c.ScalePool(context.Background(), "ate-system", "pool-a", 3, 3+n); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(5 * time.Second)
	return repoll(t, m)
}

func TestScaleKeysPrefill(t *testing.T) {
	for k, want := range map[string]string{"+": "Replicas: [4]   3 → 4", "=": "Replicas: [3]   3 → 3"} {
		n, _ := newPoolApp(t, false, nil)
		n = openScale(t, n, k)
		if d := dialogText(n); !strings.Contains(d, want) || !strings.Contains(d, "<Scale pool>") || !strings.Contains(d, "Pool: ate-system/pool-a") {
			t.Errorf("%s: dialog\n%s\nwant %q", k, d, want)
		}
	}
	n, h := newPoolApp(t, false, nil)
	n = withEmptyWorkers(t, n, h, 1)
	n = openScale(t, n, "-")
	if d := dialogText(n); !strings.Contains(d, "Replicas: [3]   4 → 3") || !strings.Contains(d, "1 worker will be removed") {
		t.Errorf("-: dialog\n%s", d)
	}
	for _, c := range []struct {
		key     string
		desired int32
		want    int32
	}{{"+", 3, 4}, {"-", 3, 2}, {"=", 3, 3}, {"-", 0, 0}, {"+", 1000, 1000}} {
		if got := prefill(c.key, c.desired); got != c.want {
			t.Errorf("prefill(%s, %d) = %d, want %d", c.key, c.desired, got, c.want)
		}
	}
}

func TestScaleDialogEditing(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openScale(t, m, "=")
	steps := []struct {
		key  string
		want string
	}{
		{"7", "Replicas: [7]   3 → 7"}, // the first digit replaces the count
		{"", "4 workers will be added"},
		{"backspace", "Replicas: []   3 → ?"},
		{"1", "Replicas: [1]   3 → 1"},
		{"", "ate-system/pool-a has 0 empty workers; removing 2 needs 2 (suspend actors first)"},
		{"0", "Replicas: [10]   3 → 10"},
		{"0", "Replicas: [100]   3 → 100"},
		{"0", "Replicas: [1000]   3 → 1000"},
		{"0", "Replicas: [1000]   3 → 1000"}, // 10000 is refused
		{"up", "Replicas: [1000]"},           // the top
		{"down", "Replicas: [999]   3 → 999"},
		{"5", "Replicas: [5]   3 → 5"}, // after an arrow, a digit replaces
		{"backspace", "Replicas: []"},
		{"up", "Replicas: [4]   3 → 4"}, // from nothing, an arrow steps from the current count
		{"down", "Replicas: [3]   3 → 3"},
		{"", "no change"},
		{"down", "Replicas: [2]"},
		{"down", "Replicas: [1]"},
		{"down", "Replicas: [0]   3 → 0"},
		{"down", "Replicas: [0]"}, // the bottom
	}
	for _, s := range steps {
		if s.key != "" {
			m = press(t, m, s.key)
		}
		if m.scale == nil {
			t.Fatalf("%s closed the dialog", s.key)
		}
		if d := dialogText(m); !strings.Contains(d, s.want) {
			t.Errorf("after %q: dialog\n%s\nwant %q", s.key, d, s.want)
		}
	}
	if n := len(h.calls()); n != 0 {
		t.Errorf("editing the count scaled: %v", h.calls())
	}
	if out := m.render(); !strings.Contains(out, "Scale pool") || !strings.Contains(out, "Replicas: [0]") {
		t.Errorf("dialog not drawn:\n%s", out)
	}
}

func TestScaleNoChangeDoesNothing(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openScale(t, m, "=")
	m = press(t, m, "enter")
	if m.scale == nil || m.scale.confirming {
		t.Error("enter with no change closed or advanced the dialog")
	}
	m = press(t, m, "backspace", "enter")
	if m.scale == nil {
		t.Error("enter with no count closed the dialog")
	}
	if n := len(h.calls()); n != 0 {
		t.Errorf("calls = %v", h.calls())
	}
}

func TestScaleEscCallsNothing(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openScale(t, m, "+")
	m = press(t, m, "esc")
	if m.scale != nil {
		t.Fatal("esc did not close the dialog")
	}
	m = openScale(t, press(t, m, "esc"), "=")
	m = press(t, m, "2", "0", "enter")
	m = typeText(t, m, "pool-a")
	m = press(t, m, "esc")
	if m.scale != nil {
		t.Fatal("esc did not close the confirmation")
	}
	if n := len(h.calls()); n != 0 {
		t.Errorf("esc scaled: %v", h.calls())
	}
}

func TestScaleUpConfirmsWithEnter(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openScale(t, m, "+")
	m, cmd := update(t, m, key("enter"))
	if m.scale != nil {
		t.Fatal("enter did not close the dialog")
	}
	if m.floor.notice != "scaling ate-system/pool-a 3 → 4…" {
		t.Errorf("progress notice = %q", m.floor.notice)
	}
	if n := len(h.calls()); n != 0 {
		t.Fatal("scaled before the command ran")
	}
	m = settle(t, m, cmd)
	if got := h.calls(); len(got) != 1 || got[0] != "ate-system/pool-a 3→4" {
		t.Fatalf("calls = %v, want one 3→4", got)
	}
	if want := "scaled ate-system/pool-a 3 → 4"; m.floor.notice != want || m.floor.noticeErr {
		t.Errorf("notice = %q (err %v), want %q", m.floor.notice, m.floor.noticeErr, want)
	}
	// The pools were listed again at once, ahead of their cadence.
	if p := m.view.Pools.Items; len(p) != 1 || p[0].Desired != 4 {
		t.Errorf("pools after the scale = %+v", p)
	}
	m = press(t, m, "w")
	if w := workerOf(t, m, "pool-a-3"); w.State != substrate.WorkerUnavailable {
		t.Errorf("new worker = %v, want UNAVAILABLE", w.State)
	}
	h.clock.Advance(5 * time.Second)
	m = repoll(t, m)
	if w := workerOf(t, m, "pool-a-3"); w.State != substrate.WorkerActive {
		t.Errorf("new worker = %v after it started, want ACTIVE", w.State)
	}

	// Ten more is still confirmed with enter alone.
	n, nh := newPoolApp(t, false, nil)
	n = openScale(t, n, "=")
	n = press(t, n, "1", "3", "enter")
	if got := nh.calls(); len(got) != 1 || got[0] != "ate-system/pool-a 3→13" || n.scale != nil {
		t.Errorf("3→13: calls %v, dialog %v", got, n.scale != nil)
	}
}

func TestScaleUpByMoreThanTenNeedsTheName(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openScale(t, m, "=")
	m = press(t, m, "1", "4", "enter")
	if m.scale == nil || !m.scale.confirming {
		t.Fatalf("3→14 did not ask for the name; calls %v", h.calls())
	}
	d := dialogText(m)
	for _, s := range []string{"3 → 14", "11 workers will be added", "Type the pool name to confirm:", "> ▏"} {
		if !strings.Contains(d, s) {
			t.Errorf("dialog lacks %q:\n%s", s, d)
		}
	}
	for _, wrong := range []string{"pool-", "POOL-A", "pool-aa", "ate-system/pool-a", "14"} {
		m = typeText(t, m, wrong)
		m = press(t, m, "enter")
		if m.scale == nil || m.scale.input != "" {
			t.Fatalf("%q: dialog %v", wrong, m.scale)
		}
	}
	if n := len(h.calls()); n != 0 {
		t.Fatalf("a mismatched name scaled: %v", h.calls())
	}
	m = typeText(t, m, "pool-ax")
	m = press(t, m, "backspace", "enter")
	if got := h.calls(); len(got) != 1 || got[0] != "ate-system/pool-a 3→14" || m.scale != nil {
		t.Errorf("calls = %v, dialog %v", got, m.scale != nil)
	}
	if want := "scaled ate-system/pool-a 3 → 14"; m.floor.notice != want {
		t.Errorf("notice = %q, want %q", m.floor.notice, want)
	}
}

func TestScaleDownRefusedWithoutEmptyWorkers(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	// Every demo worker holds actors.
	m = press(t, m, "o", "-")
	if want := "ate-system/pool-a has 0 empty workers; removing 1 needs 1 (suspend actors first)"; m.scale != nil || m.floor.notice != want {
		t.Errorf("-: dialog %v, notice %q, want %q", m.scale != nil, m.floor.notice, want)
	}
	m = withEmptyWorkers(t, m, h, 1)
	m = openScale(t, press(t, m, "esc"), "=")
	m = press(t, m, "2") // 4 → 2: one empty worker, two to remove
	want := "ate-system/pool-a has 1 empty worker; removing 2 needs 2 (suspend actors first)"
	if d := dialogText(m); !strings.Contains(d, want) || strings.Contains(d, "Removing:") {
		t.Errorf("dialog\n%s\nwant %q", d, want)
	}
	m = press(t, m, "enter")
	if m.scale == nil || m.scale.confirming {
		t.Error("enter on a refused scale-down closed or advanced the dialog")
	}
	if n := len(h.calls()); n != 0 {
		t.Errorf("calls = %v", h.calls())
	}
}

func TestScaleDownRefusedWhenListsUnavailable(t *testing.T) {
	const want = "cannot confirm the workers of ate-system/pool-a are empty: "
	for _, c := range []struct {
		name string
		what string
		mod  func(*substrate.View)
	}{
		{"actors stale", "actors unavailable", func(v *substrate.View) {
			v.Actors.Err = &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "unavailable"}
		}},
		{"down", "actors unavailable", func(v *substrate.View) { v.Down = true }},
		{"workers stale", "workers unavailable", func(v *substrate.View) {
			v.Workers.Err = &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "unavailable"}
		}},
		{"pools stale", "pools unavailable", func(v *substrate.View) {
			v.Pools.Err = &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "unavailable"}
		}},
	} {
		m, h := newPoolApp(t, false, nil)
		m = withEmptyWorkers(t, m, h, 2)
		v := m.view
		c.mod(&v)
		m, _ = update(t, m, viewMsg{view: v})
		m = press(t, m, "o", "-")
		if m.scale != nil || m.floor.notice != want+c.what {
			t.Errorf("%s: dialog %v, notice %q, want %q", c.name, m.scale != nil, m.floor.notice, want+c.what)
		}
		if n := len(h.calls()); n != 0 {
			t.Errorf("%s: calls = %v", c.name, h.calls())
		}
	}
}

func TestScaleDown(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = withEmptyWorkers(t, m, h, 2)
	p3, p4 := workerOf(t, m, "pool-a-3").Pod, workerOf(t, m, "pool-a-4").Pod
	m = openScale(t, m, "-")
	m = press(t, m, "down") // 5 → 3
	d := dialogText(m)
	for _, s := range []string{"Replicas: [3]   5 → 3", "2 workers will be removed", "Removing: " + p4 + ", " + p3} {
		if !strings.Contains(d, s) {
			t.Errorf("dialog lacks %q:\n%s", s, d)
		}
	}
	// pool-a-2 is draining in the demo: it is not counted.
	if !strings.Contains(d, "4 of 5 desired workers are registered and not draining; the others cannot be checked and do not count as empty.") {
		t.Errorf("dialog lacks the unregistered note:\n%s", d)
	}
	m = press(t, m, "enter")
	if m.scale == nil || !m.scale.confirming || len(h.calls()) != 0 {
		t.Fatalf("a decrease did not ask for the name: dialog %v, calls %v", m.scale, h.calls())
	}
	m = typeText(t, m, "pool-b")
	m = press(t, m, "enter")
	if len(h.calls()) != 0 || m.scale == nil {
		t.Fatalf("a mismatched name scaled down: %v", h.calls())
	}
	m = typeText(t, m, "pool-a")
	m, cmd := update(t, m, key("enter"))
	if m.floor.notice != "scaling ate-system/pool-a 5 → 3…" {
		t.Errorf("progress notice = %q", m.floor.notice)
	}
	m = settle(t, m, cmd)
	if got := h.calls(); len(got) != 1 || got[0] != "down ate-system/pool-a from 5 ["+p4+" "+p3+"]" {
		t.Fatalf("calls = %v, want one scale-down of %s and %s", got, p4, p3)
	}
	if want := "scaling ate-system/pool-a 5 → 3; removing " + p4 + ", " + p3; m.floor.notice != want || m.floor.noticeErr {
		t.Errorf("notice = %q (err %v), want %q", m.floor.notice, m.floor.noticeErr, want)
	}
	if p := m.view.Pools.Items; len(p) != 1 || p[0].Desired != 3 {
		t.Errorf("pools after = %+v", p)
	}
	if w := workerOf(t, m, "pool-a-3"); w.State != substrate.WorkerDraining {
		t.Errorf("pool-a-3 = %v, want DRAINING", w.State)
	}
	h.clock.Advance(4 * time.Second)
	m = repoll(t, m)
	for _, w := range m.view.Workers.Items {
		if w.Name == "pool-a-3" || w.Name == "pool-a-4" {
			t.Errorf("%s still listed after its pod stopped", w.Name)
		}
	}
	for _, a := range m.view.Actors.Items {
		if a.CrashMessage == "worker pod went away while hosting the actor" {
			t.Errorf("%s crashed: a removed worker was not empty", a.Ref)
		}
	}
}

func TestScaleDownRemovalOrder(t *testing.T) {
	w := func(name, pod string, st substrate.WorkerState, actors int32) substrate.Worker {
		return substrate.Worker{Name: name, Namespace: "ns", Pool: "p", Pod: pod, State: st, Allocated: substrate.Resources{Actors: actors}}
	}
	v := substrate.View{
		Pools: substrate.Part[substrate.Pool]{Items: []substrate.Pool{{Namespace: "ns", Name: "p", Desired: 7}}},
		Workers: substrate.Part[substrate.Worker]{Items: []substrate.Worker{
			w("a", "p-a", substrate.WorkerActive, 0),
			w("b", "p-b", substrate.WorkerActive, 2),
			w("c", "p-c", substrate.WorkerUnavailable, 0),
			w("d", "p-d", substrate.WorkerDraining, 0),
			w("e", "p-e", substrate.WorkerActive, 0),
			w("f", "", substrate.WorkerActive, 0),
			{Name: "g", Namespace: "ns", Pool: "q", Pod: "q-g", State: substrate.WorkerActive},
		}},
	}
	plan := planScale(v, v.Pools.Items[0], false)
	var pods []string
	for _, x := range plan.empty {
		pods = append(pods, x.Pod)
	}
	// Not yet ACTIVE first, then by pod name, last first; never one that is
	// draining, holds actors, has no pod or is another pool's.
	if strings.Join(pods, ",") != "p-c,p-e,p-a" || plan.registered != 5 || plan.unknown != "" {
		t.Errorf("plan = %v, registered %d, unknown %q", pods, plan.registered, plan.unknown)
	}
	s := newScale(v.Pools.Items[0], 6, plan)
	if d := strings.Join(func() []string { a, b := s.Dialog(); return []string{a, b} }(), "\n"); !strings.Contains(d, "5 of 7 desired workers are registered and not draining; the others cannot be checked and do not count as empty.") {
		t.Errorf("dialog lacks the unregistered note:\n%s", d)
	}
}

func TestScaleDownRecheckRefusesNewActor(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = withEmptyWorkers(t, m, h, 1)
	m = openScale(t, m, "-")
	// While the dialog is open an actor is placed on the empty worker: the
	// least loaded one.
	if err := h.c.ResumeActor(context.Background(), substrate.Ref{Atespace: "support", Name: "summarizer-1"}); err != nil {
		t.Fatal(err)
	}
	m = press(t, m, "enter")
	m = typeText(t, m, "pool-a")
	m = press(t, m, "enter")
	if got := h.calls(); len(got) != 0 {
		t.Fatalf("scaled down a worker that has an actor: %v", got)
	}
	if want := "pool-a-3 has 1 actor now; nothing was changed (suspend actors first)"; m.floor.notice != want || !m.floor.noticeErr {
		t.Errorf("notice = %q (err %v), want %q as an error", m.floor.notice, m.floor.noticeErr, want)
	}
	if got := stateOf(t, h.c, "summarizer-1"); got == substrate.StateCrashed {
		t.Error("the actor crashed")
	}
}

func TestScaleFailure(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&substrate.Error{Kind: substrate.ErrPermission, Msg: "scaling workerpools.ate.dev in ate-system is forbidden \x1b[31m"}, "ate-system/pool-a: scaling workerpools.ate.dev in ate-system is forbidden"},
		{&substrate.Error{Kind: substrate.ErrAborted, Msg: "pool ate-system/pool-a changed since the last refresh"}, "ate-system/pool-a changed since the last refresh; try again"},
	} {
		m, h := newPoolApp(t, false, c.err)
		m = openScale(t, m, "+")
		m = press(t, m, "enter")
		if len(h.calls()) != 1 {
			t.Errorf("calls = %v", h.calls())
		}
		if m.floor.notice != c.want || !m.floor.noticeErr {
			t.Errorf("notice = %q (err %v), want %q as an error", m.floor.notice, m.floor.noticeErr, c.want)
		}
	}
}

func TestScaleKeysOnWorkersTable(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	for _, k := range []string{"+", "-", "="} {
		m = press(t, m, "w", "down", k)
		if m.scale != nil || m.floor.notice != noticeScaleOnWorker {
			t.Errorf("%s on a worker: dialog %v, notice %q", k, m.scale != nil, m.floor.notice)
		}
	}
	for _, hn := range m.hints() {
		if hn.Key == "+" || hn.Key == "+/-" {
			t.Errorf("the workers table offers %s %s", hn.Key, hn.Label)
		}
	}
	if strings.Contains(m.render(), "Add worker") {
		t.Error("Add worker is still offered")
	}
	if len(h.calls()) != 0 {
		t.Errorf("calls = %v", h.calls())
	}
}

func TestScaleReadOnly(t *testing.T) {
	m, h := newPoolApp(t, true, nil)
	for _, k := range []string{"+", "-", "="} {
		m = press(t, m, "o", k)
		if m.scale != nil || m.floor.notice != "read-only mode" {
			t.Errorf("%s in read-only mode: dialog %v, notice %q", k, m.scale != nil, m.floor.notice)
		}
	}
	for _, hn := range m.hints() {
		if hn.Key == "+/-" && hn.Enabled {
			t.Error("<+/-> enabled in read-only mode")
		}
	}
	if len(h.calls()) != 0 {
		t.Errorf("calls = %v", h.calls())
	}
	rw, _ := newPoolApp(t, false, nil)
	rw = press(t, rw, "o")
	found := false
	for _, hn := range rw.hints() {
		found = found || (hn.Key == "+/-" && hn.Label == "Scale" && hn.Enabled)
	}
	if !found || !strings.Contains(rw.render(), "<+/-> Scale") {
		t.Errorf("<+/-> Scale not offered on the pools table:\n%s", rw.render())
	}
}

func TestScaleKeysOffThePoolsTable(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	for _, where := range [][]string{{}, {"p"}, {"a"}, {"t"}, {"s"}} {
		for _, k := range []string{"+", "-", "="} {
			m = press(t, m, append(where, k)...)
			if m.scale != nil || m.floor.notice != noticeScaleWhere {
				t.Errorf("%v %s: dialog %v, notice %q", where, k, m.scale != nil, m.floor.notice)
			}
		}
	}
	if len(h.calls()) != 0 {
		t.Errorf("calls = %v", h.calls())
	}
}

func TestScaleDialogCapturesKeys(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openScale(t, m, "=")
	for _, k := range []string{"q", "a", "w", "o", "p", "y", "e", "l", "+", "-", "=", "/", ":", "?", "s", "t", "ctrl+s", "ctrl+d", "space", "tab", "left"} {
		var cmd tea.Cmd
		m, cmd = update(t, m, key(k))
		if cmd != nil {
			if _, quit := cmd().(tea.QuitMsg); quit {
				t.Fatalf("%s quit with the dialog open", k)
			}
		}
		if m.scale == nil || m.input != nil || m.help || m.viewer != nil || m.remove != nil || m.table.res != resPools {
			t.Fatalf("%s acted with the dialog open", k)
		}
	}
	if d := dialogText(m); !strings.Contains(d, "Replicas: [3]") {
		t.Errorf("letters changed the count:\n%s", d)
	}
	m = press(t, m, "1", "9", "enter") // confirming: every key is text
	for _, k := range []string{"q", "o", "+", "1"} {
		m = press(t, m, k)
	}
	if m.scale == nil || m.scale.input != "qo+1" {
		t.Errorf("confirmation input = %+v", m.scale)
	}
	if len(h.calls()) != 0 {
		t.Errorf("calls = %v", h.calls())
	}
}

func TestScaleDialogTooSmall(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openScale(t, m, "+")
	m, _ = update(t, m, size(50, 10))
	m = press(t, m, "enter", "q")
	if m.scale == nil || len(h.calls()) != 0 {
		t.Errorf("a key acted on a dialog that cannot be seen: open %v, calls %v", m.scale != nil, h.calls())
	}
	m = press(t, m, "esc")
	if m.scale != nil {
		t.Error("esc did not close the dialog on a small screen")
	}
}

func TestPoolKeysAreTextInInputs(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = press(t, m, "o", "/")
	m = typeText(t, m, "o+wp-=e")
	if m.input == nil || m.input.text != "o+wp-=e" || m.scale != nil || m.table.res != resPools || len(m.back) != 0 {
		t.Errorf("filter input: %+v, dialog %v, res %v", m.input, m.scale != nil, m.table.res)
	}
	m = press(t, m, "esc", ":")
	m = typeText(t, m, "+o-=e")
	if m.input == nil || m.input.text != "+o-=e" || m.scale != nil {
		t.Errorf("command bar: %+v, dialog %v", m.input, m.scale != nil)
	}
	if len(h.calls()) != 0 {
		t.Errorf("scales = %v", h.calls())
	}
}

func TestHelpNamesScaling(t *testing.T) {
	h := helpBody()
	if !strings.Contains(h, "+ / - / =") || !strings.Contains(h, "pools table: set the pool's replicas (scale up or down)") || strings.Contains(h, "add workers") ||
		!strings.Contains(h, "pool: CPU and memory") {
		t.Errorf("help:\n%s", h)
	}
}
