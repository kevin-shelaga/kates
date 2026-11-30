package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// recordingClient is the demo cluster recording every call that reads an
// object or changes one.
type recordingClient struct {
	*demo.Cluster
	mu    *sync.Mutex
	calls *[]string
}

func (c recordingClient) record(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	*c.calls = append(*c.calls, s)
}

func (c recordingClient) SuspendActor(ctx context.Context, r substrate.Ref, mode substrate.SuspendMode) error {
	c.record("suspend " + r.String())
	return c.Cluster.SuspendActor(ctx, r, mode)
}

func (c recordingClient) ResumeActor(ctx context.Context, r substrate.Ref) error {
	c.record("resume " + r.String())
	return c.Cluster.ResumeActor(ctx, r)
}

func (c recordingClient) RevertActor(ctx context.Context, r substrate.Ref) error {
	c.record("revert " + r.String())
	return c.Cluster.RevertActor(ctx, r)
}

func (c recordingClient) UpdateActor(ctx context.Context, r substrate.Ref, y string) error {
	c.record("update " + r.String())
	return c.Cluster.UpdateActor(ctx, r, y)
}

func (c recordingClient) Describe(ctx context.Context, k substrate.Kind, r substrate.Ref) (string, error) {
	c.record("describe " + r.String())
	return c.Cluster.Describe(ctx, k, r)
}

type pulseHarness struct {
	c     *demo.Cluster
	clock *testClock
	calls *[]string
}

type pulseOpts struct {
	live      bool
	noMetrics bool
	deny      []string
	w, h      int
}

// newPulseApp opens kates on a demo cluster with a settable clock, as it
// starts: on the Pulse. Delayed messages are dropped.
func newPulseApp(t *testing.T, o pulseOpts) (appModel, pulseHarness) {
	t.Helper()
	clk := &testClock{t: testNow}
	c := demo.New(demo.Options{Seed: 1, Now: clk.Now, Deny: o.deny, Live: o.live})
	calls := &[]string{}
	client := recordingClient{Cluster: c, mu: &sync.Mutex{}, calls: calls}
	cfg := Config{Client: client, Logs: c, Context: "demo", Refresh: 2 * time.Second, NoColor: true}
	if !o.noMetrics {
		cfg.Metrics = c
	}
	m := newAppModel(context.Background(), cfg)
	m.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
	m.now = clk.Now
	m.poller = substrate.NewPoller(client, cfg.Metrics, substrate.PollerOptions{Refresh: cfg.Refresh, Now: clk.Now})
	if o.w == 0 {
		o.w, o.h = 140, 40
	}
	m, _ = update(t, m, size(o.w, o.h))
	m = settle(t, m, m.Init())
	return m, pulseHarness{c: c, clock: clk, calls: calls}
}

// pollAfter advances the clock by d and delivers one poll.
func pollAfter(t *testing.T, m appModel, h pulseHarness, d time.Duration) appModel {
	t.Helper()
	h.clock.Advance(d)
	return settle(t, m, m.pollCmd())
}

// checkFits fails when out is not exactly h lines of at most w cells.
func checkFits(t *testing.T, what, out string, w, h int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Errorf("%s: %d lines, want %d", what, len(lines), h)
	}
	for i, l := range lines {
		if lw := lipgloss.Width(l); lw > w {
			t.Errorf("%s: line %d is %d wide (max %d): %q", what, i, lw, w, l)
		}
	}
}

