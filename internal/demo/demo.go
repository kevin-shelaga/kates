// Package demo implements a simulated Agent Substrate cluster. It backs
// `kates --demo` and the UI tests; behaviour is deterministic for a given Seed
// and injected clock.
package demo

import (
	"context"
	"fmt"
	"math/rand"
	"strconv"
	"sync"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

const (
	suspendDuration = 1500 * time.Millisecond
	resumeDuration  = 1500 * time.Millisecond
	revertDuration  = 2 * time.Second
	logInterval     = 700 * time.Millisecond

	actorCPUMilli = 250
	actorMemBytes = 1 << 30

	// Live mode: the first event comes liveFirst after start, the next ones
	// liveMinGap plus up to liveJitter apart; one RUNNING actor in
	// liveCrashOdds picked crashes instead of being suspended.
	liveFirst     = 2 * time.Second
	liveMinGap    = 2 * time.Second
	liveJitter    = 3 * time.Second
	liveCrashOdds = 4
	maxLiveEvents = 1000 // most events one advance replays

	workerNamespace = "ate-system"
	workerPool      = "pool-a"
)

// Options configures a Cluster.
type Options struct {
	Seed int64
	Now  func() time.Time // default time.Now
	Deny []string         // permissions to deny, e.g. "can_list_workers"
	// Live makes the cluster change by itself as its clock advances: every
	// few seconds an actor is suspended, resumed, reverted or crashes, as a
	// pure function of Seed and the clock.
	Live bool
}

type actorRec struct {
	substrate.Actor
	next    substrate.ActorState // state to enter when the transition ends
	end     time.Time            // zero when not transitioning
	version int64                // bumped on every change, as the server's metadata.version
	remove  bool                 // the transition is a delete: the actor goes when it ends
	gone    bool                 // deleted; dropped from the cluster
}

type workerRec struct {
	substrate.Worker
	start time.Time // when an UNAVAILABLE worker becomes ACTIVE; zero = never
	stop  time.Time // when a removed worker's pod is gone; zero = not removed
	// drainAt is when a rollout starts removing the worker; zero = not
	// scheduled.
	drainAt time.Time
}

// Cluster is the simulated cluster. It is safe for concurrent use.
type Cluster struct {
	mu      sync.Mutex
	now     func() time.Time
	deny    map[string]bool
	rng     *rand.Rand
	spaces  []substrate.Atespace
	workers []workerRec
	actors  []*actorRec
	tpls    []substrate.Template
	tags    []*tagRec
	pools   []*poolRec
	egress  map[substrate.Ref]*policyRec // each actor's egress policy, if any
	access  map[string]*policyRec        // each atespace's access policy, "" the global one
	seed    int64

	live     *rand.Rand // nil unless Options.Live
	liveNext time.Time  // when the next live event happens
}

var (
	_ substrate.Client        = (*Cluster)(nil)
	_ substrate.MetricsSource = (*Cluster)(nil)
	_ substrate.LogSource     = (*Cluster)(nil)
)

type seedActor struct {
	space, name, template string
	state                 substrate.ActorState
	worker                int
}

var seedActors = []seedActor{
	{"support", "frontend-0", "web-frontend", substrate.StateRunning, 0},
	{"support", "frontend-1", "web-frontend", substrate.StateRunning, 1},
	{"support", "frontend-2", "web-frontend", substrate.StateRunning, 2},
	{"support", "router-0", "web-router", substrate.StateRunning, 0},
	{"support", "router-1", "web-router", substrate.StateRunning, 1},
	{"support", "summarizer-0", "summarizer", substrate.StateCrashed, 2},
	{"support", "summarizer-1", "summarizer", substrate.StateSuspended, -1},
	{"support", "archive-0", "archiver", substrate.StateSuspended, -1},
	{"research", "builder-0", "builder", substrate.StateRunning, 0},
	{"research", "builder-1", "builder", substrate.StateRunning, 1},
	{"research", "builder-2", "builder", substrate.StateRunning, 2},
	{"research", "linter-0", "linter", substrate.StateRunning, 1},
	{"research", "scanner-0", "scanner", substrate.StateSuspended, -1},
	{"research", "release-0", "releaser", substrate.StateRunning, 0},
}

var crashMessages = []string{
	"OOMKilled: container exceeded memory limit",
	"panic: runtime error: invalid memory address or nil pointer dereference",
	"exit status 137: killed by supervisor",
}

// New builds a Cluster seeded with demo data.
func New(o Options) *Cluster {
	now := o.Now
	if now == nil {
		now = time.Now
	}
	c := &Cluster{
		now:  now,
		deny: map[string]bool{},
		rng:  rand.New(rand.NewSource(o.Seed)),
		seed: o.Seed,
	}
	for _, d := range o.Deny {
		c.deny[d] = true
	}
	t0 := now()
	if o.Live {
		c.live = rand.New(rand.NewSource(o.Seed ^ 0x5eed))
		c.liveNext = t0.Add(liveFirst)
	}
	c.spaces = []substrate.Atespace{
		{Name: "support", Created: t0.Add(-30 * 24 * time.Hour)},
		{Name: "research", Created: t0.Add(-12 * 24 * time.Hour)},
	}
	for i := 0; i < 3; i++ {
		state := substrate.WorkerActive
		if i == 2 {
			state = substrate.WorkerDraining
		}
		pod := fmt.Sprintf("%s-%d-%s", workerPool, i, suffix(c.rng, 5))
		c.workers = append(c.workers, workerRec{Worker: substrate.Worker{
			Name:      fmt.Sprintf("%s-%d", workerPool, i),
			Namespace: workerNamespace,
			Pool:      workerPool,
			Pod:       pod,
			Node:      fmt.Sprintf("node-%d", i+1),
			State:     state,
			Capacity:  substrate.Resources{CPUMilli: 8000, MemBytes: 32 << 30, Actors: 20},
		}})
	}
	c.pools = []*poolRec{{namespace: workerNamespace, name: workerPool, desired: int32(len(c.workers)), compute: poolCompute, next: int32(len(c.workers)), generation: 1, created: t0.Add(-30 * 24 * time.Hour)}}
	for i, s := range seedActors {
		a := &actorRec{version: 1, Actor: substrate.Actor{
			Ref:       substrate.Ref{Atespace: s.space, Name: s.name},
			UID:       fmt.Sprintf("%08x-%04x-4%03x-a%03x-%012x", c.rng.Uint32(), c.rng.Intn(1<<16), c.rng.Intn(1<<12), c.rng.Intn(1<<12), c.rng.Int63n(1<<48)),
			State:     s.state,
			Template:  substrate.Ref{Atespace: s.space, Name: s.template},
			Snapshots: c.rng.Intn(6),
			Created:   t0.Add(-time.Duration(2+i) * time.Hour * 24 / 2),
		}}
		if s.worker >= 0 {
			a.Assignment = c.assignmentFor(s.worker)
		}
		if s.state == substrate.StateCrashed {
			a.CrashMessage = crashMessages[c.rng.Intn(len(crashMessages))]
			a.CrashTime = t0.Add(-17 * time.Minute)
		}
		c.actors = append(c.actors, a)
	}
	seen := map[substrate.Ref]bool{}
	for i, s := range seedActors {
		ref := substrate.Ref{Atespace: s.space, Name: s.template}
		if seen[ref] {
			continue
		}
		seen[ref] = true
		images := []string{"registry.example/" + s.template + "@sha256:" + hexDigest(c.rng)}
		containers := []string{"main"}
		if s.template == "web-frontend" {
			images = append(images, "registry.example/log-shipper@sha256:"+hexDigest(c.rng))
			containers = append(containers, "sidecar-1")
		}
		c.tpls = append(c.tpls, substrate.Template{Ref: ref, UID: fakeUID("template/" + ref.String()), Version: int64(1 + i%3), Images: images, Containers: containers, Created: t0.Add(-time.Duration(20-i) * 24 * time.Hour)})
	}
	c.seedTagRecs(t0)
	c.seedPolicies(t0)
	return c
}

// hexDigest is 64 hex digits, the length of a sha256 digest.
func hexDigest(r *rand.Rand) string {
	const digits = "0123456789abcdef"
	b := make([]byte, 64)
	for i := range b {
		b[i] = digits[r.Intn(len(digits))]
	}
	return string(b)
}

func suffix(r *rand.Rand, n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[r.Intn(len(letters))]
	}
	return string(b)
}

