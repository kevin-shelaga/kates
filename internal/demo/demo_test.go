package demo

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newTest(deny ...string) (*Cluster, *clock) {
	ck := &clock{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	return New(Options{Seed: 1, Now: ck.Now, Deny: deny}), ck
}

func findState(t *testing.T, c *Cluster, s substrate.ActorState) substrate.Actor {
	t.Helper()
	actors, err := c.ListActors(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actors {
		if a.State == s {
			return a
		}
	}
	t.Fatalf("no actor in state %v", s)
	return substrate.Actor{}
}

func get(t *testing.T, c *Cluster, ref substrate.Ref) substrate.Actor {
	t.Helper()
	actors, err := c.ListActors(context.Background(), ref.Atespace)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actors {
		if a.Ref == ref {
			return a
		}
	}
	t.Fatalf("actor %v not found", ref)
	return substrate.Actor{}
}

func workerByName(t *testing.T, c *Cluster, name string) substrate.Worker {
	t.Helper()
	ws, err := c.ListWorkers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ws {
		if w.Name == name {
			return w
		}
	}
	t.Fatalf("worker %q not found", name)
	return substrate.Worker{}
}

func TestSeedData(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	if c.Identity() != "demo" {
		t.Fatalf("identity = %q", c.Identity())
	}
	ats, _ := c.ListAtespaces(ctx)
	if len(ats) != 2 {
		t.Fatalf("atespaces = %v", ats)
	}
	ws, _ := c.ListWorkers(ctx)
	if len(ws) != 3 {
		t.Fatalf("workers = %d", len(ws))
	}
	draining := 0
	for _, w := range ws {
		if w.Pool != "pool-a" || w.Capacity.Actors != 20 || w.Capacity.CPUMilli != 8000 || w.Capacity.MemBytes != 32<<30 {
			t.Fatalf("bad worker %+v", w)
		}
		if w.State == substrate.WorkerDraining {
			draining++
		}
	}
	if draining != 1 {
		t.Fatalf("draining = %d", draining)
	}
	actors, _ := c.ListActors(ctx, "")
	if len(actors) < 12 || len(actors) > 16 {
		t.Fatalf("actors = %d", len(actors))
	}
	n := map[substrate.ActorState]int{}
	for _, a := range actors {
		n[a.State]++
	}
	if n[substrate.StateSuspended] < 3 || n[substrate.StateCrashed] < 1 {
		t.Fatalf("states = %v", n)
	}
	if cr := findState(t, c, substrate.StateCrashed); cr.CrashMessage == "" {
		t.Fatal("crashed actor has no message")
	}
}

func TestAllocatedMatchesActors(t *testing.T) {
	c, ck := newTest()
	check := func() {
		t.Helper()
		ws, _ := c.ListWorkers(context.Background())
		actors, _ := c.ListActors(context.Background(), "")
		for _, w := range ws {
			var n int32
			for _, a := range actors {
				if a.Assignment != nil && a.Assignment.Worker == w.Name {
					n++
				}
			}
			if w.Allocated.Actors != n {
				t.Fatalf("worker %s allocated %d, actors %d", w.Name, w.Allocated.Actors, n)
			}
			if (n == 0) != (w.Allocated.CPUMilli == 0 && w.Allocated.MemBytes == 0) {
				t.Fatalf("worker %s resources inconsistent: %+v", w.Name, w.Allocated)
			}
		}
	}
	check()
	r := findState(t, c, substrate.StateRunning)
	if err := c.SuspendActor(context.Background(), r.Ref, substrate.SuspendAsync); err != nil {
		t.Fatal(err)
	}
	check()
	ck.Advance(2 * time.Second)
	check()
}

func TestSuspendLifecycle(t *testing.T) {
	c, ck := newTest()
	ctx := context.Background()
	r := findState(t, c, substrate.StateRunning)
	wname := r.Assignment.Worker
	before := workerByName(t, c, wname).Allocated.Actors

	if err := c.SuspendActor(ctx, r.Ref, substrate.SuspendAsync); err != nil {
		t.Fatal(err)
	}
	a := get(t, c, r.Ref)
	if a.State != substrate.StateSuspending || a.Assignment == nil {
		t.Fatalf("after call: %v %+v", a.State, a.Assignment)
	}
	ck.Advance(1400 * time.Millisecond)
	if a := get(t, c, r.Ref); a.State != substrate.StateSuspending {
		t.Fatalf("at 1.4s: %v", a.State)
	}
	ck.Advance(600 * time.Millisecond)
	a = get(t, c, r.Ref)
	if a.State != substrate.StateSuspended || a.Assignment != nil {
		t.Fatalf("after 2s: %v %+v", a.State, a.Assignment)
	}
	if got := workerByName(t, c, wname).Allocated.Actors; got != before-1 {
		t.Fatalf("allocated %d, want %d", got, before-1)
	}
}

func TestResumeLifecycle(t *testing.T) {
	c, ck := newTest()
	ctx := context.Background()
	s := findState(t, c, substrate.StateSuspended)
	if err := c.ResumeActor(ctx, s.Ref); err != nil {
		t.Fatal(err)
	}
	if a := get(t, c, s.Ref); a.State != substrate.StateResuming {
		t.Fatalf("after call: %v", a.State)
	}
	ck.Advance(2 * time.Second)
	a := get(t, c, s.Ref)
	if a.State != substrate.StateRunning || a.Assignment == nil {
		t.Fatalf("after 2s: %v %+v", a.State, a.Assignment)
	}
	if w := workerByName(t, c, a.Assignment.Worker); w.State != substrate.WorkerActive {
		t.Fatalf("placed on %v worker", w.State)
	}
}

func TestResumePicksLeastLoadedActiveWorker(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	ws, _ := c.ListWorkers(ctx)
	best := int32(1 << 30)
	for _, w := range ws {
		if w.State == substrate.WorkerActive && w.Allocated.Actors < best {
			best = w.Allocated.Actors
		}
	}
	s := findState(t, c, substrate.StateSuspended)
	if err := c.ResumeActor(ctx, s.Ref); err != nil {
		t.Fatal(err)
	}
	a := get(t, c, s.Ref)
	if got := workerByName(t, c, a.Assignment.Worker).Allocated.Actors; got != best+1 {
		t.Fatalf("placed on worker with %d actors after, want %d", got, best+1)
	}
}

func TestRevertFromCrashed(t *testing.T) {
	c, ck := newTest()
	cr := findState(t, c, substrate.StateCrashed)
	if err := c.RevertActor(context.Background(), cr.Ref); err != nil {
		t.Fatal(err)
	}
	if a := get(t, c, cr.Ref); a.State != substrate.StateReverting {
		t.Fatalf("after call: %v", a.State)
	}
	ck.Advance(1900 * time.Millisecond)
	if a := get(t, c, cr.Ref); a.State != substrate.StateReverting {
		t.Fatalf("at 1.9s: %v", a.State)
	}
	ck.Advance(1100 * time.Millisecond)
	if a := get(t, c, cr.Ref); a.State != substrate.StateSuspended || a.Assignment != nil {
		t.Fatalf("after 3s: %v %+v", a.State, a.Assignment)
	}
}

func TestRevertFromSuspended(t *testing.T) {
	c, ck := newTest()
	s := findState(t, c, substrate.StateSuspended)
	if err := c.RevertActor(context.Background(), s.Ref); err != nil {
		t.Fatal(err)
	}
	if a := get(t, c, s.Ref); a.State != substrate.StateReverting || a.Assignment != nil {
		t.Fatalf("after call: %v %+v", a.State, a.Assignment)
	}
	ck.Advance(1900 * time.Millisecond)
	if a := get(t, c, s.Ref); a.State != substrate.StateReverting || a.Assignment != nil {
		t.Fatalf("at 1.9s: %v %+v", a.State, a.Assignment)
	}
	ck.Advance(100 * time.Millisecond)
	if a := get(t, c, s.Ref); a.State != substrate.StateSuspended || a.Assignment != nil {
		t.Fatalf("at 2s: %v %+v", a.State, a.Assignment)
	}
}

func TestWrongStateAborted(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	s := findState(t, c, substrate.StateSuspended)
	if k := substrate.KindOf(c.SuspendActor(ctx, s.Ref, substrate.SuspendAsync)); k != substrate.ErrAborted {
		t.Fatalf("suspend on SUSPENDED: %v", k)
	}
	r := findState(t, c, substrate.StateRunning)
	if k := substrate.KindOf(c.ResumeActor(ctx, r.Ref)); k != substrate.ErrAborted {
		t.Fatalf("resume on RUNNING: %v", k)
	}
	if err := c.SuspendActor(ctx, r.Ref, substrate.SuspendAsync); err != nil {
		t.Fatal(err)
	}
	if k := substrate.KindOf(c.RevertActor(ctx, r.Ref)); k != substrate.ErrAborted {
		t.Fatalf("revert on SUSPENDING: %v", k)
	}
}

func TestUnknownActorNotFound(t *testing.T) {
	c, _ := newTest()
	ref := substrate.Ref{Atespace: "support", Name: "nope"}
	if k := substrate.KindOf(c.SuspendActor(context.Background(), ref, substrate.SuspendAsync)); k != substrate.ErrNotFound {
		t.Fatalf("suspend: %v", k)
	}
	if _, err := c.Describe(context.Background(), substrate.KindActor, ref); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Fatalf("describe: %v", err)
	}
}

func TestDeny(t *testing.T) {
	ctx := context.Background()
	c, _ := newTest("can_list_workers", "can_suspend")
	_, err := c.ListWorkers(ctx)
	var e *substrate.Error
	if substrate.KindOf(err) != substrate.ErrPermission {
		t.Fatalf("err = %v", err)
	}
	if ok := asErr(err, &e); !ok || e.Permission != "can_list_workers" {
		t.Fatalf("permission = %+v", e)
	}
	if _, err := c.ListActors(ctx, ""); err != nil {
		t.Fatalf("ListActors: %v", err)
	}
	r := findState(t, c, substrate.StateRunning)
	err = c.SuspendActor(ctx, r.Ref, substrate.SuspendAsync)
	if substrate.KindOf(err) != substrate.ErrPermission || !asErr(err, &e) || e.Permission != "can_suspend" {
		t.Fatalf("suspend err = %v", err)
	}
}

func asErr(err error, target **substrate.Error) bool {
	e, ok := err.(*substrate.Error)
	if ok {
		*target = e
	}
	return ok
}

func TestListActorsScope(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	ps, _ := c.ListActors(ctx, "support")
	all, _ := c.ListActors(ctx, "")
	if len(ps) == 0 || len(ps) >= len(all) {
		t.Fatalf("support=%d all=%d", len(ps), len(all))
	}
	for _, a := range ps {
		if a.Atespace != "support" {
			t.Fatalf("leaked %v", a.Ref)
		}
	}
	seen := map[string]bool{}
	for _, a := range all {
		seen[a.Atespace] = true
	}
	if !seen["support"] || !seen["research"] {
		t.Fatalf("atespaces in all: %v", seen)
	}
}

func TestDeterministic(t *testing.T) {
	a, _ := newTest()
	b, _ := newTest()
	la, _ := a.ListActors(context.Background(), "")
	lb, _ := b.ListActors(context.Background(), "")
	if !reflect.DeepEqual(la, lb) {
		t.Fatal("ListActors differs between identical clusters")
	}
}

func TestDescribeActor(t *testing.T) {
	c, _ := newTest()
	r := findState(t, c, substrate.StateRunning)
	y, err := c.Describe(context.Background(), substrate.KindActor, r.Ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: " + r.Name, "atespace: " + r.Atespace, "uid: " + r.UID, "state: ACTOR_STATE_RUNNING", "version: \"", r.Assignment.Worker, "name: " + r.Template.Name} {
		if !strings.Contains(y, want) {
			t.Fatalf("missing %q in:\n%s", want, y)
		}
	}
}

func TestWorkerUsage(t *testing.T) {
	c, _ := newTest()
	u1, err := c.WorkerUsage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ws, _ := c.ListWorkers(context.Background())
	for _, w := range ws {
		u, ok := u1[w.Namespace+"/"+w.Pod]
		if !ok {
			t.Fatalf("no usage for %s/%s", w.Namespace, w.Pod)
		}
		if u.CPUMilli <= 0 || u.CPUMilli >= w.Capacity.CPUMilli || u.MemBytes <= 0 || u.MemBytes >= w.Capacity.MemBytes {
			t.Fatalf("implausible usage %+v for %s", u, w.Name)
		}
	}
	for k := range u1 {
		delete(u1, k)
	}
	if u2, _ := c.WorkerUsage(context.Background()); len(u2) != len(ws) {
		t.Fatal("map not fresh")
	}
}

func TestActorLogs(t *testing.T) {
	c, _ := newTest()
	ctx, cancel := context.WithCancel(context.Background())
	r := findState(t, c, substrate.StateRunning)
	ch, err := c.ActorLogs(ctx, r, substrate.LogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		select {
		case l, ok := <-ch:
			if !ok || l.Text == "" || l.Err != nil {
				t.Fatalf("bad line %+v ok=%v", l, ok)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no log line")
		}
	}
	cancel()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				goto closed
			}
		case <-timeout:
			t.Fatal("channel not closed after cancel")
		}
	}
