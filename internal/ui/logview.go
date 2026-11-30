package ui

import (
	"hash/fnv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

const (
	maxContainerCells = 24 // cells a container name gets in a log line's prefix
	minWrapText       = 16 // narrower text column than this, continuation rows are not indented
	logTimeFormat     = "15:04:05.000"
	hScrollStep       = 8 // cells ← and → move an unwrapped logs view
)

// logRanges are the time ranges 2-6 pick in the logs view, as k9s's.
var logRanges = map[string]time.Duration{
	"2": time.Minute, "3": 5 * time.Minute, "4": 15 * time.Minute, "5": 30 * time.Minute, "6": time.Hour,
}

// logKind is what a line of the logs view is.
type logKind uint8

const (
	logText logKind = iota // a line of the stream
	logNote                // kates's own note in the stream: "— stream restarted —"
	logMark                // a mark the operator set with m
)

// logLevel is a line's severity, as its text names it.
type logLevel uint8

const (
	levelNone logLevel = iota
	levelTrace
	levelDebug
	levelInfo
	levelWarn
	levelError
	levelFatal
)

// spanKind is how a piece of a log line is coloured.
type spanKind uint8

const (
	spanKey     spanKind = iota // a JSON or logfmt key
	spanString                  // a JSON string or quoted logfmt value
	spanNumber                  // a number
	spanLiteral                 // true, false, null
	spanPunct                   // JSON punctuation and logfmt's =
	spanLevel                   // the level token
)

// span colours body[start:end].
type span struct {
	start, end int
	kind       spanKind
}

// logPos is a row of the logs view: row (from 0) of the line numbered seq,
// numbered from the first line the view ever kept.
type logPos struct{ seq, row int }

func (p logPos) before(q logPos) bool {
	return p.seq < q.seq || p.seq == q.seq && p.row < q.row
}

// logEntry is a line of the logs view with what drawing it needs, worked
// out once when it arrives: drawing only cuts and colours it.
type logEntry struct {
	substrate.LogLine
	kind      logKind
	body      string // Text, cleaned: safe to draw
	bodyW     int    // body's width in cells
	container string // Container, cleaned and cut
	level     logLevel
	spans     []span // sorted, not overlapping

	// The rows body wraps into, for wrapKey.
	wrapKey [2]int
	starts  []int
}

// newLogEntry prepares l for drawing.
func newLogEntry(l substrate.LogLine, kind logKind) logEntry {
	e := logEntry{LogLine: l, kind: kind}
	if l.Err != nil {
		e.body = streamEnded(l.Err)
	} else {
		e.body = Clean(l.Text)
	}
	e.bodyW = ansi.StringWidth(e.body)
	if c := Clean(l.Container); c != "" {
		e.container = Truncate(c, maxContainerCells)
	}
	if kind == logText && l.Err == nil {
		e.level, e.spans = highlight(e.body)
	}
	return e
}

// highlight finds the level and the coloured pieces of a cleaned line: a
// JSON object's keys, strings, numbers and literals; logfmt keys and values
// elsewhere; and the level, from a "level" (or "lvl", "severity") field or,
// failing that, the first upper-case level word.
func highlight(s string) (logLevel, []span) {
	if t := strings.TrimSpace(s); strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
		return highlightJSON(s)
	}
	lv, spans := highlightLogfmt(s)
	if lv != levelNone {
		return lv, spans
	}
	if lv, at, end := plainLevel(s); lv != levelNone {
		return lv, insertSpan(spans, span{at, end, spanLevel})
	}
	return levelNone, spans
}

// insertSpan adds sp to sorted spans that do not overlap it.
func insertSpan(spans []span, sp span) []span {
	i := 0
	for i < len(spans) && spans[i].start < sp.start {
		i++
	}
	for _, o := range spans {
		if o.start < sp.end && sp.start < o.end {
			return spans // already coloured: a logfmt key or value
		}
	}
	return append(spans[:i], append([]span{sp}, spans[i:]...)...)
}

