package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

var refA = substrate.Ref{Atespace: "support", Name: "a"}

// jsonLine is a log record as substrate's actor logger writes it.
func jsonLine(t *testing.T, labelsKey string, ref substrate.Ref, container, msg string) string {
	t.Helper()
	labels := map[string]any{"ate.atespace": ref.Atespace, "ate.actor.name": ref.Name}
	if container != "" {
		labels["ate.actor.container.name"] = container
	}
	b, err := json.Marshal(map[string]any{
		"time":    "2026-11-26T12:00:00.5Z",
		"message": msg,
		labelsKey: labels,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseLineMatchesActor(t *testing.T) {
	for _, key := range []string{"labels", "logging.googleapis.com/labels"} {
		l, ok := parseLine([]byte(jsonLine(t, key, refA, "main", "hello world")), refA, substrate.LogFilter{})
		if !ok {
			t.Fatalf("%s: line for support/a not matched", key)
		}
		if l.Text != "hello world" {
			t.Errorf("%s: Text = %q", key, l.Text)
		}
		if want := time.Date(2026, 11, 26, 12, 0, 0, 5e8, time.UTC); !l.Time.Equal(want) {
			t.Errorf("%s: Time = %v, want %v", key, l.Time, want)
		}
		if l.Err != nil {
			t.Errorf("%s: Err = %v", key, l.Err)
		}
		if l.Container != "main" {
			t.Errorf("%s: Container = %q, want main", key, l.Container)
		}
	}
	if l, _ := parseLine([]byte(jsonLine(t, "labels", refA, "", "lifecycle")), refA, substrate.LogFilter{}); l.Container != "" {
		t.Errorf("lifecycle event Container = %q, want none", l.Container)
	}
}

func TestParseLineOtherActor(t *testing.T) {
	for _, other := range []substrate.Ref{
		{Atespace: "support", Name: "b"},
		{Atespace: "research", Name: "a"}, // same name, other atespace
	} {
		if _, ok := parseLine([]byte(jsonLine(t, "labels", other, "main", "x")), refA, substrate.LogFilter{}); ok {
			t.Errorf("line for %v matched support/a", other)
		}
	}
}

func TestParseLineNotJSON(t *testing.T) {
	for _, raw := range []string{"plain text", "", "[1,2]", `"str"`} {
		if _, ok := parseLine([]byte(raw), refA, substrate.LogFilter{}); ok {
			t.Errorf("%q matched", raw)
		}
	}
}

func TestParseLineSkipsSandbox(t *testing.T) {
	if _, ok := parseLine([]byte(jsonLine(t, "labels", refA, "_sandbox", "runsc")), refA, substrate.LogFilter{}); ok {
		t.Error("_sandbox diagnostics line shown")
	}
	if _, ok := parseLine([]byte(jsonLine(t, "labels", refA, "", "lifecycle")), refA, substrate.LogFilter{}); !ok {
		t.Error("lifecycle line (no container) not shown")
	}
}

func TestParseLineWithoutMessage(t *testing.T) {
	raw := `{"time":"2026-11-26T12:00:00Z","level":"info","count":3,"labels":{"ate.atespace":"support","ate.actor.name":"a","ate.actor.container.name":"main","app":"web"}}`
	l, ok := parseLine([]byte(raw), refA, substrate.LogFilter{})
	if !ok {
		t.Fatal("not matched")
	}
	if want := `{"count":3,"labels":{"app":"web"},"level":"info"}`; l.Text != want {
		t.Errorf("Text = %q, want %q", l.Text, want)
	}
}

func TestParseLineSanitizes(t *testing.T) {
	l, ok := parseLine([]byte(jsonLine(t, "labels", refA, "main", "\x1b]0;pwned\x07a\x1b[2Jb\r\n")), refA, substrate.LogFilter{})
	if !ok {
		t.Fatal("not matched")
	}
	if l.Text != "ab" {
		t.Errorf("Text = %q, want %q", l.Text, "ab")
	}
}

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[31mred\x1b[0m": "red",
		"a\x1b[2Jb":          "ab",
		"a\tb":               "a\tb",
		"a\x07b":             "ab",
		"a\x1b]0;title\x07b": "ab",
		"a\u009b2Jb":         "a2Jb",
		"a\rb\nc\x00d\x7fe":  "abcde",
	} {
		if got := sanitize(in); got != want {
			t.Errorf("sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

// fakeCluster scripts the resolver, the pod log streams and the re-resolve ticker.
type fakeCluster struct {
	resolves chan resolveResult // each Resolve call takes the next result
	opened   chan openedStream  // each opened stream is announced here
	tick     chan time.Time
	openErr  error
}

type resolveResult struct {
	a   substrate.Actor
	err error
}

type openedStream struct {
	namespace, pod string
	opts           corev1.PodLogOptions
	w              *io.PipeWriter
}

func newFakeCluster() *fakeCluster {
	return &fakeCluster{
		resolves: make(chan resolveResult),
		opened:   make(chan openedStream),
		tick:     make(chan time.Time),
	}
}

func (f *fakeCluster) source() *logSource {
	return &logSource{
		resolve: func(ctx context.Context, ref substrate.Ref) (substrate.Actor, error) {
			select {
			case r := <-f.resolves:
				return r.a, r.err
			case <-ctx.Done():
				return substrate.Actor{}, ctx.Err()
			}
		},
		stream: func(ctx context.Context, ns, pod string, opts *corev1.PodLogOptions) (io.ReadCloser, error) {
			if f.openErr != nil {
				return nil, f.openErr
			}
			r, w := io.Pipe()
			select {
			case f.opened <- openedStream{namespace: ns, pod: pod, opts: *opts, w: w}:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return r, nil
		},
		newTicker: func() (<-chan time.Time, func()) { return f.tick, func() {} },
	}
}

const wait = 5 * time.Second // guards against a hang only; tests never wait on it otherwise

func running(pod string) resolveResult {
	return resolveResult{a: substrate.Actor{Ref: refA, State: substrate.StateRunning,
		Assignment: &substrate.Assignment{Worker: "w", Namespace: "ate-workers", Pod: pod}}}
}

func (f *fakeCluster) resolveTo(t *testing.T, r resolveResult) {
	t.Helper()
	select {
	case f.resolves <- r:
	case <-time.After(wait):
		t.Fatal("no resolve call")
	}
}

func (f *fakeCluster) nextStream(t *testing.T) openedStream {
	t.Helper()
	select {
	case s := <-f.opened:
		return s
	case <-time.After(wait):
		t.Fatal("no stream opened")
	}
	return openedStream{}
}

func (f *fakeCluster) tickOnce(t *testing.T) {
	t.Helper()
	select {
	case f.tick <- time.Time{}:
	case <-time.After(wait):
		t.Fatal("nobody read the ticker")
	}
}

// untilStream ticks and answers resolves with r until a stream opens.
func (f *fakeCluster) untilStream(t *testing.T, r resolveResult) openedStream {
	t.Helper()
	timeout := time.After(wait)
	for {
		select {
		case s := <-f.opened:
			return s
		case f.tick <- time.Time{}:
		case f.resolves <- r:
		case <-timeout:
			t.Fatal("no stream opened")
		}
	}
}

func recv(t *testing.T, ch <-chan substrate.LogLine) (substrate.LogLine, bool) {
	t.Helper()
	select {
	case l, ok := <-ch:
		return l, ok
	case <-time.After(wait):
		t.Fatal("no log line")
	}
	return substrate.LogLine{}, false
}

func write(t *testing.T, s openedStream, lines ...string) {
	t.Helper()
	go func() {
		for _, l := range lines {
			if _, err := io.WriteString(s.w, l+"\n"); err != nil {
				return
			}
		}
	}()
}

func stamped(stamp, line string) string { return stamp + " " + line }

func TestLogsEndWhenNotRunning(t *testing.T) {
	f := newFakeCluster()
	ch, err := f.source().ActorLogs(context.Background(), substrate.Actor{Ref: refA, State: substrate.StateRunning}, substrate.LogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	f.resolveTo(t, resolveResult{a: substrate.Actor{Ref: refA, State: substrate.StateSuspended}})
	l, ok := recv(t, ch)
	if !ok || l.Err == nil {
		t.Fatalf("got %+v, %v; want a line with Err", l, ok)
	}
	if !strings.Contains(l.Err.Error(), "SUSPENDED") {
		t.Errorf("Err = %q, want it to name the state", l.Err)
	}
	if _, ok := recv(t, ch); ok {
		t.Error("channel not closed after the final line")
	}
}

func TestLogsResolverErrorEnds(t *testing.T) {
	f := newFakeCluster()
	ch, _ := f.source().ActorLogs(context.Background(), substrate.Actor{Ref: refA}, substrate.LogFilter{})
	f.resolveTo(t, resolveResult{err: errors.New("boom")})
	if l, ok := recv(t, ch); !ok || l.Err == nil || !strings.Contains(l.Err.Error(), "boom") {
		t.Fatalf("got %+v, %v; want Err boom", l, ok)
	}
	if _, ok := recv(t, ch); ok {
		t.Error("channel not closed")
	}
}

func TestLogsFollowAcrossPods(t *testing.T) {
	f := newFakeCluster()
	ch, _ := f.source().ActorLogs(context.Background(), substrate.Actor{Ref: refA}, substrate.LogFilter{})
	f.resolveTo(t, running("w-1"))
	s1 := f.nextStream(t)
	if s1.namespace != "ate-workers" || s1.pod != "w-1" {
		t.Errorf("opened %s/%s, want ate-workers/w-1", s1.namespace, s1.pod)
	}
	if !s1.opts.Follow || !s1.opts.Timestamps || s1.opts.Container != "" || s1.opts.SinceTime != nil ||
		s1.opts.TailLines == nil || *s1.opts.TailLines != 200 {
		t.Errorf("first stream options %+v, want follow+timestamps, tail 200, default container", s1.opts)
	}
	const st1, st2 = "2026-11-26T12:00:01.000000001Z", "2026-11-26T12:00:02.000000002Z"
	write(t, s1,
		stamped(st1, jsonLine(t, "labels", refA, "main", "one")),
		stamped(st1, jsonLine(t, "labels", substrate.Ref{Atespace: "support", Name: "b"}, "main", "not mine")),
		stamped(st1, "not json"),
		stamped(st2, jsonLine(t, "labels", refA, "main", "two")),
	)
	for _, want := range []string{"one", "two"} {
		if l, _ := recv(t, ch); l.Text != want || l.Err != nil {
			t.Fatalf("got %+v, want %q", l, want)
		}
	}

	// The actor moves: the monitor sees it on the next tick and the stream
	// reconnects to the new pod from the last kubelet timestamp.
	f.tickOnce(t)
	f.resolveTo(t, running("w-2"))
	f.resolveTo(t, running("w-2"))
	s2 := f.nextStream(t)
	if s2.pod != "w-2" {
		t.Errorf("reconnected to %s, want w-2", s2.pod)
	}
	want, _ := time.Parse(time.RFC3339Nano, st2)
	if s2.opts.SinceTime == nil || !s2.opts.SinceTime.Time.Equal(want) || s2.opts.TailLines != nil {
		t.Errorf("second stream options %+v, want SinceTime %v and no tail", s2.opts, want)
	}
	// Another pod's lines are not compared with the cursor.
	write(t, s2, stamped(st2, jsonLine(t, "labels", refA, "main", "three")))
	if l, _ := recv(t, ch); l.Text != "three" {
		t.Fatalf("got %+v, want three", l)
	}

	f.tickOnce(t)
	f.resolveTo(t, resolveResult{a: substrate.Actor{Ref: refA, State: substrate.StateSuspending}})
	f.resolveTo(t, resolveResult{a: substrate.Actor{Ref: refA, State: substrate.StateSuspending}})
	if l, ok := recv(t, ch); !ok || l.Err == nil {
		t.Fatalf("got %+v, %v; want the final Err line", l, ok)
	}
	if _, ok := recv(t, ch); ok {
		t.Error("channel not closed")
	}
}

func TestLogsReconnectSkipsSeenLines(t *testing.T) {
	f := newFakeCluster()
	ch, _ := f.source().ActorLogs(context.Background(), substrate.Actor{Ref: refA}, substrate.LogFilter{})
	f.resolveTo(t, running("w-1"))
	s1 := f.nextStream(t)
	const st1, st2 = "2026-11-26T12:00:01.5Z", "2026-11-26T12:00:02.5Z"
	go func() {
		_, _ = io.WriteString(s1.w, stamped(st1, jsonLine(t, "labels", refA, "main", "one"))+"\n")
		s1.w.Close() // the kubelet ends the stream
	}()
	if l, _ := recv(t, ch); l.Text != "one" {
		t.Fatalf("got %+v", l)
	}
	// The monitor may take a tick before the end of the stream is seen; either
	// way the stream reopens on the same pod once a tick has passed.
	s2 := f.untilStream(t, running("w-1"))
	if s2.opts.SinceTime == nil {
		t.Fatal("reconnect has no SinceTime")
	}
	write(t, s2,
		stamped(st1, jsonLine(t, "labels", refA, "main", "one")), // re-read: SinceTime has second precision
		stamped(st2, jsonLine(t, "labels", refA, "main", "two")),
	)
	if l, _ := recv(t, ch); l.Text != "two" {
		t.Fatalf("got %+v, want two (one was already shown)", l)
	}
}

func TestLogsCancelCloses(t *testing.T) {
	f := newFakeCluster()
	ctx, cancel := context.WithCancel(context.Background())
	ch, _ := f.source().ActorLogs(ctx, substrate.Actor{Ref: refA}, substrate.LogFilter{})
	f.resolveTo(t, running("w-1"))
	f.nextStream(t)
	cancel()
	if l, ok := recv(t, ch); ok {
		t.Errorf("got %+v after cancel, want the channel closed", l)
	}
}

func TestLogsOpenErrorEnds(t *testing.T) {
	f := newFakeCluster()
	f.openErr = errors.New("pods \"w-1\" is forbidden")
	ch, _ := f.source().ActorLogs(context.Background(), substrate.Actor{Ref: refA}, substrate.LogFilter{})
	for i := 0; i < openAttempts; i++ {
		if i > 0 {
			f.tickOnce(t)
		}
		f.resolveTo(t, running("w-1"))
	}
	if l, ok := recv(t, ch); !ok || l.Err == nil || !strings.Contains(l.Err.Error(), "forbidden") {
		t.Fatalf("got %+v, %v; want the open error", l, ok)
	}
	if _, ok := recv(t, ch); ok {
		t.Error("channel not closed")
	}
}

func TestNewLogsUsesClientset(t *testing.T) {
	// The fake clientset serves a fixed body; it carries no labels, so nothing
	// is shown, and the stream ends when the actor stops running.
	k := fake.NewClientset()
	n := 0
	resolve := func(ctx context.Context, ref substrate.Ref) (substrate.Actor, error) {
		n++
		if n == 1 {
			return running("w-1").a, nil
		}
		return substrate.Actor{Ref: ref, State: substrate.StateSuspended}, nil
	}
	src := NewLogs(k, resolve).(*logSource)
	tick := make(chan time.Time)
	done := make(chan struct{})
	defer close(done)
	go func() { // a ticker that always has a tick ready
		for {
			select {
			case tick <- time.Time{}:
			case <-done:
				return
			}
		}
	}()
	src.newTicker = func() (<-chan time.Time, func()) { return tick, func() {} }
	ch, err := src.ActorLogs(context.Background(), substrate.Actor{Ref: refA}, substrate.LogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	l, ok := recv(t, ch)
	if !ok || l.Err == nil {
		t.Fatalf("got %+v, %v", l, ok)
	}
	if got := fmt.Sprint(l.Err); !strings.Contains(got, "SUSPENDED") {
		t.Errorf("Err = %q", got)
	}
}

func TestParseLineCapsText(t *testing.T) {
	l, ok := parseLine([]byte(jsonLine(t, "labels", refA, "main", strings.Repeat("x", 1<<20))), refA, substrate.LogFilter{})
	if !ok {
		t.Fatal("not matched")
	}
	if len(l.Text) > maxTextBytes+len("…") || !utf8.ValidString(l.Text) || !strings.HasSuffix(l.Text, "…") {
		t.Errorf("Text of %d bytes (valid %v)", len(l.Text), utf8.ValidString(l.Text))
	}
	l, _ = parseLine([]byte(jsonLine(t, "labels", refA, "main", strings.Repeat("a", maxTextBytes-1)+"é tail")), refA, substrate.LogFilter{})
	if l.Text != strings.Repeat("a", maxTextBytes-1)+"…" {
		t.Errorf("multi-byte rune at the limit split: %q", l.Text[len(l.Text)-8:])
	}
}

func TestLogsSkipOversizedLine(t *testing.T) {
	f := newFakeCluster()
	ch, _ := f.source().ActorLogs(context.Background(), substrate.Actor{Ref: refA}, substrate.LogFilter{})
	f.resolveTo(t, running("w-1"))
	s := f.nextStream(t)
	other := jsonLine(t, "labels", substrate.Ref{Atespace: "research", Name: "noisy"}, "main", strings.Repeat("z", maxLineBytes+10))
	write(t, s,
		stamped("2026-11-26T12:00:01Z", other),
		stamped("2026-11-26T12:00:02Z", jsonLine(t, "labels", refA, "main", "still here")),
	)
	if l, ok := recv(t, ch); !ok || l.Text != "still here" {
		t.Fatalf("got %+v, %v; want the matching line after the oversized one", l, ok)
	}
	select {
	case l, ok := <-ch:
		t.Errorf("unexpected %+v, open %v; want the stream still open", l, ok)
	default:
	}
}

func TestLogsRecoverResolverPanic(t *testing.T) {
	s := newFakeCluster().source()
	s.resolve = func(context.Context, substrate.Ref) (substrate.Actor, error) { panic("resolver boom") }
	ch, err := s.ActorLogs(context.Background(), substrate.Actor{Ref: refA, State: substrate.StateRunning}, substrate.LogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if l, ok := recv(t, ch); !ok || l.Err == nil || !strings.Contains(l.Err.Error(), "internal error: resolver boom") {
		t.Fatalf("got %+v, %v; want Err internal error: resolver boom", l, ok)
	}
	if _, ok := recv(t, ch); ok {
		t.Error("channel not closed after the final line")
	}
}

func TestLogsRecoverMonitorPanic(t *testing.T) {
	f := newFakeCluster()
	s := f.source()
	calls := 0
	s.resolve = func(context.Context, substrate.Ref) (substrate.Actor, error) {
		calls++ // the monitor's call follows the stream opening, so no race
		if calls == 1 {
			return running("pod-1").a, nil
		}
		panic("monitor boom")
	}
	ch, err := s.ActorLogs(context.Background(), substrate.Actor{Ref: refA, State: substrate.StateRunning}, substrate.LogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	f.nextStream(t)
	f.tickOnce(t)
	if l, ok := recv(t, ch); !ok || l.Err == nil || !strings.Contains(l.Err.Error(), "internal error: monitor boom") {
		t.Fatalf("got %+v, %v; want Err internal error: monitor boom", l, ok)
	}
	if _, ok := recv(t, ch); ok {
		t.Error("channel not closed after the final line")
	}
}

// TestParseLineFilter keeps the lines kubectl ate logs actor --source and -c
// keep.
func TestParseLineFilter(t *testing.T) {
	for _, tc := range []struct {
		f    substrate.LogFilter
		want []string // containers kept, "" for a lifecycle event
	}{
		{substrate.LogFilter{}, []string{"", "main", "sidecar"}},
		{substrate.LogFilter{Source: substrate.LogContainers}, []string{"main", "sidecar"}},
		{substrate.LogFilter{Source: substrate.LogLifecycle}, []string{""}},
		{substrate.LogFilter{Container: "main"}, []string{"main"}},
		{substrate.LogFilter{Container: "_sandbox"}, []string{"_sandbox"}},
	} {
		var kept []string
		for _, c := range []string{"", "main", "sidecar", "_sandbox"} {
			if _, ok := parseLine([]byte(jsonLine(t, "labels", refA, c, "x")), refA, tc.f); ok {
				kept = append(kept, c)
			}
		}
		if strings.Join(kept, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%+v kept %q, want %q", tc.f, kept, tc.want)
		}
	}
}

func TestActorLogsRefusesLifecycleWithContainer(t *testing.T) {
	s := NewLogs(nil, nil)
	if _, err := s.ActorLogs(context.Background(), substrate.Actor{Ref: refA}, substrate.LogFilter{Source: substrate.LogLifecycle, Container: "main"}); err == nil {
		t.Fatal("lifecycle with a container opened a stream")
	}
}

func TestLogsSinceStartsFromSpan(t *testing.T) {
	f := newFakeCluster()
	ch, _ := f.source().ActorLogs(context.Background(), substrate.Actor{Ref: refA}, substrate.LogFilter{Since: 90*time.Second + time.Millisecond})
	f.resolveTo(t, running("w-1"))
	s1 := f.nextStream(t)
	if s1.opts.SinceSeconds == nil || *s1.opts.SinceSeconds != 91 || s1.opts.SinceTime != nil ||
		s1.opts.TailLines == nil || *s1.opts.TailLines != sinceLines {
		t.Errorf("first stream options %+v, want since 91s (rounded up), tail %d", s1.opts, sinceLines)
	}
	const st = "2026-11-26T12:00:01Z"
	write(t, s1, stamped(st, jsonLine(t, "labels", refA, "main", "one")))
	if l, _ := recv(t, ch); l.Text != "one" {
		t.Fatalf("got %+v, want one", l)
	}
	// A reconnect resumes from the cursor, not from the span again.
	f.tickOnce(t)
	f.resolveTo(t, running("w-2"))
	f.resolveTo(t, running("w-2"))
	s2 := f.nextStream(t)
	if s2.opts.SinceSeconds != nil || s2.opts.SinceTime == nil || s2.opts.TailLines != nil {
		t.Errorf("reconnect options %+v, want SinceTime only", s2.opts)
	}
}
