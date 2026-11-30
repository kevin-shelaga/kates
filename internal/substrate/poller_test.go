package substrate

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeClient struct {
	ates    []Atespace
	actors  []Actor
	workers []Worker
	errA    error
	errAc   error
	errW    error
	scope   string

	templates     []Template
	errT          error
	templateCalls int
	templateScope string

	tags     []Tag
	errTg    error
	tagCalls int
	tagScope string
}

func (f *fakeClient) Identity() string { return "fake" }
func (f *fakeClient) ListAtespaces(context.Context) ([]Atespace, error) {
	return f.ates, f.errA
}
func (f *fakeClient) ListActors(_ context.Context, a string) ([]Actor, error) {
	f.scope = a
	return f.actors, f.errAc
}
func (f *fakeClient) ListWorkers(context.Context) ([]Worker, error) {
	return f.workers, f.errW
}
func (f *fakeClient) ListTemplates(_ context.Context, a string) ([]Template, error) {
	f.templateCalls++
	f.templateScope = a
	return f.templates, f.errT
}
func (f *fakeClient) ListTags(_ context.Context, a string) ([]Tag, error) {
	f.tagCalls++
	f.tagScope = a
	return f.tags, f.errTg
}
func (f *fakeClient) Describe(context.Context, Kind, Ref) (string, error)  { return "", nil }
func (f *fakeClient) SuspendActor(context.Context, Ref, SuspendMode) error { return nil }
func (f *fakeClient) ResumeActor(context.Context, Ref) error               { return nil }
func (f *fakeClient) UpdateActor(context.Context, Ref, string) error       { return nil }
func (f *fakeClient) RevertActor(context.Context, Ref) error               { return nil }
func (f *fakeClient) CreateActor(context.Context, NewActor) error          { return nil }
func (f *fakeClient) DeleteActor(context.Context, Ref) error               { return nil }
func (f *fakeClient) CreateTemplate(context.Context, string) (Ref, error)  { return Ref{}, nil }
func (f *fakeClient) DeleteTemplate(context.Context, Ref) error            { return nil }
func (f *fakeClient) CreateAtespace(context.Context, string) error         { return nil }
func (f *fakeClient) DeleteAtespace(context.Context, string) error         { return nil }
func (f *fakeClient) CreateTag(context.Context, NewTag) error              { return nil }
func (f *fakeClient) SetTagPublished(context.Context, Ref, bool) error     { return nil }
func (f *fakeClient) DeleteTag(context.Context, Ref) error                 { return nil }
func (f *fakeClient) GetEgressPolicy(context.Context, Ref) (string, bool, error) {
	return "", false, nil
}
func (f *fakeClient) CreateEgressPolicy(context.Context, Ref, string) error { return nil }
func (f *fakeClient) UpdateEgressPolicy(context.Context, Ref, string) error { return nil }
func (f *fakeClient) DeleteEgressPolicy(context.Context, Ref) error         { return nil }
func (f *fakeClient) GetAccessPolicy(context.Context, string) (string, bool, error) {
	return "", false, nil
}
func (f *fakeClient) CreateAccessPolicy(context.Context, string, string) error { return nil }
func (f *fakeClient) UpdateAccessPolicy(context.Context, string, string) error { return nil }
func (f *fakeClient) DeleteAccessPolicy(context.Context, string) error         { return nil }

type fakeMetrics struct {
	calls int
	usage map[string]Usage
	err   error
}

func (m *fakeMetrics) WorkerUsage(context.Context) (map[string]Usage, error) {
	m.calls++
	return m.usage, m.err
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newClock() *clock { return &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} }

func twoActors() []Actor {
	return []Actor{
		{Ref: Ref{"ns", "b"}, State: StateRunning},
		{Ref: Ref{"ns", "a"}, State: StateSuspended},
	}
}

func TestPollHappyPath(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{
		ates:    []Atespace{{Name: "ns"}},
		actors:  twoActors(),
		workers: []Worker{{Name: "w1"}},
	}
	p := NewPoller(fc, nil, PollerOptions{Now: clk.now})
	v := p.Poll(context.Background())
	if len(v.Actors.Items) != 2 || len(v.Workers.Items) != 1 || len(v.Atespaces.Items) != 1 {
		t.Fatalf("unexpected view: %+v", v)
	}
	if v.Actors.Items[0].Name != "a" {
		t.Errorf("actors not sorted: %+v", v.Actors.Items)
	}
	for _, err := range []error{v.Actors.Err, v.Workers.Err, v.Atespaces.Err} {
		if err != nil {
			t.Errorf("unexpected err %v", err)
		}
	}
	if !v.Actors.At.Equal(clk.t) || !v.Workers.At.Equal(clk.t) || !v.Taken.Equal(clk.t) {
		t.Errorf("At/Taken not fake now: %+v", v)
	}
	if v.Down {
		t.Error("Down should be false")
	}
}

