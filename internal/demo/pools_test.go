package demo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func listPools(t *testing.T, c *Cluster) []substrate.Pool {
	t.Helper()
	pools, err := c.ListPools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return pools
}

func workerNamed(t *testing.T, c *Cluster, name string) (substrate.Worker, bool) {
	t.Helper()
	ws, err := c.ListWorkers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ws {
		if w.Name == name {
			return w, true
		}
	}
	return substrate.Worker{}, false
}

func TestPoolsMatchWorkers(t *testing.T) {
	c, _ := newTest()
	pools := listPools(t, c)
	if len(pools) != 1 {
		t.Fatalf("pools = %+v", pools)
	}
	p := pools[0]
	ws, _ := c.ListWorkers(context.Background())
	n := 0
	for _, w := range ws {
		if w.Namespace == p.Namespace && w.Pool == p.Name {
			n++
		}
	}
	if n != len(ws) || p.Desired != int32(n) || p.Replicas != int32(n) || p.Ready != int32(n) {
		t.Errorf("pool %+v, %d of %d workers in it", p, n, len(ws))
	}
	if want := (substrate.Compute{CPURequest: "4", CPULimit: "8", MemRequest: "16Gi", MemLimit: "32Gi"}); p.Compute != want {
		t.Errorf("compute = %+v, want %+v", p.Compute, want)
	}
	if p.Image == "" || len(p.SandboxClasses) != 1 || p.Created.IsZero() {
		t.Errorf("pool fields missing: %+v", p)
	}
}

func TestScalePoolAddsWorkerThatBecomesActive(t *testing.T) {
	c, ck := newTest()
	p := listPools(t, c)[0]
	if err := c.ScalePool(context.Background(), p.Namespace, p.Name, p.Desired, p.Desired+2); err != nil {
		t.Fatal(err)
	}
	after := listPools(t, c)[0]
	if after.Desired != p.Desired+2 || after.Replicas != p.Desired+2 || after.Ready != p.Desired {
		t.Errorf("after scale: %+v", after)
	}
	for _, name := range []string{"pool-a-3", "pool-a-4"} {
		w, ok := workerNamed(t, c, name)
		if !ok || w.State != substrate.WorkerUnavailable || w.Pool != p.Name || w.Namespace != p.Namespace || w.Pod == "" {
			t.Errorf("%s = %+v (present %v), want UNAVAILABLE in the pool", name, w, ok)
		}
	}
	ck.Advance(workerStartDuration - time.Millisecond)
	if w, _ := workerNamed(t, c, "pool-a-3"); w.State != substrate.WorkerUnavailable {
		t.Errorf("before it starts: %v", w.State)
	}
	ck.Advance(time.Millisecond)
	if w, _ := workerNamed(t, c, "pool-a-3"); w.State != substrate.WorkerActive {
		t.Errorf("after it starts: %v", w.State)
	}
	if got := listPools(t, c)[0]; got.Ready != got.Desired {
		t.Errorf("ready after start = %+v", got)
	}
}

func TestScalePoolRefusals(t *testing.T) {
	c, _ := newTest()
	p := listPools(t, c)[0]
	for _, tc := range []struct {
		from, to int32
		kind     substrate.ErrKind
		msg      string
	}{
		{p.Desired, p.Desired, substrate.ErrOther, "ScalePool only raises a pool's replicas"},
		{p.Desired, p.Desired - 1, substrate.ErrOther, "ScalePool only raises a pool's replicas"},
		{p.Desired, 1001, substrate.ErrOther, "a pool can have at most 1000 workers"},
		{p.Desired - 1, p.Desired + 1, substrate.ErrAborted, "changed since the last refresh"},
	} {
		err := c.ScalePool(context.Background(), p.Namespace, p.Name, tc.from, tc.to)
		if substrate.KindOf(err) != tc.kind || err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%d→%d: err = %v, want %q", tc.from, tc.to, err, tc.msg)
		}
	}
	if err := c.ScalePool(context.Background(), p.Namespace, "nope", 1, 2); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("unknown pool: %v", err)
	}
	if got := listPools(t, c)[0]; got.Desired != p.Desired {
		t.Errorf("a refused scale changed the pool: %+v", got)
	}
}

