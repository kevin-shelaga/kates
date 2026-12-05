package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
	"github.com/kevin-shelaga/kates/internal/version"
)

func newTestApp(t *testing.T, mod func(*Config)) appModel {
	t.Helper()
	c := demo.New(demo.Options{Seed: 1, Now: fixedClock})
	cfg := Config{Client: c, Metrics: c, Logs: c, Context: "demo", Refresh: 2 * time.Second, NoColor: true}
	if mod != nil {
		mod(&cfg)
	}
	m := newAppModel(context.Background(), cfg)
	m.now = fixedClock // the clock demoView polls with
	return m
}

func update(t *testing.T, m appModel, msg tea.Msg) (appModel, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	am, ok := next.(appModel)
	if !ok {
		t.Fatalf("Update returned %T", next)
	}
	return am, cmd
}

func TestTooSmall(t *testing.T) {
	m := newTestApp(t, nil)
	m, _ = update(t, m, viewMsg{view: demoView(t)})
	m, _ = update(t, m, size(50, 10))
	const msg = "terminal too small (need 60x12)"
	if !strings.Contains(m.render(), msg) {
		t.Errorf("50x10 render:\n%s", m.render())
	}
	m, _ = update(t, m, size(80, 24))
	if strings.Contains(m.render(), msg) {
		t.Errorf("80x24 render:\n%s", m.render())
	}
}

func TestHeaderStates(t *testing.T) {
	base := demoView(t)
	cases := []struct {
		name string
		mod  func(*substrate.View)
		ro   bool
		want string
	}{
		{"normal", nil, false, "⟳ 2s"},
		{"down", func(v *substrate.View) { v.Down = true }, false, "disconnected"},
		{"stale", func(v *substrate.View) {
			v.Workers.Err = &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "unavailable"}
			v.Taken = v.Taken.Add(30 * time.Second)
		}, false, "stale"},
		{"unauth", func(v *substrate.View) {
			v.Actors.Err = &substrate.Error{Kind: substrate.ErrUnauthenticated, Msg: "bad token"}
		}, false, "token expired or rejected"},
		{"readonly", nil, true, "readonly"},
		// A cluster without the metrics API, or an identity that may not
		// read pod metrics, is not a stale view: usage just shows —.
		{"metrics not installed", func(v *substrate.View) {
			v.Usage = substrate.Part[map[string]substrate.Usage]{Err: &substrate.Error{Kind: substrate.ErrNotFound, Msg: "the metrics API is not installed"}}
		}, false, "⟳ 2s"},
		{"metrics forbidden", func(v *substrate.View) {
			v.Usage = substrate.Part[map[string]substrate.Usage]{Err: &substrate.Error{Kind: substrate.ErrPermission, Msg: "pod metrics in ate-system are forbidden"}}
		}, false, "⟳ 2s"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newTestApp(t, func(cfg *Config) { cfg.ReadOnly = c.ro })
			v := base
			if c.mod != nil {
				c.mod(&v)
			}
			m, _ = update(t, m, viewMsg{view: v})
			h := m.header(120)
			if !strings.Contains(h, c.want) {
				t.Errorf("header %q lacks %q", h, c.want)
			}
			if !strings.Contains(h, "kates ▸ demo ▸ all ▸ as demo") {
				t.Errorf("header %q lacks breadcrumb", h)
			}
			if !strings.HasPrefix(c.want, "⟳") && c.name != "readonly" && strings.Contains(h, "⟳") {
				t.Errorf("header %q still shows refresh", h)
			}
			narrow := m.header(minWidth)
			if w := lipgloss.Width(narrow); w > minWidth {
				t.Errorf("header at %d is %d wide: %q", minWidth, w, narrow)
			}
			if !strings.Contains(narrow, c.want) {
				t.Errorf("narrow header %q lacks %q", narrow, c.want)
			}
		})
	}
}

func TestHelpToggle(t *testing.T) {
	m := newTestApp(t, nil)
	m, _ = update(t, m, viewMsg{view: demoView(t)})
	m, _ = update(t, m, size(120, 40))
	m, _ = update(t, m, key("?"))
	out := m.render()
	// The header always shows the Substrate version now, so the help's own
	// lines (its title and version line) say whether it is shown.
	if !strings.Contains(out, "suspend") || !strings.Contains(out, "<Help>") || !strings.Contains(out, version.String()) {
		t.Errorf("help not shown:\n%s", out)
	}
	m, _ = update(t, m, key("?"))
	if out := m.render(); strings.Contains(out, "<Help>") || strings.Contains(out, version.String()) {
		t.Errorf("help still shown:\n%s", out)
	}
}

func TestQuit(t *testing.T) {
	for _, k := range []string{"q", "ctrl+c"} {
		m := newTestApp(t, nil)
		_, cmd := update(t, m, key(k))
		if cmd == nil {
			t.Fatalf("%s: no command", k)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Errorf("%s: command does not quit", k)
		}
	}
}