func TestPulseIsTheOpeningScreen(t *testing.T) {
	m, _ := newPulseApp(t, pulseOpts{})
	if m.screen != screenPulse {
		t.Fatalf("opening screen %v, want pulse", m.screen)
	}
	out := m.render()
	for _, want := range []string{"pulse(all)", "actors", "workers", "capacity", "actors by atespace", "actors by template", "busiest workers · cpu", "recent changes", "<pulse>"} {
		if !strings.Contains(out, want) {
			t.Errorf("Pulse lacks %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "no changes since kates started (12:00)") {
		t.Errorf("empty feed text missing:\n%s", out)
	}
	checkFits(t, "140x40", out, 140, 40)
}

func TestPulseFloorAndPulseCommands(t *testing.T) {
	m, _ := newPulseApp(t, pulseOpts{})
	m = toFloor(t, m)
	for _, c := range []string{"pulse", "pulses", "pu", "home", "PULSE"} {
		m = toFloor(t, m)
		m = press(t, m, ":")
		m = typeText(t, m, c)
		m = press(t, m, "enter")
		if m.screen != screenPulse {
			t.Errorf(":%s opened %v", c, m.screen)
		}
	}
	// p opens the Pulse from a table and from the Floor.
	m = press(t, m, "w", "p")
	if m.screen != screenPulse || len(m.back) != 0 {
		t.Errorf("p from a table: %v back %d", m.screen, len(m.back))
	}
	m = toFloor(t, m)
	m = press(t, m, "p")
	if m.screen != screenPulse {
		t.Errorf("p from the Floor: %v", m.screen)
	}
	// p typed into an input is text.
	m = press(t, m, "w", "/", "p")
	if m.screen != screenTable || m.input == nil || m.input.text != "p" {
		t.Errorf("p in the filter: screen %v input %+v", m.screen, m.input)
	}
}

func TestEscFromATopLevelTableReturnsToPulse(t *testing.T) {
	m, _ := newPulseApp(t, pulseOpts{})
	for _, k := range []string{"a", "w", "t", "s"} {
		m = press(t, m, k, "esc")
		if m.screen != screenPulse {
			t.Errorf("%s, esc: %v, want pulse", k, m.screen)
		}
	}
	// A table opened from the Floor returns to the Floor.
	m = toFloor(t, m)
	m = press(t, m, "w", "esc")
	if m.screen != screenFloor {
		t.Errorf("esc from a table opened on the Floor: %v", m.screen)
	}
}

func TestPulsePanelNavigation(t *testing.T) {
	m, _ := newPulseApp(t, pulseOpts{})
	if m.pulse.focus != panelActors {
		t.Fatalf("first focus %v", m.pulse.focus)
	}
	m = press(t, m, "right")
	if m.pulse.focus != panelWorkers {
		t.Errorf("right: %v", m.pulse.focus)
	}
	m = press(t, m, "right", "right") // capacity, then nothing further
	if m.pulse.focus != panelCapacity {
		t.Errorf("right at the edge: %v", m.pulse.focus)
	}
	m = press(t, m, "h")
	if m.pulse.focus != panelWorkers {
		t.Errorf("h: %v", m.pulse.focus)
	}
	m = press(t, m, "j") // workers has no rows: down to the panel below
	if m.pulse.focus != panelTemplates {
		t.Errorf("j from workers: %v", m.pulse.focus)
	}
	// Inside a list, down moves the row; past the last row, the focus.
	m = press(t, m, "down")
	if m.pulse.focus != panelTemplates || m.pulse.sel[panelTemplates] != 1 {
		t.Errorf("down in templates: focus %v row %d", m.pulse.focus, m.pulse.sel[panelTemplates])
	}
	m = press(t, m, "k", "k")
	if m.pulse.focus != panelWorkers {
		t.Errorf("k past the first row: %v", m.pulse.focus)
	}
	m = press(t, m, "tab")
	if m.pulse.focus != panelCapacity {
		t.Errorf("tab: %v", m.pulse.focus)
	}
	m = press(t, m, "shift+tab", "shift+tab", "shift+tab")
	if m.pulse.focus != panelChanges {
		t.Errorf("shift+tab wraps: %v", m.pulse.focus)
	}
	// The highlight is visible without colour: a heavy border.
	if out := m.render(); !strings.Contains(out, "┏━ recent changes") {
		t.Errorf("focused panel not drawn heavy:\n%s", out)
	}
}

func TestPulseDrillDown(t *testing.T) {
	t.Run("actors row filters by state", func(t *testing.T) {
		m, _ := newPulseApp(t, pulseOpts{})
		m = press(t, m, "down", "down", "enter") // running, suspended, crashed
		if !m.onActorsTable() || m.table.state != "CRASHED" {
			t.Fatalf("screen %v state %q", m.screen, m.table.state)
		}
		if len(m.table.rows) != 1 || m.table.rows[0].actor.Name != "summarizer-0" {
			t.Errorf("rows %+v", m.table.rows)
		}
		if c := m.crumbs(); strings.Join(c, " ") != "pulse actors crashed" {
			t.Errorf("crumbs %v", c)
		}
		m = press(t, m, "esc")
		if m.screen != screenPulse {
			t.Errorf("esc: %v", m.screen)
		}
		m = press(t, m, "up", "up", "enter")
		if m.table.state != "RUNNING" || len(m.table.rows) != 10 {
			t.Errorf("running: state %q rows %d", m.table.state, len(m.table.rows))
		}
		m = press(t, m, "a")
		if m.table.state != "" || len(m.table.rows) != 14 {
			t.Errorf("a after a state filter: state %q rows %d", m.table.state, len(m.table.rows))
		}
	})
	t.Run("workers and capacity open workers", func(t *testing.T) {
		for _, moves := range [][]string{{"right"}, {"right", "right"}} {
			m, _ := newPulseApp(t, pulseOpts{})
			m = press(t, m, moves...)
			m = press(t, m, "enter")
			if m.screen != screenTable || m.table.res != resWorkers {
				t.Errorf("%v enter: %v %v", moves, m.screen, m.table.res)
			}
		}
	})
	t.Run("atespace row scopes and lists actors", func(t *testing.T) {
		m, _ := newPulseApp(t, pulseOpts{})
		m = press(t, m, "tab", "tab", "tab", "enter") // support has the most actors
		if !m.onActorsTable() || m.cfg.Atespace != "support" {
			t.Fatalf("screen %v scope %q", m.screen, m.cfg.Atespace)
		}
		for _, r := range m.table.rows {
			if r.actor.Atespace != "support" {
				t.Errorf("row %v", r.actor.Ref)
			}
		}
		if len(m.table.rows) != 8 {
			t.Errorf("%d rows, want support's 8", len(m.table.rows))
		}
	})
	t.Run("template row lists its actors", func(t *testing.T) {
		m, _ := newPulseApp(t, pulseOpts{})
		m = press(t, m, "right", "j", "enter")
		if !m.onActorsTable() || m.table.template != "research/builder" {
			t.Fatalf("screen %v template %q", m.screen, m.table.template)
		}
		if len(m.table.rows) != 3 {
			t.Errorf("%d rows, want the 3 builders", len(m.table.rows))
		}
	})
	t.Run("worker row lists its actors", func(t *testing.T) {
		m, _ := newPulseApp(t, pulseOpts{})
		m = press(t, m, "right", "right", "j")
		tg, ok := m.pulse.Target()
		if !ok || tg.panel != panelBusiest {
			t.Fatalf("target %+v %v", tg, ok)
		}
		m = press(t, m, "enter")
		if !m.onActorsTable() || m.table.workerKey != tg.key {
			t.Fatalf("screen %v worker %q, want %q", m.screen, m.table.workerKey, tg.key)
		}
		for _, r := range m.table.rows {
			if r.actor.Assignment == nil || r.actor.Assignment.Worker != tg.key {
				t.Errorf("row %v not on %s", r.actor.Ref, tg.key)
			}
		}
	})
	t.Run("change row selects the actor", func(t *testing.T) {
		m, h := newPulseApp(t, pulseOpts{})
		if err := h.c.SuspendActor(context.Background(), substrate.Ref{Atespace: "research", Name: "builder-1"}, substrate.SuspendAsync); err != nil {
			t.Fatal(err)
		}
		m = pollAfter(t, m, h, 2*time.Second)
		m = press(t, m, "shift+tab", "enter")
		if !m.onActorsTable() {
			t.Fatalf("screen %v", m.screen)
		}
		if a, ok := m.table.SelectedActor(); !ok || a.Name != "builder-1" {
			t.Errorf("selected %v %v", a.Ref, ok)
		}
	})
	t.Run("change row of a gone actor is a notice", func(t *testing.T) {
		m, h := newPulseApp(t, pulseOpts{})
		if err := h.c.SuspendActor(context.Background(), substrate.Ref{Atespace: "research", Name: "builder-1"}, substrate.SuspendAsync); err != nil {
			t.Fatal(err)
		}
		m = pollAfter(t, m, h, 2*time.Second)
		v := m.view
		var kept []substrate.Actor
		for _, a := range v.Actors.Items {
			if a.Name != "builder-1" {
				kept = append(kept, a)
			}
		}
		v.Actors.Items = kept
		v.Taken = v.Taken.Add(time.Second)
		v.Actors.At = v.Taken
		m, _ = update(t, m, viewMsg{view: v})
		// The feed now shows the removal first; pick the older change.
		m = press(t, m, "shift+tab", "down", "enter")
		if m.screen != screenPulse {
			t.Fatalf("screen %v, want the Pulse", m.screen)
		}
		if !strings.Contains(m.floor.notice, "research/builder-1 is gone") {
			t.Errorf("notice %q", m.floor.notice)
		}
	})
}

func TestPulseRefusesActorKeys(t *testing.T) {
	m, h := newPulseApp(t, pulseOpts{})
	for _, k := range []string{"ctrl+s", "r", "v", "space", "e", "l", "y"} {
		m = press(t, m, k)
		if m.confirm != nil || m.viewer != nil || m.screen != screenPulse {
			t.Fatalf("%s acted: confirm %v viewer %v screen %v", k, m.confirm != nil, m.viewer != nil, m.screen)
		}
		if m.floor.notice != "pick an actor first: press a" {
			t.Errorf("%s: notice %q", k, m.floor.notice)
		}
	}
	for _, k := range []string{"ctrl+d", "n"} {
		m = press(t, m, k)
		if m.remove != nil || m.del != nil || m.form != nil || m.confirm != nil || m.screen != screenPulse || (m.floor.notice != noticeTablesFirst && m.floor.notice != noticeNewWhere) {
			t.Errorf("%s acted on the Pulse: dialog %v %v %v, screen %v, notice %q", k, m.remove != nil, m.del != nil, m.form != nil, m.screen, m.floor.notice)
		}
	}
	for _, k := range []string{"+", "-", "="} {
		m = press(t, m, k)
		if m.scale != nil || m.confirm != nil || m.screen != screenPulse || m.floor.notice != noticeScaleWhere {
			t.Errorf("%s acted on the Pulse: dialog %v, screen %v, notice %q", k, m.scale != nil, m.screen, m.floor.notice)
		}
	}
	if len(*h.calls) != 0 {
		t.Errorf("client calls: %v", *h.calls)
	}
	if len(m.floor.Marked()) != 0 {
		t.Error("space marked an actor")
	}
	for _, hn := range m.hints() {
		switch hn.Key {
		case "ctrl+s", "r", "v", "space", "e", "l", "y":
			if hn.Enabled {
				t.Errorf("<%s> enabled on the Pulse", hn.Key)
			}
		case "enter", "tab", "a", "w", "t", "s", "/", ":", "?", "q":
			if !hn.Enabled {
				t.Errorf("<%s> dimmed on the Pulse", hn.Key)
			}
		}
	}
}

func TestPulseFilter(t *testing.T) {
	m, _ := newPulseApp(t, pulseOpts{})
	m = press(t, m, "/")
	m = typeText(t, m, "build")
	m = press(t, m, "enter")
	out := m.render()
	if !strings.Contains(out, "pulse(all) </build>") {
		t.Errorf("title lacks the filter:\n%s", out)
	}
	tpl := m.pulse.keys(panelTemplates)
	if len(tpl) != 1 || tpl[0] != "research/builder" {
		t.Errorf("templates after the filter: %v", tpl)
	}
	if keys := m.pulse.keys(panelAtespaces); len(keys) != 0 {
		t.Errorf("atespaces after the filter: %v", keys)
	}
	if !strings.Contains(out, "no matching changes") {
		t.Errorf("feed not filtered:\n%s", out)
	}
	m = press(t, m, "esc")
	if m.filter != "" || len(m.pulse.keys(panelAtespaces)) != 2 {
		t.Errorf("esc: filter %q atespaces %v", m.filter, m.pulse.keys(panelAtespaces))
	}
}

func TestPulseUnavailable(t *testing.T) {
	t.Run("actors", func(t *testing.T) {
		m, _ := newPulseApp(t, pulseOpts{deny: []string{"can_list_actors"}})
		out := m.render()
		if n := strings.Count(out, "actors unavailable"); n < 4 {
			t.Errorf("%d panels say actors are unavailable, want 4:\n%s", n, out)
		}
		if !strings.Contains(out, scopeHint) {
			t.Errorf("no scope hint:\n%s", out)
		}
		if !strings.Contains(lineWith(t, out, "active"), "active") || !strings.Contains(out, "slots") {
			t.Errorf("worker panels stopped working:\n%s", out)
		}
	})
	t.Run("workers", func(t *testing.T) {
		m, _ := newPulseApp(t, pulseOpts{deny: []string{"can_list_workers"}})
		out := m.render()
		if n := strings.Count(out, "workers unavailable: permission denied"); n != 3 || !strings.Contains(out, "(can_list_workers)") {
			t.Errorf("%d panels say workers are unavailable, want 3:\n%s", n, out)
		}
		if !strings.Contains(out, "running") || !strings.Contains(out, "support") {
			t.Errorf("actor panels stopped working:\n%s", out)
		}
	})
	t.Run("metrics", func(t *testing.T) {
		m, _ := newPulseApp(t, pulseOpts{noMetrics: true})
		out := m.render()
		for _, label := range []string{"cpu", "mem"} {
			l := lineWith(t, out, "│ "+label+" ")
			if !strings.Contains(l, "—") || !strings.Contains(l, "metrics unavailable") {
				t.Errorf("%s line %q", label, l)
			}
		}
		if !strings.Contains(out, "busiest workers · actors") || !strings.Contains(out, "4/20") {
			t.Errorf("busiest workers not ranked by actors:\n%s", out)
		}
	})
	t.Run("connection down", func(t *testing.T) {
		m, _ := newPulseApp(t, pulseOpts{})
		v := m.view
		v.Down = true
		v.Taken = v.Taken.Add(time.Second)
		m, _ = update(t, m, viewMsg{view: v})
		if out := m.render(); !strings.Contains(out, "disconnected") {
			t.Errorf("no disconnected status:\n%s", out)
		}
	})
}

func TestPulseFitsAt80x24(t *testing.T) {
	for _, o := range []pulseOpts{{w: 80, h: 24}, {w: 80, h: 24, live: true}, {w: 80, h: 23}, {w: 60, h: 12}} {
		m, h := newPulseApp(t, o)
		for range 40 {
			m = pollAfter(t, m, h, 2*time.Second)
		}
		out := m.render()
		checkFits(t, "pulse", out, o.w, o.h)
		if o.h >= 23 {
			for _, want := range []string{"actors", "workers", "capacity", "recent changes"} {
				if !strings.Contains(out, want) {
					t.Errorf("%dx%d lacks %q:\n%s", o.w, o.h, want, out)
				}
			}
		}
	}
	m, _ := newPulseApp(t, pulseOpts{w: 59, h: 12})
	if out := m.render(); !strings.Contains(out, "terminal too small") {
		t.Errorf("59x12: %q", out)
	}
}

// oddView is a view whose names are wide, combining or long.
func oddView() substrate.View {
	at := testNow
	w := func(name string) substrate.Worker {
		return substrate.Worker{Name: name, Namespace: "ns", Pod: name + "-ポッド", Pool: "プール", State: substrate.WorkerActive,
			Capacity: substrate.Resources{CPUMilli: 1000, MemBytes: 1 << 30, Actors: 9999}, Allocated: substrate.Resources{Actors: 1234}}
	}
	workers := []substrate.Worker{w("ワーカー-ゼロ-とても長い名前のワーカー"), w("wo\u0301rker-1"), w("w")}
	var actors []substrate.Actor
	for i, n := range []string{"アクター-一", "e\u0301clair-actor-with-a-very-long-name-indeed-0", "x", "名前名前名前名前名前名前名前名前名前名前"} {
		a := substrate.Actor{Ref: substrate.Ref{Atespace: []string{"研究所", "support", "研究所", "a-very-long-atespace-name-for-testing"}[i], Name: n},
			State:    []substrate.ActorState{substrate.StateRunning, substrate.StateReverting, substrate.StateCrashed, substrate.StateDeleting}[i],
			Template: substrate.Ref{Name: []string{"テンプレート", "te\u0301mplate", "テンプレート", "t"}[i]}}
		if i%2 == 0 {
			a.Assignment = &substrate.Assignment{Worker: workers[i%3].Name, Pool: "プール", Pod: workers[i%3].Pod}
		}
		actors = append(actors, a)
	}
	usage := map[string]substrate.Usage{}
	for _, wk := range workers {
		usage[wk.Namespace+"/"+wk.Pod] = substrate.Usage{CPUMilli: 333, MemBytes: 1 << 28}
	}
	return substrate.View{
		Atespaces: substrate.Part[substrate.Atespace]{Items: []substrate.Atespace{{Name: "研究所"}, {Name: "support"}}, At: at},
		Actors:    substrate.Part[substrate.Actor]{Items: actors, At: at},
		Workers:   substrate.Part[substrate.Worker]{Items: workers, At: at},
		Usage:     substrate.Part[map[string]substrate.Usage]{Items: []map[string]substrate.Usage{usage}, At: at},
		Taken:     at,
	}
}

func TestPulsePanelsFitTheirWidth(t *testing.T) {
	hist := substrate.NewHistory(historySamples, historyEvents)
	v0 := oddView()
	hist.Observe(v0)
	v1 := oddView()
	v1.Taken = v1.Taken.Add(2 * time.Second)
	v1.Actors.At, v1.Workers.At, v1.Usage.At = v1.Taken, v1.Taken, v1.Taken
	v1.Actors.Items[0].State = substrate.StateCrashed
	v1.Actors.Items[0].CrashMessage = "致命的なエラー: メモリ不足 \x1b[31mred\x1b[m and a long tail of text"
	v1.Actors.Items[2].State = substrate.StateResuming
	hist.Observe(v1)
	for _, color := range []bool{false, true} {
		p := newPulseModel(NewTheme(!color), hist, true, false)
		p.SetView(v1, "")
		for _, w := range []int{80, 100, 140, 200} {
			for _, h := range []int{13, 20, 31, 41} {
				p.Fit(w-2, h)
				out := p.Render(w-2, h, v1.Taken.Add(5*time.Second))
				checkFits(t, "pulse body", out, w-2, h)
				if !color && strings.Contains(out, "\x1b[31m") {
					t.Error("server text drawn with its escapes")
				}
				for _, b := range p.layout(w-2, h) {
					for i, l := range p.renderBox(b, v1.Taken) {
						if lw := lipgloss.Width(l); lw != b.w {
							t.Errorf("%dx%d %v line %d is %d wide, box %d", w, h, b.panel, i, lw, b.w)
						}
					}
				}
			}
		}
	}
	// Through the whole frame too.
	for _, w := range []int{80, 100, 140, 200} {
		m := newTestApp(t, nil)
		m, _ = update(t, m, size(w, 40))
		m, _ = update(t, m, viewMsg{view: v0})
		m, _ = update(t, m, viewMsg{view: v1})
		checkFits(t, "frame", m.render(), w, 40)
	}
}

func TestPulseAgesAdvanceBetweenPolls(t *testing.T) {
	m, h := newPulseApp(t, pulseOpts{})
	if err := h.c.SuspendActor(context.Background(), substrate.Ref{Atespace: "research", Name: "builder-1"}, substrate.SuspendAsync); err != nil {
		t.Fatal(err)
	}
	m = pollAfter(t, m, h, 2*time.Second)
	if l := lineWith(t, m.render(), "research/builder-1"); !strings.Contains(l, "0s ") || !strings.Contains(l, "RUNNING → ○ SUSPENDED") {
		t.Errorf("new change: %q", l)
	}
	h.clock.Advance(12 * time.Second) // no poll: the clock tick redraws
	m, _ = update(t, m, clockMsg{})
	if l := lineWith(t, m.render(), "research/builder-1"); !strings.Contains(l, "12s ") {
		t.Errorf("after 12s: %q", l)
	}
	h.clock.Advance(3 * time.Minute)
	if l := lineWith(t, m.render(), "research/builder-1"); !strings.Contains(l, "3m ") {
		t.Errorf("after 3m: %q", l)
	}
}

func TestPulseHistoryResetsOnScopeChange(t *testing.T) {
	m, h := newPulseApp(t, pulseOpts{live: true})
	for range 15 {
		m = pollAfter(t, m, h, 2*time.Second)
	}
	if len(m.hist.Events()) == 0 {
		t.Fatal("no changes to reset")
	}
	m = press(t, m, "1") // research
	if len(m.hist.Events()) != 0 || len(m.hist.Series(substrate.MetricRunning)) > 1 {
		t.Errorf("history kept across the scope change: %d events", len(m.hist.Events()))
	}
	if out := m.render(); !strings.Contains(out, "pulse(research)") || !strings.Contains(out, "no changes since the scope changed") {
		t.Errorf("after the scope change:\n%s", out)
	}
}

func TestPulseDemoComesAlive(t *testing.T) {
	m, h := newPulseApp(t, pulseOpts{live: true})
	first := lineWith(t, m.render(), "● running")
	for range 30 { // one minute at the default refresh
		m = pollAfter(t, m, h, 2*time.Second)
	}
	out := m.render()
	if strings.Contains(out, "no changes since") {
		t.Errorf("feed still empty after a minute:\n%s", out)
	}
	if n := len(m.hist.Events()); n < 10 {
		t.Errorf("%d changes in a minute, want at least 10", n)
	}
	running := lineWith(t, out, "● running")
	if running == first {
		t.Errorf("running sparkline did not move: %q", running)
	}
	spark := 0
	for _, r := range running {
		if strings.ContainsRune("▁▂▃▄▅▆▇█", r) {
			spark++
		}
	}
	if spark < 20 {
		t.Errorf("running line has %d samples: %q", spark, running)
	}
	cpu := lineWith(t, out, "│ cpu ")
	if strings.Count(cpu, "▁")+strings.Count(cpu, "▂")+strings.Count(cpu, "▃")+strings.Count(cpu, "▄")+strings.Count(cpu, "▅")+strings.Count(cpu, "▆")+strings.Count(cpu, "▇")+strings.Count(cpu, "█") < 5 {
		t.Errorf("cpu sparkline did not fill: %q", cpu)
	}
	// Deterministic: the same clock gives the same frame.
	m2, h2 := newPulseApp(t, pulseOpts{live: true})
	for range 30 {
		m2 = pollAfter(t, m2, h2, 2*time.Second)
	}
	if m2.render() != out {
		t.Error("two runs on the same clock differ")
	}
}

func TestPulseCompactHeader(t *testing.T) {
	m, _ := newPulseApp(t, pulseOpts{w: 79, h: 30})
	out := m.render()
	first := strings.Split(out, "\n")[0]
	if !strings.Contains(first, "3 workers") {
		t.Errorf("compact header %q", first)
	}
	hints := lineWith(t, out, "<enter> Open")
	if !strings.Contains(hints, "<tab> Panel") || !strings.Contains(hints, "<?> Help") {
		t.Errorf("hint line %q", hints)
	}
}
