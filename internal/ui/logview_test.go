package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// logsWith opens frontend-0's logs and delivers lines n000..n<n-1>.
func logsWith(t *testing.T, n int) (appModel, *fakeStream, []tea.Cmd) {
	t.Helper()
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m.now = fixedClock
	m, held := openLogs(t, m, "frontend-0")
	s := src.last(t)
	for i := range n {
		s.send(fmt.Sprintf("n%03d", i))
	}
	m, held = settleLogs(t, m, held...)
	return m, s, held
}

// paneRows are the rendered rows inside the panel's borders.
func paneRows(m appModel) []string {
	var out []string
	for _, l := range strings.Split(m.render(), "\n") {
		if strings.HasPrefix(l, "│") {
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(l, "│"), "│"))
		}
	}
	return out
}

func TestCutRows(t *testing.T) {
	cases := []struct {
		s           string
		first, rest int
		want        []string
	}{
		{"", 5, 5, []string{""}},
		{"abcde", 5, 5, []string{"abcde"}},       // exactly the width: one row
		{"abcdef", 5, 5, []string{"abcde", "f"}}, // one cell over
		{"abcdefghij", 4, 3, []string{"abcd", "efg", "hij"}},
		{"日本語テ", 5, 5, []string{"日本", "語テ"}}, // a wide rune that does not fit moves down
		{"a日本", 2, 2, []string{"a", "日", "本"}},
		{"日", 1, 1, []string{"日"}},               // wider than a row: a row alone
		{"ééé", 2, 2, []string{"éé", "é"}}, // clusters stay whole
	}
	for _, c := range cases {
		starts := cutRows(c.s, c.first, c.rest)
		var got []string
		for k, a := range starts {
			b := len(c.s)
			if k+1 < len(starts) {
				b = starts[k+1]
			}
			got = append(got, c.s[a:b])
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("cutRows(%q, %d, %d) = %q, want %q", c.s, c.first, c.rest, got, c.want)
		}
		for k, r := range got {
			if lim := map[bool]int{true: c.first, false: c.rest}[k == 0]; ansi.StringWidth(r) > lim && len([]rune(r)) > 1 {
				t.Errorf("cutRows(%q): row %q wider than %d", c.s, r, lim)
			}
		}
	}
}

func TestWindow(t *testing.T) {
	for _, c := range []struct {
		s           string
		left, width int
		want        string
		pad         int
	}{
		{"abcdef", 0, 3, "abc", 0},
		{"abcdef", 2, 3, "cde", 0},
		{"abcdef", 4, 5, "ef", 0},
		{"日本語", 1, 4, "本", 1}, // a wide rune cut at the left edge leaves a space
		{"日本語", 2, 3, "本", 0}, // and one that does not fit at the right is left out
	} {
		a, b, pad := window(c.s, c.left, c.width)
		if c.s[a:b] != c.want || pad != c.pad {
			t.Errorf("window(%q, %d, %d) = %q pad %d, want %q pad %d", c.s, c.left, c.width, c.s[a:b], pad, c.want, c.pad)
		}
	}
}

func TestLogsWrapRows(t *testing.T) {
	v := logsTable(t, 0)
	v.logWrap = true
	v.appendLog(substrate.LogLine{Time: testNow, Container: "main", Text: strings.Repeat("x", 25)})
	v.appendLog(substrate.LogLine{Time: testNow, Text: ""})
	v.appendLog(substrate.LogLine{Time: testNow, Text: strings.Repeat("日", 15)})
	rows := renderLines(v, 30, 20)[1:] // under the indicator bar
	// "main " is 5 cells, leaving exactly the 25 the line needs; 15 wide
	// runes are exactly the 30 cells of the pane.
	want := []string{"main " + strings.Repeat("x", 25), "", strings.Repeat("日", 15)}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows %q", rows)
	}
	v.appendLog(substrate.LogLine{Time: testNow, Container: "main", Text: strings.Repeat("y", 26) + "日z"})
	rows = renderLines(v, 30, 20)[1:]
	if got := rows[3:]; !reflect.DeepEqual(got, []string{"main " + strings.Repeat("y", 25), "     y日z"}) {
		t.Errorf("continuation rows %q, want them under the text column", got)
	}
	v.logTimes = true
	rows = renderLines(v, 40, 20)[1:]
	if rows[0] != "12:00:00.000 main "+strings.Repeat("x", 22) || rows[1] != strings.Repeat(" ", 18)+"xxx" {
		t.Errorf("timestamps on: %q", rows[:2])
	}
	for _, r := range renderLines(v, 30, 20) {
		if lipgloss.Width(r) > 30 {
			t.Errorf("row %q wider than the pane", r)
		}
	}
	// Too narrow for an indented text column: continuation rows start at 0.
	rows = renderLines(v, 24, 20)[1:]
	if !strings.HasPrefix(rows[1], "xxxx") {
		t.Errorf("narrow pane continuation %q", rows[1])
	}
}

