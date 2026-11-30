// Copyright 2026 The Agent Substrate Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
// Modified for kates.

package kube

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsclient "k8s.io/metrics/pkg/client/clientset/versioned"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// workerContainer is the container whose usage is a worker pod's, as upstream.
const workerContainer = "worker"

// metricsTimeout bounds the metrics list of one namespace.
const metricsTimeout = 5 * time.Second

type metricsSource struct {
	namespaces func() []string
	timeout    time.Duration
	list       func(ctx context.Context, ns string) (*metricsv1beta1.PodMetricsList, error)
}

// NewMetrics returns a MetricsSource that lists pod metrics with m in each
// namespace namespaces returns (the worker namespaces of the latest view).
func NewMetrics(m metricsclient.Interface, namespaces func() []string) substrate.MetricsSource {
	return &metricsSource{
		namespaces: namespaces,
		timeout:    metricsTimeout,
		list: func(ctx context.Context, ns string) (*metricsv1beta1.PodMetricsList, error) {
			return m.MetricsV1beta1().PodMetricses(ns).List(ctx, metav1.ListOptions{})
		},
	}
}

// WorkerUsage returns pod usage keyed "namespace/pod". Each namespace's list
// has metricsTimeout to answer. A namespace that fails
// does not hide the others: the error is returned only when every namespace
// failed, as a *substrate.Error (ErrNotFound when the metrics API is not
// installed, ErrPermission when it is forbidden).
func (s *metricsSource) WorkerUsage(ctx context.Context) (map[string]substrate.Usage, error) {
	out := map[string]substrate.Usage{}
	seen := map[string]bool{}
	var firstErr error
	listed := 0
	for _, ns := range s.namespaces() {
		if seen[ns] {
			continue
		}
		seen[ns] = true
		lctx, cancel := context.WithTimeout(ctx, s.timeout)
		list, err := s.list(lctx, ns)
		cancel()
		if err != nil {
			if firstErr == nil {
				firstErr = classify(ns, err)
			}
			continue
		}
		listed++
		for _, pm := range list.Items {
			if u, ok := podUsage(pm); ok {
				out[pm.Namespace+"/"+pm.Name] = u
			}
		}
	}
	if listed == 0 && firstErr != nil {
		return out, firstErr
	}
	return out, nil
}

// podUsage is the worker container's usage, or the sum of every container's
// when there is no worker container, as upstream; ok is false for a pod with
// no containers.
func podUsage(pm metricsv1beta1.PodMetrics) (substrate.Usage, bool) {
	for _, c := range pm.Containers {
		if c.Name == workerContainer {
			return usageOf(c.Usage[corev1.ResourceCPU], c.Usage[corev1.ResourceMemory]), true
		}
	}
	if len(pm.Containers) == 0 {
		return substrate.Usage{}, false
	}
	var cpu, mem resource.Quantity
	for _, c := range pm.Containers {
		cpu.Add(c.Usage[corev1.ResourceCPU])
		mem.Add(c.Usage[corev1.ResourceMemory])
	}
	return usageOf(cpu, mem), true
}

func usageOf(cpu, mem resource.Quantity) substrate.Usage {
	return substrate.Usage{CPUMilli: cpu.MilliValue(), MemBytes: mem.Value()}
}

// classify turns a metrics API error into a *substrate.Error with a short
// message.
func classify(ns string, err error) error {
	switch {
	case apierrors.IsForbidden(err):
		return &substrate.Error{Kind: substrate.ErrPermission, Msg: fmt.Sprintf("pod metrics in %s are forbidden", ns)}
	case apierrors.IsNotFound(err):
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: "the metrics API is not installed"}
	case apierrors.IsUnauthorized(err):
		return &substrate.Error{Kind: substrate.ErrUnauthenticated, Msg: "pod metrics: unauthorized"}
	case errors.Is(err, context.DeadlineExceeded):
		return &substrate.Error{Kind: substrate.ErrUnavailable, Msg: fmt.Sprintf("pod metrics in %s did not answer in time", ns)}
	case apierrors.IsServiceUnavailable(err), apierrors.IsTimeout(err), apierrors.IsServerTimeout(err):
		return &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "the metrics API is unavailable"}
	}
	return &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("pod metrics in %s: %v", ns, err)}
}
