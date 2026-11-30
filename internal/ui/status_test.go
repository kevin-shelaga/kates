package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
	"github.com/kevin-shelaga/kates/internal/version"
)

func TestDeniedActorsListSaysUnavailable(t *testing.T) {
	for _, onTable := range []bool{false, true} {
		m, _ := newActionApp(t, false, "can_list_actors")
		if onTable {
			m = press(t, m, ":")
			m = typeText(t, m, "actors")
			m = press(t, m, "enter")
		}
		out := m.render()
		for _, want := range []string{"actors unavailable", "can_list_actors", "try -a <atespace> or :atespace <name>"} {
			if !strings.Contains(out, want) {
				t.Errorf("table=%v: render lacks %q:\n%s", onTable, want, out)
			}
		}
		if strings.Contains(out, "no actors") {
			t.Errorf("table=%v: render says no actors:\n%s", onTable, out)
		}
	}
}

func TestDeniedActorsInOneAtespaceHasNoScopeHint(t *testing.T) {
	v := scopedView(t, "support")
	v.Actors = substrate.Part[substrate.Actor]{Err: &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_list_actors"}}
	f := newTestFloor(v)
	out := f.Render(120, 30)
	if !strings.Contains(out, "actors unavailable") || strings.Contains(out, "try -a") {
		t.Errorf("render:\n%s", out)
	}
}

func TestStaleActorsReasonOnNotice(t *testing.T) {
	v := demoView(t)
	v.Actors.Err = &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "connection refused"}
	out := newTestFloor(v).Render(120, 30)
	line := lineWith(t, out, "connection refused")
	if !strings.Contains(line, "actors unavailable") {
		t.Errorf("notice line %q does not say actors are unavailable", line)
	}
	if !strings.Contains(out, "frontend-0") {
		t.Errorf("kept actors not drawn:\n%s", out)
	}
}

func TestStatusAccessDeniedNotDisconnected(t *testing.T) {
	m, _ := newActionApp(t, false, "can_list_actors", "can_list_workers", "can_list_atespaces")
	for range 3 { // three more polls after the first
		cmd := m.pollNow()
		m = settle(t, m, cmd)
	}
	if m.view.Down {
		t.Error("three denied polls marked the connection down")
	}
	st := m.status()
	if strings.Contains(st, "disconnected") || !strings.Contains(st, "access denied") {
		t.Errorf("status = %q, want access denied", st)
	}
}

func TestStatusVersionMismatch(t *testing.T) {
	m := newTestApp(t, nil)
	v := demoView(t)
	v.Workers.Err = &substrate.Error{Kind: substrate.ErrMismatch, Msg: "server does not support this call"}
	m, _ = update(t, m, viewMsg{view: v})
	want := "version mismatch (built for " + version.Substrate + ")"
	if version.Substrate != "v1.0.0" {
		t.Fatalf("version.Substrate = %q", version.Substrate)
	}
	for _, h := range []string{m.header(120), m.header(minWidth)} {
		if !strings.Contains(h, want) {
			t.Errorf("header %q lacks %q", h, want)
		}
	}
	m, _ = update(t, m, size(120, 40))
	if out := m.render(); !strings.Contains(out, want) {
		t.Errorf("full header lacks %q:\n%s", want, out)
	}
}

func TestStatusTokenOnlyFromSubstrate(t *testing.T) {
	m := newTestApp(t, nil)
	v := demoView(t)
	v.Usage.Err = &substrate.Error{Kind: substrate.ErrUnauthenticated, Msg: "pod metrics: unauthorized"}
	m, _ = update(t, m, viewMsg{view: v})
	if st := m.status(); strings.Contains(st, "token") {
		t.Errorf("a metrics 401 shows %q", st)
	}
}

// missingAtespace fails ListActors for an atespace the cluster does not have.
type missingAtespace struct{ *demo.Cluster }

func (c missingAtespace) ListActors(ctx context.Context, atespace string) ([]substrate.Actor, error) {
	if atespace == "bogus" {
		return nil, &substrate.Error{Kind: substrate.ErrNotFound, Msg: "atespace bogus not found"}
	}
	return c.Cluster.ListActors(ctx, atespace)
}

func TestScopeToFailingAtespaceSaysWhy(t *testing.T) {
	m, _ := newActionAppWith(t, func(c *demo.Cluster) substrate.Client { return missingAtespace{c} }, false)
	m, poll := scopeTo(t, m, "bogus")
	m = settle(t, m, poll)
	out := m.render()
	if strings.Contains(out, "no actors in bogus") {
		t.Errorf("render says no actors in bogus:\n%s", out)
	}
	if !strings.Contains(out, "actors unavailable: atespace bogus not found") {
		t.Errorf("render lacks the reason:\n%s", out)
	}
}

func TestStatusStaleWhenNoViewArrives(t *testing.T) {
	now := testNow
	m := newTestApp(t, nil)
	m.now = func() time.Time { return now }
	var ticks []time.Duration
	m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		if _, ok := msg.(clockMsg); ok {
			ticks = append(ticks, d)
		}
		return nil
	}
	m, _ = update(t, m, viewMsg{view: demoView(t)}) // Taken is testNow
	if len(ticks) != 1 || ticks[0] != time.Second {
		t.Fatalf("clock ticks scheduled = %v, want one of 1s", ticks)
	}
	now = testNow.Add(5 * time.Second)
	m, _ = update(t, m, clockMsg{})
	if st := m.status(); st != "⟳ 2s" {
		t.Errorf("5s after the last view: status %q, want ⟳ 2s", st)
	}
	if len(ticks) != 2 {
		t.Errorf("the tick did not schedule the next one: %v", ticks)
	}
	now = testNow.Add(10 * time.Second)
	m, _ = update(t, m, clockMsg{})
	if st := m.status(); st != "stale 10s" {
		t.Errorf("10s after the last view: status %q, want stale 10s", st)
	}
	// A second view does not start a second clock.
	m, _ = update(t, m, viewMsg{view: demoView(t)})
	if len(ticks) != 3 {
		t.Errorf("ticks = %v, want no new clock from a later view", ticks)
	}
}

func TestUnavailableHintSurvivesLongReason(t *testing.T) {
	v := demoView(t)
	v.Actors = substrate.Part[substrate.Actor]{Err: &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_list_actors", Msg: strings.Repeat("x", 300)}}
	out := newTestFloor(v).Render(78, 20) // the Floor inside an 80-column panel
	line := lineWith(t, out, "actors unavailable")
	if !strings.Contains(line, "try -a <atespace> or :atespace <name>") {
		t.Errorf("hint cut off at 80 columns: %q", line)
	}
}