func TestPollKeepsStaleItems(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{actors: twoActors(), workers: []Worker{{Name: "w1"}}}
	p := NewPoller(fc, nil, PollerOptions{Now: clk.now})
	first := p.Poll(context.Background())
	clk.t = clk.t.Add(2 * time.Second)
	fc.errW = &Error{Kind: ErrPermission}
	v := p.Poll(context.Background())
	if len(v.Workers.Items) != 1 || v.Workers.Items[0].Name != "w1" {
		t.Errorf("workers items changed: %+v", v.Workers.Items)
	}
	if !v.Workers.Stale() || KindOf(v.Workers.Err) != ErrPermission {
		t.Errorf("workers should be stale with permission error: %v", v.Workers.Err)
	}
	if !v.Workers.At.Equal(first.Workers.At) {
		t.Errorf("workers.At = %v, want %v", v.Workers.At, first.Workers.At)
	}
	if v.Actors.Stale() || !v.Actors.At.Equal(clk.t) {
		t.Errorf("actors should be fresh: %+v", v.Actors)
	}
}

func TestPollDownAfterThree(t *testing.T) {
	clk := newClock()
	boom := &Error{Kind: ErrUnavailable, Msg: "connection refused"}
	fc := &fakeClient{errA: boom, errAc: boom, errW: boom}
	p := NewPoller(fc, nil, PollerOptions{Now: clk.now})
	var got []bool
	for i := 0; i < 3; i++ {
		got = append(got, p.Poll(context.Background()).Down)
	}
	if got[0] || got[1] || !got[2] {
		t.Fatalf("Down sequence = %v, want [false false true]", got)
	}
	fc.errA, fc.errAc, fc.errW = nil, nil, nil
	if p.Poll(context.Background()).Down {
		t.Error("success should reset Down")
	}
	fc.errA, fc.errAc, fc.errW = boom, boom, boom
	if p.Poll(context.Background()).Down {
		t.Error("counter should have restarted")
	}
}

// Only an unreachable server is a connection problem: three polls in which
// every call is denied, rejected or fails another way are not "down".
func TestPollDownOnlyWhenUnavailable(t *testing.T) {
	unavailable := &Error{Kind: ErrUnavailable, Msg: "connection refused"}
	for name, errs := range map[string][3]error{
		"all denied":      {&Error{Kind: ErrPermission, Permission: "can_list_atespaces"}, &Error{Kind: ErrPermission, Permission: "can_list_actors"}, &Error{Kind: ErrPermission, Permission: "can_list_workers"}},
		"all mismatch":    {&Error{Kind: ErrMismatch}, &Error{Kind: ErrMismatch}, &Error{Kind: ErrMismatch}},
		"all other":       {errors.New("boom"), errors.New("boom"), errors.New("boom")},
		"one denied":      {unavailable, &Error{Kind: ErrPermission, Permission: "can_list_actors"}, unavailable},
		"unauthenticated": {&Error{Kind: ErrUnauthenticated}, unavailable, unavailable},
	} {
		fc := &fakeClient{errA: errs[0], errAc: errs[1], errW: errs[2]}
		p := NewPoller(fc, nil, PollerOptions{Now: newClock().now})
		for i := 0; i < 4; i++ {
			if p.Poll(context.Background()).Down {
				t.Fatalf("%s: poll %d marked Down", name, i+1)
			}
		}
	}
}

func TestPollPartialFailureNotDown(t *testing.T) {
	boom := errors.New("boom")
	fc := &fakeClient{errA: boom, errAc: boom}
	p := NewPoller(fc, nil, PollerOptions{Now: newClock().now})
	for i := 0; i < 5; i++ {
		if p.Poll(context.Background()).Down {
			t.Fatal("partial failure must not mark Down")
		}
	}
}

