package kube

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/yaml"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

var poolsGR = schema.GroupResource{Group: "ate.dev", Resource: "workerpools"}

func workerPool(ns, name string, spec, status map[string]any) *unstructured.Unstructured {
	obj := map[string]any{
		"apiVersion": "ate.dev/v1",
		"kind":       "WorkerPool",
		"metadata": map[string]any{
			"namespace":         ns,
			"name":              name,
			"creationTimestamp": "2026-11-20T12:00:00Z",
			"resourceVersion":   "41",
			"managedFields":     []any{map[string]any{"manager": "kubectl", "operation": "Apply"}},
		},
	}
	if spec != nil {
		obj["spec"] = spec
	}
	if status != nil {
		obj["status"] = status
	}
	return &unstructured.Unstructured{Object: obj}
}

func newPoolClient(objs ...runtime.Object) *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{workerPoolsGVR: "WorkerPoolList"}, objs...)
}

func fullPool(ns, name string) *unstructured.Unstructured {
	return workerPool(ns, name,
		map[string]any{"replicas": int64(5), "workerImage": "registry.example/worker:v1", "sandboxClasses": []any{map[string]any{"name": "gvisor"}},
			"template": map[string]any{"resources": map[string]any{
				"requests": map[string]any{"cpu": "500m", "memory": "8Gi"},
				"limits":   map[string]any{"cpu": int64(2), "example.com/gpu": "1"},
			}}},
		map[string]any{"replicas": int64(5), "readyReplicas": int64(4)})
}

func TestListPoolsClusterWide(t *testing.T) {
	dc := newPoolClient(fullPool("ate-system", "pool-a"), workerPool("other", "bare", nil, nil))
	got, err := NewPools(dc, staticNamespaces()).ListPools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d pools: %+v", len(got), got)
	}
	byKey := map[string]substrate.Pool{}
	for _, p := range got {
		byKey[p.Key()] = p
	}
	a := byKey["ate-system/pool-a"]
	if a.Desired != 5 || a.Replicas != 5 || a.Ready != 4 || a.Image != "registry.example/worker:v1" ||
		len(a.SandboxClasses) != 1 || a.SandboxClasses[0] != "gvisor" ||
		!a.Created.Equal(time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("pool-a = %+v", a)
	}
	if want := (substrate.Compute{CPURequest: "500m", CPULimit: "2", MemRequest: "8Gi"}); a.Compute != want {
		t.Errorf("pool-a compute = %+v, want %+v", a.Compute, want)
	}
	b, ok := byKey["other/bare"]
	if !ok || b.Desired != 0 || b.Ready != 0 || b.Image != "" || len(b.SandboxClasses) != 0 || b.Compute != (substrate.Compute{}) {
		t.Errorf("a pool without spec or status = %+v (present %v)", b, ok)
	}
	lists := 0
	for _, a := range dc.Actions() {
		if a.GetVerb() == "list" {
			lists++
			if a.GetNamespace() != "" {
				t.Errorf("listed in %q, want cluster-wide", a.GetNamespace())
			}
		}
	}
	if lists != 1 {
		t.Errorf("%d lists, want 1", lists)
	}
}

func TestListPoolsFallsBackToNamespaces(t *testing.T) {
	dc := newPoolClient(fullPool("ate-system", "pool-a"), fullPool("workers", "pool-b"), fullPool("hidden", "pool-c"))
	dc.PrependReactor("list", "workerpools", func(a k8stesting.Action) (bool, runtime.Object, error) {
		switch a.GetNamespace() {
		case "":
			return true, nil, apierrors.NewForbidden(poolsGR, "", errors.New("cluster scope"))
		case "denied":
			return true, nil, apierrors.NewForbidden(poolsGR, "", errors.New("namespace scope"))
		}
		return false, nil, nil
	})
	got, err := NewPools(dc, staticNamespaces("ate-system", "workers", "denied", "workers")).ListPools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, p := range got {
		keys = append(keys, p.Key())
	}
	if strings.Join(keys, ",") != "ate-system/pool-a,workers/pool-b" && strings.Join(keys, ",") != "workers/pool-b,ate-system/pool-a" {
		t.Errorf("pools = %v, want those in ate-system and workers only", keys)
	}
	var listed []string
	for _, a := range dc.Actions() {
		if a.GetVerb() == "list" {
			listed = append(listed, a.GetNamespace())
		}
	}
	if strings.Join(listed, ",") != ",ate-system,workers,denied" {
		t.Errorf("listed in %q, want cluster-wide, then the system namespace and each worker namespace once", listed)
	}
}

