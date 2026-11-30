package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func TestParseCommand(t *testing.T) {
	ok := []struct {
		in, cmd, arg string
		hasArg       bool
	}{
		{"actors", "actors", "", false},
		{"actor", "actors", "", false},
		{"a", "actors", "", false},
		{"ac", "actors", "", false},
		{"ACTORS", "actors", "", false},
		{"act", "actors", "", false}, // a unique prefix
		{"  workers ", "workers", "", false},
		{"worker", "workers", "", false},
		{"w", "workers", "", false},
		{"wk", "workers", "", false},
		{"ws", "workers", "", false},
		{"wo", "workers", "", false},
		{"templates", "templates", "", false},
		{"template", "templates", "", false},
		{"t", "templates", "", false},
		{"tpl", "templates", "", false},
		{"atespaces", "atespaces", "", false},
		{"atespace", "atespaces", "", false},
		{"as", "atespaces", "", false},
		{"s", "atespaces", "", false},
		{"ns", "atespaces", "", false},
		{"at", "atespaces", "", false},
		{"pulse", "pulse", "", false},
		{"pulses", "pulse", "", false},
		{"pu", "pulse", "", false},
		{"home", "pulse", "", false},
		{"floor", "floor", "", false},
		{"fl", "floor", "", false},
		{"q", "q", "", false},
		{"quit", "q", "", false},
		{"q!", "q", "", false},
		{"atespace support", "atespace", "support", true},
		{"atespace  research ", "atespace", "research", true},
		{"actors support", "actors", "support", true},
		{"a research", "actors", "research", true},
		{"actors all", "actors", "", true},
		{"actors -", "actors", "", true},
		{"templates support", "templates", "support", true},
		{"tpl all", "templates", "", true},
	}
	for _, c := range ok {
		got, err := parseCommand(c.in)
		if err != nil || got.cmd != c.cmd || got.arg != c.arg || got.hasArg != c.hasArg {
			t.Errorf("parseCommand(%q) = (%+v, %v), want (%q, %q, %v)", c.in, got, err, c.cmd, c.arg, c.hasArg)
		}
	}
	bad := map[string]string{
		"bogus":             "unknown command: bogus",
		"":                  "unknown command: ",
		"wokrers":           "unknown command: wokrers (did you mean workers?)",
		"actros":            "unknown command: actros (did you mean actors?)",
		"workers support":   "workers takes no atespace",
		"atespaces support": "atespaces takes no atespace",
		"pulse support":     "pulse takes no atespace",
		"actors a b":        "actors takes one atespace",
		"atespace a b":      "atespace takes one atespace",
	}
	for in, want := range bad {
		if got, err := parseCommand(in); err == nil || err.Error() != want {
			t.Errorf("parseCommand(%q) = (%+v, %v), want error %q", in, got, err, want)
		}
	}
}

