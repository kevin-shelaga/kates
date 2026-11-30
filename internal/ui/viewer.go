package ui

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

const (
	maxLogLines = 2000 // lines the logs view keeps
	maxLogText  = 4096 // longest log line text kept, in bytes, before "…"
)

// errStreamClosed is the end of a log stream that closed without a reason.
var errStreamClosed = errors.New("log stream closed")

// viewerMode is what a full-screen view shows.
type viewerMode int

const (
	viewYAML viewerMode = iota // an object's YAML
	viewLogs                   // an actor's log stream
)

func (v viewerMode) String() string {
	if v == viewLogs {
		return "logs"
	}
	return "yaml"
}

// viewerModel is a full-screen view of one object, drawn in the frame's
// panel over the screen it was opened from; that screen is left as it was,
// so closing the view returns to it unchanged.
type viewerModel struct {
	mode  viewerMode
	kind  substrate.Kind
	ref   substrate.Ref
	theme Theme

	// The actor the view is about, as of the latest view; actors only.
	actor    substrate.Actor
	hasActor bool

	// YAML.
	loaded  bool   // text/err hold a describe result for ref
	missing bool   // a policy view: the result is that there is no policy
	stale   bool   // that result is out of date: a fetch for ver is due
	text    string // shown while a refetch is under way
	err     error
	ver     int        // bumped whenever the result goes out of date
	facts   actorFacts // what the YAML depends on, as of the latest view
	off     int        // lines scrolled past

	// Logs.
	noLogs    bool                // there is no log source
	logLines  []logEntry          // the last maxLogLines lines of the stream, and marks
	logBase   int                 // the number of logLines[0]: lines dropped or cleared before it
	logFollow bool                // autoscroll: the view sticks to the newest line
	logTop    logPos              // the top row when not autoscrolling
	logLeft   int                 // cells an unwrapped view is scrolled right
	logWrap   bool                // long lines wrap
	logTimes  bool                // the time column is shown
	logFull   bool                // the view takes the whole terminal
	logFilter substrate.LogFilter // the lines asked for: --source, -c and the time range
}

func newViewer(mode viewerMode, kind substrate.Kind, ref substrate.Ref, theme Theme) *viewerModel {
	return &viewerModel{mode: mode, kind: kind, ref: ref, theme: theme, logFollow: true}
}

// actorFacts are the fields of an actor its YAML shows that a view also
// carries; when one changes, the YAML is out of date.
type actorFacts struct {
	state      substrate.ActorState
	assigned   bool
	assignment substrate.Assignment
	snapshots  int
	template   substrate.Ref
}

func factsOf(a substrate.Actor) actorFacts {
	f := actorFacts{state: a.State, snapshots: a.Snapshots, template: a.Template}
	if a.Assignment != nil {
		f.assigned, f.assignment = true, *a.Assignment
	}
	return f
}

// SetView updates the view's actor from v; when the facts its YAML shows
// changed, the YAML is fetched again and the scroll position kept.
func (m *viewerModel) SetView(v substrate.View) {
	if m.kind != substrate.KindActor {
		return
	}
	var a substrate.Actor
	ok := false
	for _, x := range v.Actors.Items {
		if x.Ref == m.ref {
			a, ok = x, true
			break
		}
	}
	had := m.hasActor
	m.actor, m.hasActor = a, ok
	if !ok {
		return
	}
	if had && factsOf(a) != m.facts {
		m.Invalidate()
	}
	m.facts = factsOf(a)
}

// Invalidate marks the YAML out of date so it is fetched again.
func (m *viewerModel) Invalidate() {
	m.stale = true
	m.ver++
}

// needsDescribe reports whether a describe for the current ver is due.
func (m *viewerModel) needsDescribe() bool {
	return m.mode == viewYAML && (!m.loaded || m.stale)
}

// SetDescribe stores a describe result fetched for ver; one for an older
// ver is dropped, as the object changed after it was asked for.
func (m *viewerModel) SetDescribe(ver int, text string, err error) {
	if ver != m.ver {
		return
	}
	m.loaded, m.stale, m.text, m.err, m.missing = true, false, text, err, false
}

// SetPolicy stores a policy fetched for ver: its YAML, or, when ok is
// false, that there is none.
func (m *viewerModel) SetPolicy(ver int, text string, ok bool, err error) {
	if ver != m.ver {
		return
	}
	m.SetDescribe(ver, text, err)
	m.missing = err == nil && !ok
}

// policy reports whether the view shows an egress or access policy.
func (m *viewerModel) policy() bool {
	return m.kind == substrate.KindEgressPolicy || m.kind == substrate.KindAccessPolicy
}

// word names what the view shows, in its title and crumb.
func (m *viewerModel) word() string {
	switch m.kind {
	case substrate.KindEgressPolicy:
		return "egress-policy"
	case substrate.KindAccessPolicy:
		return "access-policy"
	}
	return m.mode.String()
}

// yamlLines are the YAML's lines, uncleaned.
func (m *viewerModel) yamlLines() []string {
	// Split first: Clean would turn the newlines into spaces.
	return strings.Split(strings.TrimRight(m.text, "\n"), "\n")
}

