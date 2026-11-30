package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// podsGVR is the core Pod resource.
var podsGVR = schema.GroupVersionResource{Version: "v1", Resource: "pods"}

const (
	// deletionCostAnnotation ranks the pods a ReplicaSet removes when it
	// scales down: the lowest cost goes first, after unscheduled, pending
	// and not-ready pods.
	deletionCostAnnotation = "controller.kubernetes.io/pod-deletion-cost"
	// workerPoolLabel names the WorkerPool on each of its worker pods, as the
	// Substrate controller sets it (workerpool_apply.go).
	workerPoolLabel = "ate.dev/worker-pool"
)

// minDeletionCost is the lowest deletion cost: the pod removed first.
var minDeletionCost = strconv.Itoa(math.MinInt32)

// RemoveWorker implements substrate.PoolSource: scaleDown for one pod.
func (s *poolSource) RemoveWorker(ctx context.Context, namespace, name, pod string, from int32) error {
	if err := substrate.CheckRemove(namespace, name, pod, from); err != nil {
		return err
	}
	return s.scaleDown(ctx, namespace, name, from, []string{pod})
}

// ScaleDownPool implements substrate.PoolSource through scaleDown.
func (s *poolSource) ScaleDownPool(ctx context.Context, namespace, name string, from int32, pods []string) error {
	if err := substrate.CheckScaleDown(namespace, name, pods, from); err != nil {
		return err
	}
	return s.scaleDown(ctx, namespace, name, from, pods)
}

// scaleDown removes pods from pool namespace/name. Each pod is checked to be
// a live worker of the pool, all of one ReplicaSet, and the pool's desired
// count to still be from; then each pod gets the lowest deletion cost, in
// order, and the pool's scale is lowered by len(pods) with the
// resourceVersion it was read at. When a step is refused every annotation
// already set is put back as it was, once. When the scale's outcome is not
// known the annotations stay: the ReplicaSet could otherwise remove other
// workers.
func (s *poolSource) scaleDown(ctx context.Context, namespace, name string, from int32, pods []string) error {
	key := namespace + "/" + name
	podsAPI := s.pods.Namespace(namespace)

	getCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	before := make([]*string, len(pods)) // the cost each pod had, to put back
	replicaSet := ""
	for i, pod := range pods {
		p, err := podsAPI.Get(getCtx, pod, metav1.GetOptions{})
		if err != nil {
			return classifyPods("reading", namespace+"/"+pod, err)
		}
		if err := checkWorkerPod(p, namespace, name); err != nil {
			return err
		}
		// A Deployment mid-rollout scales its ReplicaSets proportionally, and
		// each honours the deletion cost of its own pods only: the chosen pods
		// must all be in the one being scaled.
		if rs := metav1.GetControllerOfNoCopy(p).Name; replicaSet == "" {
			replicaSet = rs
		} else if rs != replicaSet {
			return &substrate.Error{Kind: substrate.ErrOther, Msg: "pool " + key + " is being rolled out (its workers belong to more than one ReplicaSet); try again when it finishes"}
		}
		if v, ok := p.GetAnnotations()[deletionCostAnnotation]; ok {
			before[i] = &v
		}
	}
	res := s.pools.Namespace(namespace)
	scale, err := res.Get(getCtx, name, metav1.GetOptions{}, "scale")
	if err != nil {
		return classifyPools("scaling", key, err)
	}
	if cur := num(scale.Object, "spec", "replicas"); cur != from {
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: fmt.Sprintf("pool %s changed since the last refresh (desired is now %d)", key, cur)}
	}
	if err := unstructured.SetNestedField(scale.Object, int64(from)-int64(len(pods)), "spec", "replicas"); err != nil {
		return &substrate.Error{Kind: substrate.ErrOther, Msg: err.Error()}
	}

	// undo puts back the costs of the first n pods and says what it could not.
	undo := func(n int) string {
		var kept []string
		for i := range n {
			if err := patchCost(context.WithoutCancel(ctx), podsAPI, pods[i], before[i], s.timeout); err != nil {
				kept = append(kept, pods[i])
			}
		}
		switch {
		case len(kept) == 0:
			return ""
		case len(pods) == 1:
			return "; the pod keeps its deletion-cost annotation"
		case len(kept) == 1:
			return "; pod " + kept[0] + " keeps its deletion-cost annotation"
		}
		return "; pods " + strings.Join(kept, ", ") + " keep their deletion-cost annotation"
	}
	for i, pod := range pods {
		if err := patchCost(ctx, podsAPI, pod, &minDeletionCost, s.timeout); err != nil {
			e := classifyPods("patching", namespace+"/"+pod, err)
			n := i
			if !refused(err) {
				n++ // this patch may have been applied too
			}
			if n == 0 {
				return e
			}
			return &substrate.Error{Kind: substrate.KindOf(e), Msg: e.Error() + "; the pool was not changed" + undo(n)}
		}
	}
	putCtx, cancelPut := context.WithTimeout(ctx, s.timeout)
	defer cancelPut()
	if _, err := res.Update(putCtx, scale, metav1.UpdateOptions{}, "scale"); err != nil {
		e := classifyPools("scaling", key, err)
		if !refused(err) {
			// The server may have applied the scale: the annotations must
			// stay, or the ReplicaSet could remove other workers.
			return &substrate.Error{Kind: substrate.KindOf(e), Msg: e.Error() + "; the pool may have been scaled down; refresh to check"}
		}
		return &substrate.Error{Kind: substrate.KindOf(e), Msg: e.Error() + "; the pool was not changed" + undo(len(pods))}
	}
	return nil
}