func (c *Cluster) assignmentFor(w int) *substrate.Assignment {
	wk := c.workers[w]
	return &substrate.Assignment{Worker: wk.Name, Namespace: wk.Namespace, Pool: wk.Pool, Pod: wk.Pod, Node: wk.Node}
}

// Identity implements substrate.Client.
func (c *Cluster) Identity() string { return "demo" }

func (c *Cluster) denied(perm string) error {
	if c.deny[perm] {
		return &substrate.Error{Kind: substrate.ErrPermission, Permission: perm}
	}
	return nil
}

// advance applies every live event due and every transition that has
// completed by now, in time order. Callers hold c.mu.
func (c *Cluster) advance() {
	now := c.now()
	if c.live != nil {
		for n := 0; !c.liveNext.After(now); n++ {
			if n == maxLiveEvents {
				// A long jump of the clock: skip ahead rather than replay it.
				c.liveNext = now.Add(liveFirst)
				break
			}
			c.complete(c.liveNext)
			c.liveEvent(c.liveNext)
			c.liveNext = c.liveNext.Add(liveMinGap + time.Duration(c.live.Intn(int(liveJitter/time.Millisecond)))*time.Millisecond)
		}
	}
	c.complete(now)
}

// complete ends every transition that has finished by t, advances every
// rollout, starts every added worker whose start has come and drops every
// removed worker whose pod is gone. Callers hold c.mu.
func (c *Cluster) complete(t time.Time) {
	c.roll(t)
	for i := range c.workers {
		w := &c.workers[i]
		if !w.start.IsZero() && !t.Before(w.start) {
			w.State, w.start = substrate.WorkerActive, time.Time{}
		}
	}
	c.dropStopped(t)
	for _, a := range c.actors {
		if a.end.IsZero() || t.Before(a.end) {
			continue
		}
		if a.remove {
			a.gone, a.end, a.Assignment = true, time.Time{}, nil
			continue
		}
		a.State = a.next
		a.end = time.Time{}
		a.version++
		if a.State == substrate.StateSuspended {
			a.Assignment = nil
			a.CrashMessage = ""
			a.CrashTime = time.Time{}
		}
	}
	c.dropDeleted()
}