func TestLogsUnwrappedCutAndSideScroll(t *testing.T) {
	v := logsTable(t, 0)
	v.appendLog(substrate.LogLine{Container: "main", Text: "0123456789abcdefghij"})
	row := func() string { return renderLines(v, 15, 5)[1] }
	if got := row(); got != "main 012345678…" {
		t.Errorf("cut row %q", got)
	}
	v.ScrollLogsRight(8, 15, 4)
	if got := row(); got != "main …9abcdefg…" {
		t.Errorf("scrolled 8: %q", got)
	}
	v.ScrollLogsRight(100, 15, 4) // stops with the end in view
	if got := row(); got != "main …bcdefghij" || v.logLeft != 10 {
		t.Errorf("scrolled to the end: %q, left %d", got, v.logLeft)
	}
	v.ScrollLogsRight(-100, 15, 4)
	if v.logLeft != 0 {
		t.Errorf("left %d after scrolling back", v.logLeft)
	}
	v.ScrollLogsRight(8, 15, 4)
	v.ToggleWrap()
	if v.logLeft != 0 {
		t.Error("wrap kept the side scroll")
	}
	v.ScrollLogsRight(8, 15, 4)
	if v.logLeft != 0 {
		t.Error("a wrapped view scrolled sideways")
	}
}

func TestLogsSanitizesEscapes(t *testing.T) {
	v := logsTable(t, 0)
	evil := "a\x1b[2J\x1b]52;c;ZXZpbA==\x07b\x1b[31mc\x1b[0m\rd\x1bPq#0\x1b\\e\tf"
	v.appendLog(substrate.LogLine{Container: "ma\x1b[2Jin", Text: evil + strings.Repeat("z", 80)})
	for _, wrap := range []bool{false, true} {
		v.logWrap = wrap
		out := strings.Join(renderLines(v, 40, 10), "\n")
		if strings.ContainsAny(out, "\x1b\x07\r\t") {
			t.Errorf("wrap %v: control characters reached the screen: %q", wrap, out)
		}
		if !strings.Contains(out, "main abcde f") {
			t.Errorf("wrap %v: text lost: %q", wrap, out)
		}
	}
	// With colour, only the theme's own styling is drawn.
	c := newViewer(viewLogs, substrate.KindActor, substrate.Ref{Atespace: "support", Name: "a"}, NewTheme(false))
	c.appendLog(substrate.LogLine{Text: evil})
	out := strings.Join(renderLines(c, 40, 10), "\n")
	if strings.Contains(out, "\x1b[2J") || strings.Contains(out, "\x1b]52") || strings.Contains(out, "\x07") || strings.Contains(out, "\r") {
		t.Errorf("an escape from the line reached the screen: %q", out)
	}
	if got := ansi.Strip(out); !strings.Contains(got, "abcde f") {
		t.Errorf("coloured text lost: %q", got)
	}
}

