package ui

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	headerRows      = 7   // rows of the full header
	frameWidth      = 80  // narrower than this, the header collapses to one line
	frameHeight     = 24  // shorter than this, the header collapses to one line
	logoWidth       = 100 // narrower than this, the logo is never shown
	factLabelWidth  = 11  // "Substrate: "
	maxFactsWidth   = 48  // widest the facts block gets
	minFactsWidth   = 24
	maxAtespaceName = 16 // cells an atespace name gets in the header
	maxCrumb        = 24 // cells a breadcrumb gets
	columnSep       = 2  // cells between header columns
)

// logo is the header's ASCII art, drawn right-aligned.
var logo = []string{
	" _        _",
	"| |____ _| |_ ___ ___",
	"| / / _` |  _/ -_|_-<",
	"|_\\_\\__,_|\\__\\___/__/",
}

// frameInfo is what the header shows. Its strings are raw: renderHeader cleans them.
type frameInfo struct {
	Context, Identity, Atespace string
	ReadOnly                    bool
	Preview                     bool // --preview: calls allow the server's preview features
	Version, Substrate          string
	Counts                      string // "10 run · 3 susp · 1 crash"
	Status                      string // "⟳ 2s", "stale 12s", "disconnected", "token expired or rejected"
	Marked                      int
	Forwards                    int      // port forwards listening
	Atespaces                   []string // sorted; the first nine get digits 1-9; nil when they cannot be listed
}

// hint is one key hint and whether its key does something now.
type hint struct {
	Key, Label string
	Enabled    bool
}

// frame is the screen's row budget, top to bottom.
type frame struct {
	header int  // headerHeight
	prompt int  // the open command bar or filter input
	panel  int  // the bordered panel, borders included
	hints  int  // a hint line, when the header is collapsed
	full   bool // a logs view in full screen: only the panel and the notice row
}

// frameRows are the rows under the panel: crumbs and the notice.
const frameRows = 2

// frameLayout splits a width×height screen. Rendering and key handling (the
// logs pane's page size) both use it, so they always agree.
func frameLayout(width, height int, prompt bool) frame {
	f := frame{header: headerHeight(width, height)}
	if f.header == 0 {
		return f
	}
	if prompt {
		f.prompt = 1
	}
	if f.header == 1 {
		f.hints = 1
	}
	f.panel = max(height-f.header-f.prompt-f.hints-frameRows, 0)
	return f
}

// fullScreen is f for a logs view in full screen: no header, hints or
// crumbs, the panel over every row but the notice row, so a save or copy can
// still say what it did. A screen too small for the frame stays too small.
func (f frame) fullScreen(height int) frame {
	if f.header == 0 {
		return f
	}
	f.full, f.hints = true, 0
	f.panel = max(height-f.prompt-1, 0)
	return f
}

// inner is the panel's height inside its borders.
func (f frame) inner() int { return max(f.panel-2, 0) }

// headerHeight is the header's height: 7 rows, 1 row when the terminal is
// under 80×24, and 0 when it is under the 60×12 minimum.
func headerHeight(width, height int) int {
	switch {
	case width < minWidth || height < minHeight:
		return 0
	case width < frameWidth || height < frameHeight:
		return 1
	}
	return headerRows
}

// column is a block of header rows and the width it is padded to.
type column struct {
	rows  []string
	width int
}

func newColumn(rows []string) column {
	c := column{rows: rows}
	for _, r := range rows {
		c.width = max(c.width, lipgloss.Width(r))
	}
	return c
}

