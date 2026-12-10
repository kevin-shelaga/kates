package ui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

const logoLast = `|_\_\__,_|\__\___/__/`

// headerLines returns the first headerHeight lines of m's full view.
func headerLines(t *testing.T, m appModel) []string {
	t.Helper()
	lines := strings.Split(m.render(), "\n")
	n := headerHeight(m.width, m.height)
	if len(lines) < n {
		t.Fatalf("view has %d lines, want at least %d", len(lines), n)
	}
	return lines[:n]
}

func TestHeaderShowsFacts(t *testing.T) {
	m, _ := newActionApp(t, false)
	m, _ = update(t, m, size(140, 40))
	h := strings.Join(headerLines(t, m), "\n")
	for _, want := range []string{"Context:", "demo [RW]", "Identity:", "Atespace:", "all", "Kates:", "Substrate:", "v1.0.1", "Actors:", "Status:", "⟳ 2s", "run · ", "crash"} {
		if !strings.Contains(h, want) {
			t.Errorf("header lacks %q:\n%s", want, h)
		}
	}
	m = markNames(t, m, "frontend-0", "builder-0")
	if h := strings.Join(headerLines(t, m), "\n"); !strings.Contains(h, "· 2 marked") {
		t.Errorf("header lacks the mark count:\n%s", h)
	}
}

func TestHeaderReadOnlyFlag(t *testing.T) {
	m, _ := newActionApp(t, true)
	m, _ = update(t, m, size(140, 40))
	h := strings.Join(headerLines(t, m), "\n")
	if !strings.Contains(h, "demo [RO]") || strings.Contains(h, "[RW]") {
		t.Errorf("read-only header:\n%s", h)
	}
}

func TestHeaderAtespaceDigits(t *testing.T) {
	m, _ := newActionApp(t, false)
	m, _ = update(t, m, size(140, 40))
	h := strings.Join(headerLines(t, m), "\n")
	for _, want := range []string{"<0> all", "<1> research", "<2> support"} {
		if !strings.Contains(h, want) {
			t.Errorf("header lacks %q:\n%s", want, h)
		}
	}
	// Atespaces that cannot be listed leave the block out.
	v := m.view
	v.Atespaces = substrate.Part[substrate.Atespace]{Err: &substrate.Error{Kind: substrate.ErrPermission, Msg: "forbidden"}}
	m, _ = update(t, m, viewMsg{view: v})
	if h := strings.Join(headerLines(t, m), "\n"); strings.Contains(h, "<0> all") || strings.Contains(h, "<1>") {
		t.Errorf("atespace block shown when atespaces cannot be listed:\n%s", h)
	}
}

func TestHeaderLogoHiddenWhenNarrow(t *testing.T) {
	m, _ := newActionApp(t, false)
	// The workers table: the Floor's actor keys take a fourth hint column
	// at 140, which leaves no room for the logo.
	m = press(t, m, "w")
	m, _ = update(t, m, size(140, 40))
	if h := strings.Join(headerLines(t, m), "\n"); !strings.Contains(h, logoLast) {
		t.Errorf("width 140: no logo:\n%s", h)
	}
	m, _ = update(t, m, size(99, 40))
	if h := strings.Join(headerLines(t, m), "\n"); strings.Contains(h, logoLast) {
		t.Errorf("width 99: logo shown:\n%s", h)
	}
}

func TestHeaderCollapses(t *testing.T) {
	cases := []struct{ w, h, want int }{
		{79, 40, 1}, {140, 23, 1}, {140, 40, 7}, {59, 11, 0}, {80, 24, 7}, {60, 12, 1}, {59, 40, 0}, {140, 11, 0},
	}
	for _, c := range cases {
		if got := headerHeight(c.w, c.h); got != c.want {
			t.Errorf("headerHeight(%d, %d) = %d, want %d", c.w, c.h, got, c.want)
		}
	}
	if got := renderHeader(NewTheme(true), frameInfo{Context: "demo"}, nil, 79); got != "" {
		t.Errorf("renderHeader at 79 = %q, want collapsed", got)
	}
	// A collapsed frame keeps the single-line header and a hint line.
	m, _ := newActionApp(t, false)
	m, _ = update(t, m, size(79, 30))
	lines := strings.Split(m.render(), "\n")
	if !strings.Contains(lines[0], "kates ▸ demo ▸ all ▸ as demo") {
		t.Errorf("collapsed header %q", lines[0])
	}
	if !strings.Contains(m.render(), "<?> Help") {
		t.Errorf("collapsed frame lost the help hint:\n%s", m.render())
	}
}

