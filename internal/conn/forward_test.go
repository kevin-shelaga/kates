package conn

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
)

func TestBackoffSequence(t *testing.T) {
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30, 30}
	for i, w := range want {
		if got := backoff(i); got != w*time.Second {
			t.Fatalf("backoff(%d) = %v; want %v", i, got, w*time.Second)
		}
	}
	if got := backoff(1000); got != 30*time.Second {
		t.Fatalf("backoff(1000) = %v; want 30s", got)
	}
}

// fakeTunnels hands out tunnels the test can end, and records every forward call.
type fakeTunnels struct {
	mu      sync.Mutex
	calls   []int // requested local port per call
	fail    []bool
	tunnels []*fakeTunnel
	called  chan int
}

type fakeTunnel struct {
	done     chan struct{}
	stopped  chan struct{}
	once     sync.Once
	doneOnce sync.Once
}

// drop ends the tunnel, as a lost connection to the pod does.
func (ft *fakeTunnel) drop() { ft.doneOnce.Do(func() { close(ft.done) }) }

// stop tears the tunnel down; like the real one, the tunnel then ends.
func (ft *fakeTunnel) stop() {
	ft.once.Do(func() { close(ft.stopped) })
	ft.drop()
}

func (f *fakeTunnels) forward(_ context.Context, localPort int) (tunnel, error) {
	f.mu.Lock()
	i := len(f.calls)
	f.calls = append(f.calls, localPort)
	fail := i < len(f.fail) && f.fail[i]
	var ft *fakeTunnel
	if !fail {
		ft = &fakeTunnel{done: make(chan struct{}), stopped: make(chan struct{})}
		f.tunnels = append(f.tunnels, ft)
	}
	f.mu.Unlock()
	if f.called != nil {
		f.called <- localPort
	}
	if fail {
		return tunnel{}, errors.New("no ready pods")
	}
	port := localPort
	if port == 0 {
		port = 40123
	}
	return tunnel{port: port, done: ft.done, stop: ft.stop}, nil
}

func (f *fakeTunnels) tunnel(i int) *fakeTunnel {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tunnels[i]
}

// recordingSleep records each requested delay and returns immediately unless
// the context is already done.
type recordingSleep struct {
	mu     sync.Mutex
	delays []time.Duration
}

func (r *recordingSleep) sleep(ctx context.Context, d time.Duration) error {
	r.mu.Lock()
	r.delays = append(r.delays, d)
	r.mu.Unlock()
	return ctx.Err()
}

func (r *recordingSleep) got() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.delays...)
}

func testDeps(sleep func(context.Context, time.Duration) error) supervisorDeps {
	return supervisorDeps{sleep: sleep, onReforward: func() {}, closeWait: 5 * time.Second}
}

func waitCall(t *testing.T, ch chan int) int {
	t.Helper()
	select {
	case p := <-ch:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a forward call")
		return 0
	}
}

func TestSupervisorReforwardsOnSamePortWithBackoff(t *testing.T) {
	ft := &fakeTunnels{
		fail:   []bool{false, true, true, true, true, true, true, false},
		called: make(chan int, 16),
	}
	rs := &recordingSleep{}
	s, err := startSupervised(context.Background(), ft.forward, testDeps(rs.sleep))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if waitCall(t, ft.called) != 0 {
		t.Fatal("first forward should ask for a free port (0)")
	}
	if s.Port() != 40123 {
		t.Fatalf("Port = %d; want 40123", s.Port())
	}

	ft.tunnel(0).drop() // the tunnel drops
	for i := 0; i < 7; i++ {
		if p := waitCall(t, ft.called); p != 40123 {
			t.Fatalf("re-forward %d asked for port %d; want 40123", i, p)
		}
	}
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30}
	got := rs.got()
	if len(got) != len(want) {
		t.Fatalf("delays = %v; want %v seconds", got, want)
	}
	for i := range want {
		if got[i] != want[i]*time.Second {
			t.Fatalf("delays = %v; want %v seconds", got, want)
		}
	}
	if s.Port() != 40123 {
		t.Fatalf("Port after re-forward = %d; want 40123", s.Port())
	}

	// After a successful re-forward the backoff starts again at 1 s.
	ft.tunnel(1).drop()
	waitCall(t, ft.called)
	if d := rs.got(); d[len(d)-1] != time.Second {
		t.Fatalf("delay after recovery = %v; want 1s", d[len(d)-1])
	}
}

