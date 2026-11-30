package substrate

import "testing"

func TestDiff(t *testing.T) {
	ref := func(n string) Ref { return Ref{Atespace: "x", Name: n} }
	prev := View{Actors: Part[Actor]{Items: []Actor{
		{Ref: ref("a"), State: StateRunning},
		{Ref: ref("b"), State: StateRunning},
	}}}
	next := View{Actors: Part[Actor]{Items: []Actor{
		{Ref: ref("a"), State: StateSuspending},
		{Ref: ref("b"), State: StateRunning},
		{Ref: ref("c"), State: StateRunning},
	}}}
	got := Diff(prev, next)
	want := []Change{{Actor: ref("a"), From: StateRunning, To: StateSuspending}}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("Diff = %+v, want %+v", got, want)
	}
}

func TestDiffSorted(t *testing.T) {
	r := func(n string) Ref { return Ref{Name: n} }
	prev := View{Actors: Part[Actor]{Items: []Actor{{Ref: r("z"), State: StateRunning}, {Ref: r("m"), State: StateRunning}}}}
	next := View{Actors: Part[Actor]{Items: []Actor{{Ref: r("z"), State: StateCrashed}, {Ref: r("m"), State: StateSuspended}}}}
	got := Diff(prev, next)
	if len(got) != 2 || got[0].Actor.Name != "m" || got[1].Actor.Name != "z" {
		t.Fatalf("Diff not sorted: %+v", got)
	}
}
