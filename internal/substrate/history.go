package substrate

import (
	"sort"
	"time"
)

// Metric is one series History samples.
type Metric int

const (
	MetricRunning Metric = iota
	MetricSuspended
	MetricCrashed
	MetricResuming
	MetricSuspending
	MetricReverting
	MetricDeleting
	MetricWorkersActive
	MetricWorkersDraining
	MetricWorkersUnavailable
	MetricSlots // actor slots allocated across all workers
	MetricCPU   // live CPU use as a percentage of all workers' capacity
	MetricMem   // live memory use as a percentage of all workers' capacity
	numMetrics
)

var stateMetrics = map[ActorState]Metric{
	StateRunning:    MetricRunning,
	StateSuspended:  MetricSuspended,
	StateCrashed:    MetricCrashed,
	StateResuming:   MetricResuming,
	StateSuspending: MetricSuspending,
	StateReverting:  MetricReverting,
	StateDeleting:   MetricDeleting,
}

// StateMetric is the series that counts actors in state s.
func StateMetric(s ActorState) (Metric, bool) {
	m, ok := stateMetrics[s]
	return m, ok
}

var workerMetrics = map[WorkerState]Metric{
	WorkerActive:      MetricWorkersActive,
	WorkerDraining:    MetricWorkersDraining,
	WorkerUnavailable: MetricWorkersUnavailable,
}

// WorkerMetric is the series that counts workers in state s.
func WorkerMetric(s WorkerState) (Metric, bool) {
	m, ok := workerMetrics[s]
	return m, ok
}

// EventKind classifies an Event.
type EventKind int

const (
	EventState   EventKind = iota // the actor changed state
	EventCrashed                  // the actor changed state to CRASHED
	EventAdded                    // the actor appeared
	EventRemoved                  // the actor disappeared
	EventMoved                    // the actor changed worker without changing state
)

// Event is one change History saw between two consecutive actor lists.
type Event struct {
	Kind       EventKind
	Actor      Ref
	At         time.Time   // when the view that showed it was taken
	From, To   ActorState  // From is unset for EventAdded, To for EventRemoved
	PrevWorker string      // the worker the actor was on before; "" for none
	Assignment *Assignment // where the actor is now; nil for none
	Message    string      // the crash message, for EventCrashed
}

// Age is how long before now the event was seen; never negative.
func (e Event) Age(now time.Time) time.Duration { return max(now.Sub(e.At), 0) }

// History is what kates has seen since it started: sampled counts and the
// changes between consecutive actor lists. Substrate keeps no history, so
// History is the only record, held in memory and bounded. Observe each new
// View once; it is reset when the scope changes. It is not safe for
// concurrent use.
type History struct {
	maxSamples, maxEvents int

	scope    string
	since    time.Time // when the current baseline was taken
	rescoped bool      // the baseline follows a scope change

	taken     time.Time     // the last observed view
	actors    map[Ref]Actor // the last actor list; nil before the baseline
	actorsAt  time.Time     // when that list was fetched
	workersAt time.Time     // when the last sampled worker list was fetched
	usageAt   time.Time     // when the last sampled usage was fetched
	series    [numMetrics][]float64
	events    []Event // newest first
}

// NewHistory keeps the last maxSamples samples of each series and the last
// maxEvents events.
func NewHistory(maxSamples, maxEvents int) *History {
	return &History{maxSamples: max(maxSamples, 1), maxEvents: max(maxEvents, 1)}
}

// Reset forgets everything and starts over for scope.
func (h *History) Reset(scope string) {
	rescoped := h.rescoped || !h.since.IsZero()
	*h = History{maxSamples: h.maxSamples, maxEvents: h.maxEvents, scope: scope, rescoped: rescoped}
}

// Since is when the history starts, and false before any view.
func (h *History) Since() (time.Time, bool) { return h.since, !h.since.IsZero() }

// Rescoped reports whether the history was reset since it first started.
func (h *History) Rescoped() bool { return h.rescoped }

// Series returns a copy of m's samples, oldest first.
func (h *History) Series(m Metric) []float64 {
	if m < 0 || m >= numMetrics {
		return nil
	}
	return append([]float64(nil), h.series[m]...)
}

// Events returns a copy of the events, newest first.
func (h *History) Events() []Event { return append([]Event(nil), h.events...) }

func (h *History) sample(m Metric, v float64) {
	s := append(h.series[m], v)
	if len(s) > h.maxSamples {
		s = s[len(s)-h.maxSamples:]
	}
	h.series[m] = s
}