closed:
	s := findState(t, c, substrate.StateSuspended)
	if _, err := c.ActorLogs(context.Background(), s, substrate.LogFilter{}); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Fatalf("suspended logs: %v", err)
	}
}

func TestUsageDeterministicRegardlessOfCallCount(t *testing.T) {
	a, _ := newTest()
	b, _ := newTest()
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if _, err := a.WorkerUsage(ctx); err != nil {
			t.Fatal(err)
		}
	}
	ua, _ := a.WorkerUsage(ctx)
	ub, _ := b.WorkerUsage(ctx)
	if !reflect.DeepEqual(ua, ub) {
		t.Fatalf("usage differs: %v vs %v", ua, ub)
	}
	wa, _ := a.ListWorkers(ctx)
	wb, _ := b.ListWorkers(ctx)
	if !reflect.DeepEqual(wa, wb) {
		t.Fatal("ListWorkers differs")
	}
}

func TestLogsConcurrentWithLists(t *testing.T) {
	c, ck := newTest()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := findState(t, c, substrate.StateRunning)
	ch, err := c.ActorLogs(ctx, r, substrate.LogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			c.ListActors(ctx, "")
			c.ListWorkers(ctx)
			c.WorkerUsage(ctx)
			ck.Advance(time.Millisecond)
		}
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatal("no log line")
		}
	}
	<-done
}

