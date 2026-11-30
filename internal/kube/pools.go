package kube

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// workerPoolsGVR is the WorkerPool resource: ate.dev/v1, namespaced, with a
// scale subresource on spec.replicas.
var workerPoolsGVR = schema.GroupVersionResource{Group: "ate.dev", Version: "v1", Resource: "workerpools"}

// poolsResource names the resource in messages, as kubectl does.
const poolsResource = "workerpools.ate.dev"

// poolsTimeout bounds each call of the pool source.
const poolsTimeout = 5 * time.Second

type poolSource struct {
	pools      dynamic.NamespaceableResourceInterface
	pods       dynamic.NamespaceableResourceInterface
	namespaces func() []string
	timeout    time.Duration
}

// NewPools returns a PoolSource that reads and scales WorkerPools, and
// annotates worker pods, with d.
// Pools are listed cluster-wide; when that is forbidden, in each namespace
// namespaces returns instead (the Substrate system namespace and the worker
// namespaces of the latest view).
func NewPools(d dynamic.Interface, namespaces func() []string) substrate.PoolSource {
	return &poolSource{pools: d.Resource(workerPoolsGVR), pods: d.Resource(podsGVR), namespaces: namespaces, timeout: poolsTimeout}
}

// ListPools implements substrate.PoolSource. In the namespace fallback a
// namespace that fails does not hide the others: the error is returned only
// when every namespace failed.
func (s *poolSource) ListPools(ctx context.Context) ([]substrate.Pool, error) {
	all, err := s.list(ctx, metav1.NamespaceAll)
	if err == nil {
		return all, nil
	}
	if !apierrors.IsForbidden(err) {
		return nil, classifyPools("listing", "", err)
	}
	firstErr := classifyPools("listing", "", err)
	var out []substrate.Pool
	seen := map[string]bool{}
	listed := 0
	for _, ns := range s.namespaces() {
		if ns == "" || seen[ns] {
			continue
		}
		seen[ns] = true
		pools, err := s.list(ctx, ns)
		if err != nil {
			continue
		}
		listed++
		out = append(out, pools...)
	}
	if listed == 0 {
		return nil, firstErr
	}
	return out, nil
}

func (s *poolSource) list(ctx context.Context, ns string) ([]substrate.Pool, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	list, err := s.pools.Namespace(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]substrate.Pool, 0, len(list.Items))
	for _, item := range list.Items {
		out = append(out, poolOf(item.Object))
	}
	return out, nil
}

// poolOf maps a WorkerPool object; a missing field is its zero value.
func poolOf(obj map[string]any) substrate.Pool {
	p := substrate.Pool{
		Namespace: str(obj, "metadata", "namespace"),
		Name:      str(obj, "metadata", "name"),
		Desired:   num(obj, "spec", "replicas"),
		Replicas:  num(obj, "status", "replicas"),
		Ready:     num(obj, "status", "readyReplicas"),
		Image:     str(obj, "spec", "workerImage"),
	}
	if t, err := time.Parse(time.RFC3339, str(obj, "metadata", "creationTimestamp")); err == nil {
		p.Created = t
	}
	p.Compute = computeOf(obj)
	classes, _, _ := unstructured.NestedSlice(obj, "spec", "sandboxClasses")
	for _, c := range classes {
		if m, ok := c.(map[string]any); ok {
			if n := str(m, "name"); n != "" {
				p.SandboxClasses = append(p.SandboxClasses, n)
			}
		}
	}
	return p
}

// resourcesPath is where a WorkerPool keeps its worker pods' compute
// resources (WorkerPoolPodTemplate.Resources).
var resourcesPath = []string{"spec", "template", "resources"}

// computeOf reads the CPU and memory requests and limits of a WorkerPool.
func computeOf(obj map[string]any) substrate.Compute {
	q := func(side, name string) string {
		return quantity(obj, append(append([]string(nil), resourcesPath...), side, name)...)
	}
	return substrate.Compute{
		CPURequest: q("requests", "cpu"), CPULimit: q("limits", "cpu"),
		MemRequest: q("requests", "memory"), MemLimit: q("limits", "memory"),
	}
}