func TestCompletion(t *testing.T) {
	names := []string{"research", "support"}
	cases := map[string]string{
		"":               "",
		"wo":             "workers",
		"WO":             "workers",
		"fl":             "floor",
		"a":              "actors",
		"at":             "atespaces",
		"atespace":       "atespaces",
		"p":              "pulse",
		"h":              "home",
		"t":              "templates",
		"q":              "", // a command already
		"workers":        "", // complete already
		"zz":             "",
		"actors ":        "",
		"actors s":       "actors support",
		"actors r":       "actors research",
		"actors al":      "actors all",
		"a su":           "a support",
		"templates re":   "templates research",
		"atespace su":    "atespace support",
		"atespaces su":   "", // takes no atespace
		"workers su":     "",
		"actors x":       "",
		"actors support": "",
	}
	for in, want := range cases {
		if got := completion(in, names); got != want {
			t.Errorf("completion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCommandInlineSuggestion(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "wo")
	if out := m.render(); !strings.Contains(out, ":wo▏rkers") {
		t.Errorf("no inline suggestion:\n%s", out)
	}
	m = press(t, m, "backspace", "backspace")
	m = typeText(t, m, "actors su")
	if out := m.render(); !strings.Contains(out, ":actors su▏pport") {
		t.Errorf("no atespace suggestion:\n%s", out)
	}
	// The suggestion is dimmed: typed text and suggestion differ in colour too.
	c, _ := newActionApp(t, false)
	c.theme = NewTheme(false)
	c = press(t, c, ":")
	c = typeText(t, c, "wo")
	if got := c.input.Render(c.theme, 80, c.commandSuggestion()); !strings.Contains(got, c.theme.dim.Render("rkers")) {
		t.Errorf("suggestion not dimmed: %q", got)
	}
}

func TestCommandAcceptSuggestion(t *testing.T) {
	for _, k := range []string{"tab", "right"} {
		m, _ := newActionApp(t, false)
		m = press(t, m, ":")
		m = typeText(t, m, "te")
		m = press(t, m, k)
		if m.input == nil || m.input.text != "templates" {
			t.Fatalf("%s: input %+v", k, m.input)
		}
		m = typeText(t, m, " re")
		m = press(t, m, k)
		if m.input.text != "templates research" {
			t.Errorf("%s: argument %q", k, m.input.text)
		}
		m = press(t, m, "enter")
		if m.screen != screenTable || m.table.res != resTemplates || m.cfg.Atespace != "research" {
			t.Errorf("%s: screen %v res %v scope %q", k, m.screen, m.table.res, m.cfg.Atespace)
		}
	}
}

func TestEnterRunsWhatIsTyped(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "wo") // the suggestion "workers" is not typed, but "wo" is a unique prefix
	m = press(t, m, "enter")
	if m.screen != screenTable || m.table.res != resWorkers {
		t.Errorf("wo: %v %v", m.screen, m.table.res)
	}
	for in, res := range map[string]resource{"a": resActors, "t": resTemplates, "s": resAtespaces, "W": resWorkers, "atespace": resAtespaces} {
		m = press(t, m, ":")
		m = typeText(t, m, in)
		m = press(t, m, "enter")
		if m.screen != screenTable || m.table.res != res {
			t.Errorf("%q: %v %v", in, m.screen, m.table.res)
		}
	}
}

func TestCommandScopeArgument(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "actors support")
	m = press(t, m, "enter")
	if !m.onActorsTable() || m.cfg.Atespace != "support" {
		t.Fatalf("screen %v scope %q", m.screen, m.cfg.Atespace)
	}
	for _, r := range m.table.rows {
		if r.actor.Atespace != "support" {
			t.Errorf("row %v", r.actor.Ref)
		}
	}
	for _, all := range []string{"actors all", "actors -"} {
		m = press(t, m, ":")
		m = typeText(t, m, "atespace research")
		m = press(t, m, "enter")
		if m.cfg.Atespace != "research" {
			t.Fatalf("atespace research: %q", m.cfg.Atespace)
		}
		m = press(t, m, ":")
		m = typeText(t, m, all)
		m = press(t, m, "enter")
		if !m.onActorsTable() || m.cfg.Atespace != "" {
			t.Errorf("%s: screen %v scope %q", all, m.screen, m.cfg.Atespace)
		}
		if len(m.table.rows) != 14 {
			t.Errorf("%s: %d rows", all, len(m.table.rows))
		}
	}
	m = press(t, m, ":")
	m = typeText(t, m, "workers support")
	m = press(t, m, "enter")
	if m.floor.notice != "workers takes no atespace" || m.cfg.Atespace != "" || m.table.res != resActors {
		t.Errorf("workers support: notice %q scope %q res %v", m.floor.notice, m.cfg.Atespace, m.table.res)
	}
}

func TestCommandHistory(t *testing.T) {
	m, _ := newActionApp(t, false) // the harness ran :floor
	for _, c := range []string{"workers", "templates", "atespaces"} {
		m = press(t, m, ":")
		m = typeText(t, m, c)
		m = press(t, m, "enter")
	}
	m = press(t, m, ":")
	m = typeText(t, m, "ac")
	m = press(t, m, "up")
	if m.input.text != "atespaces" {
		t.Errorf("up: %q", m.input.text)
	}
	m = press(t, m, "up", "up", "up", "up") // stops at the oldest
	if m.input.text != "floor" {
		t.Errorf("up x5: %q", m.input.text)
	}
	m = press(t, m, "down")
	if m.input.text != "workers" {
		t.Errorf("down: %q", m.input.text)
	}
	m = press(t, m, "down", "down", "down", "down")
	if m.input.text != "ac" {
		t.Errorf("down past the newest: %q, want the draft", m.input.text)
	}
	// The same command twice in a row is kept once.
	m = press(t, m, "esc", ":")
	m = typeText(t, m, "atespaces")
	m = press(t, m, "enter", ":", "up", "up")
	if m.input.text != "templates" {
		t.Errorf("duplicate kept: %q", m.input.text)
	}
}

func TestCommandLineEditing(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "actors supp")
	m = press(t, m, "ctrl+w")
	if m.input.text != "actors " {
		t.Errorf("ctrl+w: %q", m.input.text)
	}
	m = press(t, m, "ctrl+w")
	if m.input.text != "" {
		t.Errorf("ctrl+w twice: %q", m.input.text)
	}
	m = typeText(t, m, "templates re")
	m = press(t, m, "ctrl+u")
	if m.input == nil || m.input.text != "" {
		t.Errorf("ctrl+u: %+v", m.input)
	}
	m = press(t, m, "backspace") // on an empty prompt: closes it
	if m.input != nil {
		t.Errorf("backspace on empty: %+v", m.input)
	}
	// The filter keeps its behaviour: backspace on empty leaves it open.
	m = press(t, m, "/", "backspace")
	if m.input == nil {
		t.Error("backspace closed the empty filter")
	}
}

