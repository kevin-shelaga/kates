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

package conn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
)

// The Kubernetes port-forward API is pod-scoped, so "forwarding to a Service"
// means resolving its selector to one ready pod and its port mapping to a
// container port, then forwarding to that pod, as `kubectl port-forward svc/`
// does. Unlike upstream, the tunnel is supervised: when it ends while the
// session is open, a ready pod is selected again and the same local port is
// re-forwarded, so the gRPC connection reconnects by itself.

// tunnel is one established port-forward.
type tunnel struct {
	port int             // local port
	done <-chan struct{} // closed when the tunnel has ended
	stop func()          // tears the tunnel down; safe to call more than once
}

// forwardFunc establishes a tunnel on localPort (0 picks a free port).
type forwardFunc func(ctx context.Context, localPort int) (tunnel, error)

// podForwardFunc forwards localPort to targetPort on one pod.
type podForwardFunc func(ctx context.Context, namespace, pod string, localPort int, targetPort int32) (tunnel, error)

const (
	backoffBase = time.Second
	backoffMax  = 30 * time.Second
)

// backoff is the wait before re-forward attempt n (from 0): 1 s, 2 s, 4 s …
// capped at 30 s.
func backoff(n int) time.Duration {
	d := backoffBase
	for i := 0; i < n && d < backoffMax; i++ {
		d *= 2
	}
	return min(d, backoffMax)
}

// sleepCtx waits for d or until ctx is done.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// closeWaitMax bounds how long Close waits for the current tunnel to end, so
// quitting never hangs.
const closeWaitMax = 5 * time.Second

// supervisorDeps are the supervisor's injected collaborators.
type supervisorDeps struct {
	sleep       func(context.Context, time.Duration) error
	onReforward func()        // called after each successful re-forward, not the first forward
	closeWait   time.Duration // how long Close waits for the tunnel to end
}

// supervisor keeps a tunnel open on a fixed local port until Close.
type supervisor struct {
	port    int
	forward forwardFunc
	deps    supervisorDeps
	cancel  context.CancelFunc
	exited  chan struct{}
	once    sync.Once
}

// startSupervised establishes the first tunnel, returning its error if that
// fails, and then keeps it re-established until Close. The supervisor outlives
// ctx: only Close stops it.
func startSupervised(ctx context.Context, forward forwardFunc, deps supervisorDeps) (*supervisor, error) {
	first, err := safeForward(ctx, forward, 0)
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &supervisor{
		port:    first.port,
		forward: forward,
		deps:    deps,
		cancel:  cancel,
		exited:  make(chan struct{}),
	}
	go s.run(runCtx, first)
	return s, nil
}

// Port is the local port; it does not change across re-forwards.
func (s *supervisor) Port() int { return s.port }

// Close stops supervision and the current tunnel, and waits for the tunnel to
// end (at most deps.closeWait).
func (s *supervisor) Close() {
	s.once.Do(s.cancel)
	<-s.exited
}

func (s *supervisor) run(ctx context.Context, cur tunnel) {
	defer close(s.exited)
	for {
		select {
		case <-ctx.Done():
			s.end(cur)
			return
		case <-cur.done:
			cur.stop()
		}
		next, ok := s.reforward(ctx)
		if !ok {
			return
		}
		cur = next
		s.deps.onReforward()
	}
}

// end stops t and waits, at most deps.closeWait, for it to end.
func (s *supervisor) end(t tunnel) {
	t.stop()
	timer := time.NewTimer(s.deps.closeWait)
	defer timer.Stop()
	select {
	case <-t.done:
	case <-timer.C:
	}
}

// reforward retries with backoff until a tunnel is up or ctx is done.
func (s *supervisor) reforward(ctx context.Context) (tunnel, bool) {
	for attempt := 0; ; attempt++ {
		if err := s.deps.sleep(ctx, backoff(attempt)); err != nil {
			return tunnel{}, false
		}
		t, err := safeForward(ctx, s.forward, s.port)
		if ctx.Err() != nil {
			if err == nil {
				s.end(t)
			}
			return tunnel{}, false
		}
		if err == nil {
			return t, true
		}
	}
}

// safeForward calls forward, turning a panic into a failed attempt, so a bug
// in a forward is retried like any other failure instead of ending the
// process (which would leave the terminal in raw mode).
func safeForward(ctx context.Context, forward forwardFunc, localPort int) (t tunnel, err error) {
	defer func() {
		if r := recover(); r != nil {
			t, err = tunnel{}, fmt.Errorf("internal error: %v", r)
		}
	}()
	return forward(ctx, localPort)
}

// serviceForward returns a forwardFunc that, on every call, selects a ready
// pod behind the Service and forwards to the container port servicePort maps
// to on that pod.
func serviceForward(kube kubernetes.Interface, namespace, service string, servicePort int32, podForward podForwardFunc) forwardFunc {
	return func(ctx context.Context, localPort int) (tunnel, error) {
		pod, svc, err := firstReadyPodForService(ctx, kube, namespace, service)
		if err != nil {
			return tunnel{}, err
		}
		targetPort, err := resolveTargetPort(svc, pod, servicePort)
		if err != nil {
			return tunnel{}, err
		}
		return podForward(ctx, namespace, pod.Name, localPort, targetPort)
	}
}