// liveEvent changes one actor that is not in a transition, at time at:
// a RUNNING actor is suspended or crashes, a SUSPENDED one is resumed onto
// the least loaded active worker, a CRASHED one is reverted. Callers hold c.mu.
func (c *Cluster) liveEvent(at time.Time) {
	var idle []*actorRec
	for _, a := range c.actors {
		if a.end.IsZero() {
			idle = append(idle, a)
		}
	}
	if len(idle) == 0 {
		return
	}
	a := idle[c.live.Intn(len(idle))]
	switch a.State {
	case substrate.StateRunning:
		if c.live.Intn(liveCrashOdds) == 0 {
			a.State = substrate.StateCrashed
			a.CrashMessage = crashMessages[c.live.Intn(len(crashMessages))]
			a.CrashTime = at
		} else {
			a.State, a.next, a.end = substrate.StateSuspending, substrate.StateSuspended, at.Add(suspendDuration)
		}
	case substrate.StateSuspended:
		best := c.leastLoaded()
		if best < 0 {
			return
		}
		a.Assignment = c.assignmentFor(best)
		a.State, a.next, a.end = substrate.StateResuming, substrate.StateRunning, at.Add(resumeDuration)
	case substrate.StateCrashed:
		a.State, a.next, a.end = substrate.StateReverting, substrate.StateSuspended, at.Add(revertDuration)
	default:
		return
	}
	a.version++
}

// leastLoaded is the index of the active worker with the fewest actors, or
// -1 when no worker is active. Callers hold c.mu.
func (c *Cluster) leastLoaded() int {
	best, bestN := -1, 0
	for i, w := range c.workers {
		if w.State != substrate.WorkerActive {
			continue
		}
		if n := c.countOn(w.Name); best < 0 || n < bestN {
			best, bestN = i, n
		}
	}
	return best
}

func (c *Cluster) find(ref substrate.Ref) *actorRec {
	for _, a := range c.actors {
		if a.Ref == ref {
			return a
		}
	}
	return nil
}

func copyActor(a *actorRec) substrate.Actor {
	out := a.Actor
	if a.Assignment != nil {
		as := *a.Assignment
		out.Assignment = &as
	}
	return out
}

