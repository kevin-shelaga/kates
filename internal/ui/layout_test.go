package ui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func actor(name string, st substrate.ActorState, worker string) substrate.Actor {
	a := substrate.Actor{Ref: substrate.Ref{Atespace: "default", Name: name}, State: st}
	if worker != "" {
		a.Assignment = &substrate.Assignment{Worker: worker, Namespace: "ns", Pool: "pool", Pod: "pod-" + worker}
	}
	return a
}

func worker(name string) substrate.Worker {
	return substrate.Worker{Name: name, Namespace: "ns", Pool: "pool", Pod: "pod-" + name}
}

func testView() substrate.View {
	var v substrate.View
	v.Workers.Items = []substrate.Worker{worker("w1"), worker("w2")}
	v.Actors.Items = []substrate.Actor{
		actor("task-42b", substrate.StateRunning, "w1"),
		actor("task-41a", substrate.StateRunning, "w1"),
		actor("task-43c", substrate.StateResuming, "w1"),
		actor("old-1", substrate.StateSuspended, ""),
		actor("bad-1", substrate.StateCrashed, ""),
	}
	return v
}

func TestBuildFloorGroups(t *testing.T) {
	f := BuildFloor(testView(), "")
	if len(f.Boxes) != 2 {
		t.Fatalf("boxes = %d", len(f.Boxes))
	}
	if f.Boxes[0].Key != "w1" || f.Boxes[0].Title != "pool / pod-w1" || f.Boxes[0].Worker == nil {
		t.Errorf("box0 = %+v", f.Boxes[0])
	}
	if len(f.Boxes[0].Actors) != 3 || len(f.Boxes[1].Actors) != 0 {
		t.Errorf("actors = %d, %d", len(f.Boxes[0].Actors), len(f.Boxes[1].Actors))
	}
	if f.Boxes[0].Actors[0].Name != "task-41a" {
		t.Errorf("not sorted: %v", f.Boxes[0].Actors[0].Ref)
	}
	if len(f.Parked) != 1 || len(f.Crashed) != 1 {
		t.Errorf("parked=%d crashed=%d", len(f.Parked), len(f.Crashed))
	}
}

func TestBuildFloorWithoutWorkers(t *testing.T) {
	v := testView()
	v.Workers.Items = nil
	v.Workers.Err = &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_list_workers"}
	f := BuildFloor(v, "")
	if len(f.Boxes) != 1 || f.Boxes[0].Worker != nil || len(f.Boxes[0].Actors) != 3 {
		t.Fatalf("boxes = %+v", f.Boxes)
	}
	if f.Boxes[0].Key != "w1" || f.Boxes[0].Title != "pool / pod-w1" {
		t.Errorf("box = %+v", f.Boxes[0])
	}
	if !strings.Contains(f.Notice, "can_list_workers") {
		t.Errorf("notice = %q", f.Notice)
	}
}

func TestBuildFloorUnknownWorker(t *testing.T) {
	v := testView()
	v.Actors.Items = append(v.Actors.Items, actor("stray", substrate.StateRunning, "w9"))
	f := BuildFloor(v, "")
	if len(f.Boxes) != 3 {
		t.Fatalf("boxes = %d", len(f.Boxes))
	}
	if f.Boxes[2].Key != "w9" || f.Boxes[2].Worker != nil || len(f.Boxes[2].Actors) != 1 {
		t.Errorf("box = %+v", f.Boxes[2])
	}
	if f.Notice != "" {
		t.Errorf("notice = %q", f.Notice)
	}
}

func TestBuildFloorFilter(t *testing.T) {
	f := BuildFloor(testView(), "41")
	if len(f.Boxes) != 2 {
		t.Fatalf("boxes = %d", len(f.Boxes))
	}
	if len(f.Boxes[0].Actors) != 1 || f.Boxes[0].Actors[0].Name != "task-41a" {
		t.Errorf("box0 = %+v", f.Boxes[0].Actors)
	}
	if len(f.Boxes[1].Actors) != 0 || len(f.Parked) != 0 || len(f.Crashed) != 0 {
		t.Errorf("leftovers: %+v", f)
	}
	if f2 := BuildFloor(testView(), "TASK-41"); len(f2.Boxes[0].Actors) != 1 {
		t.Error("filter should be case-insensitive")
	}
}

func TestBuildFloorEmpty(t *testing.T) {
	f := BuildFloor(substrate.View{}, "")
	if len(f.Boxes)+len(f.Crashed)+len(f.Parked) != 0 || f.Notice != "" {
		t.Errorf("floor = %+v", f)
	}
}

func many(n int) []substrate.Actor {
	var as []substrate.Actor
	for i := 0; i < n; i++ {
		as = append(as, actor(fmt.Sprintf("a%d", i), substrate.StateRunning, "w1"))
	}
	return as
}

func TestChooseDensity(t *testing.T) {
	cases := []struct {
		n    int
		want Density
	}{{4, DensityNames}, {40, DensityGlyphs}, {100, DensityCounts}}
	for _, c := range cases {
		if got := ChooseDensity(many(c.n), 60, 2); got != c.want {
			t.Errorf("n=%d: got %v, want %v", c.n, got, c.want)
		}
	}
}

func TestOrder(t *testing.T) {
	got := Order(BuildFloor(testView(), ""))
	var names []string
	for _, r := range got {
		names = append(names, r.Name)
	}
	want := []string{"task-41a", "task-42b", "task-43c", "bad-1", "old-1"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("order = %v, want %v", names, want)
	}
}
