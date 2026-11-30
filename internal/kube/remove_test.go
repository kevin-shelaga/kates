package kube

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

var corePodsGR = schema.GroupResource{Resource: "pods"}

// workerPod is a worker pod of pool as the WorkerPool controller makes it:
// labelled with the pool and controlled by a ReplicaSet of the pool's
// Deployment.
func workerPod(ns, name, pool string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata": map[string]any{
			"namespace": ns,
			"name":      name,
			"labels":    map[string]any{"ate.dev/worker-pool": pool, "pod-template-hash": "7d9f8c6b5"},
			"ownerReferences": []any{map[string]any{
				"apiVersion": "apps/v1", "kind": "ReplicaSet", "name": pool + "-7d9f8c6b5",
				"uid": "rs-uid", "controller": true, "blockOwnerDeletion": true,
			}},
		},
	}}
}

func newRemoveClient(objs ...runtime.Object) *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{workerPoolsGVR: "WorkerPoolList", podsGVR: "PodList"}, objs...)
}

// mutations are the calls that change something, as "verb resource[/sub]".
func mutations(dc *dynamicfake.FakeDynamicClient) []string {
	var out []string
	for _, a := range dc.Actions() {
		switch a.GetVerb() {
		case "get", "list", "watch":
			continue
		}
		s := a.GetVerb() + " " + a.GetResource().Resource
		if a.GetSubresource() != "" {
			s += "/" + a.GetSubresource()
		}
		out = append(out, s)
	}
	return out
}

// patches are the bodies of every pod patch, in order.
func patches(t *testing.T, dc *dynamicfake.FakeDynamicClient) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, a := range dc.Actions() {
		p, ok := a.(k8stesting.PatchAction)
		if !ok {
			continue
		}
		if p.GetPatchType() != "application/merge-patch+json" {
			t.Errorf("patch type %q, want a merge patch", p.GetPatchType())
		}
		var body map[string]any
		if err := json.Unmarshal(p.GetPatch(), &body); err != nil {
			t.Fatal(err)
		}
		out = append(out, body)
	}
	return out
}

func annotations(t *testing.T, dc *dynamicfake.FakeDynamicClient, ns, name string) map[string]string {
	t.Helper()
	p, err := dc.Resource(podsGVR).Namespace(ns).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return p.GetAnnotations()
}

const minCost = "-2147483648"