// renderHeader draws the seven-row header: facts, atespace shortcuts, key
// hints and the logo. It returns "" when width is too narrow for it; callers
// use headerHeight, which applies the same rule, to choose.
func renderHeader(t Theme, info frameInfo, hints []hint, width int) string {
	if width < frameWidth {
		return ""
	}
	var ates []column
	if info.Atespaces != nil {
		ates = atespaceColumns(t, info)
	}
	atesW := 0
	for _, c := range ates {
		atesW += c.width + columnSep
	}
	// The facts give way before the first hint column does.
	firstHints := hintColumns(t, hints, 1)
	minHints := 0
	if len(firstHints) > 0 {
		minHints = firstHints[0].width + columnSep
	}
	factsW := min(maxFactsWidth, max(width-atesW-minHints-columnSep, minFactsWidth))
	facts := newColumn(factRows(t, info, factsW))

	cols := append([]column{facts}, ates...)
	used := 0
	for _, c := range cols {
		used += c.width + columnSep
	}
	// Hint columns that do not fit are dropped from the right.
	n := (len(hints) + headerRows - 1) / headerRows
	var hcols []column
	for k := n; k >= 1; k-- {
		hcols = hintColumns(t, hints, k)
		if used+columnsWidth(hcols) <= width {
			break
		}
	}
	cols = append(cols, hcols...)
	used += columnsWidth(hcols)

	showLogo := width >= logoWidth && used+columnSep+logoCells() <= width
	lines := make([]string, headerRows)
	for i := range lines {
		var sb strings.Builder
		for k, c := range cols {
			if k > 0 {
				sb.WriteString(strings.Repeat(" ", columnSep))
			}
			cell := ""
			if i < len(c.rows) {
				cell = c.rows[i]
			}
			sb.WriteString(cell)
			if k < len(cols)-1 || showLogo {
				sb.WriteString(strings.Repeat(" ", max(c.width-lipgloss.Width(cell), 0)))
			}
		}
		line := sb.String()
		if showLogo && i < len(logo) {
			art := logo[i] + strings.Repeat(" ", logoCells()-lipgloss.Width(logo[i]))
			line += strings.Repeat(" ", max(width-lipgloss.Width(line)-logoCells(), 0)) + t.logo.Render(art)
		}
		lines[i] = fit(strings.TrimRight(line, " "), width)
	}
	return strings.Join(lines, "\n")
}

func logoCells() int {
	w := 0
	for _, l := range logo {
		w = max(w, lipgloss.Width(l))
	}
	return w
}

func columnsWidth(cols []column) int {
	w := 0
	for _, c := range cols {
		w += c.width + columnSep
	}
	return w
}

// factRows are the labelled facts, each cut to width cells.
func factRows(t Theme, info frameInfo, width int) []string {
	valueW := max(width-factLabelWidth, 1)
	flag := " [RW]"
	if info.ReadOnly {
		flag = " [RO]"
	}
	if info.Preview {
		flag += " [preview]"
	}
	scope := info.Atespace
	if Clean(scope) == "" {
		scope = "all"
	}
	actors := Clean(info.Counts)
	if info.Marked > 0 {
		actors += " · " + strconv.Itoa(info.Marked) + " marked"
	}
	if info.Forwards > 0 {
		actors += " · " + forwardMark + " " + strconv.Itoa(info.Forwards)
	}
	value := func(s string) string { return t.value.Render(Truncate(s, valueW)) }
	status := t.value.Render(Truncate(info.Status, valueW))
	if ansi.Strip(info.Status) != info.Status {
		status = fit(info.Status, valueW) // already styled by its kind
	}
	rows := []struct{ label, value string }{
		{"Context:", t.value.Render(Truncate(info.Context, max(valueW-len(flag), 1)) + flag)},
		{"Identity:", value(info.Identity)},
		{"Atespace:", value(scope)},
		{"Kates:", value(info.Version)},
		{"Substrate:", value(info.Substrate)},
		{"Actors:", value(actors)},
		{"Status:", status},
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = t.label.Render(r.label+strings.Repeat(" ", factLabelWidth-len(r.label))) + r.value
	}
	return out
}

// atespaceColumns are "<0> all" and the first nine atespaces with their
// digits, in columns as tall as the header; the current scope is highlighted.
func atespaceColumns(t Theme, info frameInfo) []column {
	type entry struct{ digit, name, raw string }
	entries := []entry{{"0", "all", ""}}
	for i, a := range info.Atespaces {
		if i == 9 {
			break
		}
		entries = append(entries, entry{strconv.Itoa(i + 1), Truncate(a, maxAtespaceName), a})
	}
	var cols []column
	for start := 0; start < len(entries); start += headerRows {
		var rows []string
		for _, e := range entries[start:min(start+headerRows, len(entries))] {
			name := e.name
			if e.raw == info.Atespace {
				name = t.current.Render(name)
			}
			rows = append(rows, t.digit.Render("<"+e.digit+">")+" "+name)
		}
		cols = append(cols, newColumn(rows))
	}
	return cols
}

