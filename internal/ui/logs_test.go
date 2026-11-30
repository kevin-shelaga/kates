package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// fakeLogs is a LogSource whose streams the test fills and inspects.
type fakeLogs struct {
	mu      sync.Mutex
	streams []*fakeStream
	err     error
}

type fakeStream struct {
	ctx    context.Context
	actor  substrate.Actor
	filter substrate.LogFilter
	ch     chan substrate.LogLine
}

func (f *fakeLogs) ActorLogs(ctx context.Context, a substrate.Actor, filter substrate.LogFilter) (<-chan substrate.LogLine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	s := &fakeStream{ctx: ctx, actor: a, filter: filter, ch: make(chan substrate.LogLine, 1000)}
	f.streams = append(f.streams, s)
	return s.ch, nil
}

func (f *fakeLogs) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.streams)
}

func (f *fakeLogs) last(t *testing.T) *fakeStream {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.streams) == 0 {
		t.Fatal("no stream started")
	}
	return f.streams[len(f.streams)-1]
}

func (s *fakeStream) send(lines ...string) {
	for _, l := range lines {
		s.ch <- substrate.LogLine{Time: testNow, Text: l}
	}
}

// newLogsApp is newActionApp with logs from src (nil for none).
func newLogsApp(t *testing.T, src substrate.LogSource) appModel {
	t.Helper()
	c := demo.New(demo.Options{Seed: 1, Now: fixedClock})
	cfg := Config{Client: c, Metrics: c, Logs: src, Context: "demo", Refresh: 2 * time.Second, NoColor: true}
	m := newAppModel(context.Background(), cfg)
	m.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
	m = settle(t, m, m.Init())
	m, _ = update(t, m, size(120, 40))
	return toFloor(t, m)
}

// pressLogs is press that keeps the log reads it produces.
func pressLogs(t *testing.T, m appModel, k string) (appModel, []tea.Cmd) {
	t.Helper()
	m, cmd := update(t, m, key(k))
	return settleLogs(t, m, cmd)
}

// openLogs selects name on the Floor and presses l, returning the held reads.
func openLogs(t *testing.T, m appModel, name string) (appModel, []tea.Cmd) {
	t.Helper()
	m = selectName(t, m, name)
	return pressLogs(t, m, "l")
}

func cancelled(s *fakeStream) bool { return s.ctx.Err() != nil }

func logsTable(t *testing.T, n int) *viewerModel {
	t.Helper()
	tm := newViewer(viewLogs, substrate.KindActor, substrate.Ref{Atespace: "support", Name: "frontend-0"}, NewTheme(true))
	tm.SetView(demoView(t))
	for i := range n {
		tm.appendLog(substrate.LogLine{Time: testNow, Text: fmt.Sprintf("line %04d", i)})
	}
	return tm
}

func TestLogsPaneAppendsAndCaps(t *testing.T) {
	tm := logsTable(t, 2100)
	rendered := func(w, h int) []string { return strings.Split(tm.Render(w, h), "\n") }
	if n := len(tm.logLines); n != 2000 {
		t.Errorf("%d lines kept, want 2000", n)
	}
	if tm.logLines[0].Text != "line 0100" {
		t.Errorf("oldest kept line %q, want line 0100", tm.logLines[0].Text)
	}
	out := strings.Join(rendered(60, 20), "\n")
	if !strings.Contains(out, "line 2099") {
		t.Errorf("last line not visible:\n%s", out)
	}
}

func TestLogsPaneTruncatesLongLine(t *testing.T) {
	tm := logsTable(t, 0)
	tm.appendLog(substrate.LogLine{Time: testNow, Text: strings.Repeat("x", 500)})
	lines := renderLines(tm, 40, 10)
	found := false
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 40 {
			t.Errorf("line %d wide: %q", w, l)
		}
		if strings.Contains(l, "xxx") {
			found = true
			if !strings.HasSuffix(l, "…") {
				t.Errorf("long line not ended with …: %q", l)
			}
		}
	}
	if !found {
		t.Errorf("long line not shown: %q", lines)
	}
}