// startServiceForward is the production forward start: a supervised tunnel
// to servicePort of the Service. It returns the local port and a stop func;
// onReforward is called after each successful re-forward.
func startServiceForward(ctx context.Context, config *rest.Config, kube kubernetes.Interface, namespace, service string, servicePort int32, onReforward func()) (int, func(), error) {
	fwd := serviceForward(kube, namespace, service, servicePort, podPortForward(config, kube))
	s, err := startSupervised(ctx, fwd, supervisorDeps{sleep: sleepCtx, onReforward: onReforward, closeWait: closeWaitMax})
	if err != nil {
		return 0, nil, err
	}
	return s.Port(), s.Close, nil
}

func firstReadyPodForService(ctx context.Context, kube kubernetes.Interface, namespace, service string) (*corev1.Pod, *corev1.Service, error) {
	svc, err := kube.CoreV1().Services(namespace).Get(ctx, service, metav1.GetOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("getting %s service: %w", service, err)
	}
	if len(svc.Spec.Selector) == 0 {
		return nil, nil, fmt.Errorf("service %s has no selector", service)
	}
	selector := labels.SelectorFromSet(svc.Spec.Selector).String()
	pods, err := kube.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, nil, fmt.Errorf("listing %s pods: %w", service, err)
	}
	for i := range pods.Items {
		if isPodReady(&pods.Items[i]) {
			return &pods.Items[i], svc, nil
		}
	}
	return nil, nil, fmt.Errorf("no ready %s pods in %s", service, namespace)
}

func resolveTargetPort(svc *corev1.Service, pod *corev1.Pod, servicePort int32) (int32, error) {
	for _, sp := range svc.Spec.Ports {
		if sp.Port != servicePort {
			continue
		}
		var port int32
		switch sp.TargetPort.Type {
		case intstr.Int:
			port = sp.TargetPort.IntVal
			if port == 0 {
				// targetPort defaults to port when omitted.
				port = sp.Port
			}
		case intstr.String:
			for _, c := range pod.Spec.Containers {
				for _, cp := range c.Ports {
					if cp.Name == sp.TargetPort.StrVal {
						port = cp.ContainerPort
					}
				}
			}
			if port == 0 {
				return 0, fmt.Errorf("named targetPort %q not found on pod %s", sp.TargetPort.StrVal, pod.Name)
			}
		}
		return port, nil
	}
	return 0, fmt.Errorf("service %s has no port %d", svc.Name, servicePort)
}

// podPortForward forwards localPort (0 for a free one) to targetPort on a
// pod, over the SPDY-over-WebSocket port-forward subresource.
func podPortForward(config *rest.Config, kube kubernetes.Interface) podForwardFunc {
	return func(ctx context.Context, namespace, podName string, localPort int, targetPort int32) (tunnel, error) {
		req := kube.CoreV1().RESTClient().Post().
			Resource("pods").
			Namespace(namespace).
			Name(podName).
			SubResource("portforward")

		dialer, err := portforward.NewSPDYOverWebsocketDialer(req.URL(), config)
		if err != nil {
			return tunnel{}, fmt.Errorf("creating websocket dialer: %w", err)
		}

		stopCh := make(chan struct{})
		var stopOnce sync.Once
		stop := func() { stopOnce.Do(func() { close(stopCh) }) }
		readyCh := make(chan struct{})
		fw, err := portforward.New(dialer, []string{fmt.Sprintf("%d:%d", localPort, targetPort)}, stopCh, readyCh, io.Discard, io.Discard)
		if err != nil {
			return tunnel{}, fmt.Errorf("creating port forwarder: %w", err)
		}

		done := make(chan struct{})
		var fwdErr error
		go func() {
			defer close(done)
			defer func() {
				if r := recover(); r != nil {
					fwdErr = fmt.Errorf("internal error: %v", r) // the tunnel ends and is re-forwarded
				}
			}()
			fwdErr = fw.ForwardPorts()
		}()
		select {
		case <-readyCh:
		case <-done:
			if fwdErr == nil {
				fwdErr = fmt.Errorf("port forward to %s ended before it was ready", podName)
			}
			return tunnel{}, fmt.Errorf("port forwarding: %w", fwdErr)
		case <-ctx.Done():
			stop()
			return tunnel{}, ctx.Err()
		}

		ports, err := fw.GetPorts()
		if err == nil && len(ports) == 0 {
			err = errors.New("no ports forwarded")
		}
		if err != nil {
			stop()
			return tunnel{}, fmt.Errorf("getting forwarded ports: %w", err)
		}
		return tunnel{port: int(ports[0].Local), done: done, stop: stop}, nil
	}
}

// isPodReady reports whether pod is running, not terminating, and Ready.
func isPodReady(pod *corev1.Pod) bool {
	if pod.Status.Phase != corev1.PodRunning || pod.DeletionTimestamp != nil {
		return false
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}