func TestPollMetricsCadence(t *testing.T) {
	clk := newClock()
	fm := &fakeMetrics{usage: map[string]Usage{"ns/pod": {CPUMilli: 5}}}
	p := NewPoller(&fakeClient{}, fm, PollerOptions{MetricsEvery: 10 * time.Second, Now: clk.now})
	var calls []int
	for i := 1; i <= 7; i++ {
		v := p.Poll(context.Background())
		if len(v.Usage.Items) != 1 || v.Usage.Items[0]["ns/pod"].CPUMilli != 5 {
			t.Fatalf("poll %d: usage not carried: %+v", i, v.Usage)
		}
		if fm.calls > len(calls) {
			calls = append(calls, i)
		}
		clk.t = clk.t.Add(2 * time.Second)
	}
	if len(calls) != 2 || calls[0] != 1 || calls[1] != 6 {
		t.Fatalf("WorkerUsage called on polls %v, want [1 6]", calls)
	}
}

func TestPollMetricsFailureKeepsUsage(t *testing.T) {
	clk := newClock()
	fm := &fakeMetrics{usage: map[string]Usage{"p": {CPUMilli: 1}}}
	p := NewPoller(&fakeClient{}, fm, PollerOptions{Now: clk.now})
	first := p.Poll(context.Background())
	clk.t = clk.t.Add(10 * time.Second)
	fm.err = errors.New("no metrics")
	v := p.Poll(context.Background())
	if !v.Usage.Stale() || len(v.Usage.Items) != 1 || !v.Usage.At.Equal(first.Usage.At) {
		t.Errorf("usage should be stale with old items: %+v", v.Usage)
	}
	if v.Down {
		t.Error("metrics failure must not count toward Down")
	}
}

func TestPollNilMetrics(t *testing.T) {
	p := NewPoller(&fakeClient{}, nil, PollerOptions{Now: newClock().now})
	v := p.Poll(context.Background())
	if len(v.Usage.Items) != 0 || v.Usage.Err != nil {
		t.Errorf("usage = %+v", v.Usage)
	}
}

func TestPollViewIsIsolated(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{actors: twoActors()}
	p := NewPoller(fc, nil, PollerOptions{Now: clk.now})
	v1 := p.Poll(context.Background())
	v1.Actors.Items[0].Name = "mutated"
	fc.errAc = errors.New("fail")
	v2 := p.Poll(context.Background())
	if v2.Actors.Items[0].Name != "a" {
		t.Errorf("caller mutation leaked into poller state: %+v", v2.Actors.Items)
	}
	v2.Actors.Items[0].Name = "again"
	v3 := p.Poll(context.Background())
	if v3.Actors.Items[0].Name != "a" {
		t.Errorf("stale view shares slice: %+v", v3.Actors.Items)
	}
}

func TestSetAtespaceClearsActors(t *testing.T) {
	fc := &fakeClient{actors: twoActors()}
	p := NewPoller(fc, nil, PollerOptions{Atespace: "one", Now: newClock().now})
	v := p.Poll(context.Background())
	if v.Atespace != "one" || fc.scope != "one" || len(v.Actors.Items) != 2 {
		t.Fatalf("unexpected: %+v scope=%q", v, fc.scope)
	}
	p.SetAtespace("two")
	fc.errAc = errors.New("fail")
	v = p.Poll(context.Background())
	if v.Atespace != "two" || fc.scope != "two" {
		t.Errorf("scope not applied: %q %q", v.Atespace, fc.scope)
	}
	if len(v.Actors.Items) != 0 {
		t.Errorf("previous actors survived SetAtespace: %+v", v.Actors.Items)
	}
}

func TestInterval(t *testing.T) {
	p := NewPoller(&fakeClient{}, nil, PollerOptions{})
	busy := View{Actors: Part[Actor]{Items: []Actor{{State: StateRunning}, {State: StateSuspending}}}}
	idle := View{Actors: Part[Actor]{Items: []Actor{{State: StateRunning}}}}
	if got := p.Interval(busy); got != 500*time.Millisecond {
		t.Errorf("busy = %v", got)
	}
	if got := p.Interval(idle); got != 2*time.Second {
		t.Errorf("idle = %v", got)
	}
}

// panickingClient panics in ListWorkers.
type panickingClient struct{ fakeClient }

func (p *panickingClient) ListWorkers(context.Context) ([]Worker, error) { panic("boom") }

type panickingMetrics struct{}

func (panickingMetrics) WorkerUsage(context.Context) (map[string]Usage, error) { panic("metrics boom") }