// visibleHints keeps the hints that fit in n slots, dropping from the end but
// always keeping the help hint.
func visibleHints(hs []hint, n int) []hint {
	if len(hs) <= n {
		return hs
	}
	var help *hint
	var rest []hint
	for i := range hs {
		if hs[i].Key == "?" {
			help = &hs[i]
		} else {
			rest = append(rest, hs[i])
		}
	}
	if help == nil {
		return rest[:n]
	}
	return append(append([]hint(nil), rest[:max(n-1, 0)]...), *help)
}

// hintColumns lays out at most k columns of hints, filled column by column.
func hintColumns(t Theme, hs []hint, k int) []column {
	hs = visibleHints(hs, k*headerRows)
	var cols []column
	for start := 0; start < len(hs); start += headerRows {
		var rows []string
		for _, h := range hs[start:min(start+headerRows, len(hs))] {
			rows = append(rows, renderHint(t, h))
		}
		cols = append(cols, newColumn(rows))
	}
	return cols
}

// renderHint draws "<key> Label", the key in the key colour, or all of it
// dimmed when the key does nothing now.
func renderHint(t Theme, h hint) string {
	k := "<" + h.Key + ">"
	if !h.Enabled {
		return t.dim.Render(k + " " + h.Label)
	}
	return t.key.Render(k) + " " + h.Label
}

// renderHintLine draws hints on one line for the collapsed header, dropping
// hints from the right, but never the help hint, until they fit.
func renderHintLine(t Theme, hs []hint, width int) string {
	for n := len(hs); n > 0; n-- {
		vis := visibleHints(hs, n)
		parts := make([]string, len(vis))
		for i, h := range vis {
			parts[i] = renderHint(t, h)
		}
		if line := strings.Join(parts, " "); lipgloss.Width(line) <= width || n == 1 {
			return fit(line, width)
		}
	}
	return ""
}

// panelTitle is the panel's title: "floor(all)[14]", "workers[3]", with
// " </filter>" when a filter is set.
func panelTitle(view, scope string, count int, filter string) string {
	s := view
	if scope = Clean(scope); scope != "" {
		s += "(" + scope + ")"
	}
	s += "[" + strconv.Itoa(count) + "]"
	if filter = Clean(filter); filter != "" {
		s += " </" + filter + ">"
	}
	return s
}

// renderPanel draws body in a single-line border exactly width×height, with
// title centred in the top border; body lines are cut or padded to fit.
func renderPanel(t Theme, title, body string, width, height int) string {
	if width < 2 || height <= 0 {
		return ""
	}
	inner := width - 2
	title = Truncate(title, max(inner-2, 0))
	seg := ""
	if title != "" {
		seg = " " + title + " "
	}
	left := (inner - lipgloss.Width(seg)) / 2
	right := inner - lipgloss.Width(seg) - left
	lines := []string{t.border.Render("┌"+strings.Repeat("─", left)) + t.title.Render(seg) + t.border.Render(strings.Repeat("─", right)+"┐")}
	if height == 1 {
		return lines[0]
	}
	var rows []string
	if body != "" {
		rows = strings.Split(body, "\n")
	}
	side := t.border.Render("│")
	for i := 0; i < height-2; i++ {
		l := ""
		if i < len(rows) {
			l = fit(rows[i], inner)
		}
		lines = append(lines, side+l+strings.Repeat(" ", max(inner-lipgloss.Width(l), 0))+side)
	}
	lines = append(lines, t.border.Render("└"+strings.Repeat("─", inner)+"┘"))
	return strings.Join(lines, "\n")
}

// renderCrumbs draws the navigation stack as chips: " <floor> <actors>".
func renderCrumbs(t Theme, crumbs []string, width int) string {
	var sb strings.Builder
	for i, c := range crumbs {
		st := t.crumb
		if i == len(crumbs)-1 {
			st = t.crumbEnd
		}
		sb.WriteString(" " + st.Render("<"+Truncate(c, maxCrumb)+">"))
	}
	return fit(sb.String(), width)
}