func TestSupervisorNotifiesEachSuccessfulReforward(t *testing.T) {
	ft := &fakeTunnels{
		fail:   []bool{false, true, false, false},
		called: make(chan int, 16),
	}
	notified := make(chan struct{}, 16)
	deps := testDeps((&recordingSleep{}).sleep)
	deps.onReforward = func() { notified <- struct{}{} }
	s, err := startSupervised(context.Background(), ft.forward, deps)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	waitCall(t, ft.called)
	expectNotified := func(want int) {
		t.Helper()
		for i := 0; i < want; i++ {
			select {
			case <-notified:
			case <-time.After(5 * time.Second):
				t.Fatalf("notification %d of %d not received", i+1, want)
			}
		}
		select {
		case <-notified:
			t.Fatal("unexpected extra notification")
		case <-time.After(50 * time.Millisecond):
		}
	}
	expectNotified(0) // not on the initial forward

	ft.tunnel(0).drop()
	waitCall(t, ft.called) // fails
	waitCall(t, ft.called) // succeeds
	expectNotified(1)

	ft.tunnel(1).drop()
	waitCall(t, ft.called) // succeeds
	expectNotified(1)
}

func TestSupervisorCloseWaitsForTunnelToEnd(t *testing.T) {
	done := make(chan struct{})
	stopped := make(chan struct{})
	var once sync.Once
	fwd := func(context.Context, int) (tunnel, error) {
		// stop only asks the tunnel to end; done closes when it has.
		return tunnel{port: 1, done: done, stop: func() { once.Do(func() { close(stopped) }) }}, nil
	}
	s, err := startSupervised(context.Background(), fwd, testDeps((&recordingSleep{}).sleep))
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	<-stopped
	select {
	case <-closed:
		t.Fatal("Close returned before the tunnel ended")
	case <-time.After(50 * time.Millisecond):
	}
	close(done)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return after the tunnel ended")
	}
}

func TestSupervisorCloseWaitIsBounded(t *testing.T) {
	fwd := func(context.Context, int) (tunnel, error) {
		return tunnel{port: 1, done: make(chan struct{}), stop: func() {}}, nil // never ends
	}
	deps := testDeps((&recordingSleep{}).sleep)
	deps.closeWait = 20 * time.Millisecond
	s, err := startSupervised(context.Background(), fwd, deps)
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close waited past its bound")
	}
}

func TestSupervisorInitialFailureIsReturned(t *testing.T) {
	ft := &fakeTunnels{fail: []bool{true}}
	if _, err := startSupervised(context.Background(), ft.forward, testDeps((&recordingSleep{}).sleep)); err == nil {
		t.Fatal("expected initial forward error")
	}
}

func TestSupervisorCloseStopsTunnel(t *testing.T) {
	ft := &fakeTunnels{}
	s, err := startSupervised(context.Background(), ft.forward, testDeps((&recordingSleep{}).sleep))
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return")
	}
	select {
	case <-ft.tunnel(0).stopped:
	default:
		t.Fatal("Close did not stop the active tunnel")
	}
	s.Close() // idempotent
}