func TestPoolsDeny(t *testing.T) {
	c, _ := newTest(DenyListPools, DenyScalePools)
	if _, err := c.ListPools(context.Background()); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("ListPools: %v", err)
	}
	if err := c.ScalePool(context.Background(), "ate-system", "pool-a", 3, 4); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("ScalePool: %v", err)
	}
}

func TestDescribePool(t *testing.T) {
	c, _ := newTest()
	text, err := c.DescribePool(context.Background(), "ate-system", "pool-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"apiVersion: ate.dev/v1", "kind: WorkerPool", "name: pool-a", "namespace: ate-system", "replicas: 3", "readyReplicas: 3", "workerImage:", "- name: gvisor", "memory: 16Gi", "cpu: \"8\""} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if _, err := c.DescribePool(context.Background(), "ate-system", "nope"); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("unknown pool: %v", err)
	}
}

// addEmptyWorker scales the pool up by one and starts the new worker, which
// has no actor.
func addEmptyWorker(t *testing.T, c *Cluster, ck *clock) substrate.Worker {
	t.Helper()
	p := listPools(t, c)[0]
	if err := c.ScalePool(context.Background(), p.Namespace, p.Name, p.Desired, p.Desired+1); err != nil {
		t.Fatal(err)
	}
	ck.Advance(workerStartDuration)
	ws, _ := c.ListWorkers(context.Background())
	return ws[len(ws)-1]
}

func TestRemoveWorkerDrainsThenGoes(t *testing.T) {
	c, ck := newTest()
	w := addEmptyWorker(t, c, ck)
	if w.Name != "pool-a-3" || w.State != substrate.WorkerActive || w.Allocated.Actors != 0 {
		t.Fatalf("added worker = %+v", w)
	}
	if err := c.RemoveWorker(context.Background(), "ate-system", "pool-a", w.Pod, 4); err != nil {
		t.Fatal(err)
	}
	if got, ok := workerNamed(t, c, "pool-a-3"); !ok || got.State != substrate.WorkerDraining {
		t.Errorf("right after: %+v (present %v), want DRAINING", got, ok)
	}
	if p := listPools(t, c)[0]; p.Desired != 3 || p.Replicas != 3 || p.Ready != 3 {
		t.Errorf("pool right after = %+v, want 3 desired, 3 replicas, 3 ready", p)
	}
	ck.Advance(workerStopDuration - time.Millisecond)
	if _, ok := workerNamed(t, c, "pool-a-3"); !ok {
		t.Error("gone before its pod stopped")
	}
	ck.Advance(time.Millisecond)
	if _, ok := workerNamed(t, c, "pool-a-3"); ok {
		t.Error("still listed after its pod stopped")
	}
	if p := listPools(t, c)[0]; p.Desired != 3 || p.Replicas != 3 {
		t.Errorf("pool after = %+v", p)
	}
	// A later scale-up names its worker afresh.
	w2 := addEmptyWorker(t, c, ck)
	if w2.Name == "pool-a-3" || w2.Pod == w.Pod {
		t.Errorf("a new worker reused the removed one's name: %+v", w2)
	}
}

