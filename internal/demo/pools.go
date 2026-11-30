package demo

import (
	"context"
	"fmt"
	"math/big"
	"math/rand"
	"strconv"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

const (
	// workerStartDuration is how long a worker added by ScalePool stays
	// UNAVAILABLE before it is ACTIVE: its pod starting and registering.
	workerStartDuration = 4 * time.Second
	// workerStopDuration is how long a worker removed by RemoveWorker stays
	// DRAINING before it is gone: its pod terminating.
	workerStopDuration = 3 * time.Second

	// crashMessagePodGone is the crash an actor still on a removed worker
	// gets when the worker is gone, as the Substrate API records it.
	crashMessagePodGone = "worker pod went away while hosting the actor"

	poolImage        = "registry.example/ate-worker:v1.0.0"
	poolSandboxClass = "gvisor"
)

// poolCompute is the demo pool's per-worker CPU and memory: requests and
// limits, as a WorkerPool stores them.
var poolCompute = substrate.Compute{CPURequest: "4", CPULimit: "8", MemRequest: "16Gi", MemLimit: "32Gi"}

// Permissions Options.Deny can deny to the pool source, as Kubernetes RBAC
// names them.
const (
	DenyListPools  = "list workerpools.ate.dev"
	DenyScalePools = "update workerpools.ate.dev/scale"
	DenyPatchPods  = "patch pods"
	DenyPatchPools = "patch workerpools.ate.dev"
)

var _ substrate.PoolSource = (*Cluster)(nil)

// poolRec is a simulated WorkerPool; its workers are those whose Namespace
// and Pool are its own.
type poolRec struct {
	namespace, name string
	desired         int32
	compute         substrate.Compute
	next            int32       // the index the next added worker is named with
	replace         []time.Time // when each replacement of a rollout appears
	generation      int64
	created         time.Time
}

func (p *poolRec) key() string { return p.namespace + "/" + p.name }

// findPool is the pool namespace/name, or nil. Callers hold c.mu.
func (c *Cluster) findPool(namespace, name string) *poolRec {
	for _, p := range c.pools {
		if p.namespace == namespace && p.name == name {
			return p
		}
	}
	return nil
}

// poolOf is p as the pool source reports it, its status counted from its
// workers. Callers hold c.mu.
func (c *Cluster) poolOf(p *poolRec) substrate.Pool {
	out := substrate.Pool{
		Namespace: p.namespace, Name: p.name, Desired: p.desired, Compute: p.compute,
		Image: poolImage, SandboxClasses: []string{poolSandboxClass}, Created: p.created,
	}
	for _, w := range c.workers {
		if w.Namespace != p.namespace || w.Pool != p.name {
			continue
		}
		if !w.stop.IsZero() {
			continue // its pod is terminating: the ReplicaSet no longer counts it
		}
		out.Replicas++
		if w.State != substrate.WorkerUnavailable {
			out.Ready++
		}
	}
	return out
}

// ListPools implements substrate.PoolSource.
func (c *Cluster) ListPools(ctx context.Context) ([]substrate.Pool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied(DenyListPools); err != nil {
		return nil, err
	}
	c.advance()
	out := make([]substrate.Pool, 0, len(c.pools))
	for _, p := range c.pools {
		out = append(out, c.poolOf(p))
	}
	return out, nil
}

// ScalePool implements substrate.PoolSource, with the same refusals and
// optimistic check as the Kubernetes one. Each worker added appears at once,
// UNAVAILABLE, and is ACTIVE workerStartDuration later.
func (c *Cluster) ScalePool(ctx context.Context, namespace, name string, from, to int32) error {
	if err := substrate.CheckScale(from, to); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied(DenyScalePools); err != nil {
		return err
	}
	c.advance()
	p := c.findPool(namespace, name)
	if p == nil {
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("pool %s/%s not found", namespace, name)}
	}
	if p.desired != from {
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: fmt.Sprintf("pool %s changed since the last refresh (desired is now %d)", p.key(), p.desired)}
	}
	start := c.now().Add(workerStartDuration)
	for range to - p.desired {
		c.addWorker(p, start)
	}
	p.desired = to
	p.generation++
	return nil
}

// addWorker adds a worker to p, UNAVAILABLE until start. Callers hold c.mu.
func (c *Cluster) addWorker(p *poolRec, start time.Time) {
	// A worker is named with the pool's next index, so a removed one's name
	// is never reused. The pod's suffix is a function of seed and index
	// alone, so it does not depend on what else the cluster was asked
	// before.
	i := p.next
	p.next++
	r := rand.New(rand.NewSource(c.seed ^ int64(i+1)*104729))
	c.workers = append(c.workers, workerRec{Worker: substrate.Worker{
		Name:      fmt.Sprintf("%s-%d", p.name, i),
		Namespace: p.namespace,
		Pool:      p.name,
		Pod:       fmt.Sprintf("%s-%d-%s", p.name, i, suffix(r, 5)),
		Node:      fmt.Sprintf("node-%d", i+1),
		State:     substrate.WorkerUnavailable,
		Capacity:  p.capacity(),
	}, start: start})
}