// quantity reads a resource quantity as stored: a string, or a bare number
// when the object was written with one.
func quantity(obj map[string]any, path ...string) string {
	v, _, _ := unstructured.NestedFieldNoCopy(obj, path...)
	switch n := v.(type) {
	case string:
		return n
	case int64:
		return strconv.FormatInt(n, 10)
	case int32:
		return strconv.FormatInt(int64(n), 10)
	case int:
		return strconv.Itoa(n)
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return ""
}

func str(obj map[string]any, path ...string) string {
	v, _, _ := unstructured.NestedFieldNoCopy(obj, path...)
	s, _ := v.(string)
	return s
}

// num reads an integer field, as JSON decoding or a client built it.
func num(obj map[string]any, path ...string) int32 {
	v, _, _ := unstructured.NestedFieldNoCopy(obj, path...)
	switch n := v.(type) {
	case int64:
		return int32(n)
	case int32:
		return n
	case int:
		return int32(n)
	case float64:
		return int32(n)
	}
	return 0
}

// ScalePool implements substrate.PoolSource through the scale subresource.
// The update carries the resourceVersion the desired count was read at, so a
// change in between is rejected rather than overwritten.
func (s *poolSource) ScalePool(ctx context.Context, namespace, name string, from, to int32) error {
	if err := substrate.CheckScale(from, to); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	key := namespace + "/" + name
	res := s.pools.Namespace(namespace)
	scale, err := res.Get(ctx, name, metav1.GetOptions{}, "scale")
	if err != nil {
		return classifyPools("scaling", key, err)
	}
	if cur := num(scale.Object, "spec", "replicas"); cur != from {
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: fmt.Sprintf("pool %s changed since the last refresh (desired is now %d)", key, cur)}
	}
	if err := unstructured.SetNestedField(scale.Object, int64(to), "spec", "replicas"); err != nil {
		return &substrate.Error{Kind: substrate.ErrOther, Msg: err.Error()}
	}
	if _, err := res.Update(ctx, scale, metav1.UpdateOptions{}, "scale"); err != nil {
		return classifyPools("scaling", key, err)
	}
	return nil
}

// DescribePool implements substrate.PoolSource: the WorkerPool as YAML,
// without metadata.managedFields.
func (s *poolSource) DescribePool(ctx context.Context, namespace, name string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	obj, err := s.pools.Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return "", classifyPools("reading", namespace+"/"+name, err)
	}
	unstructured.RemoveNestedField(obj.Object, "metadata", "managedFields")
	y, err := yaml.Marshal(obj.Object)
	if err != nil {
		return "", &substrate.Error{Kind: substrate.ErrOther, Msg: err.Error()}
	}
	return string(y), nil
}

// classifyPools turns a WorkerPool API error into a *substrate.Error with a
// short message. verb is "listing", "scaling", "reading" or "patching"; key is the pool
// ("namespace/name"), or "" for a list.
func classifyPools(verb, key string, err error) error {
	where := ""
	if key != "" {
		ns, _, _ := strings.Cut(key, "/")
		where = " in " + ns
	}
	switch {
	case apierrors.IsForbidden(err):
		return &substrate.Error{Kind: substrate.ErrPermission, Msg: fmt.Sprintf("%s %s%s is forbidden", verb, poolsResource, where)}
	case apierrors.IsNotFound(err) && key == "":
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: "the WorkerPool resource (" + poolsResource + ") is not installed"}
	case apierrors.IsNotFound(err):
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: "pool " + key + " not found"}
	case apierrors.IsConflict(err):
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: "pool " + key + " changed since the last refresh"}
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		// The server's own reason, e.g. a validation rule of the WorkerPool.
		msg := err.Error()
		var st apierrors.APIStatus
		if errors.As(err, &st) && st.Status().Message != "" {
			msg = st.Status().Message
		}
		return &substrate.Error{Kind: substrate.ErrOther, Msg: "the API server refused the change: " + msg}
	case apierrors.IsUnauthorized(err):
		return &substrate.Error{Kind: substrate.ErrUnauthenticated, Msg: poolsResource + ": unauthorized"}
	case errors.Is(err, context.DeadlineExceeded):
		return &substrate.Error{Kind: substrate.ErrUnavailable, Msg: fmt.Sprintf("%s %s did not answer in time", verb, poolsResource)}
	case apierrors.IsServiceUnavailable(err), apierrors.IsTimeout(err), apierrors.IsServerTimeout(err):
		return &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "the Kubernetes API is unavailable"}
	}
	return &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("%s %s: %v", verb, poolsResource, err)}
}