// ListAtespaces implements substrate.Client.
func (c *Cluster) ListAtespaces(ctx context.Context) ([]substrate.Atespace, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_list_atespaces"); err != nil {
		return nil, err
	}
	return append([]substrate.Atespace(nil), c.spaces...), nil
}

// ListActors implements substrate.Client.
func (c *Cluster) ListActors(ctx context.Context, atespace string) ([]substrate.Actor, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_list_actors"); err != nil {
		return nil, err
	}
	c.advance()
	out := []substrate.Actor{}
	for _, a := range c.actors {
		if atespace == "" || a.Atespace == atespace {
			out = append(out, copyActor(a))
		}
	}
	return out, nil
}

// ListWorkers implements substrate.Client. Allocated is derived from the
// actors currently assigned to each worker.
func (c *Cluster) ListWorkers(ctx context.Context) ([]substrate.Worker, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_list_workers"); err != nil {
		return nil, err
	}
	c.advance()
	out := make([]substrate.Worker, len(c.workers))
	for i, w := range c.workers {
		out[i] = w.Worker
		n := c.countOn(w.Name)
		out[i].Allocated = substrate.Resources{
			CPUMilli: int64(n) * actorCPUMilli,
			MemBytes: int64(n) * actorMemBytes,
			Actors:   int32(n),
		}
	}
	return out, nil
}

// ListTemplates implements substrate.Client: one template for each template
// name the seeded actors use.
func (c *Cluster) ListTemplates(ctx context.Context, atespace string) ([]substrate.Template, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_list_actor_templates"); err != nil {
		return nil, err
	}
	out := []substrate.Template{}
	for _, t := range c.tpls {
		if atespace == "" || t.Atespace == atespace {
			t.Images = append([]string(nil), t.Images...)
			t.Containers = append([]string(nil), t.Containers...)
			out = append(out, t)
		}
	}
	return out, nil
}

func (c *Cluster) countOn(worker string) int {
	n := 0
	for _, a := range c.actors {
		if a.Assignment != nil && a.Assignment.Worker == worker {
			n++
		}
	}
	return n
}

// Describe implements substrate.Client. The YAML has the shape of the
// Substrate API's objects in their protojson form, with proto field names.
func (c *Cluster) Describe(ctx context.Context, kind substrate.Kind, ref substrate.Ref) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var obj map[string]any
	switch kind {
	case substrate.KindActor:
		if err := c.denied("can_get"); err != nil {
			return "", err
		}
		c.advance()
		a := c.find(ref)
		if a == nil {
			return "", notFound(ref)
		}
		obj = actorObject(a)
	case substrate.KindTemplate:
		for _, t := range c.tpls {
			if t.Ref == ref {
				obj = templateObject(t)
			}
		}
	case substrate.KindWorker:
		c.advance()
		for _, w := range c.workers {
			if w.Name == ref.Name {
				obj = c.workerObject(w.Worker)
			}
		}
	case substrate.KindAtespace:
		for _, s := range c.spaces {
			if s.Name == ref.Name {
				obj = map[string]any{"metadata": metadata("", s.Name, "", 1, s.Created)}
			}
		}
	case substrate.KindTag:
		if t := c.findTag(ref); t != nil {
			obj = tagObject(t)
		}
	}
	if obj == nil {
		return "", &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("%v %s not found", kind, ref)}
	}
	y, err := yaml.Marshal(obj)
	if err != nil {
		return "", &substrate.Error{Kind: substrate.ErrOther, Msg: err.Error()}
	}
	return string(y), nil
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func metadata(atespace, name, uid string, version int64, created time.Time) map[string]any {
	md := map[string]any{"name": name, "version": strconv.FormatInt(version, 10)}
	if !created.IsZero() {
		md["create_time"] = stamp(created)
	}
	if atespace != "" {
		md["atespace"] = atespace
	}
	if uid != "" {
		md["uid"] = uid
	}
	return md
}

var protoStates = map[substrate.ActorState]string{
	substrate.StateResuming:   "ACTOR_STATE_RESUMING",
	substrate.StateRunning:    "ACTOR_STATE_RUNNING",
	substrate.StateSuspending: "ACTOR_STATE_SUSPENDING",
	substrate.StateSuspended:  "ACTOR_STATE_SUSPENDED",
	substrate.StateCrashed:    "ACTOR_STATE_CRASHED",
	substrate.StateDeleting:   "ACTOR_STATE_DELETING",
	substrate.StateReverting:  "ACTOR_STATE_REVERTING",
}