func TestLogLevels(t *testing.T) {
	cases := []struct {
		text  string
		level logLevel
		token string // the text coloured as the level
	}{
		{"INFO handled request", levelInfo, "INFO"},
		{"2026-11-26 WARN cache cold", levelWarn, "WARN"},
		{"[WARNING] disk", levelWarn, "WARNING"},
		{"ERR bad", levelError, "ERR"},
		{"something ERROR happened", levelError, "ERROR"},
		{"FATAL out of memory", levelFatal, "FATAL"},
		{"DEBUG x", levelDebug, "DEBUG"},
		{"TRACE y", levelTrace, "TRACE"},
		{"INFORMATION is not a level, nor is error", levelNone, ""},
		{`level=warn msg="slow"`, levelWarn, "warn"},
		{`ts=1 lvl=ERROR msg=x`, levelError, "ERROR"},
		{`level="debug" msg=x`, levelDebug, `"debug"`},
		{`msg="INFO inside" level=error`, levelError, "error"},
		{`{"level":"error","msg":"boom"}`, levelError, `"error"`},
		{`{"msg":"x", "severity": "WARNING"}`, levelWarn, `"WARNING"`},
		{`{"msg":"level info","n":1}`, levelNone, ""},
		{`{"level":"info","msg":"ERROR in text"}`, levelInfo, `"info"`},
		{"plain line", levelNone, ""},
	}
	for _, c := range cases {
		lv, spans := highlight(c.text)
		if lv != c.level {
			t.Errorf("%q: level %d, want %d", c.text, lv, c.level)
		}
		token := ""
		for _, sp := range spans {
			if sp.kind == spanLevel {
				token = c.text[sp.start:sp.end]
			}
		}
		if token != c.token {
			t.Errorf("%q: level token %q, want %q", c.text, token, c.token)
		}
		for i := 1; i < len(spans); i++ {
			if spans[i].start < spans[i-1].end {
				t.Errorf("%q: spans overlap: %v", c.text, spans)
			}
		}
	}
}

func TestLogSpans(t *testing.T) {
	kinds := func(s string) map[string]spanKind {
		_, spans := highlight(s)
		out := map[string]spanKind{}
		for _, sp := range spans {
			out[s[sp.start:sp.end]] = sp.kind
		}
		return out
	}
	j := kinds(`{"msg":"hi","n":-12.5,"ok":true,"x":null}`)
	for tok, want := range map[string]spanKind{`"msg"`: spanKey, `"hi"`: spanString, `-12.5`: spanNumber, `true`: spanLiteral, `null`: spanLiteral, `{`: spanPunct, `:`: spanPunct} {
		if j[tok] != want {
			t.Errorf("JSON %s: kind %d, want %d (%v)", tok, j[tok], want, j)
		}
	}
	l := kinds(`msg="a b" n=3 path=/x`)
	for tok, want := range map[string]spanKind{"msg": spanKey, `"a b"`: spanString, "n": spanKey, "3": spanNumber, "path": spanKey, "=": spanPunct} {
		if l[tok] != want {
			t.Errorf("logfmt %s: kind %d, want %d (%v)", tok, l[tok], want, l)
		}
	}
	if _, ok := l["/x"]; ok {
		t.Error("a plain logfmt value coloured")
	}
}

func TestLogColours(t *testing.T) {
	th := NewTheme(false)
	v := newViewer(viewLogs, substrate.KindActor, substrate.Ref{Atespace: "support", Name: "a"}, th)
	v.logTimes = true
	lines := []substrate.LogLine{
		{Time: testNow, Container: "main", Text: "ERROR upstream failed"},
		{Time: testNow, Container: "sidecar-1", Text: "WARN slow"},
		{Time: testNow, Container: "main", Text: "DEBUG detail"},
		{Time: testNow, Container: "main", Text: "INFO fine"},
		{Time: testNow, Container: "main", Text: `{"level":"info","n":1}`},
	}
	for _, l := range lines {
		v.appendLog(l)
	}
	rows := renderLines(v, 80, 10)[1:]
	has := func(row int, st lipgloss.Style, s string) {
		t.Helper()
		if !strings.Contains(rows[row], st.Render(s)) {
			t.Errorf("row %d lacks %q styled %q: %q", row, s, st.Render(s), rows[row])
		}
	}
	has(0, th.logTime, "12:00:00.000")
	has(0, th.containerStyle("main"), "main")
	has(0, th.lvlError, "ERROR")
	has(0, th.logErrLine, " upstream failed")
	has(1, th.lvlWarn, "WARN")
	has(1, th.logWarnLine, " slow")
	has(2, th.logDebugLine, " detail")
	has(3, th.lvlInfo, "INFO")
	has(3, th.logBody, " fine")
	has(4, th.logKey, `"level"`)
	has(4, th.lvlInfo, `"info"`)
	has(4, th.logNumber, "1")
	// A container keeps its colour, and containers differ.
	if th.containerStyle("main").Render("x") != th.containerStyle("main").Render("x") || th.containerStyle("main").Render("x") == th.containerStyle("sidecar-1").Render("x") {
		t.Error("container colours not stable and distinct")
	}
	if NewTheme(true).containerStyle("main").Render("main") != "main" {
		t.Error("container coloured without colour")
	}
	// The indicator: labels, On and Off differ.
	bar := v.logIndicator(80)
	if !strings.Contains(bar, th.logLabel.Render("Autoscroll:")+th.logOn.Render("On")) || !strings.Contains(bar, th.dim.Render("Off")) {
		t.Errorf("indicator %q", bar)
	}
}