// checkWorkerPod refuses a pod that is not a live worker of pool
// namespace/name: one terminating, one without the pool's label, and one not
// controlled by a ReplicaSet of the pool's Deployment, which the controller
// names after the pool. A ReplicaSet scale-down only honours the deletion
// cost of its own pods.
func checkWorkerPod(p *unstructured.Unstructured, namespace, name string) error {
	podKey, key := namespace+"/"+p.GetName(), namespace+"/"+name
	if p.GetDeletionTimestamp() != nil {
		return &substrate.Error{Kind: substrate.ErrOther, Msg: "pod " + podKey + " is already terminating"}
	}
	if p.GetLabels()[workerPoolLabel] != name {
		return &substrate.Error{Kind: substrate.ErrOther, Msg: "pod " + podKey + " is not a worker of pool " + key}
	}
	owner := metav1.GetControllerOfNoCopy(p)
	if owner == nil || owner.Kind != "ReplicaSet" || !strings.HasPrefix(owner.APIVersion, "apps/") || !strings.HasPrefix(owner.Name, name+"-") {
		return &substrate.Error{Kind: substrate.ErrOther, Msg: "pod " + podKey + " is not managed by the Deployment of pool " + key}
	}
	return nil
}

// patchCost sets the pod's deletion cost to cost, or removes it when cost is
// nil, with a merge patch that touches only that annotation.
func patchCost(ctx context.Context, pods dynamic.ResourceInterface, pod string, cost *string, timeout time.Duration) error {
	var v any
	if cost != nil {
		v = *cost
	}
	body, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{deletionCostAnnotation: v}}})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, err = pods.Patch(ctx, pod, types.MergePatchType, body, metav1.PatchOptions{})
	return err
}

// refused reports whether err is the API server turning a request down, so
// it certainly made no change: a 4xx status other than a timeout.
func refused(err error) bool {
	var st apierrors.APIStatus
	if !errors.As(err, &st) {
		return false
	}
	code := st.Status().Code
	return code >= 400 && code < 500 && code != 408
}

// classifyPods turns a Pod API error into a *substrate.Error with a short
// message. verb is "reading" or "patching"; podKey is "namespace/name".
func classifyPods(verb, podKey string, err error) error {
	ns, _, _ := strings.Cut(podKey, "/")
	switch {
	case apierrors.IsForbidden(err):
		return &substrate.Error{Kind: substrate.ErrPermission, Msg: fmt.Sprintf("%s pods in %s is forbidden", verb, ns)}
	case apierrors.IsNotFound(err):
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: "pod " + podKey + " not found"}
	case apierrors.IsConflict(err):
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: "pod " + podKey + " changed since the last refresh"}
	case apierrors.IsUnauthorized(err):
		return &substrate.Error{Kind: substrate.ErrUnauthenticated, Msg: "pods: unauthorized"}
	case errors.Is(err, context.DeadlineExceeded):
		return &substrate.Error{Kind: substrate.ErrUnavailable, Msg: fmt.Sprintf("%s pod %s did not answer in time", verb, podKey)}
	case apierrors.IsServiceUnavailable(err), apierrors.IsTimeout(err), apierrors.IsServerTimeout(err):
		return &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "the Kubernetes API is unavailable"}
	}
	return &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("%s pod %s: %v", verb, podKey, err)}
}