func actorObject(a *actorRec) map[string]any {
	st := map[string]any{"state": protoStates[a.State]}
	if a.Assignment != nil {
		st["worker_assignment"] = map[string]any{
			"worker":           map[string]any{"name": a.Assignment.Worker},
			"worker_namespace": a.Assignment.Namespace,
			"worker_pool":      a.Assignment.Pool,
			"worker_pod":       a.Assignment.Pod,
			"node_name":        a.Assignment.Node,
		}
	}
	if a.CrashMessage != "" {
		st["crash"] = map[string]any{"message": a.CrashMessage, "crash_time": stamp(a.CrashTime)}
	}
	if a.Snapshots > 0 {
		var snaps []any
		for i := range a.Snapshots {
			snaps = append(snaps, map[string]any{"name": fmt.Sprintf("%s-snap-%d", a.Name, i+1)})
		}
		st["snapshots"] = snaps
	}
	return map[string]any{
		"metadata":       metadata(a.Atespace, a.Name, a.UID, a.version, a.Created),
		"actor_template": map[string]any{"atespace": a.Template.Atespace, "name": a.Template.Name},
		"status":         st,
	}
}

func templateObject(t substrate.Template) map[string]any {
	var containers []any
	for i, im := range t.Images {
		name := ""
		if i < len(t.Containers) {
			name = t.Containers[i]
		}
		containers = append(containers, map[string]any{"name": name, "image": im})
	}
	return map[string]any{
		"metadata":   metadata(t.Atespace, t.Name, t.UID, t.Version, t.Created),
		"containers": containers,
		"resources":  map[string]any{"limits": map[string]any{"cpu": "250m", "memory": "1Gi"}},
	}
}

func resources(r substrate.Resources) map[string]any {
	return map[string]any{"cpu_millicores": strconv.FormatInt(r.CPUMilli, 10), "memory_bytes": strconv.FormatInt(r.MemBytes, 10), "actors": r.Actors}
}

// workerObject renders w with its allocation; callers hold c.mu.
func (c *Cluster) workerObject(w substrate.Worker) map[string]any {
	n := c.countOn(w.Name)
	alloc := substrate.Resources{CPUMilli: int64(n) * actorCPUMilli, MemBytes: int64(n) * actorMemBytes, Actors: int32(n)}
	return map[string]any{
		"metadata":         metadata("", w.Name, "", 1, time.Time{}),
		"worker_namespace": w.Namespace,
		"worker_pool":      w.Pool,
		"worker_pod":       w.Pod,
		"node_name":        w.Node,
		"status": map[string]any{
			"state":     "WORKER_STATE_" + w.State.String(),
			"capacity":  resources(w.Capacity),
			"allocated": resources(alloc),
		},
	}
}

func notFound(ref substrate.Ref) error {
	return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("actor %s not found", ref)}
}

func aborted(a *actorRec, verb string) error {
	return &substrate.Error{Kind: substrate.ErrAborted, Msg: fmt.Sprintf("cannot %s actor %s in state %s", verb, a.Ref, a.State)}
}

// SuspendActor implements substrate.Client.
// Both modes act alike: the demo has no object storage to wait for.
func (c *Cluster) SuspendActor(ctx context.Context, ref substrate.Ref, _ substrate.SuspendMode) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_suspend"); err != nil {
		return err
	}
	c.advance()
	a := c.find(ref)
	if a == nil {
		return notFound(ref)
	}
	if a.State != substrate.StateRunning {
		return aborted(a, "suspend")
	}
	a.State, a.next, a.end = substrate.StateSuspending, substrate.StateSuspended, c.now().Add(suspendDuration)
	a.version++
	return nil
}

// ResumeActor implements substrate.Client.
func (c *Cluster) ResumeActor(ctx context.Context, ref substrate.Ref) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_resume"); err != nil {
		return err
	}
	c.advance()
	a := c.find(ref)
	if a == nil {
		return notFound(ref)
	}
	if a.State == substrate.StateResuming {
		return nil // a resume already under way continues
	}
	if a.State != substrate.StateSuspended {
		return aborted(a, "resume")
	}
	best := c.leastLoaded()
	if best < 0 {
		return &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "no active worker available"}
	}
	a.Assignment = c.assignmentFor(best)
	a.State, a.next, a.end = substrate.StateResuming, substrate.StateRunning, c.now().Add(resumeDuration)
	a.version++
	return nil
}