func TestRemoveWorker(t *testing.T) {
	dc := newRemoveClient(workerPod("ate-system", "pool-a-0-abcde", "pool-a"))
	sc := &scaleCluster{replicas: 5, rv: "77"}
	sc.install(dc)
	if err := NewPools(dc, staticNamespaces()).RemoveWorker(context.Background(), "ate-system", "pool-a", "pool-a-0-abcde", 5); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(mutations(dc), ","); got != "patch pods,update workerpools/scale" {
		t.Fatalf("mutations = %s, want the pod annotated, then the pool scaled", got)
	}
	ps := patches(t, dc)
	want := map[string]any{"metadata": map[string]any{"annotations": map[string]any{"controller.kubernetes.io/pod-deletion-cost": minCost}}}
	if len(ps) != 1 || !jsonEqual(ps[0], want) {
		t.Errorf("patch = %v, want only the deletion-cost annotation", ps)
	}
	if a := annotations(t, dc, "ate-system", "pool-a-0-abcde"); a["controller.kubernetes.io/pod-deletion-cost"] != minCost {
		t.Errorf("annotations = %v", a)
	}
	if len(sc.updates) != 1 {
		t.Fatalf("%d scale updates, want 1", len(sc.updates))
	}
	u := sc.updates[0]
	n, _, _ := unstructured.NestedInt64(u.Object, "spec", "replicas")
	if n != 4 || u.GetResourceVersion() != "77" || u.GetName() != "pool-a" || u.GetNamespace() != "ate-system" {
		t.Errorf("scale update = %v, want replicas 4 at resourceVersion 77", u.Object)
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestRemoveWorkerRefusesWithoutCalling(t *testing.T) {
	for _, c := range []struct {
		ns, pool, pod string
		from          int32
	}{
		{"ate-system", "pool-a", "pool-a-0-abcde", 0},
		{"ate-system", "pool-a", "pool-a-0-abcde", -1},
		{"", "pool-a", "pool-a-0-abcde", 5},
		{"ate-system", "", "pool-a-0-abcde", 5},
		{"ate-system", "pool-a", "", 5},
	} {
		dc := newRemoveClient(workerPod("ate-system", "pool-a-0-abcde", "pool-a"))
		(&scaleCluster{replicas: 5, rv: "1"}).install(dc)
		err := NewPools(dc, staticNamespaces()).RemoveWorker(context.Background(), c.ns, c.pool, c.pod, c.from)
		if err == nil {
			t.Errorf("%+v: no error", c)
		}
		if n := len(dc.Actions()); n != 0 {
			t.Errorf("%+v: %d API calls, want none", c, n)
		}
	}
}

func TestRemoveWorkerRefusals(t *testing.T) {
	terminating := workerPod("ate-system", "pool-a-0-abcde", "pool-a")
	now := metav1.NewTime(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC))
	terminating.SetDeletionTimestamp(&now)
	otherPool := workerPod("ate-system", "pool-a-0-abcde", "pool-b")
	unlabelled := workerPod("ate-system", "pool-a-0-abcde", "pool-a")
	unlabelled.SetLabels(nil)
	notReplicaSet := workerPod("ate-system", "pool-a-0-abcde", "pool-a")
	notReplicaSet.SetOwnerReferences(nil)
	otherOwner := workerPod("ate-system", "pool-a-0-abcde", "pool-a")
	refs := otherOwner.GetOwnerReferences()
	refs[0].Name = "pool-b-7d9f8c6b5"
	otherOwner.SetOwnerReferences(refs)
	for _, c := range []struct {
		name string
		pod  *unstructured.Unstructured // nil: no pod
		from int32
		kind substrate.ErrKind
		msg  string
	}{
		{"pod missing", nil, 5, substrate.ErrNotFound, "pod ate-system/pool-a-0-abcde not found"},
		{"terminating", terminating, 5, substrate.ErrOther, "pod ate-system/pool-a-0-abcde is already terminating"},
		{"another pool", otherPool, 5, substrate.ErrOther, "pod ate-system/pool-a-0-abcde is not a worker of pool ate-system/pool-a"},
		{"no pool label", unlabelled, 5, substrate.ErrOther, "pod ate-system/pool-a-0-abcde is not a worker of pool ate-system/pool-a"},
		{"no ReplicaSet", notReplicaSet, 5, substrate.ErrOther, "pod ate-system/pool-a-0-abcde is not managed by the Deployment of pool ate-system/pool-a"},
		{"another ReplicaSet", otherOwner, 5, substrate.ErrOther, "pod ate-system/pool-a-0-abcde is not managed by the Deployment of pool ate-system/pool-a"},
		{"stale from", workerPod("ate-system", "pool-a-0-abcde", "pool-a"), 4, substrate.ErrAborted, "pool ate-system/pool-a changed since the last refresh (desired is now 5)"},
	} {
		var objs []runtime.Object
		if c.pod != nil {
			objs = append(objs, c.pod)
		}
		dc := newRemoveClient(objs...)
		sc := &scaleCluster{replicas: 5, rv: "1"}
		sc.install(dc)
		err := NewPools(dc, staticNamespaces()).RemoveWorker(context.Background(), "ate-system", "pool-a", "pool-a-0-abcde", c.from)
		if substrate.KindOf(err) != c.kind || err.Error() != c.msg {
			t.Errorf("%s: err = %v (%v), want %q", c.name, err, substrate.KindOf(err), c.msg)
		}
		if m := mutations(dc); len(m) != 0 {
			t.Errorf("%s: mutations %v, want none", c.name, m)
		}
	}
}

func TestRemoveWorkerScaleFailsAfterAnnotation(t *testing.T) {
	for _, c := range []struct {
		name string
		put  error
		kind substrate.ErrKind
		msg  string
	}{
		{"conflict", apierrors.NewConflict(poolsGR, "pool-a", errors.New("modified")), substrate.ErrAborted,
			"pool ate-system/pool-a changed since the last refresh; the pool was not changed"},
		{"forbidden", apierrors.NewForbidden(poolsGR, "pool-a", errors.New("no")), substrate.ErrPermission,
			"scaling workerpools.ate.dev in ate-system is forbidden; the pool was not changed"},
	} {
		pod := workerPod("ate-system", "pool-a-0-abcde", "pool-a")
		dc := newRemoveClient(pod)
		sc := &scaleCluster{replicas: 5, rv: "77", failPut: c.put}
		sc.install(dc)
		err := NewPools(dc, staticNamespaces()).RemoveWorker(context.Background(), "ate-system", "pool-a", "pool-a-0-abcde", 5)
		if substrate.KindOf(err) != c.kind || err.Error() != c.msg {
			t.Errorf("%s: err = %v (%v), want %q", c.name, err, substrate.KindOf(err), c.msg)
		}
		if got := strings.Join(mutations(dc), ","); got != "patch pods,update workerpools/scale,patch pods" {
			t.Errorf("%s: mutations = %s, want annotate, scale, annotation removed", c.name, got)
		}
		ps := patches(t, dc)
		undo := map[string]any{"metadata": map[string]any{"annotations": map[string]any{"controller.kubernetes.io/pod-deletion-cost": nil}}}
		if len(ps) != 2 || !jsonEqual(ps[1], undo) {
			t.Errorf("%s: patches = %v, want the annotation removed", c.name, ps)
		}
		if a := annotations(t, dc, "ate-system", "pool-a-0-abcde"); a["controller.kubernetes.io/pod-deletion-cost"] != "" {
			t.Errorf("%s: annotation left behind: %v", c.name, a)
		}
	}
}

func TestRemoveWorkerRestoresAnEarlierCost(t *testing.T) {
	pod := workerPod("ate-system", "pool-a-0-abcde", "pool-a")
	pod.SetAnnotations(map[string]string{"controller.kubernetes.io/pod-deletion-cost": "100", "keep": "me"})
	dc := newRemoveClient(pod)
	(&scaleCluster{replicas: 5, rv: "77", failPut: apierrors.NewConflict(poolsGR, "pool-a", errors.New("modified"))}).install(dc)
	if err := NewPools(dc, staticNamespaces()).RemoveWorker(context.Background(), "ate-system", "pool-a", "pool-a-0-abcde", 5); err == nil {
		t.Fatal("no error")
	}
	a := annotations(t, dc, "ate-system", "pool-a-0-abcde")
	if a["controller.kubernetes.io/pod-deletion-cost"] != "100" || a["keep"] != "me" {
		t.Errorf("annotations = %v, want the earlier cost restored and the others untouched", a)
	}
}

func TestRemoveWorkerUncertainScaleKeepsAnnotation(t *testing.T) {
	dc := newRemoveClient(workerPod("ate-system", "pool-a-0-abcde", "pool-a"))
	(&scaleCluster{replicas: 5, rv: "77", failPut: apierrors.NewServerTimeout(poolsGR, "update", 1)}).install(dc)
	err := NewPools(dc, staticNamespaces()).RemoveWorker(context.Background(), "ate-system", "pool-a", "pool-a-0-abcde", 5)
	if err == nil || !strings.Contains(err.Error(), "the pool may have been scaled down; refresh to check") {
		t.Errorf("err = %v", err)
	}
	if got := strings.Join(mutations(dc), ","); got != "patch pods,update workerpools/scale" {
		t.Errorf("mutations = %s: an annotation must stay while the scale may have happened", got)
	}
}

func TestRemoveWorkerUndoFails(t *testing.T) {
	dc := newRemoveClient(workerPod("ate-system", "pool-a-0-abcde", "pool-a"))
	(&scaleCluster{replicas: 5, rv: "77", failPut: apierrors.NewConflict(poolsGR, "pool-a", errors.New("modified"))}).install(dc)
	patched := 0
	dc.PrependReactor("patch", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if patched++; patched > 1 {
			return true, nil, apierrors.NewForbidden(corePodsGR, "pool-a-0-abcde", errors.New("no"))
		}
		return false, nil, nil
	})
	err := NewPools(dc, staticNamespaces()).RemoveWorker(context.Background(), "ate-system", "pool-a", "pool-a-0-abcde", 5)
	want := "pool ate-system/pool-a changed since the last refresh; the pool was not changed; the pod keeps its deletion-cost annotation"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestRemoveWorkerPodErrors(t *testing.T) {
	for _, c := range []struct {
		name       string
		verb       string
		err        error
		kind       substrate.ErrKind
		msg        string
		mutationsN int
	}{
		{"get forbidden", "get", apierrors.NewForbidden(corePodsGR, "pool-a-0-abcde", errors.New("no")), substrate.ErrPermission, "reading pods in ate-system is forbidden", 0},
		{"patch forbidden", "patch", apierrors.NewForbidden(corePodsGR, "pool-a-0-abcde", errors.New("no")), substrate.ErrPermission, "patching pods in ate-system is forbidden", 1},
		{"patch gone", "patch", apierrors.NewNotFound(corePodsGR, "pool-a-0-abcde"), substrate.ErrNotFound, "pod ate-system/pool-a-0-abcde not found", 1},
	} {
		dc := newRemoveClient(workerPod("ate-system", "pool-a-0-abcde", "pool-a"))
		sc := &scaleCluster{replicas: 5, rv: "1"}
		sc.install(dc)
		dc.PrependReactor(c.verb, "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, c.err
		})
		err := NewPools(dc, staticNamespaces()).RemoveWorker(context.Background(), "ate-system", "pool-a", "pool-a-0-abcde", 5)
		if substrate.KindOf(err) != c.kind || err.Error() != c.msg {
			t.Errorf("%s: err = %v (%v), want %q", c.name, err, substrate.KindOf(err), c.msg)
		}
		if len(sc.updates) != 0 {
			t.Errorf("%s: the pool was scaled", c.name)
		}
		if m := mutations(dc); len(m) != c.mutationsN {
			t.Errorf("%s: mutations %v", c.name, m)
		}
	}
}