func TestRemoveWorkerRefusals(t *testing.T) {
	c, ck := newTest()
	w := addEmptyWorker(t, c, ck)
	ctx := context.Background()
	for _, tc := range []struct {
		name          string
		ns, pool, pod string
		from          int32
		kind          substrate.ErrKind
		msg           string
	}{
		{"bad args", "ate-system", "pool-a", "", 4, substrate.ErrOther, "a worker to remove needs a namespace, a pool and a pod"},
		{"empty pool", "ate-system", "pool-a", w.Pod, 0, substrate.ErrOther, "pool ate-system/pool-a has no worker to remove"},
		{"no pool", "ate-system", "pool-z", w.Pod, 4, substrate.ErrNotFound, "pool ate-system/pool-z not found"},
		{"no pod", "ate-system", "pool-a", "nope", 4, substrate.ErrNotFound, "pod ate-system/nope not found"},
		{"stale", "ate-system", "pool-a", w.Pod, 5, substrate.ErrAborted, "pool ate-system/pool-a changed since the last refresh (desired is now 4)"},
	} {
		err := c.RemoveWorker(ctx, tc.ns, tc.pool, tc.pod, tc.from)
		if substrate.KindOf(err) != tc.kind || err.Error() != tc.msg {
			t.Errorf("%s: err = %v (%v), want %q", tc.name, err, substrate.KindOf(err), tc.msg)
		}
	}
	if p := listPools(t, c)[0]; p.Desired != 4 {
		t.Errorf("a refused removal changed the pool: %+v", p)
	}
	if err := c.RemoveWorker(ctx, "ate-system", "pool-a", w.Pod, 4); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveWorker(ctx, "ate-system", "pool-a", w.Pod, 3); err == nil || err.Error() != "pod ate-system/"+w.Pod+" is already terminating" {
		t.Errorf("second removal: %v", err)
	}

	d, dck := newTest(DenyPatchPods)
	dw := addEmptyWorker(t, d, dck)
	if err := d.RemoveWorker(ctx, "ate-system", "pool-a", dw.Pod, 4); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied: %v", err)
	}
	if p := listPools(t, d)[0]; p.Desired != 4 {
		t.Errorf("a denied removal changed the pool: %+v", p)
	}
}

func TestRemoveWorkerWithActorsCrashesThem(t *testing.T) {
	c, ck := newTest()
	w, _ := workerNamed(t, c, "pool-a-0")
	var on []substrate.Ref
	actors, _ := c.ListActors(context.Background(), "")
	for _, a := range actors {
		if a.Assignment != nil && a.Assignment.Worker == w.Name {
			on = append(on, a.Ref)
		}
	}
	if len(on) == 0 {
		t.Fatal("pool-a-0 has no actor")
	}
	if err := c.RemoveWorker(context.Background(), "ate-system", "pool-a", w.Pod, 3); err != nil {
		t.Fatal(err)
	}
	ck.Advance(workerStopDuration)
	actors, _ = c.ListActors(context.Background(), "")
	for _, a := range actors {
		for _, r := range on {
			if a.Ref == r && (a.State != substrate.StateCrashed || a.Assignment != nil || !strings.Contains(a.CrashMessage, "worker pod went away")) {
				t.Errorf("%s = %v on %+v (%q), want CRASHED and released", r, a.State, a.Assignment, a.CrashMessage)
			}
		}
	}
	ws, _ := c.ListWorkers(context.Background())
	for _, x := range ws {
		if x.Name == w.Name {
			t.Error("the worker is still listed")
		}
	}
}

func TestScalePoolByMoreThanTen(t *testing.T) {
	c, _ := newTest()
	if err := c.ScalePool(context.Background(), "ate-system", "pool-a", 3, 15); err != nil {
		t.Fatal(err)
	}
	if p := listPools(t, c)[0]; p.Desired != 15 || p.Replicas != 15 {
		t.Errorf("pool = %+v", p)
	}
}