func TestLogsMarkAndStreamLines(t *testing.T) {
	v := logsTable(t, 1)
	v.MarkLogs(testNow.Add(90 * time.Second))
	v.noteLog("— stream restarted —")
	v.appendLog(substrate.LogLine{Err: errStreamClosed})
	rows := renderLines(v, 40, 10)[1:]
	if want := "── mark 12:01:30.000 " + strings.Repeat("─", 40-21); rows[1] != want {
		t.Errorf("mark %q, want %q", rows[1], want)
	}
	if rows[2] != "— stream restarted —" || rows[3] != "log stream ended" {
		t.Errorf("rows %q", rows)
	}
	c := newViewer(viewLogs, substrate.KindActor, substrate.Ref{Atespace: "support", Name: "a"}, NewTheme(false))
	c.appendLog(substrate.LogLine{Err: errStreamClosed})
	if got := renderLines(c, 40, 3)[1]; got != c.theme.red.Render("log stream ended") {
		t.Errorf("stream end %q", got)
	}
}

func TestLogsScrollBounds(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		v := logsTable(t, 0)
		v.logWrap = wrap
		for i := range 30 {
			text := fmt.Sprintf("n%03d", i)
			if i%3 == 0 {
				text += strings.Repeat(" long", 10) // 3 rows of 20 when wrapped
			}
			v.appendLog(substrate.LogLine{Text: text})
		}
		const w, h = 20, 5
		total := 0
		for i := range v.logLines {
			total += v.rowsOf(i, w)
		}
		if want := map[bool]int{false: 30, true: 50}[wrap]; total != want {
			t.Fatalf("wrap %v: %d rows, want %d", wrap, total, want)
		}
		top := func() string { return renderLines(v, w, h+1)[1] }
		// Up past the first row stops there.
		v.ScrollLogs(-1000, w, h)
		if !strings.HasPrefix(top(), "n000") || v.logFollow {
			t.Errorf("wrap %v: top row %q follow %v", wrap, top(), v.logFollow)
		}
		v.ScrollLogs(-1, w, h)
		if !strings.HasPrefix(top(), "n000") {
			t.Errorf("wrap %v: scrolled above the first row", wrap)
		}
		// Down one row at a time reaches the bottom after total-h rows.
		for i := 0; i < total-h-1; i++ {
			v.ScrollLogs(1, w, h)
			if v.logFollow {
				t.Fatalf("wrap %v: autoscroll on after %d rows of %d", wrap, i+1, total-h)
			}
		}
		v.ScrollLogs(1, w, h)
		rows := renderLines(v, w, h+1)
		if !v.logFollow || !strings.HasPrefix(rows[len(rows)-1], "n029") || len(rows) != h+1 {
			t.Errorf("wrap %v: at the bottom follow %v rows %q", wrap, v.logFollow, rows)
		}
		v.ScrollLogs(1000, w, h)
		if !v.logFollow {
			t.Errorf("wrap %v: down past the bottom", wrap)
		}
		// One row up from the bottom shows the row above.
		v.ScrollLogs(-1, w, h)
		if got := renderLines(v, w, h+1); got[len(got)-1] == rows[len(rows)-1] {
			t.Errorf("wrap %v: up one row did not move: %q", wrap, got)
		}
	}
}