func TestPollRecoversPanics(t *testing.T) {
	c := &panickingClient{fakeClient{actors: twoActors()}}
	p := NewPoller(c, panickingMetrics{}, PollerOptions{Now: newClock().now})
	v := p.Poll(context.Background())
	if v.Workers.Err == nil || v.Workers.Err.Error() != "internal error: boom" {
		t.Errorf("Workers.Err = %v, want internal error: boom", v.Workers.Err)
	}
	if v.Usage.Err == nil || v.Usage.Err.Error() != "internal error: metrics boom" {
		t.Errorf("Usage.Err = %v, want internal error: metrics boom", v.Usage.Err)
	}
	if v.Actors.Err != nil || len(v.Actors.Items) != 2 {
		t.Errorf("actors = %+v, want the two actors without error", v.Actors)
	}
}

// blockingMetrics blocks until its context is cancelled.
type blockingMetrics struct{}

func (blockingMetrics) WorkerUsage(ctx context.Context) (map[string]Usage, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// stuckMetrics never returns until released, whatever its context says.
type stuckMetrics struct{ release chan struct{} }

func (s stuckMetrics) WorkerUsage(context.Context) (map[string]Usage, error) {
	<-s.release
	return nil, nil
}

func TestPollHasADeadline(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{ates: []Atespace{{Name: "ns"}}, actors: twoActors(), workers: []Worker{{Name: "w1"}}}
	stuck := stuckMetrics{release: make(chan struct{})}
	defer close(stuck.release)
	for name, m := range map[string]MetricsSource{"blocks until cancelled": blockingMetrics{}, "ignores cancellation": stuck} {
		p := NewPoller(fc, m, PollerOptions{Now: clk.now, Timeout: 20 * time.Millisecond})
		done := make(chan View, 1)
		go func() { done <- p.Poll(context.Background()) }()
		var v View
		select {
		case v = <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: Poll did not return after its deadline", name)
		}
		if v.Usage.Err == nil {
			t.Errorf("%s: Usage.Err not set", name)
		}
		if v.Actors.Err != nil || len(v.Actors.Items) != 2 || v.Workers.Err != nil || v.Atespaces.Err != nil {
			t.Errorf("%s: other parts not fresh: %+v", name, v)
		}
	}
}

func TestPollTimeoutDefault(t *testing.T) {
	p := NewPoller(&fakeClient{}, nil, PollerOptions{})
	if p.opt.Timeout != 30*time.Second {
		t.Errorf("default poll deadline = %v, want 30s", p.opt.Timeout)
	}
}

func TestPollTemplatesCadence(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{templates: []Template{{Ref: Ref{"ns", "t2"}}, {Ref: Ref{"ns", "t1"}}}}
	p := NewPoller(fc, nil, PollerOptions{MetricsEvery: 10 * time.Second, Now: clk.now})
	var calls []int
	for i := 1; i <= 7; i++ {
		v := p.Poll(context.Background())
		if len(v.Templates.Items) != 2 || v.Templates.Items[0].Name != "t1" {
			t.Fatalf("poll %d: templates not carried or not sorted: %+v", i, v.Templates)
		}
		if fc.templateCalls > len(calls) {
			calls = append(calls, i)
		}
		clk.t = clk.t.Add(2 * time.Second)
	}
	if len(calls) != 2 || calls[0] != 1 || calls[1] != 6 {
		t.Fatalf("ListTemplates called on polls %v, want [1 6]", calls)
	}
}

func TestPollTemplatesOnScopeChange(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{templates: []Template{{Ref: Ref{"one", "t"}}}}
	p := NewPoller(fc, nil, PollerOptions{Atespace: "one", Now: clk.now})
	p.Poll(context.Background())
	if fc.templateScope != "one" {
		t.Fatalf("templates listed in %q, want one", fc.templateScope)
	}
	clk.t = clk.t.Add(2 * time.Second)
	p.SetAtespace("two")
	fc.templates = []Template{{Ref: Ref{"two", "u"}}}
	v := p.Poll(context.Background())
	if fc.templateCalls != 2 || fc.templateScope != "two" {
		t.Fatalf("calls %d scope %q, want a second call for two", fc.templateCalls, fc.templateScope)
	}
	if len(v.Templates.Items) != 1 || v.Templates.Items[0].Name != "u" {
		t.Errorf("templates = %+v", v.Templates.Items)
	}
}

func TestPollTemplatesErrorIsSeparate(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{actors: twoActors(), errT: &Error{Kind: ErrPermission, Permission: "can_list_actor_templates"}}
	p := NewPoller(fc, nil, PollerOptions{Now: clk.now})
	v := p.Poll(context.Background())
	if KindOf(v.Templates.Err) != ErrPermission {
		t.Errorf("Templates.Err = %v, want permission denied", v.Templates.Err)
	}
	if v.Actors.Err != nil || v.Workers.Err != nil || v.Atespaces.Err != nil || len(v.Actors.Items) != 2 {
		t.Errorf("other parts affected: %+v", v)
	}
	boom := &Error{Kind: ErrUnavailable}
	fc.errA, fc.errAc, fc.errW, fc.errT = boom, boom, boom, nil
	for i := 0; i < 3; i++ {
		v = p.Poll(context.Background())
	}
	if !v.Down {
		t.Error("a template listing that works must not keep the view from going Down")
	}
}

func TestPollTagsCadence(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{tags: []Tag{{Ref: Ref{"ns", "v2"}}, {Ref: Ref{"ns", "v1"}}}}
	p := NewPoller(fc, nil, PollerOptions{MetricsEvery: 10 * time.Second, Now: clk.now})
	var calls []int
	for i := 1; i <= 7; i++ {
		v := p.Poll(context.Background())
		if len(v.Tags.Items) != 2 || v.Tags.Items[0].Name != "v1" {
			t.Fatalf("poll %d: tags not carried or not sorted: %+v", i, v.Tags)
		}
		if fc.tagCalls > len(calls) {
			calls = append(calls, i)
		}
		clk.t = clk.t.Add(2 * time.Second)
	}
	if len(calls) != 2 || calls[0] != 1 || calls[1] != 6 {
		t.Fatalf("ListTags called on polls %v, want [1 6]", calls)
	}
	p.RefreshTags()
	p.Poll(context.Background())
	if fc.tagCalls != 3 {
		t.Errorf("RefreshTags: %d calls, want a third at once", fc.tagCalls)
	}
}

func TestPollTagsOnScopeChange(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{tags: []Tag{{Ref: Ref{"one", "t"}}}}
	p := NewPoller(fc, nil, PollerOptions{Atespace: "one", Now: clk.now})
	p.Poll(context.Background())
	if fc.tagScope != "one" {
		t.Fatalf("tags listed in %q, want one", fc.tagScope)
	}
	clk.t = clk.t.Add(2 * time.Second)
	p.SetAtespace("two")
	fc.tags = []Tag{{Ref: Ref{"two", "u"}}}
	v := p.Poll(context.Background())
	if fc.tagCalls != 2 || fc.tagScope != "two" {
		t.Fatalf("calls %d scope %q, want a second call for two", fc.tagCalls, fc.tagScope)
	}
	if len(v.Tags.Items) != 1 || v.Tags.Items[0].Name != "u" {
		t.Errorf("tags = %+v", v.Tags.Items)
	}
}

func TestPollTagsErrorIsSeparate(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{actors: twoActors(), tags: []Tag{{Ref: Ref{"ns", "v1"}}}}
	p := NewPoller(fc, nil, PollerOptions{Now: clk.now})
	p.Poll(context.Background())
	fc.errTg = &Error{Kind: ErrPermission, Permission: "can_list_tags"}
	p.RefreshTags()
	v := p.Poll(context.Background())
	if KindOf(v.Tags.Err) != ErrPermission || len(v.Tags.Items) != 1 {
		t.Errorf("Tags = %+v, want permission denied with the last items kept", v.Tags)
	}
	if v.Actors.Err != nil || v.Workers.Err != nil || v.Atespaces.Err != nil || v.Templates.Err != nil || len(v.Actors.Items) != 2 {
		t.Errorf("other parts affected: %+v", v)
	}
	boom := &Error{Kind: ErrUnavailable}
	fc.errA, fc.errAc, fc.errW, fc.errTg = boom, boom, boom, nil
	for i := 0; i < 3; i++ {
		v = p.Poll(context.Background())
	}
	if !v.Down {
		t.Error("a tag listing that works must not keep the view from going Down")
	}
}

func TestPollRefreshTemplates(t *testing.T) {
	clk := newClock()
	fc := &fakeClient{}
	p := NewPoller(fc, nil, PollerOptions{Now: clk.now})
	p.Poll(context.Background())
	p.Poll(context.Background())
	p.RefreshTemplates()
	p.Poll(context.Background())
	if fc.templateCalls != 2 {
		t.Errorf("RefreshTemplates: %d calls, want 2", fc.templateCalls)
	}
}
