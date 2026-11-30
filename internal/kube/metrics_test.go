package kube

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsfake "k8s.io/metrics/pkg/client/clientset/versioned/fake"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

var podMetricsGVR = metricsv1beta1.SchemeGroupVersion.WithResource("pods")

func usage(cpu, mem string) corev1.ResourceList {
	return corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(mem)}
}

func podMetrics(ns, name string, containers ...metricsv1beta1.ContainerMetrics) *metricsv1beta1.PodMetrics {
	return &metricsv1beta1.PodMetrics{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}, Containers: containers}
}

func newMetricsClient(t *testing.T, pods ...*metricsv1beta1.PodMetrics) *metricsfake.Clientset {
	t.Helper()
	cs := metricsfake.NewSimpleClientset()
	for _, p := range pods {
		if err := cs.Tracker().Create(podMetricsGVR, p, p.Namespace); err != nil {
			t.Fatal(err)
		}
	}
	return cs
}

func staticNamespaces(ns ...string) func() []string { return func() []string { return ns } }

func TestMetricsKeyedByNamespacePod(t *testing.T) {
	cs := newMetricsClient(t,
		podMetrics("ate-workers", "w-7f2",
			metricsv1beta1.ContainerMetrics{Name: "worker", Usage: usage("250m", "512Mi")},
			metricsv1beta1.ContainerMetrics{Name: "sidecar", Usage: usage("100m", "64Mi")},
		),
		podMetrics("ate-workers", "w-nowkr",
			metricsv1beta1.ContainerMetrics{Name: "a", Usage: usage("100m", "64Mi")},
			metricsv1beta1.ContainerMetrics{Name: "b", Usage: usage("50m", "32Mi")},
		),
		podMetrics("ate-workers", "w-empty"),
		podMetrics("elsewhere", "other", metricsv1beta1.ContainerMetrics{Name: "worker", Usage: usage("1", "1Gi")}),
	)
	got, err := NewMetrics(cs, staticNamespaces("ate-workers", "ate-workers")).WorkerUsage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]substrate.Usage{
		"ate-workers/w-7f2":   {CPUMilli: 250, MemBytes: 512 << 20}, // the worker container only
		"ate-workers/w-nowkr": {CPUMilli: 150, MemBytes: 96 << 20},  // no worker container: the sum
	}
	if len(got) != len(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %+v, want %+v", k, got[k], w)
		}
	}
	lists := 0
	for _, a := range cs.Actions() {
		if a.GetVerb() == "list" {
			lists++
		}
	}
	if lists != 1 {
		t.Errorf("%d list calls, want one per distinct namespace", lists)
	}
}

func TestMetricsNoNamespaces(t *testing.T) {
	cs := newMetricsClient(t)
	got, err := NewMetrics(cs, staticNamespaces()).WorkerUsage(context.Background())
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("got %v, %v; want an empty map and no error", got, err)
	}
	if n := len(cs.Actions()); n != 0 {
		t.Errorf("%d API calls with no namespaces", n)
	}
}

func failIn(cs *metricsfake.Clientset, ns string, err error) {
	cs.PrependReactor("list", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetNamespace() == ns {
			return true, nil, err
		}
		return false, nil, nil
	})
}

var podsGR = schema.GroupResource{Group: "metrics.k8s.io", Resource: "pods"}

func TestMetricsForbidden(t *testing.T) {
	cs := newMetricsClient(t)
	failIn(cs, "ate-workers", apierrors.NewForbidden(podsGR, "", errors.New("rbac says no")))
	_, err := NewMetrics(cs, staticNamespaces("ate-workers")).WorkerUsage(context.Background())
	if substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("err = %v (kind %v), want ErrPermission", err, substrate.KindOf(err))
	}
}

func TestMetricsNotInstalled(t *testing.T) {
	cs := newMetricsClient(t)
	failIn(cs, "ate-workers", apierrors.NewNotFound(podsGR, ""))
	_, err := NewMetrics(cs, staticNamespaces("ate-workers")).WorkerUsage(context.Background())
	if substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("err = %v (kind %v), want ErrNotFound", err, substrate.KindOf(err))
	}
}

func TestMetricsPartialFailure(t *testing.T) {
	cs := newMetricsClient(t, podMetrics("ate-workers", "w-1", metricsv1beta1.ContainerMetrics{Name: "worker", Usage: usage("1", "1Gi")}))
	failIn(cs, "locked", apierrors.NewForbidden(podsGR, "", errors.New("rbac says no")))
	got, err := NewMetrics(cs, staticNamespaces("locked", "ate-workers")).WorkerUsage(context.Background())
	if err != nil {
		t.Errorf("err = %v, want none while one namespace succeeded", err)
	}
	if got["ate-workers/w-1"] != (substrate.Usage{CPUMilli: 1000, MemBytes: 1 << 30}) {
		t.Errorf("got %v", got)
	}
}

func TestMetricsNamespaceTimeout(t *testing.T) {
	src := NewMetrics(newMetricsClient(t), staticNamespaces("slow", "fast")).(*metricsSource)
	if src.timeout != 5*time.Second {
		t.Errorf("per-namespace timeout = %v, want 5s", src.timeout)
	}
	src.timeout = 20 * time.Millisecond
	src.list = func(ctx context.Context, ns string) (*metricsv1beta1.PodMetricsList, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Errorf("%s: list has no deadline", ns)
		}
		if ns == "slow" {
			<-ctx.Done() // a metrics API that never answers
			return nil, ctx.Err()
		}
		return &metricsv1beta1.PodMetricsList{Items: []metricsv1beta1.PodMetrics{*podMetrics("fast", "w", metricsv1beta1.ContainerMetrics{Name: "worker", Usage: usage("1", "1Gi")})}}, nil
	}
	got, err := src.WorkerUsage(context.Background())
	if err != nil {
		t.Fatalf("err = %v; a slow namespace must not hide the others", err)
	}
	if _, ok := got["fast/w"]; !ok || len(got) != 1 {
		t.Errorf("usage = %v", got)
	}
	src.list = func(ctx context.Context, ns string) (*metricsv1beta1.PodMetricsList, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	_, err = src.WorkerUsage(context.Background())
	if substrate.KindOf(err) != substrate.ErrUnavailable || !strings.Contains(err.Error(), "did not answer in time") {
		t.Errorf("all namespaces timed out: err = %v", err)
	}
}