// RevertActor implements substrate.Client.
func (c *Cluster) RevertActor(ctx context.Context, ref substrate.Ref) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_revert"); err != nil {
		return err
	}
	c.advance()
	a := c.find(ref)
	if a == nil {
		return notFound(ref)
	}
	switch a.State {
	case substrate.StateRunning, substrate.StateCrashed, substrate.StateSuspended:
	default:
		return aborted(a, "revert")
	}
	a.State, a.next, a.end = substrate.StateReverting, substrate.StateSuspended, c.now().Add(revertDuration)
	a.version++
	return nil
}

// actorDoc is the part of an actor's YAML UpdateActor reads.
type actorDoc struct {
	Metadata struct {
		Atespace string `json:"atespace"`
		Name     string `json:"name"`
		UID      string `json:"uid"`
		Version  any    `json:"version"`
	} `json:"metadata"`
	ActorTemplate *struct {
		Atespace string `json:"atespace"`
		Name     string `json:"name"`
	} `json:"actor_template"`
}

// UpdateActor implements substrate.Client. It checks the YAML the way the
// server does, name, atespace, uid and version, and applies a changed
// template reference; other fields are accepted and ignored.
func (c *Cluster) UpdateActor(ctx context.Context, ref substrate.Ref, text string) error {
	var doc actorDoc
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("invalid YAML: %v", err)}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_update"); err != nil {
		return err
	}
	if doc.Metadata.Atespace != ref.Atespace || doc.Metadata.Name != ref.Name {
		return &substrate.Error{Kind: substrate.ErrOther, Msg: "cannot rename or move an actor"}
	}
	c.advance()
	a := c.find(ref)
	if a == nil {
		return notFound(ref)
	}
	if doc.Metadata.UID != a.UID || fmt.Sprint(doc.Metadata.Version) != strconv.FormatInt(a.version, 10) {
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: fmt.Sprintf("actor %s has changed", ref)}
	}
	if t := doc.ActorTemplate; t != nil {
		next := substrate.Ref{Atespace: t.Atespace, Name: t.Name}
		if next.Atespace == "" {
			next.Atespace = ref.Atespace
		}
		found := false
		for _, x := range c.tpls {
			found = found || x.Ref == next
		}
		if !found {
			return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("template %s not found", next)}
		}
		a.Template = next
	}
	a.version++
	return nil
}

// WorkerUsage implements substrate.MetricsSource. Usage is a plausible
// fraction of each worker's capacity and is returned in a fresh map.
func (c *Cluster) WorkerUsage(ctx context.Context) (map[string]substrate.Usage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.advance()
	out := make(map[string]substrate.Usage, len(c.workers))
	sec := c.now().Unix()
	for i, w := range c.workers {
		n := int64(c.countOn(w.Name))
		// Jitter is a pure function of seed, worker and the current second.
		jr := rand.New(rand.NewSource(c.seed ^ sec*1000003 ^ int64(i+1)*7919))
		cpu := 300 + n*180 + int64(jr.Intn(200))
		mem := (1 << 30) + n*(700<<20) + int64(jr.Intn(256))<<20
		out[w.Namespace+"/"+w.Pod] = substrate.Usage{CPUMilli: min(cpu, w.Capacity.CPUMilli-1), MemBytes: min(mem, w.Capacity.MemBytes-1)}
	}
	return out, nil
}

// Demo log history: a stream starts with logTail lines, or with the lines of
// LogFilter.Since (at most logMaxHistory), as a worker pod's log would.
const (
	logTail       = 200
	logMaxHistory = 2000
)