// levelKeys are the field names a level is read from.
var levelKeys = map[string]bool{"level": true, "lvl": true, "severity": true}

// parseLevel reads a level name, in any case.
func parseLevel(s string) logLevel {
	switch strings.ToLower(s) {
	case "trace":
		return levelTrace
	case "debug", "dbg":
		return levelDebug
	case "info", "inf", "notice":
		return levelInfo
	case "warn", "warning", "wrn":
		return levelWarn
	case "error", "err", "eror":
		return levelError
	case "fatal", "panic", "crit", "critical", "alert", "emerg", "emergency":
		return levelFatal
	}
	return levelNone
}

// plainLevels are the words that give a plain-text line its level.
var plainLevels = map[string]logLevel{
	"TRACE": levelTrace, "DEBUG": levelDebug, "INFO": levelInfo, "WARN": levelWarn, "WARNING": levelWarn,
	"ERROR": levelError, "ERR": levelError, "FATAL": levelFatal,
}

// plainLevel finds the first upper-case level word in s, standing alone
// (not part of a longer word), and its byte range.
func plainLevel(s string) (logLevel, int, int) {
	isWord := func(b byte) bool {
		return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_'
	}
	for i := 0; i < len(s); {
		if !isWord(s[i]) {
			i++
			continue
		}
		j := i
		for j < len(s) && isWord(s[j]) {
			j++
		}
		if lv, ok := plainLevels[s[i:j]]; ok {
			return lv, i, j
		}
		i = j
	}
	return levelNone, 0, 0
}

// highlightJSON colours a JSON object's tokens. It never fails: text that
// is not quite JSON is coloured as far as it reads like it.
func highlightJSON(s string) (logLevel, []span) {
	var spans []span
	lv := levelNone
	levelNext := false // the last key was a level key
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			j = min(j+1, len(s))
			k := j
			for k < len(s) && s[k] == ' ' {
				k++
			}
			if k < len(s) && s[k] == ':' {
				spans = append(spans, span{i, j, spanKey})
				levelNext = levelKeys[strings.ToLower(strings.Trim(s[i:j], `"`))]
				i = j
				continue
			}
			kind := spanString
			if levelNext && lv == levelNone {
				if l := parseLevel(strings.Trim(s[i:j], `"`)); l != levelNone {
					lv, kind = l, spanLevel
				}
			}
			spans = append(spans, span{i, j, kind})
			levelNext = false
			i = j
		case c == '-' || c >= '0' && c <= '9':
			j := i + 1
			for j < len(s) && strings.IndexByte("0123456789.eE+-", s[j]) >= 0 {
				j++
			}
			spans = append(spans, span{i, j, spanNumber})
			levelNext = false
			i = j
		case strings.HasPrefix(s[i:], "true") || strings.HasPrefix(s[i:], "null"):
			spans = append(spans, span{i, i + 4, spanLiteral})
			levelNext = false
			i += 4
		case strings.HasPrefix(s[i:], "false"):
			spans = append(spans, span{i, i + 5, spanLiteral})
			levelNext = false
			i += 5
		case strings.IndexByte("{}[]:,", c) >= 0:
			spans = append(spans, span{i, i + 1, spanPunct})
			i++
		default:
			i++
		}
	}
	return lv, spans
}