func TestRemoveWorkerScaleReadErrors(t *testing.T) {
	for _, c := range []struct {
		name string
		get  error
		kind substrate.ErrKind
		msg  string
	}{
		{"forbidden", apierrors.NewForbidden(poolsGR, "pool-a", errors.New("no")), substrate.ErrPermission, "scaling workerpools.ate.dev in ate-system is forbidden"},
		{"gone", apierrors.NewNotFound(poolsGR, "pool-a"), substrate.ErrNotFound, "pool ate-system/pool-a not found"},
	} {
		dc := newRemoveClient(workerPod("ate-system", "pool-a-0-abcde", "pool-a"))
		(&scaleCluster{replicas: 5, rv: "1", failGet: c.get}).install(dc)
		err := NewPools(dc, staticNamespaces()).RemoveWorker(context.Background(), "ate-system", "pool-a", "pool-a-0-abcde", 5)
		if substrate.KindOf(err) != c.kind || err.Error() != c.msg {
			t.Errorf("%s: err = %v (%v), want %q", c.name, err, substrate.KindOf(err), c.msg)
		}
		if m := mutations(dc); len(m) != 0 {
			t.Errorf("%s: mutations %v", c.name, m)
		}
	}
}

func TestScalePoolStillRefusesScaleDown(t *testing.T) {
	dc := newRemoveClient(workerPod("ate-system", "pool-a-0-abcde", "pool-a"))
	(&scaleCluster{replicas: 5, rv: "1"}).install(dc)
	err := NewPools(dc, staticNamespaces()).ScalePool(context.Background(), "ate-system", "pool-a", 5, 4)
	if err == nil || err.Error() != "ScalePool only raises a pool's replicas" || len(dc.Actions()) != 0 {
		t.Errorf("ScalePool 5→4: err %v, %d calls", err, len(dc.Actions()))
	}
}