func TestListTemplatesMatchActors(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	all, err := c.ListTemplates(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	have := map[substrate.Ref]bool{}
	for _, tp := range all {
		if len(tp.Images) == 0 || tp.Created.IsZero() {
			t.Errorf("template %v has no image or created time", tp.Ref)
		}
		have[tp.Ref] = true
	}
	actors, _ := c.ListActors(ctx, "")
	for _, a := range actors {
		if !have[a.Template] {
			t.Errorf("actor %v uses template %v, which is not listed", a.Ref, a.Template)
		}
	}
	scoped, _ := c.ListTemplates(ctx, "research")
	for _, tp := range scoped {
		if tp.Atespace != "research" {
			t.Errorf("research listing has %v", tp.Ref)
		}
	}
	if len(scoped) == 0 || len(scoped) >= len(all) {
		t.Errorf("research has %d of %d templates", len(scoped), len(all))
	}
	d, _ := newTest("can_list_actor_templates")
	if _, err := d.ListTemplates(ctx, ""); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied listing: %v", err)
	}
}

func TestDescribeOtherKinds(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	for _, tc := range []struct {
		kind substrate.Kind
		ref  substrate.Ref
		want string
	}{
		{substrate.KindTemplate, substrate.Ref{Atespace: "support", Name: "web-frontend"}, "image: registry.example/web-frontend@sha256:"},
		{substrate.KindWorker, substrate.Ref{Name: "pool-a-0"}, "worker_pool: pool-a"},
		{substrate.KindAtespace, substrate.Ref{Name: "research"}, "name: research"},
	} {
		y, err := c.Describe(ctx, tc.kind, tc.ref)
		if err != nil || !strings.Contains(y, tc.want) {
			t.Errorf("%v %v: err %v, yaml lacks %q:\n%s", tc.kind, tc.ref, err, tc.want, y)
		}
		if _, err := c.Describe(ctx, tc.kind, substrate.Ref{Atespace: tc.ref.Atespace, Name: "nope"}); substrate.KindOf(err) != substrate.ErrNotFound {
			t.Errorf("%v nope: %v", tc.kind, err)
		}
	}
}

