package substrate

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

var hT0 = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

// hView builds a view taken at t0+sec with the given actors and workers,
// both freshly listed.
func hView(sec int, actors []Actor, workers []Worker) View {
	at := hT0.Add(time.Duration(sec) * time.Second)
	return View{
		Actors:  Part[Actor]{Items: actors, At: at},
		Workers: Part[Worker]{Items: workers, At: at},
		Taken:   at,
	}
}

func hActor(name string, s ActorState, worker string) Actor {
	a := Actor{Ref: Ref{Atespace: "support", Name: name}, State: s}
	if worker != "" {
		a.Assignment = &Assignment{Worker: worker, Pool: "pool-a", Pod: worker + "-pod"}
	}
	return a
}

func hWorker(name string, s WorkerState, used, capacity int32) Worker {
	return Worker{Name: name, Namespace: "ate-system", Pod: name + "-pod", State: s,
		Capacity:  Resources{CPUMilli: 1000, MemBytes: 1000, Actors: capacity},
		Allocated: Resources{Actors: used}}
}

func TestHistorySamplesCounts(t *testing.T) {
	h := NewHistory(120, 200)
	ws := []Worker{hWorker("w0", WorkerActive, 2, 10), hWorker("w1", WorkerDraining, 1, 10)}
	h.Observe(hView(0, []Actor{hActor("a", StateRunning, "w0"), hActor("b", StateSuspended, "")}, ws))
	h.Observe(hView(2, []Actor{hActor("a", StateRunning, "w0"), hActor("b", StateResuming, "w0")}, ws))
	checks := map[Metric][]float64{
		MetricRunning:            {1, 1},
		MetricSuspended:          {1, 0},
		MetricResuming:           {0, 1},
		MetricCrashed:            {0, 0},
		MetricWorkersActive:      {1, 1},
		MetricWorkersDraining:    {1, 1},
		MetricWorkersUnavailable: {0, 0},
		MetricSlots:              {3, 3},
	}
	for m, want := range checks {
		if got := h.Series(m); !reflect.DeepEqual(got, want) {
			t.Errorf("series %v = %v, want %v", m, got, want)
		}
	}
	if got := h.Series(MetricCPU); len(got) != 0 {
		t.Errorf("cpu sampled without metrics: %v", got)
	}
}

func TestHistorySamplesOncePerView(t *testing.T) {
	h := NewHistory(120, 200)
	v := hView(0, []Actor{hActor("a", StateRunning, "w0")}, nil)
	h.Observe(v)
	h.Observe(v) // the same view again, e.g. a redraw
	if got := h.Series(MetricRunning); len(got) != 1 {
		t.Errorf("same view sampled %d times", len(got))
	}
	// A failed actor list carries the previous items: they are not sampled again.
	stale := hView(2, nil, nil)
	stale.Actors = Part[Actor]{Items: v.Actors.Items, At: v.Actors.At, Err: errors.New("boom")}
	h.Observe(stale)
	if got := h.Series(MetricRunning); len(got) != 1 {
		t.Errorf("stale actors sampled: %v", got)
	}
}

func TestHistoryUsage(t *testing.T) {
	h := NewHistory(120, 200)
	ws := []Worker{hWorker("w0", WorkerActive, 0, 10), hWorker("w1", WorkerActive, 0, 10)}
	v := hView(0, nil, ws)
	v.Usage = Part[map[string]Usage]{Items: []map[string]Usage{{
		"ate-system/w0-pod": {CPUMilli: 500, MemBytes: 100},
		"ate-system/w1-pod": {CPUMilli: 100, MemBytes: 300},
	}}, At: v.Taken}
	h.Observe(v)
	// The next view repeats the same usage (metrics are polled less often).
	v2 := hView(2, nil, ws)
	v2.Usage = v.Usage
	h.Observe(v2)
	if got, want := h.Series(MetricCPU), []float64{30}; !reflect.DeepEqual(got, want) {
		t.Errorf("cpu = %v, want %v", got, want)
	}
	if got, want := h.Series(MetricMem), []float64{20}; !reflect.DeepEqual(got, want) {
		t.Errorf("mem = %v, want %v", got, want)
	}
}

func TestHistoryBounded(t *testing.T) {
	h := NewHistory(5, 3)
	for i := range 20 {
		s := StateRunning
		if i%2 == 1 {
			s = StateSuspended
		}
		h.Observe(hView(i, []Actor{hActor("a", s, "")}, nil))
	}
	if got := h.Series(MetricRunning); len(got) != 5 {
		t.Errorf("kept %d samples, want 5", len(got))
	}
	ev := h.Events()
	if len(ev) != 3 {
		t.Fatalf("kept %d events, want 3", len(ev))
	}
	if !ev[0].At.Equal(hT0.Add(19 * time.Second)) {
		t.Errorf("newest event at %v, want the last view", ev[0].At)
	}
}

func TestHistoryFirstViewIsBaseline(t *testing.T) {
	h := NewHistory(120, 200)
	if _, ok := h.Since(); ok {
		t.Error("Since before any view")
	}
	h.Observe(hView(0, []Actor{hActor("a", StateCrashed, "")}, nil))
	if ev := h.Events(); len(ev) != 0 {
		t.Errorf("baseline produced events: %+v", ev)
	}
	if s, ok := h.Since(); !ok || !s.Equal(hT0) {
		t.Errorf("Since = %v %v", s, ok)
	}
}