func TestScaleDownPoolDrainsThenGoes(t *testing.T) {
	c, ck := newTest()
	before := map[string]substrate.WorkerState{}
	ws, _ := c.ListWorkers(context.Background())
	for _, w := range ws {
		before[w.Name] = w.State
	}
	a := addEmptyWorker(t, c, ck)
	b := addEmptyWorker(t, c, ck)
	ctx := context.Background()
	if err := c.ScaleDownPool(ctx, "ate-system", "pool-a", 5, []string{b.Pod, a.Pod}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []substrate.Worker{a, b} {
		if got, ok := workerNamed(t, c, w.Name); !ok || got.State != substrate.WorkerDraining {
			t.Errorf("%s right after: %+v (present %v), want DRAINING", w.Name, got, ok)
		}
	}
	if p := listPools(t, c)[0]; p.Desired != 3 || p.Replicas != 3 {
		t.Errorf("pool right after = %+v", p)
	}
	ck.Advance(workerStopDuration)
	for _, w := range []substrate.Worker{a, b} {
		if _, ok := workerNamed(t, c, w.Name); ok {
			t.Errorf("%s still listed after its pod stopped", w.Name)
		}
	}
	for name, want := range before {
		if w, ok := workerNamed(t, c, name); !ok || w.State != want {
			t.Errorf("%s = %+v (present %v), want %v: an unchosen worker was touched", name, w, ok, want)
		}
	}
}

func TestScaleDownPoolRefusals(t *testing.T) {
	c, ck := newTest()
	a := addEmptyWorker(t, c, ck)
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		pods []string
		from int32
		kind substrate.ErrKind
		msg  string
	}{
		{"none", nil, 4, substrate.ErrOther, "no worker to remove was chosen"},
		{"twice", []string{a.Pod, a.Pod}, 4, substrate.ErrOther, "pod " + a.Pod + " is listed twice"},
		{"too many", []string{a.Pod, "x", "y"}, 2, substrate.ErrOther, "pool ate-system/pool-a has 2 desired workers; 3 cannot be removed"},
		{"no pod", []string{a.Pod, "nope"}, 4, substrate.ErrNotFound, "pod ate-system/nope not found"},
		{"stale", []string{a.Pod}, 5, substrate.ErrAborted, "pool ate-system/pool-a changed since the last refresh (desired is now 4)"},
	} {
		err := c.ScaleDownPool(ctx, "ate-system", "pool-a", tc.from, tc.pods)
		if substrate.KindOf(err) != tc.kind || err == nil || err.Error() != tc.msg {
			t.Errorf("%s: err = %v (%v), want %q", tc.name, err, substrate.KindOf(err), tc.msg)
		}
	}
	if p := listPools(t, c)[0]; p.Desired != 4 {
		t.Errorf("a refused scale-down changed the pool: %+v", p)
	}
	if w, _ := workerNamed(t, c, a.Name); w.State != substrate.WorkerActive {
		t.Errorf("a refused scale-down drained %s", a.Name)
	}
	d, dck := newTest(DenyScalePools)
	dw := addEmptyWorkerUnchecked(t, d, dck)
	if err := d.ScaleDownPool(ctx, "ate-system", "pool-a", 3, []string{dw.Pod}); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied: %v", err)
	}
}

// addEmptyWorkerUnchecked returns the last worker of c, for a cluster whose
// pools cannot be scaled.
func addEmptyWorkerUnchecked(t *testing.T, c *Cluster, _ *clock) substrate.Worker {
	t.Helper()
	ws, _ := c.ListWorkers(context.Background())
	return ws[len(ws)-1]
}

// poolWorkers are the names and states of the pool's listed workers.
func poolWorkers(t *testing.T, c *Cluster) map[string]substrate.WorkerState {
	t.Helper()
	ws, err := c.ListWorkers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]substrate.WorkerState{}
	for _, w := range ws {
		out[w.Name] = w.State
	}
	return out
}