func TestSupervisorCloseDuringBackoff(t *testing.T) {
	ft := &fakeTunnels{called: make(chan int, 4)}
	sleeping := make(chan struct{})
	blockingSleep := func(ctx context.Context, d time.Duration) error {
		close(sleeping)
		<-ctx.Done() // a real 30 s wait: only Close ends it
		return ctx.Err()
	}
	s, err := startSupervised(context.Background(), ft.forward, testDeps(blockingSleep))
	if err != nil {
		t.Fatal(err)
	}
	waitCall(t, ft.called)
	ft.tunnel(0).drop()
	<-sleeping
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not interrupt the backoff wait")
	}
	select {
	case p := <-ft.called:
		t.Fatalf("forward called after Close (port %d)", p)
	default:
	}
}

func TestSupervisorCloseDuringForward(t *testing.T) {
	started := make(chan struct{}, 2)
	var calls int
	var mu sync.Mutex
	stopped := make(chan struct{})
	first := make(chan struct{})
	fwd := func(ctx context.Context, localPort int) (tunnel, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			return tunnel{port: 5000, done: first, stop: func() {}}, nil
		}
		started <- struct{}{}
		<-ctx.Done()
		// A forward that completes despite the cancel must still be stopped.
		var once sync.Once
		done := make(chan struct{})
		return tunnel{port: localPort, done: done, stop: func() { once.Do(func() { close(stopped); close(done) }) }}, nil
	}
	s, err := startSupervised(context.Background(), fwd, testDeps((&recordingSleep{}).sleep))
	if err != nil {
		t.Fatal(err)
	}
	close(first)
	<-started
	s.Close()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("tunnel established during Close was not stopped")
	}
}

func TestSupervisorOutlivesOpenContext(t *testing.T) {
	ft := &fakeTunnels{called: make(chan int, 4)}
	ctx, cancel := context.WithCancel(context.Background())
	s, err := startSupervised(ctx, ft.forward, testDeps((&recordingSleep{}).sleep))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	waitCall(t, ft.called)
	cancel()
	ft.tunnel(0).drop()
	if p := waitCall(t, ft.called); p != 40123 {
		t.Fatalf("re-forward port = %d", p)
	}
}

func readyPod(name string, labels map[string]string, ready bool) *corev1.Pod {
	cond := corev1.ConditionFalse
	if ready {
		cond = corev1.ConditionTrue
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ate-system", Labels: labels},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name:  "api",
			Ports: []corev1.ContainerPort{{Name: "grpc", ContainerPort: 8443}},
		}}},
		Status: corev1.PodStatus{
			Phase:      corev1.PodRunning,
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: cond}},
		},
	}
}

func apiService(target intstr.IntOrString) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "ate-system"},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": "api"},
			Ports:    []corev1.ServicePort{{Port: 443, TargetPort: target}},
		},
	}
}

func TestIsPodReady(t *testing.T) {
	lbl := map[string]string{"app": "api"}
	if !isPodReady(readyPod("a", lbl, true)) {
		t.Fatal("ready running pod reported not ready")
	}
	if isPodReady(readyPod("a", lbl, false)) {
		t.Fatal("unready pod reported ready")
	}
	p := readyPod("a", lbl, true)
	p.Status.Phase = corev1.PodPending
	if isPodReady(p) {
		t.Fatal("pending pod reported ready")
	}
	p = readyPod("a", lbl, true)
	now := metav1.Now()
	p.DeletionTimestamp = &now
	if isPodReady(p) {
		t.Fatal("terminating pod reported ready")
	}
}

func TestResolveTargetPort(t *testing.T) {
	pod := readyPod("a", nil, true)
	for _, tc := range []struct {
		name    string
		target  intstr.IntOrString
		want    int32
		wantErr bool
	}{
		{"int", intstr.FromInt32(9000), 9000, false},
		{"omitted defaults to port", intstr.IntOrString{}, 443, false},
		{"named", intstr.FromString("grpc"), 8443, false},
		{"named missing", intstr.FromString("nope"), 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveTargetPort(apiService(tc.target), pod, 443)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("resolveTargetPort = %d, %v; want %d (err %t)", got, err, tc.want, tc.wantErr)
			}
		})
	}
	if _, err := resolveTargetPort(apiService(intstr.FromInt32(1)), pod, 80); err == nil {
		t.Fatal("expected error for unpublished service port")
	}
}

