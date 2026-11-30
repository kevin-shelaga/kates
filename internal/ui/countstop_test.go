package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// crowdClient is the demo cluster plus extra actors, recording every
// mutating call instead of passing it on for those extra actors.
type crowdClient struct {
	*demo.Cluster
	parked  int // suspended actors with no worker
	running int // running actors on worker pool-a-0
	mu      *sync.Mutex
	calls   *[]string
	gone    *map[string]bool
}

func (c crowdClient) ListActors(ctx context.Context, atespace string) ([]substrate.Actor, error) {
	out, err := c.Cluster.ListActors(ctx, atespace)
	if err != nil || atespace == "research" {
		return out, err
	}
	var on *substrate.Assignment
	for _, a := range out {
		if a.Assignment != nil && a.Assignment.Worker == "pool-a-0" {
			as := *a.Assignment
			on = &as
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.parked {
		n := fmt.Sprintf("park-%03d", i)
		if !(*c.gone)[n] {
			out = append(out, substrate.Actor{Ref: substrate.Ref{Atespace: "support", Name: n}, State: substrate.StateSuspended})
		}
	}
	for i := range c.running {
		as := *on
		out = append(out, substrate.Actor{Ref: substrate.Ref{Atespace: "support", Name: fmt.Sprintf("zz-%03d", i)}, State: substrate.StateRunning, Assignment: &as})
	}
	return out, nil
}

func (c crowdClient) record(verb string, r substrate.Ref) {
	c.mu.Lock()
	defer c.mu.Unlock()
	*c.calls = append(*c.calls, verb+" "+r.String())
}

func (c crowdClient) SuspendActor(ctx context.Context, r substrate.Ref, mode substrate.SuspendMode) error {
	c.record("suspend", r)
	return c.Cluster.SuspendActor(ctx, r, mode)
}

func (c crowdClient) ResumeActor(ctx context.Context, r substrate.Ref) error {
	c.record("resume", r)
	return c.Cluster.ResumeActor(ctx, r)
}

func (c crowdClient) RevertActor(ctx context.Context, r substrate.Ref) error {
	c.record("revert", r)
	return c.Cluster.RevertActor(ctx, r)
}

type crowd struct {
	calls *[]string
	gone  *map[string]bool
	mu    *sync.Mutex
	h     actionHarness
}

func newCrowdApp(t *testing.T, parked, running, w, h int) (appModel, crowd) {
	t.Helper()
	cr := crowd{calls: &[]string{}, gone: &map[string]bool{}, mu: &sync.Mutex{}}
	m, harness := newActionAppWith(t, func(c *demo.Cluster) substrate.Client {
		return crowdClient{Cluster: c, parked: parked, running: running, mu: cr.mu, calls: cr.calls, gone: cr.gone}
	}, false)
	cr.h = harness
	m, _ = update(t, m, size(w, h))
	return m, cr
}

// toParkedRow moves right until the selection is on the parked shelf.
func toParkedRow(t *testing.T, m appModel) appModel {
	t.Helper()
	for i := 0; i <= len(m.floor.order); i++ {
		if a, ok := m.floor.Selected(); ok && a.Assignment == nil && a.State == substrate.StateSuspended {
			return m
		}
		m = press(t, m, "right")
	}
	t.Fatal("could not reach the parked row")
	return m
}

const countNotice = "actors here; press enter to list and pick one"

func TestCountStopRefusesActions(t *testing.T) {
	m, cr := newCrowdApp(t, 400, 0, 140, 40)
	m = toParkedRow(t, m)
	marksBefore := len(m.floor.Marked())
	for _, k := range []string{"r", "ctrl+s", "v", "space", "l", "y", "e"} {
		m = press(t, m, k)
		if m.confirm != nil {
			t.Fatalf("%s opened a dialog on the count stop", k)
		}
		if m.screen != screenFloor || m.viewer != nil {
			t.Fatalf("%s left the Floor", k)
		}
		if n := m.floor.notice; n != "403 "+countNotice {
			t.Errorf("%s: notice %q, want %q", k, n, "403 "+countNotice)
		}
	}
	m = press(t, m, "ctrl+d")
	if m.remove != nil || m.del != nil || m.confirm != nil || m.screen != screenFloor || m.floor.notice != "403 "+countNotice {
		t.Errorf("ctrl+d on the count stop: dialog %v %v, screen %v, notice %q", m.remove != nil, m.del != nil, m.screen, m.floor.notice)
	}
	for _, k := range []string{"+", "-", "="} {
		m = press(t, m, k)
		if m.scale != nil || m.confirm != nil || m.screen != screenFloor || m.floor.notice != noticeScaleWhere {
			t.Errorf("%s on the count stop: dialog %v, screen %v, notice %q", k, m.scale != nil, m.screen, m.floor.notice)
		}
	}
	if len(*cr.calls) != 0 {
		t.Errorf("client calls on the count stop: %v", *cr.calls)
	}
	if got := len(m.floor.Marked()); got != marksBefore {
		t.Errorf("space marked a hidden actor: %d marks", got)
	}
	if got := stateOf(t, cr.h.c, "archive-0"); got != substrate.StateSuspended {
		t.Errorf("archive-0 %v", got)
	}
	m = press(t, m, "enter")
	if m.screen != screenTable || m.table.res != resActors {
		t.Fatalf("enter: screen %v res %v", m.screen, m.table.res)
	}
	if len(m.table.rows) != 403 {
		t.Errorf("table has %d rows, want the 403 parked actors", len(m.table.rows))
	}
	for _, r := range m.table.rows {
		if r.actor.Assignment != nil || r.actor.State == substrate.StateCrashed {
			t.Errorf("row %v is not parked", r.actor.Ref)
		}
	}
}

func TestCountStopSummaryDescribesGroup(t *testing.T) {
	m, cr := newCrowdApp(t, 400, 0, 140, 40)
	m = toParkedRow(t, m)
	check := func(step string) {
		t.Helper()
		out := m.render()
		line := lineWith(t, out, "│▸ ")
		if !strings.Contains(line, "▸ 403 parked actors — press enter to list") {
			t.Errorf("%s: summary %q", step, line)
		}
		for _, n := range []string{"scanner-0", "archive-0", "summarizer-1", "park-"} {
			if strings.Contains(line, n) {
				t.Errorf("%s: summary names %s: %q", step, n, line)
			}
		}
	}
	check("on the row")
	// The selected hidden actor disappears; the selection moves within the
	// group, and still nothing names a single actor or acts on one.
	sel, _ := m.floor.Selected()
	v := m.view
	v.Actors.Items = slices.DeleteFunc(slices.Clone(v.Actors.Items), func(a substrate.Actor) bool { return a.Ref == sel.Ref })
	m, _ = update(t, m, viewMsg{view: v})
	if now, _ := m.floor.Selected(); now.Ref == sel.Ref {
		t.Fatalf("%v still selected", sel.Ref)
	}
	out := m.render()
	if !strings.Contains(out, "▸ 402 parked actors — press enter to list") || strings.Contains(lineWith(t, out, "│▸ "), "park-") {
		t.Errorf("after removal:\n%s", out)
	}
	m = press(t, m, "r")
	if len(*cr.calls) != 0 {
		t.Errorf("r after removal called %v", *cr.calls)
	}
}

func TestCountBoxRefusesActions(t *testing.T) {
	m, cr := newCrowdApp(t, 0, 200, 60, 20)
	for i := 0; i <= len(m.floor.order); i++ {
		if k, ok := m.floor.CountsWorker(); ok && k == "pool-a-0" {
			break
		}
		m = press(t, m, "right")
	}
	if k, ok := m.floor.CountsWorker(); !ok || k != "pool-a-0" {
		t.Fatalf("not on the pool-a-0 count box (%q %v):\n%s", k, ok, m.render())
	}
	for _, k := range []string{"ctrl+s", "r", "v", "space"} {
		m = press(t, m, k)
		if m.confirm != nil {
			t.Fatalf("%s opened a dialog", k)
		}
		if !strings.Contains(m.floor.notice, countNotice) {
			t.Errorf("%s: notice %q", k, m.floor.notice)
		}
	}
	if len(*cr.calls) != 0 || len(m.floor.Marked()) != 0 {
		t.Errorf("calls %v marks %d", *cr.calls, len(m.floor.Marked()))
	}
	if out := m.render(); !strings.Contains(out, "actors — press enter to list") {
		t.Errorf("summary does not describe the box:\n%s", out)
	}
	m = press(t, m, "enter")
	if m.screen != screenTable || m.table.workerKey != "pool-a-0" {
		t.Errorf("enter: screen %v worker %q", m.screen, m.table.workerKey)
	}
}

func TestCountStopHints(t *testing.T) {
	m, _ := newCrowdApp(t, 400, 0, 140, 40)
	m = toParkedRow(t, m)
	for _, h := range m.hints() {
		switch h.Key {
		case "ctrl+s", "r", "v", "space", "l", "y", "e":
			if h.Enabled {
				t.Errorf("<%s> enabled on a count stop", h.Key)
			}
		case "enter":
			if !h.Enabled {
				t.Error("<enter> disabled on a count stop")
			}
		}
	}
}

func TestBulkSuspendRefusedOnCountStop(t *testing.T) {
	m, cr := newCrowdApp(t, 400, 0, 140, 40)
	for _, n := range []string{"frontend-0", "builder-0"} {
		m = selectName(t, m, n)
		m = press(t, m, "space")
	}
	m = toParkedRow(t, m)
	m = press(t, m, "ctrl+s")
	if m.confirm != nil {
		t.Fatal("bulk suspend dialog opened on a count stop")
	}
	if !strings.Contains(m.floor.notice, countNotice) {
		t.Errorf("notice %q", m.floor.notice)
	}
	if len(*cr.calls) != 0 || len(m.floor.Marked()) != 2 {
		t.Errorf("calls %v marks %d", *cr.calls, len(m.floor.Marked()))
	}
}

func TestVisibleMarkedExcludesCountedActors(t *testing.T) {
	m, _ := newCrowdApp(t, 400, 0, 140, 40)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "space")
	// Mark a parked actor the Floor draws only as part of the count.
	m.floor.ToggleMark(substrate.Ref{Atespace: "support", Name: "park-007"})
	vis := m.floor.VisibleMarked()
	if len(vis) != 1 || vis[0].Name != "frontend-0" {
		t.Errorf("VisibleMarked = %v, want only frontend-0", vis)
	}
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s")
	if m.confirm == nil || !strings.Contains(m.confirm.Render(200), "1 marked actor is hidden") {
		t.Errorf("bulk dialog does not disclose the counted mark: %v", m.confirm)
	}
}

func TestDrawnActorsStillAct(t *testing.T) {
	m, cr := newCrowdApp(t, 0, 0, 140, 40)
	m = selectName(t, m, "archive-0")
	m = press(t, m, "r")
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s", "y")
	want := []string{"resume support/archive-0", "suspend support/frontend-0"}
	if strings.Join(*cr.calls, ",") != strings.Join(want, ",") {
		t.Errorf("calls %v, want %v", *cr.calls, want)
	}
}