func TestLogsPaneCleansText(t *testing.T) {
	tm := logsTable(t, 0)
	tm.appendLog(substrate.LogLine{Time: testNow, Text: "a\x1b[2J\x1b]0;title\x07b\x1b[Hc\rd"})
	out := strings.Join(renderLines(tm, 60, 10), "\n")
	if strings.ContainsAny(out, "\x1b\x07\r") {
		t.Errorf("control characters reached the screen: %q", out)
	}
	if !strings.Contains(out, "abcd") {
		t.Errorf("text lost: %q", out)
	}
}

func TestLogsPaneShowsStreamError(t *testing.T) {
	tm := logsTable(t, 3)
	tm.appendLog(substrate.LogLine{Err: errors.New("actor support/a is \x1b[2JSUSPENDED")})
	lines := renderLines(tm, 60, 10)
	last := lines[len(lines)-1]
	if last != "log stream ended: actor support/a is SUSPENDED" {
		t.Errorf("last line %q", last)
	}
}

func TestLogsKeyNeedsRunning(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m = selectName(t, m, "archive-0")
	m, held := pressLogs(t, m, "l")
	if want := "logs need a running actor (archive-0 is SUSPENDED)"; m.floor.notice != want {
		t.Errorf("notice %q, want %q", m.floor.notice, want)
	}
	if m.screen != screenFloor || src.count() != 0 || len(held) != 0 {
		t.Errorf("screen %v, %d streams, %d reads; want nothing started", m.screen, src.count(), len(held))
	}
}

