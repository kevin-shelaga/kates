package substrate

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// ConfirmScaleStep is the largest increase of a pool's replicas that is
// confirmed with enter alone; a larger one, and any decrease, needs the
// pool's name typed.
const ConfirmScaleStep = 10

// MaxReplicas is the most workers kates sets on a pool.
const MaxReplicas = 1000

// Pool is a WorkerPool: the Kubernetes resource whose pods become workers.
// A worker belongs to it when the worker's Namespace and Pool are its own.
type Pool struct {
	Namespace, Name string
	Desired         int32    // spec.replicas
	Replicas        int32    // status.replicas: worker pods that exist
	Ready           int32    // status.readyReplicas
	Image           string   // spec.workerImage
	SandboxClasses  []string // spec.sandboxClasses[].name
	Compute         Compute  // spec.template.resources: each worker pod's CPU and memory
	Created         time.Time
}

// Compute is the CPU and memory of each worker pod of a pool, as Kubernetes
// quantities exactly as the WorkerPool stores them under
// spec.template.resources.requests and .limits; "" is unset.
type Compute struct {
	CPURequest, CPULimit, MemRequest, MemLimit string
}

// Key is the pool as "namespace/name".
func (p Pool) Key() string { return p.Namespace + "/" + p.Name }

// PoolSource reads WorkerPools, sets their replicas and worker resources and
// removes chosen workers. It talks to Kubernetes with the user's kubeconfig identity, not
// the Substrate API.
type PoolSource interface {
	ListPools(ctx context.Context) ([]Pool, error)
	// ScalePool raises the pool's desired replicas from from to to: the
	// only path that adds workers. It fails with ErrAborted when the pool's
	// desired count is no longer from, and refuses, without calling the
	// cluster, anything CheckScale refuses.
	ScalePool(ctx context.Context, namespace, name string, from, to int32) error
	// ScaleDownPool removes the worker pods pods of pool namespace/name and
	// lowers its desired replicas from from to from-len(pods): the only path
	// that lowers a replica count. It checks that each pod is a live worker
	// of that pool, marks them as the ones to remove and scales the pool
	// down. It fails with ErrAborted when the pool's desired count is no
	// longer from, and refuses, without calling the cluster, anything
	// CheckScaleDown refuses. It does not check that the workers are empty:
	// the caller must.
	ScaleDownPool(ctx context.Context, namespace, name string, from int32, pods []string) error
	// RemoveWorker is ScaleDownPool for the one pod pod, refusing what
	// CheckRemove refuses.
	RemoveWorker(ctx context.Context, namespace, name, pod string, from int32) error
	// SetPoolResources changes the CPU and memory requests and limits of
	// each worker pod of pool namespace/name from old to new: the values that
	// differ are set, or removed when new leaves them empty. The controller
	// then replaces every worker of the pool. It fails with ErrAborted when
	// the pool's values are no longer old, and refuses, without calling the
	// cluster, anything CheckCompute refuses.
	SetPoolResources(ctx context.Context, namespace, name string, old, new Compute) error
	// DescribePool returns the WorkerPool as YAML.
	DescribePool(ctx context.Context, namespace, name string) (string, error)
}

// CheckScale refuses a ScalePool that kates does not make: any that does not
// add workers, and any above MaxReplicas.
func CheckScale(from, to int32) error {
	switch {
	case to < 0 || to <= from:
		return &Error{Kind: ErrOther, Msg: "ScalePool only raises a pool's replicas"}
	case to > MaxReplicas:
		return &Error{Kind: ErrOther, Msg: fmt.Sprintf("a pool can have at most %d workers", MaxReplicas)}
	}
	return nil
}

// CheckScaleDown refuses a ScaleDownPool that kates does not make: one
// missing a namespace, pool or pod, one naming no pod or a pod twice, and
// one removing more workers than the pool desires.
func CheckScaleDown(namespace, pool string, pods []string, from int32) error {
	if namespace == "" || pool == "" || slices.Contains(pods, "") {
		return &Error{Kind: ErrOther, Msg: "a worker to remove needs a namespace, a pool and a pod"}
	}
	seen := map[string]bool{}
	for _, p := range pods {
		if seen[p] {
			return &Error{Kind: ErrOther, Msg: "pod " + p + " is listed twice"}
		}
		seen[p] = true
	}
	key := namespace + "/" + pool
	switch {
	case len(pods) == 0:
		return &Error{Kind: ErrOther, Msg: "no worker to remove was chosen"}
	case from <= 0:
		return &Error{Kind: ErrOther, Msg: "pool " + key + " has no worker to remove"}
	case int64(len(pods)) > int64(from):
		return &Error{Kind: ErrOther, Msg: fmt.Sprintf("pool %s has %s; %d cannot be removed", key, plural(int(from), "desired worker"), len(pods))}
	}
	return nil
}

// CheckRemove refuses a RemoveWorker that kates does not make: what
// CheckScaleDown refuses for the one pod.
func CheckRemove(namespace, pool, pod string, from int32) error {
	return CheckScaleDown(namespace, pool, []string{pod}, from)
}

// plural is "1 thing" or "n things".
func plural(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return fmt.Sprintf("%d %ss", n, thing)
}

// errNoPools is the pools part of a view when there is no PoolSource.
var errNoPools = &Error{Kind: ErrNotFound, Msg: "no Kubernetes client"}

// clonePools copies p down to each pool's sandbox classes.
func clonePools(p Part[Pool]) Part[Pool] {
	p = clonePart(p)
	for i := range p.Items {
		p.Items[i].SandboxClasses = clone(p.Items[i].SandboxClasses)
	}
	return p
}