func TestPromptLettersAreText(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, ":")
	m = typeText(t, m, "awtsplyervq0123456789?")
	m = press(t, m, "space", "ctrl+s")
	if m.input == nil || m.input.text != "awtsplyervq0123456789? " {
		t.Fatalf("input %+v", m.input)
	}
	if m.screen != screenFloor || m.confirm != nil || m.viewer != nil || m.help || m.cfg.Atespace != "" {
		t.Errorf("keys leaked: screen %v confirm %v viewer %v help %v scope %q", m.screen, m.confirm != nil, m.viewer != nil, m.help, m.cfg.Atespace)
	}
	if len(m.floor.Marked()) != 0 || stateOf(t, h.c, "frontend-0") != substrate.StateRunning {
		t.Error("an actor key acted")
	}
}

func TestUnknownCommandNotice(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "bogus")
	m = press(t, m, "enter")
	if m.input != nil {
		t.Error("command bar still open after enter")
	}
	if out := m.render(); !strings.Contains(out, "unknown command: bogus") {
		t.Errorf("no notice:\n%s", out)
	}
	m = press(t, m, ":")
	m = typeText(t, m, "wrokers")
	m = press(t, m, "enter")
	if m.floor.notice != "unknown command: wrokers (did you mean workers?)" {
		t.Errorf("notice %q", m.floor.notice)
	}
	if m.screen != screenFloor {
		t.Errorf("screen = %v, want floor", m.screen)
	}

	m = press(t, m, ":")
	m.input.text = "bo\x1b[2Jgus" // pasted text can carry escapes
	m = press(t, m, "enter")
	if out := m.render(); strings.Contains(out, "\x1b[2J") {
		t.Errorf("notice echoes control text: %q", out)
	}
}

func TestCommandTabCompletesAndShows(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "wo")
	m = press(t, m, "tab")
	if m.input == nil || m.input.text != "workers" {
		t.Fatalf("input = %+v, want workers", m.input)
	}
	if out := m.render(); !strings.Contains(out, ":workers") {
		t.Errorf("command bar not shown:\n%s", out)
	}
	m = press(t, m, "enter")
	if m.screen != screenTable || m.table.res != resWorkers {
		t.Errorf("screen %v res %v, want workers table", m.screen, m.table.res)
	}
}

func TestCommandQuits(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":", "q")
	_, cmd := update(t, m, key("enter"))
	if cmd == nil {
		t.Fatal(":q returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error(":q does not quit")
	}
}

func TestInputCapturesKeys(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "/")
	m = typeText(t, m, "qsrv0?dl")
	if m.input == nil {
		t.Fatal("filter input closed")
	}
	if m.filter != "qsrv0?dl" {
		t.Errorf("filter = %q", m.filter)
	}
	if m.confirm != nil || m.help || m.screen != screenFloor {
		t.Errorf("keys leaked: confirm=%v help=%v screen=%v", m.confirm != nil, m.help, m.screen)
	}
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateRunning {
		t.Errorf("state = %v", got)
	}
	m = press(t, m, "backspace", "backspace")
	if m.filter != "qsrv0?" {
		t.Errorf("after backspace filter = %q", m.filter)
	}
	m = press(t, m, "esc")
	if m.input != nil || m.filter != "" {
		t.Errorf("esc: input %+v filter %q, want closed and cleared", m.input, m.filter)
	}

	m = press(t, m, ":")
	m = typeText(t, m, "q")
	if m.input == nil || m.input.text != "q" {
		t.Fatalf("command input = %+v", m.input)
	}
	m = press(t, m, "esc")
	if m.input != nil || m.screen != screenFloor {
		t.Error("esc did not cancel the command bar")
	}

	m = press(t, m, "/")
	_, cmd := update(t, m, key("ctrl+c"))
	if cmd == nil {
		t.Fatal("ctrl+c in input returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("ctrl+c in input does not quit")
	}
}

func TestFloorFilterInHeader(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, "/")
	m = typeText(t, m, "front")
	m = press(t, m, "enter")
	if m.input != nil {
		t.Error("input still open after enter")
	}
	if h := m.header(120); !strings.Contains(h, "/front") {
		t.Errorf("header %q lacks /front", h)
	}
	if len(m.floor.order) != 3 {
		t.Errorf("floor shows %d actors, want 3 frontends", len(m.floor.order))
	}
	for _, r := range m.floor.order {
		if !strings.Contains(r.Name, "front") {
			t.Errorf("%v passed the filter", r)
		}
	}
	m = press(t, m, "/", "esc")
	if m.filter != "" || strings.Contains(m.header(120), "/front") {
		t.Errorf("filter not cleared: %q", m.filter)
	}
	if len(m.floor.order) != 14 {
		t.Errorf("floor shows %d actors after clearing, want 14", len(m.floor.order))
	}
}

func TestHelpCapturesNewKeys(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, "?", ":", "/", "0", "enter", "y", "l")
	if !m.help {
		t.Fatal("help closed")
	}
	if m.input != nil || m.screen != screenFloor {
		t.Errorf("keys leaked under help: input=%+v screen=%v", m.input, m.screen)
	}
	out := m.render()
	for _, want := range []string{"YAML", "templates", "filter"} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q:\n%s", want, out)
		}
	}
}