// capacity is what a worker of p offers: its CPU and memory limits (else
// requests), else the demo's default.
func (p *poolRec) capacity() substrate.Resources {
	r := substrate.Resources{CPUMilli: 8000, MemBytes: 32 << 30, Actors: 20}
	value := func(limit, request string) (*big.Rat, bool) {
		if limit == "" {
			limit = request
		}
		return substrate.QuantityValue(limit)
	}
	if v, ok := value(p.compute.CPULimit, p.compute.CPURequest); ok {
		m := new(big.Rat).Mul(v, big.NewRat(1000, 1))
		r.CPUMilli = new(big.Int).Quo(m.Num(), m.Denom()).Int64()
	}
	if v, ok := value(p.compute.MemLimit, p.compute.MemRequest); ok {
		r.MemBytes = new(big.Int).Quo(v.Num(), v.Denom()).Int64()
	}
	return r
}

// rolling reports whether p's workers are being replaced. Callers hold c.mu.
func (c *Cluster) rolling(p *poolRec) bool {
	if len(p.replace) > 0 {
		return true
	}
	for _, w := range c.workers {
		if w.Namespace == p.namespace && w.Pool == p.name && !w.drainAt.IsZero() {
			return true
		}
	}
	return false
}

// errRolling refuses a change to p while its workers are being replaced.
func errRolling(p *poolRec) error {
	return &substrate.Error{Kind: substrate.ErrOther, Msg: "pool " + p.key() + " is being rolled out; try again when it finishes"}
}

// SetPoolResources implements substrate.PoolSource, with the same refusals
// and optimistic check as the Kubernetes one, and replaces the pool's
// workers as the controller's Deployment does: at most 10% of the desired
// count (at least one) at a time, with no surge. Each old worker of a batch
// turns DRAINING, is gone workerStopDuration later (its actors CRASHED, as
// when any worker pod goes away), and a new worker with the new resources
// appears then, ACTIVE workerStartDuration later, when the next batch
// starts. A change, or a scale-down, while the workers are being replaced is
// refused.
func (c *Cluster) SetPoolResources(ctx context.Context, namespace, name string, old, new substrate.Compute) error {
	if err := substrate.CheckCompute(old, new); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied(DenyPatchPools); err != nil {
		return err
	}
	c.advance()
	p := c.findPool(namespace, name)
	switch {
	case p == nil:
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("pool %s/%s not found", namespace, name)}
	case p.compute != old:
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: "pool " + p.key() + " changed since the last refresh"}
	case c.rolling(p):
		return errRolling(p)
	}
	p.compute = new
	p.generation++
	batch := max((int(p.desired)+9)/10, 1)
	cycle := workerStopDuration + workerStartDuration
	now := c.now()
	n := 0
	for i := range c.workers {
		w := &c.workers[i]
		if w.Namespace != p.namespace || w.Pool != p.name || !w.stop.IsZero() {
			continue
		}
		w.drainAt = now.Add(time.Duration(n/batch) * cycle)
		p.replace = append(p.replace, w.drainAt.Add(workerStopDuration))
		n++
	}
	return nil
}

// roll advances every rollout to t: workers whose batch has come turn
// DRAINING, and replacements whose time has come appear. Callers hold c.mu.
func (c *Cluster) roll(t time.Time) {
	for i := range c.workers {
		w := &c.workers[i]
		if !w.drainAt.IsZero() && !t.Before(w.drainAt) {
			w.State, w.start, w.stop = substrate.WorkerDraining, time.Time{}, w.drainAt.Add(workerStopDuration)
			w.drainAt = time.Time{}
		}
	}
	for _, p := range c.pools {
		kept := p.replace[:0]
		for _, at := range p.replace {
			if t.Before(at) {
				kept = append(kept, at)
				continue
			}
			c.addWorker(p, at.Add(workerStartDuration))
		}
		p.replace = kept
	}
}

// RemoveWorker implements substrate.PoolSource: scaleDown for one pod.
func (c *Cluster) RemoveWorker(ctx context.Context, namespace, name, pod string, from int32) error {
	if err := substrate.CheckRemove(namespace, name, pod, from); err != nil {
		return err
	}
	return c.scaleDown(namespace, name, from, []string{pod})
}

// ScaleDownPool implements substrate.PoolSource through scaleDown.
func (c *Cluster) ScaleDownPool(ctx context.Context, namespace, name string, from int32, pods []string) error {
	if err := substrate.CheckScaleDown(namespace, name, pods, from); err != nil {
		return err
	}
	return c.scaleDown(namespace, name, from, pods)
}