// manyAtespaces is info with nine atespaces and a long context.
func manyAtespaces() frameInfo {
	return frameInfo{
		Context:   "arn:aws:eks:ca-central-1:123456789012:cluster/production",
		Identity:  "system:serviceaccount:ate-system:operator",
		Version:   "v0.1.0",
		Substrate: "v1.0.0",
		Counts:    "10 run · 3 susp · 1 crash",
		Status:    "⟳ 2s",
		Atespaces: []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india"},
	}
}

func TestHeaderHintsDroppedButHelpKept(t *testing.T) {
	m := newLogsApp(t, &fakeLogs{})
	m = press(t, selectName(t, m, "frontend-0"), "enter")
	hs := m.hints()
	info := manyAtespaces()
	th := NewTheme(true)
	wide := renderHeader(th, info, hs, 200)
	for _, h := range hs {
		if s := "<" + h.Key + "> " + h.Label; !strings.Contains(wide, s) {
			t.Errorf("width 200 lacks %q:\n%s", s, wide)
		}
	}
	narrow := renderHeader(th, info, hs, 100)
	missing := 0
	for _, h := range hs {
		if !strings.Contains(narrow, "<"+h.Key+"> "+h.Label) {
			missing++
		}
	}
	if missing == 0 {
		t.Errorf("width 100 shows every hint:\n%s", narrow)
	}
	if !strings.Contains(narrow, "<?> Help") {
		t.Errorf("width 100 lost <?> Help:\n%s", narrow)
	}
	if !strings.Contains(narrow, "<ctrl+s> Suspend") {
		t.Errorf("width 100 dropped hints from the left:\n%s", narrow)
	}
}

func TestHeaderLinesFitWidth(t *testing.T) {
	m, _ := newActionApp(t, false)
	infos := []frameInfo{m.frameInfo(), manyAtespaces()}
	for _, info := range infos {
		for _, noColor := range []bool{true, false} {
			for _, w := range []int{80, 100, 120, 200} {
				out := renderHeader(NewTheme(noColor), info, m.hints(), w)
				lines := strings.Split(out, "\n")
				if len(lines) != headerHeight(w, 40) {
					t.Errorf("width %d: %d lines, want %d", w, len(lines), headerHeight(w, 40))
				}
				for i, l := range lines {
					if got := lipgloss.Width(l); got > w {
						t.Errorf("width %d: line %d is %d wide: %q", w, i, got, l)
					}
				}
			}
		}
	}
}

func TestPanelTitle(t *testing.T) {
	cases := []struct {
		view, scope string
		count       int
		filter      string
		want        string
	}{
		{"floor", "all", 14, "", "floor(all)[14]"},
		{"actors", "support", 8, "build", "actors(support)[8] </build>"},
		{"workers", "", 3, "", "workers[3]"},
		{"atespaces", "", 2, "re", "atespaces[2] </re>"},
		{"actors", "ns\x1b[2J", 1, "f\x07", "actors(ns)[1] </f>"},
	}
	for _, c := range cases {
		if got := panelTitle(c.view, c.scope, c.count, c.filter); got != c.want {
			t.Errorf("panelTitle(%q, %q, %d, %q) = %q, want %q", c.view, c.scope, c.count, c.filter, got, c.want)
		}
	}
}

func checkPanel(t *testing.T, out, title string, w, h int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("%d lines, want %d", len(lines), h)
	}
	for i, l := range lines {
		if got := lipgloss.Width(l); got != w {
			t.Errorf("line %d is %d wide, want %d: %q", i, got, w, l)
		}
	}
	top, bottom := ansi.Strip(lines[0]), ansi.Strip(lines[h-1])
	if !strings.Contains(top, title) {
		t.Errorf("top %q lacks %q", top, title)
	}
	if !strings.HasPrefix(top, "┌") || !strings.HasSuffix(top, "┐") || !strings.HasPrefix(bottom, "└") || !strings.HasSuffix(bottom, "┘") {
		t.Errorf("corners missing: %q / %q", top, bottom)
	}
	// The title is centred within a cell.
	i := strings.Index(top, title)
	left := lipgloss.Width(top[:i])
	right := lipgloss.Width(top[i+len(title):])
	if d := left - right; d < -1 || d > 1 {
		t.Errorf("title not centred: %d cells left, %d right", left, right)
	}
}

func TestPanelGeometry(t *testing.T) {
	for _, noColor := range []bool{true, false} {
		out := renderPanel(NewTheme(noColor), "floor(all)[14]", "a\nb\nc", 80, 20)
		checkPanel(t, out, "floor(all)[14]", 80, 20)
		if !strings.Contains(ansi.Strip(strings.Split(out, "\n")[1]), "│a") {
			t.Errorf("body not inside the border: %q", strings.Split(out, "\n")[1])
		}
	}
}