func TestLogsScrollEmptyAndShort(t *testing.T) {
	v := logsTable(t, 0)
	v.ScrollLogs(-5, 40, 10)
	v.ScrollLogs(5, 40, 10)
	v.ScrollLogsRight(8, 40, 10)
	if v.logLeft != 0 {
		t.Error("an empty view scrolled sideways")
	}
	v = logsTable(t, 3)
	v.ScrollLogs(-1, 40, 10) // everything fits: up still turns autoscroll off
	if v.logFollow {
		t.Error("up left autoscroll on")
	}
	v.appendLog(substrate.LogLine{Text: "new"})
	if out := strings.Join(renderLines(v, 40, 11), "\n"); !strings.Contains(out, "line 0000") || !strings.Contains(out, "new") {
		t.Errorf("a short held view lost lines:\n%s", out)
	}
}

func TestLogsHeldViewKeepsItsLines(t *testing.T) {
	v := logsTable(t, 100)
	v.ScrollLogs(-10, 40, 5)
	before := renderLines(v, 40, 6)
	for i := range 50 {
		v.appendLog(substrate.LogLine{Text: fmt.Sprintf("more %d", i)})
	}
	if after := renderLines(v, 40, 6); !reflect.DeepEqual(before, after) {
		t.Errorf("held view moved: %q then %q", before, after)
	}
	// Lines dropped off the front take the view to the oldest kept line.
	v.LogsHead()
	for i := range maxLogLines {
		v.appendLog(substrate.LogLine{Text: fmt.Sprintf("flood %d", i)})
	}
	if got := renderLines(v, 40, 6)[1]; got != "flood 0" {
		t.Errorf("top after the front was dropped: %q", got)
	}
}

func TestLogsKeys(t *testing.T) {
	m, s, held := logsWith(t, 100)
	_, h := m.logPane()
	top := func() string { return paneRows(m)[1] }
	bottom := func() string { r := paneRows(m); return r[len(r)-1] }
	steps := []struct {
		key    string
		top    string // "" for any
		bottom string
		follow bool
	}{
		{"up", "", "n098", false},
		{"k", "", "n097", false},
		{"down", "", "n098", false},
		{"j", "", "n099", true},
		{"pgup", "", fmt.Sprintf("n%03d", 99-h), false},
		{"pgdown", "", "n099", true},
		{"ctrl+b", "", fmt.Sprintf("n%03d", 99-h), false},
		{"ctrl+f", "", "n099", true},
		{"g", "n000", "", false},
		{"G", "", "n099", true},
		{"home", "n000", "", false},
		{"end", "", "n099", true},
		{"1", "n000", "", false},
		{"0", "", "n099", true},
	}
	for _, st := range steps {
		m, _ = pressLogs(t, m, st.key)
		if st.top != "" && !strings.HasPrefix(top(), st.top) {
			t.Errorf("%s: top %q, want %s", st.key, top(), st.top)
		}
		if st.bottom != "" && !strings.HasPrefix(bottom(), st.bottom) {
			t.Errorf("%s: bottom %q, want %s", st.key, bottom(), st.bottom)
		}
		if m.viewer.logFollow != st.follow {
			t.Errorf("%s: autoscroll %v, want %v", st.key, m.viewer.logFollow, st.follow)
		}
	}
	toggles := []struct {
		key string
		get func(*viewerModel) bool
		bar string
	}{
		{"s", func(v *viewerModel) bool { return v.logFollow }, "Autoscroll:"},
		{"w", func(v *viewerModel) bool { return v.logWrap }, "Wrap:"},
		{"t", func(v *viewerModel) bool { return v.logTimes }, "Timestamps:"},
		{"f", func(v *viewerModel) bool { return v.logFull }, "FullScreen:"},
	}
	for _, tg := range toggles {
		was := tg.get(m.viewer)
		m, _ = pressLogs(t, m, tg.key)
		on := map[bool]string{true: "On", false: "Off"}
		if tg.get(m.viewer) == was || !strings.Contains(paneRows(m)[0], tg.bar+on[!was]) {
			t.Errorf("%s: %v -> %v, bar %q", tg.key, was, tg.get(m.viewer), paneRows(m)[0])
		}
		m, _ = pressLogs(t, m, tg.key)
		if tg.get(m.viewer) != was {
			t.Errorf("%s twice did not toggle back", tg.key)
		}
	}
	// Sideways: l and → scroll right, h and ← back; needs a long line.
	s.send(strings.Repeat("w", 300))
	m, held = settleLogs(t, m, held...)
	for _, k := range []string{"l", "right"} {
		before := m.viewer.logLeft
		m, _ = pressLogs(t, m, k)
		if m.viewer.logLeft != before+hScrollStep {
			t.Errorf("%s: left %d, want %d", k, m.viewer.logLeft, before+hScrollStep)
		}
	}
	for _, k := range []string{"h", "left"} {
		before := m.viewer.logLeft
		m, _ = pressLogs(t, m, k)
		if m.viewer.logLeft != before-hScrollStep {
			t.Errorf("%s: left %d, want %d", k, m.viewer.logLeft, before-hScrollStep)
		}
	}
	// m marks the end; shift+c clears and the stream goes on.
	m, _ = pressLogs(t, m, "m")
	if r := paneRows(m); !strings.Contains(r[len(r)-1], "── mark 12:00:00.000 ─") {
		t.Errorf("m: last row %q", r[len(r)-1])
	}
	m, _ = pressLogs(t, m, "C")
	if len(m.viewer.logLines) != 0 || cancelled(s) || strings.Contains(m.render(), "n099") {
		t.Errorf("shift+c: %d lines, stream cancelled %v", len(m.viewer.logLines), cancelled(s))
	}
	s.send("after clear")
	m, _ = settleLogs(t, m, held...)
	if !strings.Contains(m.render(), "after clear") {
		t.Error("the stream stopped after shift+c")
	}
	if m.viewer == nil {
		t.Fatal("a key closed the view")
	}
	m, _ = pressLogs(t, m, "esc")
	if m.viewer != nil {
		t.Error("esc did not close the view")
	}
}