func TestSetPoolResourcesRollsTheWorkers(t *testing.T) {
	c, ck := newTest()
	ctx := context.Background()
	p := listPools(t, c)[0]
	// The actors on the first worker to be replaced.
	var onFirst []substrate.Ref
	actors, _ := c.ListActors(ctx, "")
	for _, a := range actors {
		if a.Assignment != nil && a.Assignment.Worker == "pool-a-0" && a.State == substrate.StateRunning {
			onFirst = append(onFirst, a.Ref)
		}
	}
	if len(onFirst) == 0 {
		t.Fatal("pool-a-0 runs no actor")
	}
	next := p.Compute
	next.CPURequest, next.CPULimit = "6", "12"
	if err := c.SetPoolResources(ctx, p.Namespace, p.Name, p.Compute, next); err != nil {
		t.Fatal(err)
	}
	if got := listPools(t, c)[0]; got.Compute != next || got.Desired != p.Desired {
		t.Errorf("pool after = %+v", got)
	}
	// Three workers: one at a time. The first drains at once.
	if s := poolWorkers(t, c); s["pool-a-0"] != substrate.WorkerDraining || s["pool-a-1"] != substrate.WorkerActive {
		t.Errorf("right after: %v", s)
	}
	ck.Advance(workerStopDuration)
	s := poolWorkers(t, c)
	if _, ok := s["pool-a-0"]; ok || s["pool-a-3"] != substrate.WorkerUnavailable || s["pool-a-1"] != substrate.WorkerActive {
		t.Errorf("after the first drain: %v", s)
	}
	actors, _ = c.ListActors(ctx, "")
	for _, a := range actors {
		for _, r := range onFirst {
			if a.Ref == r && (a.State != substrate.StateCrashed || a.CrashMessage != crashMessagePodGone || a.Assignment != nil) {
				t.Errorf("%s = %v (%q) on %+v, want CRASHED as its worker pod went away", r, a.State, a.CrashMessage, a.Assignment)
			}
		}
	}
	if w, _ := workerNamed(t, c, "pool-a-3"); w.Capacity.CPUMilli != 12000 {
		t.Errorf("new worker capacity = %+v, want the new CPU limit", w.Capacity)
	}
	ck.Advance(workerStartDuration)
	if s := poolWorkers(t, c); s["pool-a-3"] != substrate.WorkerActive || s["pool-a-1"] != substrate.WorkerDraining {
		t.Errorf("second batch: %v", s)
	}
	// Refused while the rollout runs.
	if err := c.SetPoolResources(ctx, p.Namespace, p.Name, next, p.Compute); err == nil || !strings.Contains(err.Error(), "is being rolled out") {
		t.Errorf("a change mid-rollout: %v", err)
	}
	ck.Advance(2 * (workerStopDuration + workerStartDuration))
	s = poolWorkers(t, c)
	if len(s) != 3 || s["pool-a-3"] != substrate.WorkerActive || s["pool-a-4"] != substrate.WorkerActive || s["pool-a-5"] != substrate.WorkerActive {
		t.Errorf("after the rollout: %v", s)
	}
	if got := listPools(t, c)[0]; got.Desired != 3 || got.Replicas != 3 || got.Ready != 3 {
		t.Errorf("pool after the rollout = %+v", got)
	}
	// Done: another change is accepted.
	if err := c.SetPoolResources(ctx, p.Namespace, p.Name, next, p.Compute); err != nil {
		t.Errorf("after the rollout: %v", err)
	}
}

func TestSetPoolResourcesBatches(t *testing.T) {
	c, ck := newTest()
	ctx := context.Background()
	if err := c.ScalePool(ctx, "ate-system", "pool-a", 3, 15); err != nil {
		t.Fatal(err)
	}
	ck.Advance(workerStartDuration)
	p := listPools(t, c)[0]
	next := p.Compute
	next.MemLimit = "64Gi"
	if err := c.SetPoolResources(ctx, p.Namespace, p.Name, p.Compute, next); err != nil {
		t.Fatal(err)
	}
	draining := 0
	for name, st := range poolWorkers(t, c) {
		if st == substrate.WorkerDraining && name != "pool-a-2" { // pool-a-2 was draining already
			draining++
		}
	}
	if draining != 2 { // 10% of 15, rounded up
		t.Errorf("%d draining at first, want 2", draining)
	}
}

func TestSetPoolResourcesRefusals(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	p := listPools(t, c)[0]
	stale := p.Compute
	stale.CPULimit = "99"
	next := p.Compute
	next.CPURequest = "5"
	for _, tc := range []struct {
		name     string
		old, new substrate.Compute
		kind     substrate.ErrKind
		msg      string
	}{
		{"no change", p.Compute, p.Compute, substrate.ErrOther, "nothing to change"},
		{"invalid", p.Compute, substrate.Compute{CPURequest: "x"}, substrate.ErrOther, `CPU request "x" is not a quantity (e.g. 500m, 2, 1.5)`},
		{"stale", stale, next, substrate.ErrAborted, "pool ate-system/pool-a changed since the last refresh"},
	} {
		err := c.SetPoolResources(ctx, p.Namespace, p.Name, tc.old, tc.new)
		if substrate.KindOf(err) != tc.kind || err == nil || err.Error() != tc.msg {
			t.Errorf("%s: err = %v (%v), want %q", tc.name, err, substrate.KindOf(err), tc.msg)
		}
	}
	if err := c.SetPoolResources(ctx, p.Namespace, "nope", p.Compute, next); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("unknown pool: %v", err)
	}
	if got := listPools(t, c)[0]; got.Compute != p.Compute {
		t.Errorf("a refused change changed the pool: %+v", got)
	}
	d, _ := newTest(DenyPatchPools)
	if err := d.SetPoolResources(ctx, p.Namespace, p.Name, p.Compute, next); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied: %v", err)
	}
}