// highlightLogfmt colours the key=value pairs of a line: keys, quoted
// values and numbers, and the value of a level key.
func highlightLogfmt(s string) (logLevel, []span) {
	var spans []span
	lv := levelNone
	isKey := func(b byte, first bool) bool {
		alpha := b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b == '_'
		return alpha || !first && (b >= '0' && b <= '9' || b == '.' || b == '-' || b == '/')
	}
	for i := 0; i < len(s); {
		if (i > 0 && s[i-1] != ' ') || !isKey(s[i], true) {
			i++
			continue
		}
		j := i + 1
		for j < len(s) && isKey(s[j], false) {
			j++
		}
		if j >= len(s) || s[j] != '=' {
			i = j
			continue
		}
		key := s[i:j]
		spans = append(spans, span{i, j, spanKey}, span{j, j + 1, spanPunct})
		v := j + 1
		end := v
		quoted := v < len(s) && s[v] == '"'
		if quoted {
			end = v + 1
			for end < len(s) && s[end] != '"' {
				if s[end] == '\\' {
					end++
				}
				end++
			}
			end = min(end+1, len(s))
		} else {
			for end < len(s) && s[end] != ' ' {
				end++
			}
		}
		val := s[v:end]
		switch {
		case end == v:
		case levelKeys[strings.ToLower(key)] && lv == levelNone && parseLevel(strings.Trim(val, `"`)) != levelNone:
			lv = parseLevel(strings.Trim(val, `"`))
			spans = append(spans, span{v, end, spanLevel})
		case quoted:
			spans = append(spans, span{v, end, spanString})
		case isNumber(val):
			spans = append(spans, span{v, end, spanNumber})
		}
		i = end
	}
	return lv, spans
}

// isNumber reports whether s is a plain decimal number.
func isNumber(s string) bool {
	digits := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			digits++
		case c == '-' && i == 0, c == '.':
		default:
			return false
		}
	}
	return digits > 0
}

// cutRows splits s into rows of at most first cells, then rest cells each,
// between grapheme clusters, and returns each row's starting byte. There is
// always one row, even for "". A cluster wider than a row gets a row alone.
func cutRows(s string, first, rest int) []int {
	starts := []int{0}
	limit, col := max(first, 1), 0
	for i := 0; i < len(s); {
		g, w := ansi.FirstGraphemeCluster(s[i:], ansi.GraphemeWidth)
		if len(g) == 0 {
			break
		}
		if col+w > limit && col > 0 {
			starts = append(starts, i)
			limit, col = max(rest, 1), 0
		}
		col += w
		i += len(g)
	}
	return starts
}

// window finds the part of s in cells [left, left+width): its byte range,
// and the cells of padding a wide cluster cut at the left edge leaves.
func window(s string, left, width int) (a, b, pad int) {
	col, i := 0, 0
	for i < len(s) && col < left {
		g, w := ansi.FirstGraphemeCluster(s[i:], ansi.GraphemeWidth)
		if len(g) == 0 {
			break
		}
		col += w
		i += len(g)
	}
	pad = max(col-left, 0)
	a, col = i, pad
	for i < len(s) {
		g, w := ansi.FirstGraphemeCluster(s[i:], ansi.GraphemeWidth)
		if len(g) == 0 || col+w > width {
			break
		}
		col += w
		i += len(g)
	}
	return a, i, pad
}