func TestPanelClipsLongBody(t *testing.T) {
	var body []string
	for range 100 {
		body = append(body, strings.Repeat("x", 300))
	}
	out := renderPanel(NewTheme(false), "actors(all)[100]", strings.Join(body, "\n"), 80, 20)
	checkPanel(t, out, "actors(all)[100]", 80, 20)
}

func TestCrumbs(t *testing.T) {
	out := renderCrumbs(NewTheme(true), []string{"floor", "actors"}, 80)
	if out != " <floor> <actors>" {
		t.Errorf("crumbs = %q", out)
	}
	if out := renderCrumbs(NewTheme(false), []string{"floor", "a\x1b[2J" + strings.Repeat("x", 200)}, 60); lipgloss.Width(out) > 60 || strings.Contains(out, "\x1b[2J") {
		t.Errorf("crumbs not cut or cleaned: %q", out)
	}
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "enter")
	lines := strings.Split(m.render(), "\n")
	if got := lines[len(lines)-2]; got != " <floor> <actors>" {
		t.Errorf("crumbs row = %q", got)
	}
}

// screens returns m on the Floor, each table and the YAML and logs views.
func screens(t *testing.T, m appModel) map[string]appModel {
	t.Helper()
	out := map[string]appModel{"floor": m}
	for _, c := range []string{"actors", "workers", "templates", "atespaces"} {
		n := press(t, m, ":")
		n = typeText(t, n, c)
		out[c] = press(t, n, "enter")
	}
	out["logs"] = press(t, selectName(t, m, "frontend-0"), "l")
	out["yaml"] = press(t, selectName(t, m, "frontend-0"), "y")
	out["help"] = press(t, m, "?")
	out["confirm"] = press(t, selectName(t, m, "frontend-0"), "ctrl+s")
	out["revert"] = press(t, selectName(t, m, "frontend-0"), "v")
	out["filter"] = press(t, m, "/")
	return out
}

func TestScreenFitsTerminal(t *testing.T) {
	for _, noColor := range []bool{true, false} {
		m, _ := newActionApp(t, false)
		m.theme = NewTheme(noColor)
		m.floor.theme = m.theme
		for name, s := range screens(t, m) {
			for _, sz := range [][2]int{{60, 12}, {79, 23}, {80, 24}, {100, 30}, {120, 40}, {200, 60}} {
				w, h := sz[0], sz[1]
				s, _ := update(t, s, size(w, h))
				lines := strings.Split(s.render(), "\n")
				if len(lines) != h {
					t.Errorf("noColor=%v %s %dx%d: %d lines", noColor, name, w, h, len(lines))
				}
				for i, l := range lines {
					if got := lipgloss.Width(l); got > w {
						t.Errorf("noColor=%v %s %dx%d: line %d is %d wide: %q", noColor, name, w, h, i, got, l)
					}
				}
			}
		}
	}
}

func TestDigitSwitchesAtespace(t *testing.T) {
	m, h := newActionApp(t, false)
	m, cmd := update(t, m, key("1"))
	if m.cfg.Atespace != "research" || cmd == nil {
		t.Fatalf("1: scope %q, poll %v; want research and a poll", m.cfg.Atespace, cmd != nil)
	}
	if out := m.render(); !strings.Contains(out, "loading research…") || strings.Contains(out, "frontend") {
		t.Errorf("1: old scope shown or no loading state:\n%s", out)
	}
	m = settle(t, m, cmd)
	if m.view.Atespace != "research" || len(m.view.Actors.Items) != 6 {
		t.Errorf("view scope %q with %d actors", m.view.Atespace, len(m.view.Actors.Items))
	}
	m = press(t, m, "2")
	if m.cfg.Atespace != "support" || m.view.Atespace != "support" {
		t.Errorf("2: scope %q", m.cfg.Atespace)
	}
	before := len(*h.sched)
	m, cmd = update(t, m, key("9"))
	if m.cfg.Atespace != "support" || cmd != nil || len(*h.sched) != before {
		t.Errorf("9 with two atespaces: scope %q, cmd %v", m.cfg.Atespace, cmd != nil)
	}
	m = press(t, m, "0")
	if m.cfg.Atespace != "" || len(m.view.Actors.Items) != 14 {
		t.Errorf("0: scope %q", m.cfg.Atespace)
	}
	// Digits do nothing when atespaces cannot be listed.
	v := m.view
	v.Atespaces = substrate.Part[substrate.Atespace]{Err: &substrate.Error{Kind: substrate.ErrPermission, Msg: "forbidden"}}
	m, _ = update(t, m, viewMsg{view: v})
	if m, cmd = update(t, m, key("1")); m.cfg.Atespace != "" || cmd != nil {
		t.Errorf("1 without atespaces: scope %q", m.cfg.Atespace)
	}
}

