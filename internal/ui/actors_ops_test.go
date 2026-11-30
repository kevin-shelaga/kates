package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// toActorsIn scopes the app to atespace and opens the actors table.
func toActorsIn(t *testing.T, m appModel, atespace string) appModel {
	t.Helper()
	m = press(t, m, ":")
	m = typeText(t, m, "actors "+atespace)
	return press(t, m, "enter")
}

func TestNewActorFormOpens(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = toActorsIn(t, m, "support")
	m = press(t, m, "n")
	if m.form == nil || m.form.kind != formActor {
		t.Fatalf("n opened %v", m.form)
	}
	d := dialogOf(m)
	for _, w := range []string{"<New actor>", "Name:", "Atespace: support", "Template:", "Tag:", "(optional)", "esc cancel"} {
		if !strings.Contains(d, w) {
			t.Errorf("form lacks %q:\n%s", w, d)
		}
	}
	m = assertCaptures(t, m, h)
	m = press(t, m, "esc")
	if m.form != nil || len(h.got()) != 0 {
		t.Errorf("esc: form %v calls %v", m.form != nil, h.got())
	}
}

func TestNewActorValidation(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = toActorsIn(t, m, "support")
	m = press(t, m, "n")
	if strings.Contains(dialogOf(m), "required") {
		t.Errorf("missing values named before enter:\n%s", dialogOf(m))
	}
	m = press(t, m, "enter")
	if m.form == nil || !strings.Contains(dialogOf(m), "actor name is required") {
		t.Fatalf("empty name:\n%s", dialogOf(m))
	}
	m = typeText(t, m, "Foo")
	if !strings.Contains(dialogOf(m), `invalid actor name "Foo"`) {
		t.Errorf("bad name:\n%s", dialogOf(m))
	}
	m = press(t, m, "ctrl+u")
	m = typeText(t, m, "foo")
	m = press(t, m, "enter")
	if !strings.Contains(dialogOf(m), "template is required") {
		t.Errorf("no template:\n%s", dialogOf(m))
	}
	m = press(t, m, "tab", "tab")
	m = typeText(t, m, "a/b/c")
	if !strings.Contains(dialogOf(m), `malformed reference "a/b/c" (expected <name> or <atespace>/<name>)`) {
		t.Errorf("bad template:\n%s", dialogOf(m))
	}
	m = press(t, m, "enter")
	if m.form == nil || len(h.got()) != 0 {
		t.Fatalf("an invalid form was sent: %v", h.got())
	}
	// The atespace is required too.
	m = press(t, m, "up")
	m = press(t, m, "ctrl+u", "enter")
	if !strings.Contains(dialogOf(m), "atespace is required") {
		t.Errorf("no atespace:\n%s", dialogOf(m))
	}
}

func TestNewActorSubmitsOnce(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = toActorsIn(t, m, "support")
	m = press(t, m, "n")
	m = typeText(t, m, "foo")
	m = press(t, m, "tab", "tab")
	m = typeText(t, m, "web-f")
	if !strings.Contains(dialogOf(m), "→ web-frontend") {
		t.Errorf("no completion:\n%s", dialogOf(m))
	}
	m = press(t, m, "right")
	if got := m.form.value(actorTemplate); got != "web-frontend" {
		t.Fatalf("→ gave %q", got)
	}
	m = press(t, m, "up") // enter sends from any field
	m = press(t, m, "enter")
	want := []string{"create actor support/foo template support/web-frontend"}
	if got := h.got(); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if m.form != nil || m.floor.notice != "created support/foo" {
		t.Errorf("form %v notice %q", m.form != nil, m.floor.notice)
	}
	if a, ok := m.table.SelectedActor(); !ok || a.Name != "foo" || a.State != substrate.StateSuspended {
		t.Errorf("selected %+v, want the new actor", a)
	}
}