// containerStyle is the stable colour of a container's name.
func (t Theme) containerStyle(name string) lipgloss.Style {
	if len(t.containers) == 0 {
		return lipgloss.Style{}
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return t.containers[h.Sum32()%uint32(len(t.containers))]
}

// lineStyle is the colour of a log line's uncoloured text: tinted by level.
func (t Theme) lineStyle(lv logLevel) lipgloss.Style {
	switch lv {
	case levelError, levelFatal:
		return t.logErrLine
	case levelWarn:
		return t.logWarnLine
	case levelDebug, levelTrace:
		return t.logDebugLine
	}
	return t.logBody
}

// levelStyle is the colour of a level token.
func (t Theme) levelStyle(lv logLevel) lipgloss.Style {
	switch lv {
	case levelTrace:
		return t.lvlTrace
	case levelDebug:
		return t.lvlDebug
	case levelInfo:
		return t.lvlInfo
	case levelWarn:
		return t.lvlWarn
	case levelError:
		return t.lvlError
	case levelFatal:
		return t.lvlFatal
	}
	return t.logBody
}

func (t Theme) spanStyle(k spanKind, lv logLevel) lipgloss.Style {
	switch k {
	case spanKey:
		return t.logKey
	case spanString:
		return t.logString
	case spanNumber:
		return t.logNumber
	case spanLiteral:
		return t.logLiteral
	case spanPunct:
		return t.logPunct
	}
	return t.levelStyle(lv)
}

// paint draws e.body[a:b] in its colours.
func (t Theme) paint(e *logEntry, a, b int) string {
	var sb strings.Builder
	base := t.lineStyle(e.level)
	pos := a
	for _, sp := range e.spans {
		if sp.end <= a {
			continue
		}
		if sp.start >= b {
			break
		}
		s, end := max(sp.start, a), min(sp.end, b)
		if s > pos {
			sb.WriteString(base.Render(e.body[pos:s]))
		}
		sb.WriteString(t.spanStyle(sp.kind, e.level).Render(e.body[s:end]))
		pos = end
	}
	if pos < b {
		sb.WriteString(base.Render(e.body[pos:b]))
	}
	return sb.String()
}

// prefix is a text line's time and container, styled.
func (m *viewerModel) prefix(e *logEntry) string {
	if e.kind != logText || e.Err != nil {
		return ""
	}
	var s string
	if m.logTimes && !e.Time.IsZero() {
		s += m.theme.logTime.Render(e.Time.Format(logTimeFormat)) + " "
	}
	if e.container != "" {
		s += m.theme.containerStyle(e.container).Render(e.container) + " "
	}
	return s
}

// prefixWidth is the width of e's prefix in cells.
func (m *viewerModel) prefixWidth(e *logEntry) int {
	if e.kind != logText || e.Err != nil {
		return 0
	}
	w := 0
	if m.logTimes && !e.Time.IsZero() {
		w += len(logTimeFormat) + 1
	}
	if e.container != "" {
		w += lipgloss.Width(e.container) + 1
	}
	return w
}

// textWidths are the cells e's text gets on its first row and on each
// continuation row, and the indent of a continuation row, in a pane width
// cells wide.
func (m *viewerModel) textWidths(e *logEntry, width int) (first, rest, indent int) {
	p := m.prefixWidth(e)
	if width-p >= minWrapText {
		indent = p
	}
	return max(width-p, 1), max(width-indent, 1), indent
}

// rowStarts are the rows e's body wraps into in a pane width cells wide.
func (m *viewerModel) rowStarts(e *logEntry, width int) []int {
	first, rest, _ := m.textWidths(e, width)
	if key := [2]int{first, rest}; e.starts == nil || e.wrapKey != key {
		e.wrapKey, e.starts = key, cutRows(e.body, first, rest)
	}
	return e.starts
}

// rowsOf is how many rows line i takes in a pane width cells wide.
func (m *viewerModel) rowsOf(i, width int) int {
	e := &m.logLines[i]
	if !m.logWrap || e.kind != logText || e.Err != nil {
		return 1
	}
	return len(m.rowStarts(e, width))
}

// tailTop is the top row of a view of height rows showing the newest row
// at its bottom; the first row when every line fits.
func (m *viewerModel) tailTop(width, height int) logPos {
	need := max(height, 1)
	for i := len(m.logLines) - 1; i >= 0; i-- {
		r := m.rowsOf(i, width)
		if r >= need {
			return logPos{m.logBase + i, r - need}
		}
		need -= r
	}
	return logPos{m.logBase, 0}
}

// logTopRow is the view's top row: the tail's when autoscrolling, else
// where it was left, kept inside the lines there are.
func (m *viewerModel) logTopRow(width, height int) logPos {
	tail := m.tailTop(width, height)
	if m.logFollow {
		return tail
	}
	p := m.logTop
	if p.seq < m.logBase {
		p = logPos{m.logBase, 0}
	}
	if i := p.seq - m.logBase; i < len(m.logLines) {
		p.row = min(p.row, m.rowsOf(i, width)-1)
	}
	if tail.before(p) {
		return tail
	}
	return p
}

// moveRows moves p by n rows (negative is up), stopping at the first and
// last rows.
func (m *viewerModel) moveRows(p logPos, n, width int) logPos {
	if len(m.logLines) == 0 {
		return logPos{m.logBase, 0}
	}
	for ; n < 0; n++ {
		switch {
		case p.row > 0:
			p.row--
		case p.seq > m.logBase:
			p.seq--
			p.row = m.rowsOf(p.seq-m.logBase, width) - 1
		default:
			return p
		}
	}
	for ; n > 0; n-- {
		i := p.seq - m.logBase
		switch {
		case p.row+1 < m.rowsOf(i, width):
			p.row++
		case i+1 < len(m.logLines):
			p.seq, p.row = p.seq+1, 0
		default:
			return p
		}
	}
	return p
}

// ScrollLogs moves the logs view by n rows (negative is up, towards older
// lines) in a pane width cells wide with height rows of lines. Scrolling up
// turns autoscroll off; scrolling down to the newest row turns it back on.
func (m *viewerModel) ScrollLogs(n, width, height int) {
	p := m.moveRows(m.logTopRow(width, height), n, width)
	if n < 0 {
		m.logTop, m.logFollow = p, false
		return
	}
	if !p.before(m.tailTop(width, height)) {
		m.logFollow = true
		return
	}
	m.logTop = p
}

// LogsHead shows the oldest line, autoscroll off.
func (m *viewerModel) LogsHead() {
	m.logTop, m.logFollow = logPos{m.logBase, 0}, false
}

// LogsTail shows the newest line and turns autoscroll on.
func (m *viewerModel) LogsTail() { m.logFollow = true }

// ToggleAutoscroll turns autoscroll off, holding the view where it is, or on,
// jumping to the newest line.
func (m *viewerModel) ToggleAutoscroll(width, height int) {
	if m.logFollow {
		m.logTop = m.logTopRow(width, height)
	}
	m.logFollow = !m.logFollow
}

// ToggleWrap switches wrapping long lines; unwrapped, a view scrolled to the
// right starts at the left again.
func (m *viewerModel) ToggleWrap() {
	m.logWrap = !m.logWrap
	m.logLeft = 0
}

// ToggleTimestamps switches the time column.
func (m *viewerModel) ToggleTimestamps() { m.logTimes = !m.logTimes }

// ToggleFullScreen switches the logs view between the panel and the whole
// terminal.
func (m *viewerModel) ToggleFullScreen() { m.logFull = !m.logFull }

// maxLeft is how far right the unwrapped view can scroll: until the widest
// shown line's end is in view.
func (m *viewerModel) maxLeft(width, height int) int {
	most := 0
	p := m.logTopRow(width, height)
	for i := p.seq - m.logBase; i >= 0 && i < len(m.logLines) && i < p.seq-m.logBase+height; i++ {
		e := &m.logLines[i]
		if e.kind != logText || e.Err != nil {
			continue
		}
		// Scrolled left cells, the text shows from cell left+1 (a "…" marks
		// the cut) to cell left+first, so its end shows at bodyW-first.
		if first, _, _ := m.textWidths(e, width); e.bodyW > first {
			most = max(most, e.bodyW-first)
		}
	}
	return most
}

// ScrollLogsRight moves an unwrapped logs view n cells right (negative is
// left); a wrapped view has nothing to the side.
func (m *viewerModel) ScrollLogsRight(n, width, height int) {
	if m.logWrap {
		return
	}
	m.logLeft = min(max(m.logLeft+n, 0), m.maxLeft(width, height))
}

// ClearLogs empties the logs view; the stream goes on.
func (m *viewerModel) ClearLogs() {
	m.logBase += len(m.logLines)
	m.logLines, m.logLeft = nil, 0
	m.logTop = logPos{m.logBase, 0}
}

// MarkLogs adds a mark at the newest line: a rule with the time.
func (m *viewerModel) MarkLogs(at time.Time) {
	m.pushLog(newLogEntry(substrate.LogLine{Time: at}, logMark))
}

// logIndicator is the bar over the lines: each toggle and whether it is on.
func (m *viewerModel) logIndicator(width int) string {
	t := m.theme
	var parts []string
	for _, x := range []struct {
		label string
		on    bool
	}{{"Autoscroll", m.logFollow}, {"FullScreen", m.logFull}, {"Timestamps", m.logTimes}, {"Wrap", m.logWrap}} {
		v := t.dim.Render("Off")
		if x.on {
			v = t.logOn.Render("On")
		}
		parts = append(parts, t.logLabel.Render(x.label+":")+v)
	}
	return fit(strings.Join(parts, "  "), width)
}

// renderLogLines draws height rows of lines from the view's top row.
func (m *viewerModel) renderLogLines(width, height int) []string {
	var out []string
	p := m.logTopRow(width, height)
	left := 0
	if !m.logWrap {
		left = min(m.logLeft, m.maxLeft(width, height))
	}
	for i := p.seq - m.logBase; i < len(m.logLines) && len(out) < height; i++ {
		rows := m.renderEntry(&m.logLines[i], width, left)
		if i == p.seq-m.logBase {
			rows = rows[min(p.row, len(rows)-1):]
		}
		out = append(out, rows[:min(len(rows), height-len(out))]...)
	}
	return out
}

// renderEntry draws e's rows in a pane width cells wide, with an unwrapped
// line's text scrolled left cells.
func (m *viewerModel) renderEntry(e *logEntry, width, left int) []string {
	t := m.theme
	switch {
	case e.Err != nil:
		return []string{t.red.Render(fit(e.body, width))}
	case e.kind == logNote:
		return []string{t.dim.Render(fit(e.body, width))}
	case e.kind == logMark:
		head := "── mark " + e.Time.Format(logTimeFormat) + " "
		return []string{t.logMark.Render(fit(head+strings.Repeat("─", max(width-lipgloss.Width(head), 0)), width))}
	}
	pre := m.prefix(e)
	first, _, indent := m.textWidths(e, width)
	if m.logWrap {
		starts := m.rowStarts(e, width)
		rows := make([]string, len(starts))
		for k, a := range starts {
			b := len(e.body)
			if k+1 < len(starts) {
				b = starts[k+1]
			}
			lead := pre
			if k > 0 {
				lead = strings.Repeat(" ", indent)
			}
			rows[k] = fit(lead+t.paint(e, a, b), width)
		}
		return rows
	}
	// One row: the text from cell left, with "…" where it is cut.
	var sb strings.Builder
	sb.WriteString(pre)
	avail, from := first, left
	if left > 0 {
		sb.WriteString(t.dim.Render("…"))
		avail, from = avail-1, from+1
	}
	cutRight := e.bodyW > from+avail
	if cutRight {
		avail--
	}
	a, b, pad := window(e.body, from, max(avail, 0))
	sb.WriteString(strings.Repeat(" ", pad))
	sb.WriteString(t.paint(e, a, b))
	if cutRight {
		got := ansi.StringWidth(e.body[a:b]) + pad
		sb.WriteString(strings.Repeat(" ", max(avail-got, 0)))
		sb.WriteString(t.dim.Render("…"))
	}
	return []string{fit(sb.String(), width)}
}

// logPlain is the view's lines as plain text, for saving and copying: each
// line's time (RFC 3339), container and text, without colour.
func (m *viewerModel) logPlain() string {
	var sb strings.Builder
	for i := range m.logLines {
		e := &m.logLines[i]
		switch {
		case e.kind == logMark:
			sb.WriteString("-- mark " + e.Time.Format(time.RFC3339Nano) + " --")
		case e.Err != nil, e.kind == logNote:
			sb.WriteString(e.body)
		default:
			if !e.Time.IsZero() {
				sb.WriteString(e.Time.Format(time.RFC3339Nano) + " ")
			}
			if e.container != "" {
				sb.WriteString(e.container + " ")
			}
			sb.WriteString(e.body)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}