// costs are the deletion-cost annotations of the named pods, "" when unset.
func costs(t *testing.T, dc *dynamicfake.FakeDynamicClient, ns string, pods ...string) []string {
	t.Helper()
	var out []string
	for _, p := range pods {
		out = append(out, annotations(t, dc, ns, p)[deletionCostAnnotation])
	}
	return out
}

// patchedPods are the pods each pod patch was sent to, in order.
func patchedPods(dc *dynamicfake.FakeDynamicClient) []string {
	var out []string
	for _, a := range dc.Actions() {
		if p, ok := a.(k8stesting.PatchAction); ok {
			out = append(out, p.GetName())
		}
	}
	return out
}

func TestScaleDownPool(t *testing.T) {
	dc := newRemoveClient(
		workerPod("ate-system", "pool-a-0-aaaaa", "pool-a"),
		workerPod("ate-system", "pool-a-1-bbbbb", "pool-a"),
		workerPod("ate-system", "pool-a-2-ccccc", "pool-a"),
	)
	sc := &scaleCluster{replicas: 5, rv: "77"}
	sc.install(dc)
	err := NewPools(dc, staticNamespaces()).ScaleDownPool(context.Background(), "ate-system", "pool-a", 5, []string{"pool-a-2-ccccc", "pool-a-0-aaaaa"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(mutations(dc), ","); got != "patch pods,patch pods,update workerpools/scale" {
		t.Fatalf("mutations = %s, want both pods annotated, then the pool scaled", got)
	}
	if got := strings.Join(patchedPods(dc), ","); got != "pool-a-2-ccccc,pool-a-0-aaaaa" {
		t.Errorf("patched %s", got)
	}
	want := map[string]any{"metadata": map[string]any{"annotations": map[string]any{deletionCostAnnotation: minCost}}}
	for _, p := range patches(t, dc) {
		if !jsonEqual(p, want) {
			t.Errorf("patch = %v, want only the deletion-cost annotation", p)
		}
	}
	if got := costs(t, dc, "ate-system", "pool-a-0-aaaaa", "pool-a-1-bbbbb", "pool-a-2-ccccc"); strings.Join(got, ",") != minCost+",,"+minCost {
		t.Errorf("costs = %q, want only the chosen pods marked", got)
	}
	if len(sc.updates) != 1 {
		t.Fatalf("%d scale updates, want 1", len(sc.updates))
	}
	n, _, _ := unstructured.NestedInt64(sc.updates[0].Object, "spec", "replicas")
	if n != 3 || sc.updates[0].GetResourceVersion() != "77" {
		t.Errorf("scale update = %v, want replicas 3 at resourceVersion 77", sc.updates[0].Object)
	}
}

func TestScaleDownPoolRefusesWithoutCalling(t *testing.T) {
	for _, pods := range [][]string{nil, {}, {"pool-a-0-aaaaa", "pool-a-0-aaaaa"}, {"pool-a-0-aaaaa", ""}, {"a", "b", "c", "d", "e", "f"}} {
		dc := newRemoveClient(workerPod("ate-system", "pool-a-0-aaaaa", "pool-a"))
		(&scaleCluster{replicas: 5, rv: "1"}).install(dc)
		err := NewPools(dc, staticNamespaces()).ScaleDownPool(context.Background(), "ate-system", "pool-a", 5, pods)
		if err == nil {
			t.Errorf("%q: no error", pods)
		}
		if n := len(dc.Actions()); n != 0 {
			t.Errorf("%q: %d API calls, want none", pods, n)
		}
	}
}

func TestScaleDownPoolRefusals(t *testing.T) {
	terminating := workerPod("ate-system", "pool-a-1-bbbbb", "pool-a")
	now := metav1.NewTime(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC))
	terminating.SetDeletionTimestamp(&now)
	newerRS := workerPod("ate-system", "pool-a-1-bbbbb", "pool-a")
	refs := newerRS.GetOwnerReferences()
	refs[0].Name = "pool-a-5c4b3a291"
	newerRS.SetOwnerReferences(refs)
	for _, c := range []struct {
		name   string
		second *unstructured.Unstructured // nil: no such pod
		from   int32
		kind   substrate.ErrKind
		msg    string
	}{
		{"second missing", nil, 5, substrate.ErrNotFound, "pod ate-system/pool-a-1-bbbbb not found"},
		{"second terminating", terminating, 5, substrate.ErrOther, "pod ate-system/pool-a-1-bbbbb is already terminating"},
		{"second of another pool", workerPod("ate-system", "pool-a-1-bbbbb", "pool-b"), 5, substrate.ErrOther, "pod ate-system/pool-a-1-bbbbb is not a worker of pool ate-system/pool-a"},
		{"mid-rollout", newerRS, 5, substrate.ErrOther, "pool ate-system/pool-a is being rolled out (its workers belong to more than one ReplicaSet); try again when it finishes"},
		{"stale from", workerPod("ate-system", "pool-a-1-bbbbb", "pool-a"), 4, substrate.ErrAborted, "pool ate-system/pool-a changed since the last refresh (desired is now 5)"},
	} {
		objs := []runtime.Object{workerPod("ate-system", "pool-a-0-aaaaa", "pool-a")}
		if c.second != nil {
			objs = append(objs, c.second)
		}
		dc := newRemoveClient(objs...)
		sc := &scaleCluster{replicas: 5, rv: "1"}
		sc.install(dc)
		err := NewPools(dc, staticNamespaces()).ScaleDownPool(context.Background(), "ate-system", "pool-a", c.from, []string{"pool-a-0-aaaaa", "pool-a-1-bbbbb"})
		if substrate.KindOf(err) != c.kind || err.Error() != c.msg {
			t.Errorf("%s: err = %v (%v), want %q", c.name, err, substrate.KindOf(err), c.msg)
		}
		if m := mutations(dc); len(m) != 0 {
			t.Errorf("%s: mutations %v, want none", c.name, m)
		}
	}
}

func TestScaleDownPoolConflictRestoresEveryAnnotation(t *testing.T) {
	first := workerPod("ate-system", "pool-a-0-aaaaa", "pool-a")
	first.SetAnnotations(map[string]string{deletionCostAnnotation: "100", "keep": "me"})
	dc := newRemoveClient(first, workerPod("ate-system", "pool-a-1-bbbbb", "pool-a"))
	(&scaleCluster{replicas: 5, rv: "77", failPut: apierrors.NewConflict(poolsGR, "pool-a", errors.New("modified"))}).install(dc)
	err := NewPools(dc, staticNamespaces()).ScaleDownPool(context.Background(), "ate-system", "pool-a", 5, []string{"pool-a-0-aaaaa", "pool-a-1-bbbbb"})
	if want := "pool ate-system/pool-a changed since the last refresh; the pool was not changed"; substrate.KindOf(err) != substrate.ErrAborted || err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if got := strings.Join(mutations(dc), ","); got != "patch pods,patch pods,update workerpools/scale,patch pods,patch pods" {
		t.Errorf("mutations = %s", got)
	}
	if got := costs(t, dc, "ate-system", "pool-a-0-aaaaa", "pool-a-1-bbbbb"); strings.Join(got, ",") != "100," {
		t.Errorf("costs = %q, want each put back as it was", got)
	}
	if a := annotations(t, dc, "ate-system", "pool-a-0-aaaaa"); a["keep"] != "me" {
		t.Errorf("annotations = %v", a)
	}
}

func TestScaleDownPoolUncertainScaleKeepsAnnotations(t *testing.T) {
	dc := newRemoveClient(workerPod("ate-system", "pool-a-0-aaaaa", "pool-a"), workerPod("ate-system", "pool-a-1-bbbbb", "pool-a"))
	(&scaleCluster{replicas: 5, rv: "77", failPut: apierrors.NewServerTimeout(poolsGR, "update", 1)}).install(dc)
	err := NewPools(dc, staticNamespaces()).ScaleDownPool(context.Background(), "ate-system", "pool-a", 5, []string{"pool-a-0-aaaaa", "pool-a-1-bbbbb"})
	if err == nil || !strings.Contains(err.Error(), "the pool may have been scaled down; refresh to check") {
		t.Errorf("err = %v", err)
	}
	if got := strings.Join(mutations(dc), ","); got != "patch pods,patch pods,update workerpools/scale" {
		t.Errorf("mutations = %s: annotations must stay while the scale may have happened", got)
	}
	if got := costs(t, dc, "ate-system", "pool-a-0-aaaaa", "pool-a-1-bbbbb"); strings.Join(got, ",") != minCost+","+minCost {
		t.Errorf("costs = %q", got)
	}
}

func TestScaleDownPoolPatchFailsUndoesTheFirst(t *testing.T) {
	dc := newRemoveClient(workerPod("ate-system", "pool-a-0-aaaaa", "pool-a"), workerPod("ate-system", "pool-a-1-bbbbb", "pool-a"))
	sc := &scaleCluster{replicas: 5, rv: "77"}
	sc.install(dc)
	dc.PrependReactor("patch", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.(k8stesting.PatchAction).GetName() == "pool-a-1-bbbbb" {
			return true, nil, apierrors.NewForbidden(corePodsGR, "pool-a-1-bbbbb", errors.New("no"))
		}
		return false, nil, nil
	})
	err := NewPools(dc, staticNamespaces()).ScaleDownPool(context.Background(), "ate-system", "pool-a", 5, []string{"pool-a-0-aaaaa", "pool-a-1-bbbbb"})
	if want := "patching pods in ate-system is forbidden; the pool was not changed"; err == nil || err.Error() != want || substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("err = %v, want %q", err, want)
	}
	if len(sc.updates) != 0 {
		t.Error("the pool was scaled")
	}
	if got := strings.Join(patchedPods(dc), ","); got != "pool-a-0-aaaaa,pool-a-1-bbbbb,pool-a-0-aaaaa" {
		t.Errorf("patched %s, want the first put back", got)
	}
	if got := costs(t, dc, "ate-system", "pool-a-0-aaaaa"); got[0] != "" {
		t.Errorf("cost left behind: %q", got)
	}
}

func TestScaleDownPoolUndoFailsNamesThePods(t *testing.T) {
	dc := newRemoveClient(workerPod("ate-system", "pool-a-0-aaaaa", "pool-a"), workerPod("ate-system", "pool-a-1-bbbbb", "pool-a"))
	(&scaleCluster{replicas: 5, rv: "77", failPut: apierrors.NewConflict(poolsGR, "pool-a", errors.New("modified"))}).install(dc)
	patched := 0
	dc.PrependReactor("patch", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if patched++; patched > 2 {
			return true, nil, apierrors.NewForbidden(corePodsGR, "x", errors.New("no"))
		}
		return false, nil, nil
	})
	err := NewPools(dc, staticNamespaces()).ScaleDownPool(context.Background(), "ate-system", "pool-a", 5, []string{"pool-a-0-aaaaa", "pool-a-1-bbbbb"})
	want := "pool ate-system/pool-a changed since the last refresh; the pool was not changed; pods pool-a-0-aaaaa, pool-a-1-bbbbb keep their deletion-cost annotation"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}
