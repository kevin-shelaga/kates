package kube

import (
	"context"
	"errors"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	k8stesting "k8s.io/client-go/testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// templatePool is pool-a with a pod template carrying more than resources:
// a node selector, and a GPU limit beside CPU and memory.
func templatePool() *unstructured.Unstructured {
	return workerPool("ate-system", "pool-a", map[string]any{
		"replicas": int64(5), "workerImage": "registry.example/worker:v1",
		"template": map[string]any{
			"nodeSelector": map[string]any{"pool": "workers"},
			"resources": map[string]any{
				"requests": map[string]any{"cpu": "1", "memory": "4Gi"},
				"limits":   map[string]any{"cpu": "2", "memory": "8Gi", "example.com/gpu": "1"},
			},
		},
	}, nil)
}

var templateCompute = substrate.Compute{CPURequest: "1", CPULimit: "2", MemRequest: "4Gi", MemLimit: "8Gi"}

// patchBodies are the raw bodies of every patch, in order.
func patchBodies(t *testing.T, actions []k8stesting.Action) []string {
	t.Helper()
	var out []string
	for _, a := range actions {
		if p, ok := a.(k8stesting.PatchAction); ok {
			if p.GetPatchType() != "application/merge-patch+json" {
				t.Errorf("patch type %q, want a merge patch", p.GetPatchType())
			}
			out = append(out, string(p.GetPatch()))
		}
	}
	return out
}

func TestSetPoolResources(t *testing.T) {
	dc := newPoolClient(templatePool())
	next := substrate.Compute{CPURequest: "1500m", CPULimit: "2", MemRequest: "4Gi"} // CPU request raised, memory limit unset
	if err := NewPools(dc, staticNamespaces()).SetPoolResources(context.Background(), "ate-system", "pool-a", templateCompute, next); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(mutations(dc), ","); got != "patch workerpools" {
		t.Fatalf("mutations = %s, want one patch of the WorkerPool", got)
	}
	want := `{"metadata":{"resourceVersion":"41"},"spec":{"template":{"resources":{"limits":{"memory":null},"requests":{"cpu":"1500m"}}}}}`
	if got := patchBodies(t, dc.Actions()); len(got) != 1 || got[0] != want {
		t.Errorf("patch = %v, want %s", got, want)
	}
	obj, err := dc.Resource(workerPoolsGVR).Namespace("ate-system").Get(context.Background(), "pool-a", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if c := computeOf(obj.Object); c != next {
		t.Errorf("compute after = %+v, want %+v", c, next)
	}
	if gpu, _, _ := unstructured.NestedString(obj.Object, "spec", "template", "resources", "limits", "example.com/gpu"); gpu != "1" {
		t.Errorf("the GPU limit was disturbed: %v", obj.Object)
	}
	if sel, _, _ := unstructured.NestedString(obj.Object, "spec", "template", "nodeSelector", "pool"); sel != "workers" {
		t.Errorf("the node selector was disturbed: %v", obj.Object)
	}
	if img, _, _ := unstructured.NestedString(obj.Object, "spec", "workerImage"); img != "registry.example/worker:v1" {
		t.Errorf("the image was disturbed")
	}
}

func TestSetPoolResourcesOnAPoolWithoutTemplate(t *testing.T) {
	dc := newPoolClient(workerPool("ate-system", "pool-a", map[string]any{"replicas": int64(2), "workerImage": "w"}, nil))
	next := substrate.Compute{CPURequest: "2", MemLimit: "8Gi"}
	if err := NewPools(dc, staticNamespaces()).SetPoolResources(context.Background(), "ate-system", "pool-a", substrate.Compute{}, next); err != nil {
		t.Fatal(err)
	}
	want := `{"metadata":{"resourceVersion":"41"},"spec":{"template":{"resources":{"limits":{"memory":"8Gi"},"requests":{"cpu":"2"}}}}}`
	if got := patchBodies(t, dc.Actions()); len(got) != 1 || got[0] != want {
		t.Errorf("patch = %v, want %s", got, want)
	}
}

func TestSetPoolResourcesRefusesWithoutCalling(t *testing.T) {
	for _, c := range []struct {
		name string
		next substrate.Compute
		want string
	}{
		{"no change", templateCompute, "nothing to change"},
		{"syntax", substrate.Compute{CPURequest: "lots", CPULimit: "2", MemRequest: "4Gi", MemLimit: "8Gi"}, `CPU request "lots" is not a quantity (e.g. 500m, 2, 1.5)`},
		{"request over limit", substrate.Compute{CPURequest: "3", CPULimit: "2", MemRequest: "4Gi", MemLimit: "8Gi"}, "CPU request 3 is more than its limit 2"},
		{"zero", substrate.Compute{CPURequest: "1", CPULimit: "2", MemRequest: "0", MemLimit: "8Gi"}, "memory request must be more than 0"},
	} {
		dc := newPoolClient(templatePool())
		err := NewPools(dc, staticNamespaces()).SetPoolResources(context.Background(), "ate-system", "pool-a", templateCompute, c.next)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
		if n := len(dc.Actions()); n != 0 {
			t.Errorf("%s: %d API calls, want none", c.name, n)
		}
	}
	// The authoritative parse compares what the syntax check cannot: an
	// unchanged request in exponent form against a new limit.
	dc := newPoolClient(templatePool())
	odd := templateCompute
	odd.CPURequest = "1e3"
	next := odd
	next.CPULimit = "4"
	err := NewPools(dc, staticNamespaces()).SetPoolResources(context.Background(), "ate-system", "pool-a", odd, next)
	if want := "CPU request 1e3 is more than its limit 4"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if n := len(dc.Actions()); n != 0 {
		t.Errorf("%d API calls, want none", n)
	}
}

func TestSetPoolResourcesStale(t *testing.T) {
	dc := newPoolClient(templatePool())
	shown := templateCompute
	shown.CPULimit = "4" // not what the pool has now
	next := shown
	next.CPURequest = "2"
	err := NewPools(dc, staticNamespaces()).SetPoolResources(context.Background(), "ate-system", "pool-a", shown, next)
	if substrate.KindOf(err) != substrate.ErrAborted || err.Error() != "pool ate-system/pool-a changed since the last refresh" {
		t.Errorf("err = %v (%v)", err, substrate.KindOf(err))
	}
	if m := mutations(dc); len(m) != 0 {
		t.Errorf("mutations = %v", m)
	}
}

func TestSetPoolResourcesErrors(t *testing.T) {
	invalid := apierrors.NewInvalid(schema.GroupKind{Group: "ate.dev", Kind: "WorkerPool"}, "pool-a", field.ErrorList{field.Invalid(field.NewPath("spec", "template", "resources", "requests"), "64", "must be less than or equal to cpu limit of 2 \x1b[31m")})
	for _, c := range []struct {
		name string
		verb string
		err  error
		kind substrate.ErrKind
		msg  string
	}{
		{"conflict", "patch", apierrors.NewConflict(poolsGR, "pool-a", errors.New("modified")), substrate.ErrAborted, "pool ate-system/pool-a changed since the last refresh"},
		{"forbidden", "patch", apierrors.NewForbidden(poolsGR, "pool-a", errors.New("no")), substrate.ErrPermission, "patching workerpools.ate.dev in ate-system is forbidden"},
		{"read forbidden", "get", apierrors.NewForbidden(poolsGR, "pool-a", errors.New("no")), substrate.ErrPermission, "reading workerpools.ate.dev in ate-system is forbidden"},
		{"gone", "get", apierrors.NewNotFound(poolsGR, "pool-a"), substrate.ErrNotFound, "pool ate-system/pool-a not found"},
		{"invalid", "patch", invalid, substrate.ErrOther, "the API server refused the change: " + invalid.ErrStatus.Message},
	} {
		dc := newPoolClient(templatePool())
		dc.PrependReactor(c.verb, "workerpools", func(a k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, c.err
		})
		next := templateCompute
		next.CPURequest = "2"
		err := NewPools(dc, staticNamespaces()).SetPoolResources(context.Background(), "ate-system", "pool-a", templateCompute, next)
		if substrate.KindOf(err) != c.kind || err == nil || err.Error() != c.msg {
			t.Errorf("%s: err = %v (%v), want %q", c.name, err, substrate.KindOf(err), c.msg)
		}
	}
}