func TestListPoolsForbiddenEverywhere(t *testing.T) {
	dc := newPoolClient()
	dc.PrependReactor("list", "workerpools", func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(poolsGR, "", errors.New("no"))
	})
	_, err := NewPools(dc, staticNamespaces("ate-system", "workers")).ListPools(context.Background())
	if substrate.KindOf(err) != substrate.ErrPermission || err.Error() != "listing workerpools.ate.dev is forbidden" {
		t.Errorf("err = %v (%v)", err, substrate.KindOf(err))
	}
}

func TestListPoolsNotInstalled(t *testing.T) {
	dc := newPoolClient()
	dc.PrependReactor("list", "workerpools", func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(poolsGR, "")
	})
	_, err := NewPools(dc, staticNamespaces("workers")).ListPools(context.Background())
	if substrate.KindOf(err) != substrate.ErrNotFound || err.Error() != "the WorkerPool resource (workerpools.ate.dev) is not installed" {
		t.Errorf("err = %v (%v)", err, substrate.KindOf(err))
	}
	if n := len(dc.Actions()); n != 1 {
		t.Errorf("%d calls, want 1: a missing resource type is not retried per namespace", n)
	}
}

// scaleCluster serves the scale subresource of pool-a as the API server
// does, recording each update.
type scaleCluster struct {
	replicas int64
	rv       string
	updates  []*unstructured.Unstructured
	failGet  error
	failPut  error
}

func (s *scaleCluster) install(dc *dynamicfake.FakeDynamicClient) {
	dc.PrependReactor("get", "workerpools", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetSubresource() != "scale" {
			return false, nil, nil
		}
		if s.failGet != nil {
			return true, nil, s.failGet
		}
		g := a.(k8stesting.GetAction)
		return true, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "autoscaling/v1", "kind": "Scale",
			"metadata": map[string]any{"name": g.GetName(), "namespace": g.GetNamespace(), "resourceVersion": s.rv},
			"spec":     map[string]any{"replicas": s.replicas},
			"status":   map[string]any{"replicas": s.replicas},
		}}, nil
	})
	dc.PrependReactor("update", "workerpools", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetSubresource() != "scale" {
			return false, nil, nil
		}
		if s.failPut != nil {
			return true, nil, s.failPut
		}
		u := a.(k8stesting.UpdateAction).GetObject().(*unstructured.Unstructured)
		s.updates = append(s.updates, u.DeepCopy())
		return true, u, nil
	})
}

func TestScalePool(t *testing.T) {
	dc := newPoolClient()
	sc := &scaleCluster{replicas: 5, rv: "77"}
	sc.install(dc)
	if err := NewPools(dc, staticNamespaces()).ScalePool(context.Background(), "ate-system", "pool-a", 5, 7); err != nil {
		t.Fatal(err)
	}
	if len(sc.updates) != 1 {
		t.Fatalf("%d updates, want 1", len(sc.updates))
	}
	u := sc.updates[0]
	n, _, _ := unstructured.NestedInt64(u.Object, "spec", "replicas")
	if n != 7 || u.GetResourceVersion() != "77" || u.GetName() != "pool-a" || u.GetNamespace() != "ate-system" || u.GetKind() != "Scale" {
		t.Errorf("update = %v", u.Object)
	}
	for _, a := range dc.Actions() {
		if a.GetSubresource() != "scale" || a.GetResource() != workerPoolsGVR {
			t.Errorf("call %s %v/%s, want only the workerpools scale subresource", a.GetVerb(), a.GetResource(), a.GetSubresource())
		}
	}
}

func TestScalePoolByMoreThanTen(t *testing.T) {
	dc := newPoolClient()
	sc := &scaleCluster{replicas: 5, rv: "77"}
	sc.install(dc)
	if err := NewPools(dc, staticNamespaces()).ScalePool(context.Background(), "ate-system", "pool-a", 5, 40); err != nil {
		t.Fatal(err)
	}
	if n, _, _ := unstructured.NestedInt64(sc.updates[0].Object, "spec", "replicas"); len(sc.updates) != 1 || n != 40 {
		t.Errorf("updates = %v", sc.updates)
	}
}