func TestServiceForwardReselectsReadyPod(t *testing.T) {
	lbl := map[string]string{"app": "api"}
	kube := fake.NewClientset(
		apiService(intstr.FromString("grpc")),
		readyPod("api-0", lbl, true),
		readyPod("api-1", lbl, true),
		readyPod("other", map[string]string{"app": "other"}, true),
	)
	type call struct {
		pod       string
		target    int32
		localPort int
	}
	var calls []call
	podFwd := func(_ context.Context, ns, pod string, localPort int, target int32) (tunnel, error) {
		if ns != "ate-system" {
			t.Errorf("namespace = %q", ns)
		}
		calls = append(calls, call{pod, target, localPort})
		return tunnel{port: 7000, done: make(chan struct{}), stop: func() {}}, nil
	}
	fwd := serviceForward(kube, "ate-system", "api", 443, podFwd)
	if _, err := fwd(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	// api-0 becomes unready; the next forward must pick api-1 on the same local port.
	p, _ := kube.CoreV1().Pods("ate-system").Get(context.Background(), "api-0", metav1.GetOptions{})
	p.Status.Conditions[0].Status = corev1.ConditionFalse
	if _, err := kube.CoreV1().Pods("ate-system").UpdateStatus(context.Background(), p, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := fwd(context.Background(), 7000); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %v", calls)
	}
	if calls[0].pod != "api-0" || calls[0].target != 8443 || calls[0].localPort != 0 {
		t.Fatalf("first forward = %+v", calls[0])
	}
	if calls[1].pod != "api-1" || calls[1].target != 8443 || calls[1].localPort != 7000 {
		t.Fatalf("second forward = %+v", calls[1])
	}
}

func TestServiceForwardNoReadyPods(t *testing.T) {
	kube := fake.NewClientset(apiService(intstr.FromInt32(8443)), readyPod("api-0", map[string]string{"app": "api"}, false))
	fwd := serviceForward(kube, "ate-system", "api", 443, func(context.Context, string, string, int, int32) (tunnel, error) {
		t.Fatal("pod forward called with no ready pods")
		return tunnel{}, nil
	})
	_, err := fwd(context.Background(), 0)
	if err == nil || !strings.Contains(err.Error(), "no ready api pods in ate-system") {
		t.Fatalf("err = %v", err)
	}
}

func TestServiceForwardNoSelector(t *testing.T) {
	svc := apiService(intstr.FromInt32(8443))
	svc.Spec.Selector = nil
	kube := fake.NewClientset(svc)
	_, err := serviceForward(kube, "ate-system", "api", 443, nil)(context.Background(), 0)
	if err == nil || !strings.Contains(err.Error(), "has no selector") {
		t.Fatalf("err = %v", err)
	}
}

func TestSupervisorRecoversForwardPanic(t *testing.T) {
	ft := &fakeTunnels{called: make(chan int, 16)}
	var mu sync.Mutex
	calls := 0
	forward := func(ctx context.Context, port int) (tunnel, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 2 {
			panic("forward boom")
		}
		return ft.forward(ctx, port)
	}
	s, err := startSupervised(context.Background(), forward, testDeps((&recordingSleep{}).sleep))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	waitCall(t, ft.called)
	ft.tunnel(0).drop() // the re-forward panics, and the next one succeeds
	if p := waitCall(t, ft.called); p != 40123 {
		t.Fatalf("re-forward after the panic asked for port %d; want 40123", p)
	}
}

func TestSupervisorFirstForwardPanicIsError(t *testing.T) {
	forward := func(context.Context, int) (tunnel, error) { panic("first boom") }
	_, err := startSupervised(context.Background(), forward, testDeps((&recordingSleep{}).sleep))
	if err == nil || err.Error() != "internal error: first boom" {
		t.Fatalf("err = %v, want internal error: first boom", err)
	}
}
