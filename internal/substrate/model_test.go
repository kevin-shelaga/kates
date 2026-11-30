package substrate

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestActorStateString(t *testing.T) {
	if got := StateRunning.String(); got != "RUNNING" {
		t.Errorf("StateRunning.String() = %q, want RUNNING", got)
	}
	if got := ActorState(99).String(); got != "UNSPECIFIED" {
		t.Errorf("ActorState(99).String() = %q, want UNSPECIFIED", got)
	}
}

func TestTransitional(t *testing.T) {
	want := map[ActorState]bool{
		StateUnspecified: false,
		StateResuming:    true,
		StateRunning:     false,
		StateSuspending:  true,
		StateSuspended:   false,
		StateCrashed:     false,
		StateDeleting:    true,
		StateReverting:   true,
	}
	for s, w := range want {
		if got := s.Transitional(); got != w {
			t.Errorf("%v.Transitional() = %v, want %v", s, got, w)
		}
	}
}

func TestRefString(t *testing.T) {
	if got := (Ref{"support", "a"}).String(); got != "support/a" {
		t.Errorf("got %q", got)
	}
	if got := (Ref{"", "w1"}).String(); got != "w1" {
		t.Errorf("got %q", got)
	}
}

func TestKindOf(t *testing.T) {
	err := fmt.Errorf("wrap: %w", &Error{Kind: ErrPermission})
	if got := KindOf(err); got != ErrPermission {
		t.Errorf("KindOf(wrapped) = %v, want ErrPermission", got)
	}
	if got := KindOf(errors.New("x")); got != ErrOther {
		t.Errorf("KindOf(foreign) = %v, want ErrOther", got)
	}
	if got := KindOf(nil); got != ErrOther {
		t.Errorf("KindOf(nil) = %v, want ErrOther", got)
	}
}

func TestPermissionErrorMessage(t *testing.T) {
	e := &Error{Kind: ErrPermission, Permission: "can_list_workers"}
	if !strings.Contains(e.Error(), "can_list_workers") {
		t.Errorf("Error() = %q, want it to contain can_list_workers", e.Error())
	}
}

func TestWorkerStateString(t *testing.T) {
	for s, want := range map[WorkerState]string{
		WorkerUnspecified: "UNSPECIFIED",
		WorkerActive:      "ACTIVE",
		WorkerDraining:    "DRAINING",
		WorkerUnavailable: "UNAVAILABLE",
		WorkerState(99):   "UNSPECIFIED",
	} {
		if got := s.String(); got != want {
			t.Errorf("WorkerState(%d).String() = %q, want %q", int(s), got, want)
		}
	}
}

func TestKindString(t *testing.T) {
	for k, want := range map[Kind]string{KindActor: "actor", KindTemplate: "template", KindWorker: "worker", KindAtespace: "atespace"} {
		if k.String() != want {
			t.Errorf("%d.String() = %q, want %q", k, k.String(), want)
		}
	}
}