func TestScalePoolStale(t *testing.T) {
	dc := newPoolClient()
	sc := &scaleCluster{replicas: 6, rv: "78"}
	sc.install(dc)
	err := NewPools(dc, staticNamespaces()).ScalePool(context.Background(), "ate-system", "pool-a", 5, 6)
	if substrate.KindOf(err) != substrate.ErrAborted {
		t.Errorf("err = %v, want ErrAborted", err)
	}
	if len(sc.updates) != 0 {
		t.Error("a stale scale was written")
	}
}

func TestScalePoolConflict(t *testing.T) {
	dc := newPoolClient()
	sc := &scaleCluster{replicas: 5, rv: "77", failPut: apierrors.NewConflict(poolsGR, "pool-a", errors.New("modified"))}
	sc.install(dc)
	err := NewPools(dc, staticNamespaces()).ScalePool(context.Background(), "ate-system", "pool-a", 5, 6)
	if substrate.KindOf(err) != substrate.ErrAborted {
		t.Errorf("err = %v, want ErrAborted", err)
	}
}

func TestScalePoolErrors(t *testing.T) {
	for _, c := range []struct {
		name string
		get  error
		put  error
		kind substrate.ErrKind
		msg  string
	}{
		{"get forbidden", apierrors.NewForbidden(poolsGR, "pool-a", errors.New("no")), nil, substrate.ErrPermission, "scaling workerpools.ate.dev in ate-system is forbidden"},
		{"put forbidden", nil, apierrors.NewForbidden(poolsGR, "pool-a", errors.New("no")), substrate.ErrPermission, "scaling workerpools.ate.dev in ate-system is forbidden"},
		{"gone", apierrors.NewNotFound(poolsGR, "pool-a"), nil, substrate.ErrNotFound, "pool ate-system/pool-a not found"},
	} {
		dc := newPoolClient()
		sc := &scaleCluster{replicas: 5, rv: "1", failGet: c.get, failPut: c.put}
		sc.install(dc)
		err := NewPools(dc, staticNamespaces()).ScalePool(context.Background(), "ate-system", "pool-a", 5, 6)
		if substrate.KindOf(err) != c.kind || err.Error() != c.msg {
			t.Errorf("%s: err = %v (%v), want %q", c.name, err, substrate.KindOf(err), c.msg)
		}
	}
}

func TestScalePoolRefusesWithoutCalling(t *testing.T) {
	for _, c := range []struct {
		from, to int32
		want     string
	}{
		{5, 5, "ScalePool only raises a pool's replicas"},
		{5, 4, "ScalePool only raises a pool's replicas"},
		{0, -1, "ScalePool only raises a pool's replicas"},
		{5, 1001, "a pool can have at most 1000 workers"},
	} {
		dc := newPoolClient()
		(&scaleCluster{replicas: int64(c.from), rv: "1"}).install(dc)
		err := NewPools(dc, staticNamespaces()).ScalePool(context.Background(), "ate-system", "pool-a", c.from, c.to)
		if err == nil || err.Error() != c.want {
			t.Errorf("%d→%d: err = %v, want %q", c.from, c.to, err, c.want)
		}
		if n := len(dc.Actions()); n != 0 {
			t.Errorf("%d→%d: %d API calls, want none", c.from, c.to, n)
		}
	}
}

func TestDescribePool(t *testing.T) {
	dc := newPoolClient(fullPool("ate-system", "pool-a"))
	text, err := NewPools(dc, staticNamespaces()).DescribePool(context.Background(), "ate-system", "pool-a")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "managedFields") {
		t.Errorf("managedFields not removed:\n%s", text)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["kind"] != "WorkerPool" || doc["apiVersion"] != "ate.dev/v1" {
		t.Errorf("YAML:\n%s", text)
	}
	if !strings.Contains(text, "workerImage: registry.example/worker:v1") {
		t.Errorf("spec missing:\n%s", text)
	}
	_, err = NewPools(dc, staticNamespaces()).DescribePool(context.Background(), "ate-system", "nope")
	if substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("missing pool: %v", err)
	}
}