func TestHistoryFirstActorListIsBaseline(t *testing.T) {
	h := NewHistory(120, 200)
	denied := hView(0, nil, nil)
	denied.Actors = Part[Actor]{Err: &Error{Kind: ErrPermission}}
	h.Observe(denied)
	h.Observe(hView(2, []Actor{hActor("a", StateRunning, "")}, nil))
	if ev := h.Events(); len(ev) != 0 {
		t.Errorf("first actor list produced events: %+v", ev)
	}
}

func TestHistoryEvents(t *testing.T) {
	h := NewHistory(120, 200)
	h.Observe(hView(0, []Actor{
		hActor("move", StateRunning, "w0"),
		hActor("gone", StateSuspended, ""),
		hActor("crash", StateRunning, "w0"),
		hActor("resume", StateResuming, "w1"),
		hActor("same", StateRunning, "w0"),
	}, nil))
	crashed := hActor("crash", StateCrashed, "w0")
	crashed.CrashMessage = "exit status 137"
	h.Observe(hView(2, []Actor{
		crashed,
		hActor("move", StateRunning, "w1"),
		hActor("new", StateSuspended, ""),
		hActor("resume", StateRunning, "w1"),
		hActor("same", StateRunning, "w0"),
	}, nil))
	at := hT0.Add(2 * time.Second)
	ref := func(n string) Ref { return Ref{Atespace: "support", Name: n} }
	w1 := &Assignment{Worker: "w1", Pool: "pool-a", Pod: "w1-pod"}
	want := []Event{
		{Kind: EventCrashed, Actor: ref("crash"), At: at, From: StateRunning, To: StateCrashed, PrevWorker: "w0", Assignment: &Assignment{Worker: "w0", Pool: "pool-a", Pod: "w0-pod"}, Message: "exit status 137"},
		{Kind: EventRemoved, Actor: ref("gone"), At: at, From: StateSuspended},
		{Kind: EventMoved, Actor: ref("move"), At: at, From: StateRunning, To: StateRunning, PrevWorker: "w0", Assignment: w1},
		{Kind: EventAdded, Actor: ref("new"), At: at, To: StateSuspended},
		{Kind: EventState, Actor: ref("resume"), At: at, From: StateResuming, To: StateRunning, PrevWorker: "w1", Assignment: w1},
	}
	got := h.Events()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events:\n got %+v\nwant %+v", got, want)
	}

	// Newer events come first.
	h.Observe(hView(4, []Actor{hActor("same", StateSuspending, "w0")}, nil))
	got = h.Events()
	newest := hT0.Add(4 * time.Second)
	if len(got) != len(want)+5 {
		t.Fatalf("%d events, want %d", len(got), len(want)+5)
	}
	for i, e := range got[:5] {
		if !e.At.Equal(newest) {
			t.Errorf("event %d at %v, want the newest view first", i, e.At)
		}
	}
	if s := got[4]; s.Actor.Name != "same" || s.Kind != EventState || s.To != StateSuspending {
		t.Errorf("same: %+v", s)
	}
}

func TestHistoryResetOnScopeChange(t *testing.T) {
	h := NewHistory(120, 200)
	h.Observe(hView(0, []Actor{hActor("a", StateRunning, "")}, nil))
	h.Observe(hView(2, []Actor{hActor("a", StateSuspended, "")}, nil))
	if len(h.Events()) != 1 || len(h.Series(MetricRunning)) != 2 {
		t.Fatalf("setup: %d events %d samples", len(h.Events()), len(h.Series(MetricRunning)))
	}
	v := hView(4, []Actor{{Ref: Ref{Atespace: "research", Name: "b"}, State: StateRunning}}, nil)
	v.Atespace = "research"
	h.Observe(v)
	if len(h.Events()) != 0 {
		t.Errorf("events survived the scope change: %+v", h.Events())
	}
	if got := h.Series(MetricRunning); !reflect.DeepEqual(got, []float64{1}) {
		t.Errorf("samples after the scope change = %v", got)
	}
	if !h.Rescoped() {
		t.Error("Rescoped false after a scope change")
	}
	if s, _ := h.Since(); !s.Equal(v.Taken) {
		t.Errorf("Since = %v, want the new baseline", s)
	}
	// The new scope's first view was its baseline; the next one diffs.
	v2 := hView(6, []Actor{{Ref: Ref{Atespace: "research", Name: "b"}, State: StateSuspending}}, nil)
	v2.Atespace = "research"
	h.Observe(v2)
	if len(h.Events()) != 1 {
		t.Errorf("events = %+v", h.Events())
	}

	// Reset by hand, as the UI does when the scope is changed.
	h.Reset("")
	if len(h.Events()) != 0 || len(h.Series(MetricRunning)) != 0 {
		t.Error("Reset kept history")
	}
}

func TestEventAge(t *testing.T) {
	e := Event{At: hT0}
	if got := e.Age(hT0.Add(12 * time.Second)); got != 12*time.Second {
		t.Errorf("age = %v", got)
	}
	if got := e.Age(hT0.Add(3 * time.Minute)); got != 3*time.Minute {
		t.Errorf("age = %v", got)
	}
	if got := e.Age(hT0.Add(-time.Second)); got != 0 {
		t.Errorf("age before the event = %v, want 0", got)
	}
}