func TestNewActorWithTagElsewhere(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = toActorsIn(t, m, "research")
	m = press(t, m, "n")
	m = typeText(t, m, "sum-r")
	m = press(t, m, "tab", "tab")
	m = typeText(t, m, "support/summarizer")
	m = press(t, m, "tab")
	// Only the scope's tags are listed, so a published tag of another
	// atespace is typed in full.
	m = typeText(t, m, "support/summarizer-v1")
	m = press(t, m, "enter")
	want := []string{"create actor research/sum-r template support/summarizer tag support/summarizer-v1"}
	if got := h.got(); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}

func TestNewActorServerRefusal(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = toActorsIn(t, m, "support")
	m = press(t, m, "n")
	m = typeText(t, m, "frontend-0")
	m = press(t, m, "tab", "tab")
	m = typeText(t, m, "web-frontend")
	m = press(t, m, "enter")
	if len(h.got()) != 1 || !m.floor.noticeErr || !strings.Contains(m.floor.notice, "Actor support/frontend-0 already exists") {
		t.Errorf("calls %v notice %q (err %v)", h.got(), m.floor.notice, m.floor.noticeErr)
	}
}

func TestNewActorOnlyOnItsTable(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = press(t, m, "n") // the Floor
	if m.form != nil || m.floor.notice != noticeNewWhere {
		t.Errorf("Floor: form %v notice %q", m.form != nil, m.floor.notice)
	}
	for _, k := range []string{"w", "o"} {
		m = press(t, m, k, "n")
		if m.form != nil || m.floor.notice != noticeNewWhere {
			t.Errorf("%s: form %v notice %q", k, m.form != nil, m.floor.notice)
		}
	}
	if len(h.got()) != 0 {
		t.Errorf("calls %v", h.got())
	}
}

func TestNewAndDeleteReadOnly(t *testing.T) {
	m, h := newOpsApp(t, true)
	m = toActorsIn(t, m, "support")
	for _, k := range []string{"n", "ctrl+d"} {
		m = press(t, m, k)
		if m.form != nil || m.del != nil || m.floor.notice != "read-only mode" {
			t.Errorf("%s: form %v delete %v notice %q", k, m.form != nil, m.del != nil, m.floor.notice)
		}
	}
	for _, hn := range m.hints() {
		if (hn.Key == "n" || hn.Key == "ctrl+d") && hn.Enabled {
			t.Errorf("<%s> enabled in read-only mode", hn.Key)
		}
	}
	m = press(t, m, "esc") // the Floor
	m = press(t, m, "ctrl+d")
	if m.del != nil || len(h.got()) != 0 {
		t.Errorf("Floor: delete %v calls %v", m.del != nil, h.got())
	}
}

// openDeleteActor opens <Delete actor> for name on the actors table.
func openDeleteActor(t *testing.T, m appModel, name string) appModel {
	t.Helper()
	m = toActorsIn(t, m, "support")
	if !m.table.Select("support/" + name) {
		t.Fatalf("no row %s", name)
	}
	m = press(t, m, "ctrl+d")
	if m.del == nil || m.del.kind != substrate.KindActor {
		t.Fatalf("ctrl+d opened no delete dialog; notice %q", m.floor.notice)
	}
	return m
}

func TestDeleteActorNeedsTheExactName(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = openDeleteActor(t, m, "frontend-0")
	d := dialogOf(m)
	for _, w := range []string{"<Delete actor>", "Delete actor support/frontend-0?", "It is RUNNING on pool-a-", "workload is terminated", "tags keep their own copies", "Type the actor name to confirm:"} {
		if !strings.Contains(d, w) {
			t.Errorf("dialog lacks %q:\n%s", w, d)
		}
	}
	for _, typed := range []string{"frontend", "Frontend-0", "frontend-1", "frontend-00", "frontend-0x"} {
		m = typeText(t, m, typed)
		m = press(t, m, "enter")
		if m.del == nil || len(h.got()) != 0 {
			t.Fatalf("%q: dialog %v calls %v", typed, m.del != nil, h.got())
		}
		if m.del.input != "" {
			t.Errorf("%q left %q typed", typed, m.del.input)
		}
	}
	m = typeText(t, m, "frontend-0")
	m = press(t, m, "enter")
	if got := h.got(); !slices.Equal(got, []string{"delete actor support/frontend-0"}) {
		t.Fatalf("calls %v", got)
	}
	if m.del != nil || m.floor.notice != "deleted support/frontend-0" {
		t.Errorf("dialog %v notice %q", m.del != nil, m.floor.notice)
	}
}