func TestLogsNumberKeysPickRangesNotAtespaces(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	if len(m.atespaceNames()) < 2 {
		t.Fatal("need atespaces for 1 and 2 to pick")
	}
	m, _ = openLogs(t, m, "frontend-0")
	for k, want := range map[string]time.Duration{"2": time.Minute, "3": 5 * time.Minute, "4": 15 * time.Minute, "5": 30 * time.Minute, "6": time.Hour} {
		before := src.last(t)
		m, _ = pressLogs(t, m, k)
		s := src.last(t)
		if s == before || !cancelled(before) || s.filter.Since != want {
			t.Errorf("%s: stream restarted %v with since %v, want %v", k, s != before, s.filter.Since, want)
		}
		if title := m.panelTitle(); !strings.Contains(title, "since "+formatSince(want)) {
			t.Errorf("%s: title %q", k, title)
		}
	}
	for _, k := range []string{"0", "1", "2", "7", "8", "9"} {
		m, _ = pressLogs(t, m, k)
		if m.cfg.Atespace != "" || !m.logsShown() {
			t.Fatalf("%s switched the atespace to %q", k, m.cfg.Atespace)
		}
	}
	// 0 went back to the tail: the stream restarted without a range.
	n := src.count()
	m, _ = pressLogs(t, m, "0")
	if f := src.last(t).filter; f.Since != 0 || src.count() != n+1 {
		t.Errorf("0: since %v, %d new streams", f.Since, src.count()-n)
	}
	if strings.Contains(m.panelTitle(), "since") {
		t.Errorf("title after 0: %q", m.panelTitle())
	}
	m, _ = pressLogs(t, m, "0")
	if src.count() != n+1 {
		t.Error("0 at the tail restarted the stream")
	}
	// The range keeps the source and container.
	m, _ = pressLogs(t, m, "S")
	m, _ = pressLogs(t, m, "N")
	m, _ = pressLogs(t, m, "3")
	if f := src.last(t).filter; f != (substrate.LogFilter{Source: substrate.LogContainers, Container: "main", Since: 5 * time.Minute}) {
		t.Errorf("filter %+v", f)
	}
}