func TestUpdateActor(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	ref := substrate.Ref{Atespace: "support", Name: "archive-0"}
	y, err := c.Describe(ctx, substrate.KindActor, ref)
	if err != nil {
		t.Fatal(err)
	}
	// Unchanged YAML is accepted and changes nothing visible.
	if err := c.UpdateActor(ctx, ref, y); err != nil {
		t.Fatalf("unchanged: %v", err)
	}
	y, _ = c.Describe(ctx, substrate.KindActor, ref)
	if err := c.UpdateActor(ctx, ref, strings.Replace(y, "name: archiver", "name: summarizer", 1)); err != nil {
		t.Fatalf("template change: %v", err)
	}
	if got := get(t, c, ref).Template; got != (substrate.Ref{Atespace: "support", Name: "summarizer"}) {
		t.Errorf("template = %v, want support/summarizer", got)
	}
	// The YAML read before that update is now out of date.
	if err := c.UpdateActor(ctx, ref, y); substrate.KindOf(err) != substrate.ErrAborted {
		t.Errorf("stale version: %v, want aborted", err)
	}
	y, _ = c.Describe(ctx, substrate.KindActor, ref)
	for name, tc := range map[string]struct {
		yaml string
		kind substrate.ErrKind
		msg  string
	}{
		"rename":  {strings.Replace(y, "name: archive-0", "name: archive-9", 1), substrate.ErrOther, "cannot rename or move an actor"},
		"move":    {strings.Replace(y, "atespace: support\n  create_time", "atespace: research\n  create_time", 1), substrate.ErrOther, "cannot rename or move an actor"},
		"no tpl":  {strings.Replace(y, "name: summarizer", "name: nope", 1), substrate.ErrNotFound, "template support/nope not found"},
		"garbage": {"metadata: [", substrate.ErrOther, "invalid YAML"},
	} {
		err := c.UpdateActor(ctx, ref, tc.yaml)
		if substrate.KindOf(err) != tc.kind || err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: err %v, want %v %q", name, err, tc.kind, tc.msg)
		}
	}
	d, _ := newTest("can_update")
	if err := d.UpdateActor(ctx, ref, y); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied: %v", err)
	}
}