// fresh reports whether a part holds a list fetched after at.
func fresh[T any](p Part[T], at time.Time) bool {
	return p.Err == nil && !p.At.IsZero() && !p.At.Equal(at)
}

// Observe records v. A view already observed, and parts that failed or were
// not fetched again since the last view, add nothing.
func (h *History) Observe(v View) {
	if v.Atespace != h.scope {
		h.Reset(v.Atespace)
	}
	if !h.taken.IsZero() && v.Taken.Equal(h.taken) {
		return
	}
	h.taken = v.Taken
	if h.since.IsZero() {
		h.since = v.Taken
	}
	if fresh(v.Actors, h.actorsAt) {
		h.actorsAt = v.Actors.At
		h.observeActors(v.Actors.Items, v.Taken)
	}
	if fresh(v.Workers, h.workersAt) {
		h.workersAt = v.Workers.At
		n := map[Metric]float64{}
		var slots float64
		for _, w := range v.Workers.Items {
			if m, ok := WorkerMetric(w.State); ok {
				n[m]++
			}
			slots += float64(w.Allocated.Actors)
		}
		for _, m := range []Metric{MetricWorkersActive, MetricWorkersDraining, MetricWorkersUnavailable} {
			h.sample(m, n[m])
		}
		h.sample(MetricSlots, slots)
	}
	if fresh(v.Usage, h.usageAt) && len(v.Usage.Items) > 0 {
		h.usageAt = v.Usage.At
		if cpu, mem, ok := UsagePercent(v.Workers.Items, v.Usage.Items[0]); ok {
			h.sample(MetricCPU, cpu)
			h.sample(MetricMem, mem)
		}
	}
}

// UsagePercent is the live CPU and memory use of workers as percentages of
// their total capacity; false when no worker has usage or capacity.
func UsagePercent(workers []Worker, usage map[string]Usage) (cpu, mem float64, ok bool) {
	var uc, um, cc, cm int64
	for _, w := range workers {
		u, found := usage[w.Namespace+"/"+w.Pod]
		if !found {
			continue
		}
		ok = true
		uc, um = uc+u.CPUMilli, um+u.MemBytes
		cc, cm = cc+w.Capacity.CPUMilli, cm+w.Capacity.MemBytes
	}
	if !ok || cc <= 0 || cm <= 0 {
		return 0, 0, false
	}
	return float64(uc) * 100 / float64(cc), float64(um) * 100 / float64(cm), true
}

func (h *History) observeActors(items []Actor, at time.Time) {
	n := map[Metric]float64{}
	next := make(map[Ref]Actor, len(items))
	for _, a := range items {
		next[a.Ref] = a
		if m, ok := StateMetric(a.State); ok {
			n[m]++
		}
	}
	for m := MetricRunning; m <= MetricDeleting; m++ {
		h.sample(m, n[m])
	}
	if h.actors != nil {
		h.record(diffActors(h.actors, next, at))
	}
	h.actors = next
}

func (h *History) record(batch []Event) {
	if len(batch) == 0 {
		return
	}
	h.events = append(batch, h.events...)
	if len(h.events) > h.maxEvents {
		h.events = h.events[:h.maxEvents]
	}
}

func workerOf(a Actor) string {
	if a.Assignment == nil {
		return ""
	}
	return a.Assignment.Worker
}

func cloneAssignment(as *Assignment) *Assignment {
	if as == nil {
		return nil
	}
	c := *as
	return &c
}

// diffActors returns the events between two actor lists, sorted by actor.
func diffActors(prev, next map[Ref]Actor, at time.Time) []Event {
	var out []Event
	for ref, a := range next {
		p, ok := prev[ref]
		e := Event{Actor: ref, At: at, To: a.State, Assignment: cloneAssignment(a.Assignment)}
		switch {
		case !ok:
			e.Kind = EventAdded
		case p.State != a.State:
			e.Kind, e.From, e.PrevWorker = EventState, p.State, workerOf(p)
			if a.State == StateCrashed {
				e.Kind, e.Message = EventCrashed, a.CrashMessage
			}
		case workerOf(p) != workerOf(a):
			e.Kind, e.From, e.PrevWorker = EventMoved, p.State, workerOf(p)
		default:
			continue
		}
		out = append(out, e)
	}
	for ref, p := range prev {
		if _, ok := next[ref]; !ok {
			out = append(out, Event{Kind: EventRemoved, Actor: ref, At: at, From: p.State, PrevWorker: workerOf(p)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Actor.String() < out[j].Actor.String() })
	return out
}