// ActorLogs implements substrate.LogSource. It sends the actor's recent
// history (see LogHistory), then streams a synthetic line about every 700 ms
// while the actor is RUNNING, keeping the lines f selects.
func (c *Cluster) ActorLogs(ctx context.Context, a substrate.Actor, f substrate.LogFilter) (<-chan substrate.LogLine, error) {
	if err := f.Problem(); err != nil {
		return nil, &substrate.Error{Kind: substrate.ErrOther, Msg: err.Error()}
	}
	c.mu.Lock()
	c.advance()
	rec := c.find(a.Ref)
	running := rec != nil && rec.State == substrate.StateRunning
	containers := c.logContainers(rec)
	now := c.now()
	c.mu.Unlock()
	if !running {
		return nil, &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("no logs for actor %s", a.Ref)}
	}
	n := logTail
	if f.Since > 0 {
		n = min(int(f.Since/logInterval), logMaxHistory)
	}
	// The history is waiting on the channel when ActorLogs returns.
	history := logHistory(containers, f, now, n)
	ch := make(chan substrate.LogLine, len(history))
	for _, l := range history {
		ch <- l
	}
	go func() {
		defer close(ch)
		tick := time.NewTicker(logInterval)
		defer tick.Stop()
		for i := n; ; i++ {
			c.mu.Lock()
			ts := c.now()
			c.mu.Unlock()
			if l, ok := logLine(containers, f, i, ts); ok {
				select {
				case ch <- l:
				case <-ctx.Done():
					return
				}
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

// LogHistory is the n lines of history before end that a's log stream starts
// with, 700 ms apart and the last at end, keeping the lines f selects; with
// ActorLogs's own history n is 200, or LogFilter.Since's worth.
func (c *Cluster) LogHistory(a substrate.Actor, f substrate.LogFilter, end time.Time, n int) []substrate.LogLine {
	c.mu.Lock()
	containers := c.logContainers(c.find(a.Ref))
	c.mu.Unlock()
	return logHistory(containers, f, end, n)
}

func logHistory(containers []string, f substrate.LogFilter, end time.Time, n int) []substrate.LogLine {
	var out []substrate.LogLine
	for i := range n {
		if l, ok := logLine(containers, f, i, end.Add(-time.Duration(n-1-i)*logInterval)); ok {
			out = append(out, l)
		}
	}
	return out
}

// logContainers are the containers of rec's template, which take turns
// writing; c.mu must be held.
func (c *Cluster) logContainers(rec *actorRec) []string {
	if rec != nil {
		if t, ok := c.findTemplate(rec.Template); ok && len(t.Containers) > 0 {
			return append([]string(nil), t.Containers...)
		}
	}
	return []string{"main"}
}

// logLine is line i of a demo stream, written at t: from each container in
// turn, with a lifecycle event every fifth line, in the formats workloads
// use (plain text with a level, logfmt, JSON) and at varied levels. ok is
// false when f does not select it.
func logLine(containers []string, f substrate.LogFilter, i int, t time.Time) (substrate.LogLine, bool) {
	l := substrate.LogLine{Time: t, Container: containers[i%len(containers)]}
	if i%5 == 4 {
		l.Container, l.Text = "", fmt.Sprintf("lifecycle: checkpoint taken seq=%d", 1000+i)
	} else {
		k := i - (i+1)/5 // the lines before i that are not lifecycle events
		l.Text = fmt.Sprintf(logTemplates[k%len(logTemplates)], 1000+i, 3+(i*7)%40)
	}
	return l, f.Matches(l.Container)
}

// logTemplates take the line's seq, then a small number.
var logTemplates = []string{
	"INFO handled request seq=%d path=/v1/summaries latency=%dms",
	`level=info msg="checkpoint written" seq=%d size=%dKiB`,
	`{"level":"debug","msg":"heartbeat","seq":%d,"peers":%d,"healthy":true}`,
	"WARN cache hit ratio below target seq=%d pct=%d",
	"DEBUG polling queue seq=%d depth=%d",
	"ERROR upstream https://api.example.com/v1/research timed out seq=%d attempt=%d",
	`level=info msg="request completed" seq=%d method=POST path=/v1/summaries/batch status=200 items=%d user_agent="kates-demo/1.0 (+https://example.com/agents)" trace_id=4bf92f3577b34da6a3ce929d0e0e4736 span_id=00f067aa0ba902b7 note="a long line, for wrapping and horizontal scrolling"`,
	`{"level":"error","msg":"tool call failed","seq":%d,"tool":"search","retry_in_ms":%d,"error":"connection reset by peer"}`,
	"TRACE span closed seq=%d dur=%dµs",
}