// scaleDown removes pods from pool namespace/name, with the same refusals
// and optimistic check as the Kubernetes one: nothing changes unless every
// pod is a live worker of the pool. Each worker turns DRAINING at once and
// is gone workerStopDuration later; the pool's desired count drops at once.
// Like the Substrate API, it does not refuse a worker with actors: those
// still on it when it is gone become CRASHED.
func (c *Cluster) scaleDown(namespace, name string, from int32, pods []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied(DenyPatchPods); err != nil {
		return err
	}
	if err := c.denied(DenyScalePools); err != nil {
		return err
	}
	c.advance()
	p := c.findPool(namespace, name)
	chosen := make([]*workerRec, 0, len(pods))
	for _, pod := range pods {
		var w *workerRec
		for i := range c.workers {
			if c.workers[i].Namespace == namespace && c.workers[i].Pod == pod {
				w = &c.workers[i]
			}
		}
		podKey := namespace + "/" + pod
		switch {
		case w == nil:
			return &substrate.Error{Kind: substrate.ErrNotFound, Msg: "pod " + podKey + " not found"}
		case !w.stop.IsZero():
			return &substrate.Error{Kind: substrate.ErrOther, Msg: "pod " + podKey + " is already terminating"}
		case p == nil:
			return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("pool %s/%s not found", namespace, name)}
		case w.Pool != name:
			return &substrate.Error{Kind: substrate.ErrOther, Msg: "pod " + podKey + " is not a worker of pool " + p.key()}
		}
		chosen = append(chosen, w)
	}
	if p == nil {
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("pool %s/%s not found", namespace, name)}
	}
	if p.desired != from {
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: fmt.Sprintf("pool %s changed since the last refresh (desired is now %d)", p.key(), p.desired)}
	}
	if c.rolling(p) {
		return errRolling(p)
	}
	stop := c.now().Add(workerStopDuration)
	for _, w := range chosen {
		w.State, w.start, w.stop = substrate.WorkerDraining, time.Time{}, stop
	}
	p.desired -= int32(len(chosen))
	p.generation++
	return nil
}

// dropStopped removes every removed worker whose pod is gone by t, crashing
// and releasing the actors still on it, as the Substrate API's worker delete
// does. Callers hold c.mu.
func (c *Cluster) dropStopped(t time.Time) {
	kept := c.workers[:0]
	for _, w := range c.workers {
		if w.stop.IsZero() || t.Before(w.stop) {
			kept = append(kept, w)
			continue
		}
		for _, a := range c.actors {
			if a.Assignment == nil || a.Assignment.Worker != w.Name {
				continue
			}
			if a.State != substrate.StateCrashed {
				a.State, a.CrashMessage, a.CrashTime = substrate.StateCrashed, crashMessagePodGone, w.stop
			}
			a.Assignment, a.next, a.end = nil, 0, time.Time{}
			a.version++
		}
	}
	c.workers = kept
}

// DescribePool implements substrate.PoolSource: the pool as a WorkerPool
// object, in the shape kubectl prints it.
func (c *Cluster) DescribePool(ctx context.Context, namespace, name string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied(DenyListPools); err != nil {
		return "", err
	}
	c.advance()
	p := c.findPool(namespace, name)
	if p == nil {
		return "", &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("pool %s/%s not found", namespace, name)}
	}
	pool := c.poolOf(p)
	status := map[string]any{"replicas": pool.Replicas}
	if pool.Ready > 0 {
		status["readyReplicas"] = pool.Ready
	}
	obj := map[string]any{
		"apiVersion": "ate.dev/v1",
		"kind":       "WorkerPool",
		"metadata": map[string]any{
			"name":              p.name,
			"namespace":         p.namespace,
			"generation":        p.generation,
			"resourceVersion":   strconv.FormatInt(1000+p.generation, 10),
			"creationTimestamp": stamp(p.created),
		},
		"spec": map[string]any{
			"replicas":       p.desired,
			"workerImage":    poolImage,
			"sandboxClasses": []any{map[string]any{"name": poolSandboxClass}},
		},
		"status": status,
	}
	if r := resourcesObject(p.compute); r != nil {
		obj["spec"].(map[string]any)["template"] = map[string]any{"resources": r}
	}
	y, err := yaml.Marshal(obj)
	if err != nil {
		return "", &substrate.Error{Kind: substrate.ErrOther, Msg: err.Error()}
	}
	return string(y), nil
}

// resourcesObject is c as a WorkerPool's spec.template.resources, or nil
// when nothing is set.
func resourcesObject(c substrate.Compute) map[string]any {
	side := func(cpu, mem string) map[string]any {
		m := map[string]any{}
		if cpu != "" {
			m["cpu"] = cpu
		}
		if mem != "" {
			m["memory"] = mem
		}
		return m
	}
	out := map[string]any{}
	if r := side(c.CPURequest, c.MemRequest); len(r) > 0 {
		out["requests"] = r
	}
	if l := side(c.CPULimit, c.MemLimit); len(l) > 0 {
		out["limits"] = l
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