// Scroll moves the YAML view by lines (negative is up), rows being how many
// lines the view shows.
func (m *viewerModel) Scroll(lines, rows int) {
	if !m.loaded || m.err != nil || m.missing {
		return
	}
	m.off = min(max(m.off+lines, 0), max(len(m.yamlLines())-rows, 0))
}

// ScrollPages moves the YAML view by pages; a page keeps one line for the
// "… N more lines" marker.
func (m *viewerModel) ScrollPages(pages, rows int) {
	m.Scroll(pages*max(rows-1, 1), rows)
}

// resetLogs empties the logs view and makes it autoscroll; the toggles
// stay as they are.
func (m *viewerModel) resetLogs() {
	m.ClearLogs()
	m.logFollow = true
}

// appendLog adds a line of the stream to the logs view, keeping the last
// maxLogLines. A line with Err ends the stream and is shown as the last line.
func (m *viewerModel) appendLog(l substrate.LogLine) {
	l.Text = capLogText(l.Text)
	m.pushLog(newLogEntry(l, logText))
}

// noteLog adds kates's own note to the logs view.
func (m *viewerModel) noteLog(text string) {
	m.pushLog(newLogEntry(substrate.LogLine{Text: text}, logNote))
}

// pushLog adds e, keeping the last maxLogLines. A view that is not
// autoscrolling stays on the rows it shows.
func (m *viewerModel) pushLog(e logEntry) {
	m.logLines = append(m.logLines, e)
	if n := len(m.logLines); n > maxLogLines {
		drop := n - maxLogLines
		m.logLines = m.logLines[drop:]
		m.logBase += drop
	}
}

// capLogText cuts s to at most maxLogText bytes on a rune boundary, adding
// "…" when it cuts. Every source is capped here, not only internal/kube.
func capLogText(s string) string {
	if len(s) <= maxLogText {
		return s
	}
	i := maxLogText
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "…"
}

// logEnded reports whether the view shows the end of its stream.
func (m *viewerModel) logEnded() bool {
	n := len(m.logLines)
	return n > 0 && m.logLines[n-1].Err != nil
}

// Title is the panel title: "yaml(support/frontend-0)", or for logs
// "logs(support/frontend-0) · source all", with " · -c <name>" when a
// container is picked, " · since 5m" for a time range, and " · ended" once
// the stream ends.
func (m *viewerModel) Title() string {
	subject := Clean(m.ref.String())
	if m.kind == substrate.KindAccessPolicy && m.ref.Name == "" {
		subject = "global"
	}
	s := m.word() + "(" + subject + ")"
	if m.mode == viewLogs && !m.noLogs {
		s += " · source " + m.logFilter.Source.String()
		if c := m.logFilter.Container; c != "" {
			s += " · -c " + Clean(c)
		}
		if d := m.logFilter.Since; d > 0 {
			s += " · since " + formatSince(d)
		}
		if m.logEnded() {
			s += " · ended"
		}
	}
	return s
}

// Render draws the view in at most height lines no wider than width.
func (m *viewerModel) Render(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	var lines []string
	switch {
	case m.mode == viewLogs:
		lines = m.renderLogs(width, height)
	case !m.loaded:
		lines = []string{m.theme.dim.Render(Truncate("loading…", width))}
	case m.err != nil:
		lines = []string{m.theme.red.Render(Truncate("describe failed: "+strings.TrimSpace(Clean(m.err.Error())), width))}
	case m.missing:
		for _, l := range policyMissingLines(m.kind, m.ref) {
			lines = append(lines, Truncate(l, width))
		}
	default:
		lines = m.renderYAML(width, height)
	}
	return strings.Join(lines[:min(len(lines), height)], "\n")
}

func (m *viewerModel) renderYAML(width, height int) []string {
	text := m.yamlLines()
	text = text[min(m.off, max(len(text)-height, 0)):]
	more := 0
	if len(text) > height {
		// Cut, and say so: the YAML continues below.
		text, more = text[:max(height-1, 0)], len(text)-max(height-1, 0)
	}
	var out []string
	for _, l := range text {
		out = append(out, Truncate(l, width))
	}
	if more > 0 {
		out = append(out, m.theme.dim.Render(Truncate(fmt.Sprintf("… %d more lines", more), width)))
	}
	return out
}

// renderLogs draws the indicator bar, then the lines from the view's top
// row. Every line was cleaned when it arrived and is cut to width here:
// sources need not be trusted.
func (m *viewerModel) renderLogs(width, height int) []string {
	if m.noLogs {
		return []string{m.theme.dim.Render(Truncate("logs unavailable", width))}
	}
	out := []string{m.logIndicator(width)}
	if len(m.logLines) == 0 {
		msg := "waiting for logs…"
		if m.hasActor {
			if allowed, why := Allowed(ActLogs, m.actor.State); !allowed {
				msg = whyNot(why, m.actor)
			}
		}
		return append(out, m.theme.dim.Render(Truncate(msg, width)))
	}
	return append(out, m.renderLogLines(width, height-1)...)
}

// formatSince is a time range as k9s names it: "1m", "1h".
func formatSince(d time.Duration) string {
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.String()
}

// streamEnded is the line shown when a log stream ends with err.
func streamEnded(err error) string {
	if errors.Is(err, errStreamClosed) {
		return "log stream ended"
	}
	return "log stream ended: " + strings.TrimSpace(Clean(err.Error()))
}
