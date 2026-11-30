package substrate

import (
	"sort"
	"time"
)

// Part is one slice of a View together with the outcome of fetching it.
type Part[T any] struct {
	Items []T
	Err   error     // error from the most recent attempt; nil if it succeeded
	At    time.Time // time of the last success; zero if never
}

// Stale reports whether the most recent attempt failed.
func (p Part[T]) Stale() bool { return p.Err != nil }

// View is an immutable snapshot of cluster state.
type View struct {
	Atespace  string // scope this view was polled with; "" = all
	Atespaces Part[Atespace]
	Actors    Part[Actor]
	Workers   Part[Worker]
	Templates Part[Template]         // polled on the metrics cadence and on a scope change
	Tags      Part[Tag]              // as Templates
	Usage     Part[map[string]Usage] // Items has 0 or 1 element
	Pools     Part[Pool]             // polled on the metrics cadence and after a scale
	Forwards  []Forward              // not polled: the UI fills in its own port forwards
	Taken     time.Time
	Down      bool // 3+ consecutive polls in which every Substrate call failed with ErrUnavailable
}

// Change records an actor whose state differs between two views.
type Change struct {
	Actor    Ref
	From, To ActorState
}

// Diff returns the actors present in both views whose State differs,
// sorted by Ref.String().
func Diff(prev, next View) []Change {
	before := make(map[Ref]ActorState, len(prev.Actors.Items))
	for _, a := range prev.Actors.Items {
		before[a.Ref] = a.State
	}
	var out []Change
	for _, a := range next.Actors.Items {
		if from, ok := before[a.Ref]; ok && from != a.State {
			out = append(out, Change{Actor: a.Ref, From: from, To: a.State})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Actor.String() < out[j].Actor.String() })
	return out
}