func TestLogsFullScreen80x24(t *testing.T) {
	m, _, _ := logsWith(t, 100)
	m, _ = update(t, m, size(80, 24))
	normal := m.viewerRows()
	m, _ = pressLogs(t, m, "f")
	out := m.render()
	lines := strings.Split(out, "\n")
	if len(lines) != 24 {
		t.Fatalf("%d lines, want 24", len(lines))
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w > 80 {
			t.Errorf("line %d is %d wide", i, w)
		}
	}
	if !strings.HasPrefix(lines[0], "┌") || !strings.HasPrefix(lines[22], "└") || strings.Contains(out, "Context:") || strings.Contains(out, "<logs>") {
		t.Errorf("not the whole terminal:\n%s", out)
	}
	if got := m.viewerRows(); got != 21 || got <= normal {
		t.Errorf("full screen shows %d rows (normal %d), want 21", got, normal)
	}
	if !strings.Contains(lines[1], "FullScreen:On") || !strings.HasPrefix(lines[21], "│n099") {
		t.Errorf("bar %q, last row %q", lines[1], lines[21])
	}
	// A page is the full-screen page.
	m, _ = pressLogs(t, m, "pgup")
	if r := paneRows(m); !strings.HasPrefix(r[len(r)-1], "n079") {
		t.Errorf("full-screen pgup: last row %q", r[len(r)-1])
	}
	// The notice row stays: a save says where it went.
	t.Setenv("TMPDIR", t.TempDir())
	m, _ = pressLogs(t, m, "ctrl+s")
	if lines := strings.Split(m.render(), "\n"); !strings.Contains(lines[23], "saved 100 log lines") {
		t.Errorf("notice row %q", lines[23])
	}
	m, _ = pressLogs(t, m, "esc")
	if out := m.render(); !strings.Contains(out, "floor(") {
		t.Errorf("esc from full screen:\n%s", out)
	}
}

func TestLogsSave(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m.cfg.ReadOnly = true // a local file: allowed read-only
	m.now = fixedClock
	m, held := openLogs(t, m, "frontend-0")
	s := src.last(t)
	s.ch <- substrate.LogLine{Time: testNow, Container: "main", Text: "ERROR \x1b[31mred\x1b[0m line"}
	s.ch <- substrate.LogLine{Time: testNow.Add(time.Second), Text: `{"level":"info"}`}
	m, _ = settleLogs(t, m, held...)
	m, _ = pressLogs(t, m, "m")
	m, _ = pressLogs(t, m, "ctrl+s")
	dir := filepath.Join(os.TempDir(), logSaveDir)
	path := filepath.Join(dir, "support-frontend-0-"+testNow.Format("20060102-150405")+".log")
	if !strings.Contains(m.floor.notice, "saved 3 log lines to "+path) || m.floor.noticeErr {
		t.Fatalf("notice %q, want the path %s", m.floor.notice, path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "2026-11-26T12:00:00Z main ERROR red line\n2026-11-26T12:00:01Z {\"level\":\"info\"}\n-- mark 2026-11-26T12:00:00Z --\n"
	if string(b) != want {
		t.Errorf("file:\n%q\nwant\n%q", b, want)
	}
	fi, _ := os.Stat(path)
	di, _ := os.Stat(dir)
	if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Errorf("file mode %v, dir mode %v; want 0600 and 0700", fi.Mode().Perm(), di.Mode().Perm())
	}
	// A second save in the same second gets its own file.
	m, _ = pressLogs(t, m, "ctrl+s")
	if !strings.Contains(m.floor.notice, "-2.log") {
		t.Errorf("second save: %q", m.floor.notice)
	}
}

func TestWriteLogFileRefusesALink(t *testing.T) {
	tmp := t.TempDir()
	target := t.TempDir()
	link := filepath.Join(tmp, logSaveDir)
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	if _, err := writeLogFile(link, "x", "y"); err == nil {
		t.Error("wrote through a symbolic link")
	}
	if got := fileSafe("../a/b c"); got != "___a_b_c" {
		t.Errorf("fileSafe = %q", got)
	}
}

func TestLogsCopy(t *testing.T) {
	m, _, _ := logsWith(t, 3)
	m, cmd := update(t, m, key("c"))
	if !strings.Contains(m.floor.notice, "copied 3 log lines") {
		t.Errorf("notice %q", m.floor.notice)
	}
	var clip string
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				walk(c)
			}
		default:
			if v := reflect.ValueOf(msg); v.Kind() == reflect.String && strings.Contains(fmt.Sprintf("%T", msg), "setClipboardMsg") {
				clip = v.String()
			}
		}
	}
	walk(cmd)
	if want := "2026-11-26T12:00:00Z n000\n2026-11-26T12:00:00Z n001\n2026-11-26T12:00:00Z n002\n"; clip != want {
		t.Errorf("clipboard %q, want %q", clip, want)
	}
}