func TestLogsKeyOpensStream(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, held := openLogs(t, m, "frontend-1")
	if !m.logsShown() || m.viewer.ref.Name != "frontend-1" || m.screen != screenFloor {
		t.Fatalf("screen %v viewer %+v; want the logs view of frontend-1 over the Floor", m.screen, m.viewer)
	}
	if out := m.render(); !strings.Contains(out, "logs(support/frontend-1)") || strings.Contains(out, "STATE") {
		t.Errorf("not a full-screen logs view:\n%s", out)
	}
	s := src.last(t)
	if s.actor.Name != "frontend-1" || src.count() != 1 {
		t.Errorf("%d streams, last for %q", src.count(), s.actor.Name)
	}
	if out := m.render(); !strings.Contains(out, "waiting for logs…") {
		t.Errorf("no waiting state:\n%s", out)
	}
	s.send("hello", "world")
	m, held = settleLogs(t, m, held...)
	if len(held) != 1 {
		t.Errorf("%d reads pending, want the next one", len(held))
	}
	out := m.render()
	for _, want := range []string{"hello", "world", "Autoscroll:On  FullScreen:Off  Timestamps:Off  Wrap:Off"} {
		if !strings.Contains(out, want) {
			t.Errorf("pane lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "12:00:00") {
		t.Errorf("timestamps shown by default:\n%s", out)
	}
	m, _ = pressLogs(t, m, "t")
	if out := m.render(); !strings.Contains(out, "12:00:00.000 hello") || !strings.Contains(out, "Timestamps:On") {
		t.Errorf("t did not show the time column:\n%s", out)
	}
	// Closing the view and pressing l again restarts the stream.
	m, _ = pressLogs(t, m, "esc")
	m, _ = pressLogs(t, m, "l")
	if src.count() != 2 || !cancelled(s) {
		t.Errorf("%d streams, first cancelled %v; want a fresh stream", src.count(), cancelled(s))
	}
	if strings.Contains(m.render(), "hello") {
		t.Error("old stream's lines kept after restart")
	}
}

func TestLogsKeyFromActorsTable(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m = selectName(t, m, "router-0")
	m = press(t, m, "enter")
	m, _ = pressLogs(t, m, "l")
	if !m.logsShown() || src.count() != 1 || src.last(t).actor.Name != "router-0" {
		t.Errorf("logs shown %v, %d streams", m.logsShown(), src.count())
	}
	m, _ = pressLogs(t, m, "esc")
	if !m.onActorsTable() || m.viewer != nil {
		t.Fatalf("esc: res %v viewer %v; want the actors table back", m.table.res, m.viewer)
	}
	if a, _ := m.table.SelectedActor(); a.Name != "router-0" {
		t.Errorf("selection %q after esc, want router-0", a.Name)
	}
}

func TestLogsCancelOnLeave(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, _ = openLogs(t, m, "frontend-0")
	s := src.last(t)
	if cancelled(s) {
		t.Fatal("cancelled at once")
	}
	m, _ = pressLogs(t, m, "esc")
	if !cancelled(s) {
		t.Error("esc did not cancel the stream")
	}
	if m.screen != screenFloor || m.viewer != nil {
		t.Errorf("screen %v viewer %v, want the Floor", m.screen, m.viewer)
	}
	if a, _ := m.floor.Selected(); a.Name != "frontend-0" {
		t.Errorf("selection %q after esc, want frontend-0", a.Name)
	}
}

func TestLogsOtherActorAfterEsc(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, held := openLogs(t, m, "frontend-0")
	first := src.last(t)
	first.send("old line")
	m, _ = pressLogs(t, m, "down") // scrolls; the stream stays
	if cancelled(first) {
		t.Fatal("a scroll key cancelled the stream")
	}
	m, _ = pressLogs(t, m, "esc")
	m, _ = openLogs(t, m, "router-1")
	if !cancelled(first) || src.count() != 2 || src.last(t).actor.Name != "router-1" {
		t.Errorf("%d streams, first cancelled %v", src.count(), cancelled(first))
	}
	// The cancelled stream's read lands late and is dropped.
	m, _ = settleLogs(t, m, held...)
	if strings.Contains(m.render(), "old line") {
		t.Error("line from a cancelled stream shown")
	}
}

func TestLogsViewOfActorThatStops(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, _ = update(t, m, size(200, 40))
	m, _ = openLogs(t, m, "frontend-0")
	m, _ = settleLogs(t, m, func() tea.Msg { return viewMsg{view: viewWithState(m, "frontend-0", substrate.StateSuspended)} })
	if out := m.render(); !strings.Contains(out, "logs need a running actor (frontend-0 is SUSPENDED)") {
		t.Errorf("view:\n%s", out)
	}
}

func TestLogsCancelOnScopeChangeAndQuit(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, _ = openLogs(t, m, "builder-0")
	s := src.last(t)
	m = press(t, m, ":") // a view takes no commands
	if m.input != nil {
		t.Fatal(": opened the command bar in the logs view")
	}
	cmd := m.setScope("support")
	m, _ = settleLogs(t, m, cmd)
	if !cancelled(s) {
		t.Error("scope change did not cancel the stream")
	}

	m = newLogsApp(t, src)
	m, _ = openLogs(t, m, "frontend-0")
	s = src.last(t)
	m, cmd = update(t, m, key("q"))
	if cmd == nil || !cancelled(s) || m.logOn {
		t.Errorf("quit: cmd %v, cancelled %v, stream on %v", cmd != nil, cancelled(s), m.logOn)
	}
}

func TestLogsStreamEnd(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, _ = update(t, m, size(200, 40))
	m, held := openLogs(t, m, "frontend-0")
	s := src.last(t)
	s.send("one")
	s.ch <- substrate.LogLine{Err: &substrate.Error{Kind: substrate.ErrOther, Msg: "actor support/frontend-0 is SUSPENDED"}}
	close(s.ch)
	m, held = settleLogs(t, m, held...)
	m, held = settleLogs(t, m, held...)
	if len(held) != 0 {
		t.Errorf("%d reads after the stream closed", len(held))
	}
	out := m.render()
	if !strings.Contains(out, "log stream ended: actor support/frontend-0 is SUSPENDED") || strings.Count(out, "log stream ended") != 1 {
		t.Errorf("pane:\n%s", out)
	}
	if src.count() != 1 {
		t.Error("ended stream restarted on its own")
	}

	// A stream that closes without a reason still says so.
	m, _ = pressLogs(t, m, "esc")
	m, held = pressLogs(t, m, "l")
	close(src.last(t).ch)
	m, _ = settleLogs(t, m, held...)
	if out := m.render(); !strings.Contains(out, "log stream ended") {
		t.Errorf("pane:\n%s", out)
	}
}

func TestLogsOpenError(t *testing.T) {
	src := &fakeLogs{err: &substrate.Error{Kind: substrate.ErrNotFound, Msg: "no logs\x1b[2J for frontend-0"}}
	m := newLogsApp(t, src)
	m, _ = update(t, m, size(200, 40))
	m, _ = openLogs(t, m, "frontend-0")
	if out := m.render(); !strings.Contains(out, "log stream ended: no logs for frontend-0") {
		t.Errorf("pane:\n%s", out)
	}
}

func TestLogsBatches(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, held := openLogs(t, m, "frontend-0")
	s := src.last(t)
	for i := range 500 {
		s.send(fmt.Sprintf("n%03d", i))
	}
	if len(held) != 1 {
		t.Fatalf("%d reads held", len(held))
	}
	msg := held[0]()
	b, ok := msg.(logBatchMsg)
	if !ok {
		t.Fatalf("read returned %T", msg)
	}
	if len(b.lines) != 200 || b.closed {
		t.Errorf("batch of %d lines (closed %v), want 200", len(b.lines), b.closed)
	}
}

func TestLogsFollowAndScroll(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, held := openLogs(t, m, "frontend-0")
	s := src.last(t)
	for i := range 100 {
		s.send(fmt.Sprintf("n%03d", i))
	}
	m, held = settleLogs(t, m, held...)
	if out := m.render(); !strings.Contains(out, "n099") || !strings.Contains(out, "Autoscroll:On") {
		t.Fatalf("tail not shown:\n%s", out)
	}
	m, _ = pressLogs(t, m, "pgup")
	if out := m.render(); strings.Contains(out, "n099") || m.viewer.logFollow || !strings.Contains(out, "Autoscroll:Off") {
		t.Errorf("pgup did not scroll up and stop autoscrolling:\n%s", out)
	}
	s.send("n100")
	m, held = settleLogs(t, m, held...)
	if out := m.render(); strings.Contains(out, "n100") {
		t.Errorf("held pane jumped to a new line:\n%s", out)
	}
	m, _ = pressLogs(t, m, "s")
	if out := m.render(); !strings.Contains(out, "n100") || !m.viewer.logFollow {
		t.Errorf("s did not turn autoscroll back on:\n%s", out)
	}
	m, _ = pressLogs(t, m, "s")
	if m.viewer.logFollow {
		t.Error("s did not turn autoscroll off")
	}
	s.send("n101")
	m, held = settleLogs(t, m, held...)
	if out := m.render(); strings.Contains(out, "n101") || !strings.Contains(out, "n100") {
		t.Errorf("autoscroll off did not hold the view at the tail it showed:\n%s", out)
	}
	m, _ = pressLogs(t, m, "pgup")
	m, _ = pressLogs(t, m, "pgdown") // back where it was: n101 is still below
	if m.viewer.logFollow {
		t.Error("autoscroll on before reaching the newest line")
	}
	m, _ = pressLogs(t, m, "pgdown")
	if out := m.render(); !strings.Contains(out, "n101") || !m.viewer.logFollow {
		t.Errorf("pgdown did not return to the tail and autoscroll:\n%s", out)
	}
}

func TestLogsPaneKeysOnlyInLogsMode(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "f", "pgup")
	if m.screen != screenFloor {
		t.Errorf("pane keys acted on the Floor")
	}
	m = press(t, m, "enter", "f")
	if m.logsShown() || !m.onActorsTable() {
		t.Errorf("f acted on the actors table")
	}
	m = press(t, m, "/", "f")
	if m.filter != "f" {
		t.Errorf("filter = %q; the filter input must capture f", m.filter)
	}
}

func TestLogsUnavailableWithoutSource(t *testing.T) {
	m := newLogsApp(t, nil)
	m, held := openLogs(t, m, "frontend-0")
	if len(held) != 0 {
		t.Errorf("%d reads with no log source", len(held))
	}
	if out := m.render(); !strings.Contains(out, "logs unavailable") {
		t.Errorf("pane:\n%s", out)
	}
}

func TestLogsHintsAndHelp(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	if out := m.render(); !strings.Contains(out, "<l> Logs") {
		t.Errorf("Floor hints lack <l> Logs:\n%s", out)
	}
	m, _ = openLogs(t, m, "frontend-0")
	out := m.render()
	for _, want := range []string{"<s> Autoscroll", "<w> Wrap", "<t> Timestamps", "<f> FullScreen", "<↑↓ pgup/pgdn> Scroll", "<esc> Back"} {
		if !strings.Contains(out, want) {
			t.Errorf("hints lack %q:\n%s", want, out)
		}
	}
	keys := map[string]bool{}
	for _, h := range m.hints() {
		keys[h.Key] = true
	}
	for _, k := range []string{"s", "w", "t", "f", "0/1", "2-6", "m", "c", "shift+c", "ctrl+s", "shift+s", "shift+n", "←→"} {
		if !keys[k] {
			t.Errorf("no hint for %s", k)
		}
	}
	m = press(t, m, "?")
	out = m.render()
	for _, want := range []string{"pgup/pgdn", "autoscroll; wrap; timestamps; full screen", "since 1m-1h", "shift+s/n: source, -c", "save to a file"} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}

func TestDemoLogsStream(t *testing.T) {
	c := demo.New(demo.Options{Seed: 1, Now: fixedClock})
	m := newLogsApp(t, c)
	m, held := openLogs(t, m, "frontend-0")
	if len(held) != 1 {
		t.Fatalf("%d reads", len(held))
	}
	// The demo sends its history at once, the newest line last.
	m, _ = settleLogs(t, m, held...)
	if out := m.render(); !strings.Contains(out, "lifecycle: checkpoint taken seq=1199") {
		t.Errorf("demo line not shown:\n%s", out)
	}
	m, _ = pressLogs(t, m, "esc")
}

// visibleN returns the numbers of the visible "nNNN" log lines, oldest first.
func visibleN(t *testing.T, m appModel) []int {
	t.Helper()
	var ns []int
	for _, l := range strings.Split(m.render(), "\n") {
		var n int
		if i := strings.Index(l, "│n"); i >= 0 {
			if _, err := fmt.Sscanf(l[i+len("│n"):], "%03d", &n); err == nil {
				ns = append(ns, n)
			}
		}
	}
	return ns
}

func TestLogsPageScroll(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, held := openLogs(t, m, "frontend-0")
	s := src.last(t)
	for i := range 100 {
		s.send(fmt.Sprintf("n%03d", i))
	}
	m, _ = settleLogs(t, m, held...)
	vis := visibleN(t, m)
	h := len(vis)
	if h < 10 || vis[h-1] != 99 {
		t.Fatalf("visible %v, want the tail of a tall pane", vis)
	}
	m, _ = pressLogs(t, m, "pgup")
	vis = visibleN(t, m)
	if len(vis) != h || vis[len(vis)-1] > 99-(h-1) {
		t.Errorf("after pgup visible %v; want %d lines with at least %d newest hidden", vis, h, h-1)
	}
	m, _ = pressLogs(t, m, "pgdown")
	if vis = visibleN(t, m); len(vis) != h || vis[h-1] != 99 {
		t.Errorf("after pgdown visible %v; want the tail back", vis)
	}
	for range 10 {
		m, _ = pressLogs(t, m, "pgup")
	}
	if vis = visibleN(t, m); len(vis) != h || vis[0] != 0 {
		t.Errorf("after many pgup visible %v; want a full page from n000", vis)
	}
	for range 10 {
		m, _ = pressLogs(t, m, "pgdown")
	}
	if vis = visibleN(t, m); len(vis) != h || vis[h-1] != 99 || !m.viewer.logFollow {
		t.Errorf("after many pgdown visible %v (follow %v); want the tail and following", vis, m.viewer.logFollow)
	}
}

func TestLogsCapLineLength(t *testing.T) {
	tm := logsTable(t, 0)
	tm.appendLog(substrate.LogLine{Text: strings.Repeat("x", 1<<20)})
	if n := len(tm.logLines[0].Text); n > maxLogText+len("…") {
		t.Errorf("stored %d bytes, want at most %d+…", n, maxLogText)
	}
	tm.appendLog(substrate.LogLine{Text: strings.Repeat("a", maxLogText-1) + "é" + "tail"})
	got := tm.logLines[1].Text
	if !utf8.ValidString(got) || got != strings.Repeat("a", maxLogText-1)+"…" {
		t.Errorf("rune split or wrong cut: len %d, valid %v, suffix %q", len(got), utf8.ValidString(got), got[len(got)-6:])
	}
	short := "short line"
	tm.appendLog(substrate.LogLine{Text: short})
	if tm.logLines[2].Text != short {
		t.Errorf("short line changed to %q", tm.logLines[2].Text)
	}
}

// viewWithState returns m's view with the named actor in state s.
func viewWithState(m appModel, name string, s substrate.ActorState) substrate.View {
	v := m.view
	v.Actors.Items = append([]substrate.Actor(nil), v.Actors.Items...)
	for i := range v.Actors.Items {
		if v.Actors.Items[i].Name == name {
			v.Actors.Items[i].State = s
		}
	}
	return v
}

func TestLogsRestartWhenRunningAgain(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, _ = update(t, m, size(200, 40))
	m, held := openLogs(t, m, "frontend-0")
	first := src.last(t)
	first.send("before")
	first.ch <- substrate.LogLine{Err: errors.New("actor support/frontend-0 is SUSPENDED")}
	close(first.ch)
	m, held = settleLogs(t, m, held...)
	m, held = settleLogs(t, m, held...)
	if len(held) != 0 || !cancelled(first) {
		t.Fatalf("%d reads held, ctx released %v; want the ended stream released", len(held), cancelled(first))
	}
	m, _ = settleLogs(t, m, func() tea.Msg { return viewMsg{view: viewWithState(m, "frontend-0", substrate.StateSuspended)} })
	if src.count() != 1 {
		t.Fatal("stream started for a suspended actor")
	}
	m, held = settleLogs(t, m, func() tea.Msg { return viewMsg{view: viewWithState(m, "frontend-0", substrate.StateRunning)} })
	if src.count() != 2 {
		t.Fatalf("%d streams; want a restart when the actor runs again", src.count())
	}
	second := src.last(t)
	second.send("after")
	m, held = settleLogs(t, m, held...)
	out := m.render()
	b, sep, a := strings.Index(out, "before"), strings.Index(out, "— stream restarted —"), strings.Index(out, "after")
	if b < 0 || sep < 0 || a < 0 || !(b < sep && sep < a) {
		t.Errorf("want before, separator, after in order:\n%s", out)
	}
	// While the new stream is live, another not-running/running flip starts nothing.
	m, _ = settleLogs(t, m, func() tea.Msg { return viewMsg{view: viewWithState(m, "frontend-0", substrate.StateSuspended)} })
	m, _ = settleLogs(t, m, func() tea.Msg { return viewMsg{view: viewWithState(m, "frontend-0", substrate.StateRunning)} })
	if src.count() != 2 || cancelled(second) {
		t.Errorf("%d streams, live one cancelled %v; want the live stream kept", src.count(), cancelled(second))
	}
}

func TestLogsTitleEnded(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, held := openLogs(t, m, "frontend-0")
	s := src.last(t)
	for i := range 100 {
		s.send(fmt.Sprintf("n%03d", i))
	}
	m, held = settleLogs(t, m, held...)
	m, _ = pressLogs(t, m, "pgup")
	s.ch <- substrate.LogLine{Err: errors.New("gone")}
	close(s.ch)
	m, held = settleLogs(t, m, held...)
	m, _ = settleLogs(t, m, held...)
	out := m.render()
	if !strings.Contains(out, "source all · ended") {
		t.Errorf("title does not say ended:\n%s", out)
	}
}

// renderLines is the view's Render, split into lines.
func renderLines(v *viewerModel, w, h int) []string { return strings.Split(v.Render(w, h), "\n") }