func TestViewMsgSchedulesPoll(t *testing.T) {
	m := newTestApp(t, nil)
	init := m.Init()
	if init == nil {
		t.Fatal("Init returned no command")
	}
	batch, ok := init().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatalf("Init command returned %T, want a batch starting with the poll", init())
	}
	msg := batch[0]()
	vm, ok := msg.(viewMsg)
	if !ok {
		t.Fatalf("Init's first command returned %T, want viewMsg", msg)
	}
	_, cmd := update(t, m, vm)
	if cmd == nil {
		t.Fatal("viewMsg did not schedule the next poll")
	}
}

func TestBackgroundColorPicksTheme(t *testing.T) {
	m := newTestApp(t, func(c *Config) { c.NoColor = false })
	want := newTheme(false, false).text.GetForeground()
	m, _ = update(t, m, tea.BackgroundColorMsg{Color: lipgloss.Color("#f6f8fa")})
	for name, th := range map[string]Theme{"app": m.theme, "floor": m.floor.theme, "pulse": m.pulse.theme} {
		if got := th.text.GetForeground(); got != want {
			t.Errorf("%s: light background text = %v, want %v", name, got, want)
		}
	}
	m, _ = update(t, m, tea.BackgroundColorMsg{Color: lipgloss.Color("#000000")})
	if got, want := m.theme.text.GetForeground(), NewTheme(false).text.GetForeground(); got != want {
		t.Errorf("dark background text = %v, want %v", got, want)
	}
}

func TestTooSmallIgnoresKeys(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "archive-0")
	m, _ = update(t, m, size(50, 10))
	m = press(t, m, "r")
	if got := stateOf(t, h.c, "archive-0"); got != substrate.StateSuspended {
		t.Errorf("r at 50x10: archive-0 %v, want SUSPENDED", got)
	}
	m, _ = update(t, m, size(120, 40))
	m = selectName(t, m, "frontend-0")
	m, _ = update(t, m, size(50, 10))
	m = press(t, m, "ctrl+s", "y", "space", "?", ":", "right")
	if m.confirm != nil || m.help || m.input != nil {
		t.Errorf("keys at 50x10 opened something: confirm=%v help=%v input=%v", m.confirm != nil, m.help, m.input != nil)
	}
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateRunning {
		t.Errorf("s y at 50x10: frontend-0 %v, want RUNNING", got)
	}
	if a, _ := m.floor.Selected(); a.Name != "frontend-0" || len(m.floor.Marked()) != 0 {
		t.Errorf("selection %q marks %d after keys at 50x10", a.Name, len(m.floor.Marked()))
	}
	if !strings.Contains(m.render(), "terminal too small") {
		t.Fatal("not too small")
	}

	// Restored, the keys work again.
	m, _ = update(t, m, size(120, 40))
	m = press(t, m, "ctrl+s")
	if m.confirm == nil {
		t.Fatal("s at 120x40 opened no dialog")
	}
	// A dialog open when the terminal shrinks stays open but cannot be confirmed.
	m, _ = update(t, m, size(50, 10))
	m = press(t, m, "y")
	if m.confirm == nil {
		t.Fatal("dialog closed by y at 50x10")
	}
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateRunning {
		t.Errorf("y at 50x10 confirmed: frontend-0 %v", got)
	}
	m, _ = update(t, m, size(120, 40))
	m = press(t, m, "y")
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateSuspending {
		t.Errorf("y at 120x40: frontend-0 %v, want SUSPENDING", got)
	}
}

func TestTooSmallEscAndQuit(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s")
	m, _ = update(t, m, size(50, 10))
	if _, cmd := update(t, m, key("q")); cmd != nil {
		if _, ok := cmd().(tea.QuitMsg); ok {
			t.Error("q quit with a dialog open")
		}
	}
	m = press(t, m, "esc")
	if m.confirm != nil {
		t.Error("esc at 50x10 did not cancel the dialog")
	}
	for _, k := range []string{"q", "ctrl+c"} {
		_, cmd := update(t, m, key(k))
		if cmd == nil {
			t.Fatalf("%s at 50x10: no command", k)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Errorf("%s at 50x10 does not quit", k)
		}
	}
	m = press(t, m, ":")
	if m.input != nil {
		t.Fatal(": opened the command bar at 50x10")
	}
}

func TestIsPanic(t *testing.T) {
	if !IsPanic(fmt.Errorf("%w: %w", tea.ErrProgramKilled, tea.ErrProgramPanic)) || !IsPanic(tea.ErrProgramPanic) {
		t.Error("a panic error is not recognised")
	}
	if IsPanic(nil) || IsPanic(tea.ErrProgramKilled) || IsPanic(errors.New("other")) {
		t.Error("a non-panic error is taken for a panic")
	}
}