// states lists every actor's state, keyed by ref.
func states(t *testing.T, c *Cluster) map[substrate.Ref]substrate.ActorState {
	t.Helper()
	actors, err := c.ListActors(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	out := map[substrate.Ref]substrate.ActorState{}
	for _, a := range actors {
		out[a.Ref] = a.State
	}
	return out
}

func TestLiveClusterChangesByItself(t *testing.T) {
	ck := &clock{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	c := New(Options{Seed: 1, Now: ck.Now, Live: true})
	before := states(t, c)
	changes, crashes := 0, 0
	prev := before
	for range 30 { // the first minute, polled every 2s
		ck.Advance(2 * time.Second)
		now := states(t, c)
		for r, s := range now {
			if prev[r] != s {
				changes++
				if s == substrate.StateCrashed {
					crashes++
				}
			}
		}
		prev = now
	}
	if changes < 10 {
		t.Errorf("%d state changes in the first minute, want at least 10", changes)
	}
	if crashes == 0 {
		t.Error("no crash in the first minute")
	}
	// Allocation still follows placement.
	ws, err := c.ListWorkers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ws {
		if int(w.Allocated.Actors) != c.countOn(w.Name) {
			t.Errorf("%s allocated %d, placed %d", w.Name, w.Allocated.Actors, c.countOn(w.Name))
		}
		if w.State != substrate.WorkerActive && w.Allocated.Actors > 0 && w.Name != "pool-a-2" {
			t.Errorf("%s not active but has actors", w.Name)
		}
	}
}

func TestLiveClusterDeterministic(t *testing.T) {
	run := func() []map[substrate.Ref]substrate.ActorState {
		ck := &clock{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
		c := New(Options{Seed: 7, Now: ck.Now, Live: true})
		var out []map[substrate.Ref]substrate.ActorState
		for range 40 {
			ck.Advance(1500 * time.Millisecond)
			out = append(out, states(t, c))
		}
		return out
	}
	if a, b := run(), run(); !reflect.DeepEqual(a, b) {
		t.Error("two live runs with the same seed and clock differ")
	}
	// One big jump reaches the same state as small steps.
	ck := &clock{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	c := New(Options{Seed: 7, Now: ck.Now, Live: true})
	ck.Advance(40 * 1500 * time.Millisecond)
	if got, want := states(t, c), run()[39]; !reflect.DeepEqual(got, want) {
		t.Errorf("jump:\n got %v\nwant %v", got, want)
	}
}

func TestNotLiveByDefault(t *testing.T) {
	c, ck := newTest()
	before := states(t, c)
	ck.Advance(10 * time.Minute)
	if after := states(t, c); !reflect.DeepEqual(before, after) {
		t.Error("a cluster without Live changed by itself")
	}
}

func TestActorLogsFilter(t *testing.T) {
	c, _ := newTest()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := substrate.Actor{Ref: substrate.Ref{Atespace: "support", Name: "frontend-0"}}
	ch, err := c.ActorLogs(ctx, a, substrate.LogFilter{Container: "sidecar-1"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case l := <-ch:
		// Line 0 is main's; line 1, the first the sidecar writes, is kept.
		if !strings.Contains(l.Text, "seq=1001") {
			t.Errorf("first sidecar line %q", l.Text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no log line")
	}
	if _, err := c.ActorLogs(ctx, a, substrate.LogFilter{Source: substrate.LogLifecycle, Container: "main"}); err == nil {
		t.Error("lifecycle with a container opened a stream")
	}
}

func TestActorLogsHistory(t *testing.T) {
	c, _ := newTest()
	a := substrate.Actor{Ref: substrate.Ref{Atespace: "support", Name: "frontend-0"}}
	read := func(f substrate.LogFilter, n int) []substrate.LogLine {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch, err := c.ActorLogs(ctx, a, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []substrate.LogLine
		for range n {
			select {
			case l := <-ch:
				out = append(out, l)
			case <-time.After(3 * time.Second):
				t.Fatal("no log line")
			}
		}
		return out
	}
	tail := read(substrate.LogFilter{}, logTail)
	now := c.now()
	if first, last := tail[0].Time, tail[len(tail)-1].Time; !last.Equal(now) || now.Sub(first) != (logTail-1)*logInterval {
		t.Errorf("history from %v to %v, want %d lines up to %v", first, last, logTail, now)
	}
	levels := map[string]bool{}
	lifecycle, containers := 0, map[string]bool{}
	for _, l := range tail {
		for _, lv := range []string{"INFO", "WARN", "ERROR", "DEBUG", "TRACE", "level=info", `"level":"debug"`, `"level":"error"`} {
			if strings.Contains(l.Text, lv) {
				levels[lv] = true
			}
		}
		if l.Container == "" {
			lifecycle++
		}
		containers[l.Container] = true
	}
	if len(levels) != 8 || lifecycle != logTail/5 || len(containers) < 3 {
		t.Errorf("levels %v, %d lifecycle events, containers %v", levels, lifecycle, containers)
	}
	// One minute back is 85 lines at 700 ms apart.
	since := c.LogHistory(a, substrate.LogFilter{Since: time.Minute}, now, int(time.Minute/logInterval))
	got := read(substrate.LogFilter{Since: time.Minute}, len(since))
	if len(got) != 85 || !reflect.DeepEqual(got, since) {
		t.Errorf("since 1m: %d lines, LogHistory %d", len(got), len(since))
	}
	if now.Sub(got[0].Time) >= time.Minute {
		t.Errorf("since 1m starts at %v, more than a minute before %v", got[0].Time, now)
	}
}