func TestDigitsIgnoredInInputAndDialog(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, "/", "1")
	if m.filter != "1" || m.cfg.Atespace != "" {
		t.Errorf("filter %q scope %q; the input must capture 1", m.filter, m.cfg.Atespace)
	}
	m = press(t, m, "esc", ":", "2")
	if m.input == nil || m.input.text != "2" || m.cfg.Atespace != "" {
		t.Errorf("command bar did not capture 2: scope %q", m.cfg.Atespace)
	}
	m = press(t, m, "esc")
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s", "1")
	if m.confirm == nil || m.cfg.Atespace != "" {
		t.Errorf("dialog: open %v scope %q", m.confirm != nil, m.cfg.Atespace)
	}
	m = press(t, m, "esc", "?", "1")
	if !m.help || m.cfg.Atespace != "" {
		t.Errorf("help: open %v scope %q", m.help, m.cfg.Atespace)
	}
}

// reversed returns the lines of out holding reverse video and the text of
// their first reversed run.
func reversed(out string) (lines []string, runs []string) {
	const on = "\x1b[7m"
	for _, l := range strings.Split(out, "\n") {
		i := strings.Index(l, on)
		if i < 0 {
			continue
		}
		rest := l[i+len(on):]
		if j := strings.Index(rest, "\x1b["); j >= 0 {
			rest = rest[:j]
		}
		lines, runs = append(lines, l), append(runs, rest)
	}
	return lines, runs
}

func TestSelectionVisibleWithoutColour(t *testing.T) {
	m, _ := newActionApp(t, false) // NO_COLOR
	m = selectName(t, m, "frontend-0")
	if strings.Contains(m.render(), "\x1b[3") || strings.Contains(m.render(), "\x1b[4") || strings.Contains(m.render(), "38;") {
		t.Errorf("NO_COLOR output carries colour:\n%q", m.render())
	}
	lines, runs := reversed(m.render())
	if len(lines) != 1 || !strings.Contains(runs[0], "frontend-0") {
		t.Errorf("floor: reversed runs %q, want exactly the selected cell", runs)
	}

	m = press(t, m, ":")
	m = typeText(t, m, "workers")
	m = press(t, m, "enter")
	lines, runs = reversed(m.render())
	if len(lines) != 1 || !strings.Contains(runs[0], "pool-a-0") {
		t.Fatalf("workers: reversed runs %q, want the selected row", runs)
	}
	if got := lipgloss.Width(runs[0]); got != m.width-2 {
		t.Errorf("selected row is %d wide, want the panel's inner width %d", got, m.width-2)
	}
}

// evilIdentity reports an identity carrying escapes.
type evilIdentity struct{ *demo.Cluster }

func (evilIdentity) Identity() string { return "id\x1b[2J\x07" }

func TestServerTextInFrameIsCleaned(t *testing.T) {
	for _, noColor := range []bool{true, false} {
		m, _ := newActionAppWith(t, func(c *demo.Cluster) substrate.Client { return evilIdentity{c} }, false)
		m.cfg.Context = "ctx\x1b[2J"
		m.theme = NewTheme(noColor)
		m.floor.theme = m.theme
		v := m.view
		v.Atespaces.Items = append([]substrate.Atespace{{Name: "aa\x1b[2J\x07"}}, v.Atespaces.Items...)
		m, _ = update(t, m, viewMsg{view: v})
		m, _ = update(t, m, size(140, 40))
		m = press(t, m, "/")
		m.input.text = "f\x1b[2J"
		m.filter = m.input.text
		onTable := typeText(t, press(t, m, "enter", ":"), "actors")
		onTable = press(t, onTable, "enter")
		for _, out := range []string{m.render(), onTable.render()} {
			if strings.Contains(out, "\x1b[2J") || strings.Contains(out, "\x07") {
				t.Errorf("noColor=%v: control text reached the frame:\n%q", noColor, out)
			}
			for _, want := range []string{"ctx [RW]", "id", "<1> aa"} {
				if !strings.Contains(ansi.Strip(out), want) {
					t.Errorf("noColor=%v: frame lacks %q", noColor, want)
				}
			}
		}
		// The scope itself (the header, the panel title and the dialog) is cleaned too.
		m2, _ := update(t, m, key("esc"))
		m2, _ = update(t, m2, key("1")) // the poll it starts is not run: the scope stays loading
		if out := m2.render(); strings.Contains(out, "\x1b[2J") || strings.Contains(out, "\x07") || !strings.Contains(ansi.Strip(out), "loading aa…") {
			t.Errorf("noColor=%v: scope not cleaned:\n%q", noColor, out)
		}
	}
}