func TestDeleteActorEscAndCapture(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = openDeleteActor(t, m, "archive-0")
	if d := dialogOf(m); !strings.Contains(d, "It is SUSPENDED.") || !strings.Contains(d, "Its volumes are deleted.") {
		t.Errorf("suspended actor's dialog:\n%s", d)
	}
	m = assertCaptures(t, m, h)
	m = press(t, m, "esc")
	if m.del != nil || len(h.got()) != 0 {
		t.Errorf("esc: dialog %v calls %v", m.del != nil, h.got())
	}
}

func TestDeleteActorProgressAndRedrive(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = openDeleteActor(t, m, "router-0")
	m = typeText(t, m, "router-0")
	m, cmd := update(t, m, key("enter"))
	if m.floor.notice != "deleting support/router-0…" {
		t.Errorf("progress notice %q", m.floor.notice)
	}
	m = settle(t, m, cmd)
	if a, _ := m.table.SelectedActor(); a.Name != "router-0" || a.State != substrate.StateDeleting {
		t.Fatalf("selected %+v, want router-0 DELETING", a)
	}
	// A DELETING actor can be deleted again: the server's workflow continues.
	m = press(t, m, "ctrl+d")
	if m.del == nil || !strings.Contains(dialogOf(m), "runs it again") {
		t.Fatalf("no re-drive dialog:\n%s", dialogOf(m))
	}
	m = typeText(t, m, "router-0")
	m = press(t, m, "enter")
	if got := h.got(); len(got) != 2 {
		t.Errorf("calls %v", got)
	}
	h.clock.Advance(2 * time.Second)
	m = settle(t, m, m.pollNow())
	if m.table.Select("support/router-0") {
		t.Error("router-0 still listed after its delete")
	}
}

func TestDeleteActorServerRefusal(t *testing.T) {
	m, h := newOpsApp(t, false)
	*h.fail = &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_delete", Msg: "denied"}
	m = openDeleteActor(t, m, "frontend-1")
	m = typeText(t, m, "frontend-1")
	m = press(t, m, "enter")
	if !m.floor.noticeErr || m.floor.notice != "support/frontend-1: denied: missing can_delete" {
		t.Errorf("notice %q err %v", m.floor.notice, m.floor.noticeErr)
	}
	*h.fail = errors.New("boom \x1b[2J")
	m = press(t, m, "ctrl+d")
	m = typeText(t, m, "frontend-1")
	m = press(t, m, "enter")
	if strings.Contains(m.render(), "\x1b[2J") || !strings.Contains(m.floor.notice, "boom") {
		t.Errorf("server text not cleaned: %q", m.floor.notice)
	}
}

func TestDeleteActorOnTheFloor(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = selectName(t, m, "frontend-2")
	m = press(t, m, "ctrl+d")
	if m.del == nil || m.del.ref != (substrate.Ref{Atespace: "support", Name: "frontend-2"}) {
		t.Fatalf("Floor ctrl+d: %+v notice %q", m.del, m.floor.notice)
	}
	m = typeText(t, m, "frontend-2")
	m = press(t, m, "enter")
	if got := h.got(); !slices.Equal(got, []string{"delete actor support/frontend-2"}) {
		t.Errorf("calls %v", got)
	}
}

func TestDeleteActorDialogClosesWhenGone(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = openDeleteActor(t, m, "archive-0")
	if err := h.c.DeleteActor(t.Context(), substrate.Ref{Atespace: "support", Name: "archive-0"}); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(2 * time.Second)
	m = settle(t, m, m.pollNow())
	if m.del != nil || m.floor.notice != "support/archive-0 is gone" {
		t.Errorf("dialog %v notice %q", m.del != nil, m.floor.notice)
	}
}
