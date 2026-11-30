package ui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// pulsePanel is one panel of the Pulse dashboard, in navigation order.
type pulsePanel int

const (
	panelActors pulsePanel = iota
	panelWorkers
	panelCapacity
	panelAtespaces
	panelTemplates
	panelBusiest
	panelChanges
	numPanels
)

const (
	pulseGap      = 1  // cells between panels side by side
	pulseCols3    = 34 // narrowest a panel gets in three columns
	pulseCols2    = 28 // narrowest a panel gets in two columns
	pulseListMax  = 8  // most entries a list panel asks room for
	pulseMinList  = 3  // a list panel's least height, borders included
	pulseLabel    = 12 // "◐ suspending"
	pulseMaxName  = 24 // cells a name gets in a list panel
	pulseCountMin = 3  // cells a count gets
	// Sparkline floors: a count of actors or workers is drawn against at
	// least 1, a percentage against at least 10%.
	countFloor   = 1
	percentFloor = 10
)

// pulseItem is one line of a panel. key is what enter acts on; "" when the
// line cannot be selected.
type pulseItem struct {
	key    string
	ref    substrate.Ref                      // the actor, for a change
	filter string                             // the text "/" matches; "" = never filtered
	render func(width int, plain bool) string // a line at most width cells; plain = unstyled
}

// pulseTarget is what enter on the Pulse drills into.
type pulseTarget struct {
	panel pulsePanel
	key   string
	ref   substrate.Ref // the changed actor, for a change
}

// pulseBox is where a panel is drawn, in cells of the Pulse body.
type pulseBox struct {
	panel      pulsePanel
	x, y, w, h int
	open       bool // drawn without its bottom border, to save a row
}

// rows is how many lines of content the box holds.
func (b pulseBox) rows() int {
	if b.open {
		return max(b.h-1, 0)
	}
	return max(b.h-2, 0)
}

// pulseModel is the Pulse dashboard: counts, graphs and recent changes
// from the latest view and the history kates keeps since it started.
type pulseModel struct {
	theme   Theme
	hist    *substrate.History
	metrics bool // a metrics source is configured
	preview bool // --preview: calls allow the server's preview features

	view   substrate.View
	filter string

	focus  pulsePanel
	sel    [numPanels]int
	selKey [numPanels]string

	boxes []pulseBox // the layout of the last Fit
}

func newPulseModel(t Theme, h *substrate.History, metrics, preview bool) *pulseModel {
	return &pulseModel{theme: t, hist: h, metrics: metrics, preview: preview}
}

// SetView shows v with the "/" filter, keeping each panel's selection on
// the same entry when it is still there.
func (p *pulseModel) SetView(v substrate.View, filter string) {
	p.view, p.filter = v, filter
	p.reselect()
}

func (p *pulseModel) reselect() {
	for panel := range numPanels {
		keys := p.keys(panel)
		if k := p.selKey[panel]; k != "" {
			for i, key := range keys {
				if key == k {
					p.sel[panel] = i
				}
			}
		}
		p.sel[panel] = min(max(p.sel[panel], 0), max(len(keys)-1, 0))
		if p.sel[panel] < len(keys) {
			p.selKey[panel] = keys[p.sel[panel]]
		}
	}
}

// keys are the selectable entries of panel that the last Fit drew.
func (p *pulseModel) keys(panel pulsePanel) []string {
	var out []string
	items, _ := p.items(panel)
	limit := len(items)
	if b, ok := p.box(panel); ok {
		limit = len(visibleItems(items, b.rows()))
	}
	for _, it := range items[:min(limit, len(items))] {
		if it.key != "" {
			out = append(out, it.key)
		}
	}
	return out
}

func (p *pulseModel) box(panel pulsePanel) (pulseBox, bool) {
	for _, b := range p.boxes {
		if b.panel == panel {
			return b, true
		}
	}
	return pulseBox{}, false
}

// Fit lays the dashboard out at the size Render draws it, so navigation
// moves between the panels and rows on screen.
func (p *pulseModel) Fit(width, height int) {
	p.boxes = p.layout(width, height)
	p.reselect()
}

// Target is what enter drills into: the focused panel and its selected entry.
func (p *pulseModel) Target() (pulseTarget, bool) {
	switch p.focus {
	case panelWorkers, panelCapacity:
		return pulseTarget{panel: p.focus}, true
	}
	keys := p.keys(p.focus)
	if len(keys) == 0 {
		return pulseTarget{}, false
	}
	key := keys[min(p.sel[p.focus], len(keys)-1)]
	items, _ := p.items(p.focus)
	for _, it := range items {
		if it.key == key {
			return pulseTarget{panel: p.focus, key: key, ref: it.ref}, true
		}
	}
	return pulseTarget{}, false
}

// Cycle moves the focus to the next (d = 1) or previous (d = -1) panel.
func (p *pulseModel) Cycle(d int) {
	p.focus = pulsePanel((int(p.focus) + d + int(numPanels)) % int(numPanels))
}

// Move moves the row selection inside the focused panel by dy, or, at its
// first or last row and for dx, the focus to the panel next to it.
func (p *pulseModel) Move(dx, dy int) {
	if dy != 0 {
		keys := p.keys(p.focus)
		if n := p.sel[p.focus] + dy; len(keys) > 0 && n >= 0 && n < len(keys) {
			p.sel[p.focus] = n
			p.selKey[p.focus] = keys[n]
			return
		}
	}
	if next, ok := p.neighbour(dx, dy); ok {
		p.focus = next
	}
}

// neighbour is the panel next to the focused one in direction (dx, dy).
func (p *pulseModel) neighbour(dx, dy int) (pulsePanel, bool) {
	cur, ok := p.box(p.focus)
	if !ok {
		return 0, false
	}
	cx := cur.x + cur.w/2
	best, bestDist := pulseBox{}, -1
	for _, b := range p.boxes {
		if b.panel == cur.panel {
			continue
		}
		var dist int
		switch {
		case dx < 0 && b.y == cur.y && b.x < cur.x:
			dist = cur.x - b.x
		case dx > 0 && b.y == cur.y && b.x > cur.x:
			dist = b.x - cur.x
		case dy < 0 && b.y < cur.y:
			dist = (cur.y-b.y)*1000 + abs(b.x+b.w/2-cx)
		case dy > 0 && b.y > cur.y:
			dist = (b.y-cur.y)*1000 + abs(b.x+b.w/2-cx)
		default:
			continue
		}
		if bestDist < 0 || dist < bestDist {
			best, bestDist = b, dist
		}
	}
	return best.panel, bestDist >= 0
}

// pulseColumns is how many panels sit side by side in width cells.
func pulseColumns(width int) int {
	switch {
	case width >= 3*pulseCols3+2*pulseGap:
		return 3
	case width >= 2*pulseCols2+pulseGap:
		return 2
	}
	return 1
}

// layout places the panels in width×height: the six small panels in rows of
// up to three, then the changes feed across the full width with the rest of
// the height. List panels give up rows first when the height is short; when
// that is not enough, panels drop their bottom borders, the next panel's top
// border separating them.
func (p *pulseModel) layout(width, height int) []pulseBox {
	if width <= 0 || height <= 0 {
		return nil
	}
	// Closed boxes while the feed keeps three lines, then open boxes with
	// two, then with one.
	for _, try := range []struct{ borders, feed int }{{2, 3}, {1, 3}} {
		if boxes, ok := p.layoutBorders(width, height, try.borders, try.feed); ok {
			return boxes
		}
	}
	boxes, _ := p.layoutBorders(width, height, 1, 1)
	return boxes
}

// layoutBorders is layout with borders (2, or 1 for open boxes) rows of
// border per panel and at least feedRows lines of changes; false when even
// the least heights do not fit.
func (p *pulseModel) layoutBorders(width, height, borders, feedRows int) ([]pulseBox, bool) {
	open := borders == 1
	cols := pulseColumns(width)
	grid := []pulsePanel{panelActors, panelWorkers, panelCapacity, panelAtespaces, panelTemplates, panelBusiest}
	type row struct {
		panels   []pulsePanel
		want, lo int
	}
	var rows []row
	for i := 0; i < len(grid); i += cols {
		r := row{panels: grid[i:min(i+cols, len(grid))]}
		for _, panel := range r.panels {
			want, lo := p.wantHeight(panel)
			r.want, r.lo = max(r.want, want-2+borders), max(r.lo, lo-2+borders)
		}
		rows = append(rows, r)
	}
	minFeed := feedRows + borders
	total := minFeed
	for _, r := range rows {
		total += r.want
	}
	// Shrink the tallest row that can give up a line until everything fits.
	least := minFeed
	for _, r := range rows {
		least += r.lo
	}
	fits := least <= height
	for total > height {
		tallest := -1
		for i, r := range rows {
			if r.want > r.lo && (tallest < 0 || r.want > rows[tallest].want) {
				tallest = i
			}
		}
		if tallest < 0 {
			break
		}
		rows[tallest].want--
		total--
	}
	var out []pulseBox
	y := 0
	for _, r := range rows {
		x := 0
		boxW := (width - (cols-1)*pulseGap) / cols
		for i, panel := range r.panels {
			w := boxW
			if i == cols-1 {
				w = width - x // the last column takes the remainder
			}
			out = append(out, pulseBox{panel: panel, x: x, y: y, w: w, h: r.want, open: open})
			x += w + pulseGap
		}
		y += r.want
	}
	if rest := height - y; rest >= minFeed {
		out = append(out, pulseBox{panel: panelChanges, x: 0, y: y, w: width, h: rest, open: open})
	}
	return out, fits
}

// wantHeight is the height panel asks for and the least it can live with,
// borders included.
func (p *pulseModel) wantHeight(panel pulsePanel) (want, lo int) {
	items, _ := p.items(panel)
	switch panel {
	case panelAtespaces, panelTemplates, panelBusiest:
		return max(min(len(items), pulseListMax), 1) + 2, pulseMinList
	}
	return len(items) + 2, len(items) + 2
}

// visibleItems is what fits in height lines: every item, or the first
// height-1 and a "… N more" line.
func visibleItems(items []pulseItem, height int) []pulseItem {
	if height <= 0 {
		return nil
	}
	if len(items) <= height {
		return items
	}
	if height == 1 {
		return items[:1] // no room to say how many more
	}
	return items[:height-1]
}

// Render draws the dashboard in exactly height lines of width cells.
func (p *pulseModel) Render(width, height int, now time.Time) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	canvas := make([][]string, height) // each line as box segments
	segW := make([]int, height)
	for _, b := range p.layout(width, height) {
		lines := p.renderBox(b, now)
		for i, l := range lines {
			y := b.y + i
			if y >= height {
				break
			}
			if pad := b.x - segW[y]; pad > 0 {
				canvas[y] = append(canvas[y], strings.Repeat(" ", pad))
				segW[y] += pad
			}
			canvas[y] = append(canvas[y], l)
			segW[y] += b.w
		}
	}
	out := make([]string, height)
	for i, segs := range canvas {
		out[i] = fit(strings.Join(segs, ""), width)
	}
	return strings.Join(out, "\n")
}

// renderBox draws one panel in its box: a single border, heavy when the
// panel has the focus, with the title in the top border.
func (p *pulseModel) renderBox(b pulseBox, now time.Time) []string {
	t := p.theme
	focused := b.panel == p.focus
	h, v, tl, tr, bl, br := "─", "│", "┌", "┐", "└", "┘"
	if focused {
		h, v, tl, tr, bl, br = "━", "┃", "┏", "┓", "┗", "┛"
	}
	inner := max(b.w-2, 0)
	title := Truncate(p.title(b.panel), max(inner-3, 0))
	seg := ""
	if title != "" {
		seg = " " + title + " "
	}
	titleSt := t.title
	if focused {
		titleSt = t.current
	}
	top := t.border.Render(tl+h) + titleSt.Render(seg) + t.border.Render(strings.Repeat(h, max(inner-1-lipgloss.Width(seg), 0))+tr)
	if b.h == 1 {
		return []string{fit(top, b.w)}
	}
	lines := []string{fit(top, b.w)}
	body := p.body(b.panel, inner, b.rows(), focused, now)
	side := t.border.Render(v)
	for i := 0; i < b.rows(); i++ {
		l := ""
		if i < len(body) {
			l = fit(body[i], inner)
		}
		lines = append(lines, side+l+strings.Repeat(" ", max(inner-lipgloss.Width(l), 0))+side)
	}
	if b.open {
		return lines
	}
	return append(lines, t.border.Render(bl+strings.Repeat(h, inner)+br))
}

func (p *pulseModel) title(panel pulsePanel) string {
	switch panel {
	case panelActors:
		// Tags are counted here, in the title, so the layout keeps its rows.
		if note := p.tagsNote(); note != "" {
			return "actors · " + note
		}
		return "actors"
	case panelWorkers:
		return "workers"
	case panelCapacity:
		return "capacity"
	case panelAtespaces:
		return "actors by atespace"
	case panelTemplates:
		return "actors by template"
	case panelBusiest:
		if _, ok := p.usage(); ok {
			return "busiest workers · cpu"
		}
		return "busiest workers · actors"
	}
	// What kates itself has on, in the full-width title: the layout keeps
	// its rows, and changes keep theirs.
	title := "recent changes"
	if n := listening(p.view.Forwards); n == 1 {
		title += " · " + forwardMark + " 1 port forward"
	} else if n > 1 {
		title += fmt.Sprintf(" · %s %d port forwards", forwardMark, n)
	}
	if p.preview {
		title += " · preview on"
	}
	return title
}

// body draws a panel's lines inside its borders.
func (p *pulseModel) body(panel pulsePanel, width, height int, focused bool, now time.Time) []string {
	items, note := p.itemsAt(panel, now)
	if note != "" {
		var out []string
		for _, l := range strings.Split(ansi.Wrap(Clean(note), max(width-1, 1), ""), "\n") {
			out = append(out, p.theme.dim.Render(" "+Truncate(l, width-1)))
		}
		return out
	}
	vis := visibleItems(items, height)
	more := len(items) - len(vis)
	if len(vis) == height {
		more = 0 // no line left to say so
	}
	selKey := ""
	if focused {
		if keys := p.keys(panel); len(keys) > 0 {
			selKey = keys[min(p.sel[panel], len(keys)-1)]
		}
	}
	var out []string
	for _, it := range vis {
		if it.key != "" && it.key == selKey {
			l := fit(it.render(width, true), width)
			out = append(out, p.theme.selected.Render(l+strings.Repeat(" ", max(width-lipgloss.Width(l), 0))))
			selKey = "" // one selected line
			continue
		}
		out = append(out, it.render(width, false))
	}
	if more > 0 {
		out = append(out, p.theme.dim.Render(fit(fmt.Sprintf(" … %d more", more), width)))
	}
	return out
}

// items are a panel's lines, or a note to show in their place when its
// data cannot be listed.
func (p *pulseModel) items(panel pulsePanel) ([]pulseItem, string) {
	return p.itemsAt(panel, p.view.Taken)
}

func (p *pulseModel) itemsAt(panel pulsePanel, now time.Time) ([]pulseItem, string) {
	switch panel {
	case panelActors:
		if note := p.actorsNote(); note != "" {
			return nil, note
		}
		return p.actorItems(), ""
	case panelWorkers:
		if note := p.workersNote(); note != "" {
			return nil, note
		}
		return p.workerItems(), ""
	case panelCapacity:
		if note := p.workersNote(); note != "" {
			return nil, note
		}
		return p.capacityItems(), ""
	case panelAtespaces:
		if note := p.actorsNote(); note != "" {
			return nil, note
		}
		return p.filtered(p.atespaceItems()), ""
	case panelTemplates:
		if note := p.actorsNote(); note != "" {
			return nil, note
		}
		return p.filtered(p.templateItems()), ""
	case panelBusiest:
		if note := p.workersNote(); note != "" {
			return nil, note
		}
		return p.filtered(p.busiestItems()), ""
	}
	if note := p.actorsNote(); note != "" {
		return nil, note
	}
	return p.changeItems(now), ""
}

// actorsNote says why actors cannot be shown: they were never listed.
func (p *pulseModel) actorsNote() string {
	if a := p.view.Actors; a.Err != nil && len(a.Items) == 0 {
		return unavailableText("actors", a.Err, p.view.Atespace == "")
	}
	return ""
}

func (p *pulseModel) workersNote() string {
	if w := p.view.Workers; w.Err != nil && len(w.Items) == 0 {
		return unavailableText("workers", w.Err, false)
	}
	return ""
}

func (p *pulseModel) filtered(items []pulseItem) []pulseItem {
	if p.filter == "" {
		return items
	}
	f := strings.ToLower(Clean(p.filter))
	var out []pulseItem
	for _, it := range items {
		if strings.Contains(strings.ToLower(it.filter), f) {
			out = append(out, it)
		}
	}
	return out
}

// statLine is " label  count  graph": the label padded, the count right
// aligned in countW cells, the graph in the rest.
func statLine(label string, labelSt lipgloss.Style, count string, countW int, graph string, graphSt lipgloss.Style, width int, plain bool) string {
	head := " " + label + strings.Repeat(" ", max(pulseLabel-lipgloss.Width(label), 0))
	num := strings.Repeat(" ", max(countW-lipgloss.Width(count), 0)) + count
	room := max(width-lipgloss.Width(head)-1-countW-2-1, 0)
	graph = fit(graph, room)
	if plain {
		return fit(head+" "+num+"  "+graph, width)
	}
	return fit(labelSt.Render(head)+" "+num+"  "+graphSt.Render(graph), width)
}

// graphRoom is how many cells statLine leaves for the graph.
func graphRoom(width, countW int) int {
	return max(width-1-pulseLabel-1-countW-2-1, 0)
}

// series is the sparkline of m in at most cells, newest sample last.
func (p *pulseModel) series(m substrate.Metric, cells int, floor float64) string {
	return Sparkline(p.hist.Series(m), cells, floor)
}

var pulseStates = []substrate.ActorState{substrate.StateRunning, substrate.StateSuspended, substrate.StateCrashed}

var transitionalStates = []substrate.ActorState{substrate.StateResuming, substrate.StateSuspending, substrate.StateReverting, substrate.StateDeleting}

func (p *pulseModel) actorItems() []pulseItem {
	n := map[substrate.ActorState]int{}
	for _, a := range p.view.Actors.Items {
		n[a.State]++
	}
	states := append([]substrate.ActorState(nil), pulseStates...)
	for _, s := range transitionalStates {
		if n[s] > 0 {
			states = append(states, s)
		}
	}
	countW := pulseCountMin
	for _, s := range states {
		countW = max(countW, len(strconv.Itoa(n[s])))
	}
	var out []pulseItem
	for _, s := range states {
		s, count := s, n[s]
		metric, _ := substrate.StateMetric(s)
		st := p.theme.State(s)
		out = append(out, pulseItem{key: s.String(), render: func(width int, plain bool) string {
			label := Glyph(s) + " " + strings.ToLower(s.String())
			return statLine(label, st, strconv.Itoa(count), countW, p.series(metric, graphRoom(width, countW), countFloor), st, width, plain)
		}})
	}
	return out
}

// tagsNote is "tags 3 · 1 published" for the actors panel's title, or ""
// when tags could not be listed.
func (p *pulseModel) tagsNote() string {
	tags := p.view.Tags
	if tags.Err != nil && len(tags.Items) == 0 {
		return ""
	}
	pub := 0
	for _, t := range tags.Items {
		if t.Published {
			pub++
		}
	}
	return fmt.Sprintf("tags %d · %d published", len(tags.Items), pub)
}

func (p *pulseModel) workerItems() []pulseItem {
	n := map[substrate.WorkerState]int{}
	for _, w := range p.view.Workers.Items {
		n[w.State]++
	}
	rows := []struct {
		s     substrate.WorkerState
		label string
		st    lipgloss.Style
	}{
		{substrate.WorkerActive, "active", p.theme.green},
		{substrate.WorkerDraining, "draining", p.theme.yellow},
		{substrate.WorkerUnavailable, "unavail.", p.theme.red},
	}
	countW := pulseCountMin
	for _, r := range rows {
		countW = max(countW, len(strconv.Itoa(n[r.s])))
	}
	var out []pulseItem
	for _, r := range rows {
		r, count := r, n[r.s]
		metric, _ := substrate.WorkerMetric(r.s)
		out = append(out, pulseItem{render: func(width int, plain bool) string {
			return statLine(r.label, r.st, strconv.Itoa(count), countW, p.series(metric, graphRoom(width, countW), countFloor), r.st, width, plain)
		}})
	}
	if pools := p.view.Pools; pools.Err == nil && len(pools.Items) > 0 {
		var ready, desired int32
		for _, pl := range pools.Items {
			ready += pl.Ready
			desired += pl.Desired
		}
		text := fmt.Sprintf(" pools %d · %d/%d ready", len(pools.Items), ready, desired)
		// Not a row to select: the panel opens the workers table as a whole.
		out = append(out, pulseItem{render: func(width int, plain bool) string {
			if plain {
				return fit(text, width)
			}
			return p.theme.dim.Render(fit(text, width))
		}})
	}
	return out
}

// usage is the latest worker usage, when metrics can be shown.
func (p *pulseModel) usage() (map[string]substrate.Usage, bool) {
	u := p.view.Usage
	if !p.metrics || len(u.Items) == 0 {
		return nil, false
	}
	if _, _, ok := substrate.UsagePercent(p.view.Workers.Items, u.Items[0]); !ok {
		return nil, false
	}
	return u.Items[0], true
}

func (p *pulseModel) capacityItems() []pulseItem {
	var used, total int64
	for _, w := range p.view.Workers.Items {
		used += int64(w.Allocated.Actors)
		total += int64(w.Capacity.Actors)
	}
	slots := fmt.Sprintf("%d/%d", used, total)
	countW := max(pulseCountMin, len(slots))
	t := p.theme
	out := []pulseItem{{render: func(width int, plain bool) string {
		cells := graphRoom(width, countW)
		return statLine("slots", t.label, slots, countW, EighthBar(float64(used), float64(total), cells), t.cyan, width, plain)
	}}}
	usage, ok := p.usage()
	cpu, mem := 0.0, 0.0
	if ok {
		cpu, mem, _ = substrate.UsagePercent(p.view.Workers.Items, usage)
	}
	for _, r := range []struct {
		label  string
		pct    float64
		metric substrate.Metric
	}{{"cpu", cpu, substrate.MetricCPU}, {"mem", mem, substrate.MetricMem}} {
		r := r
		out = append(out, pulseItem{render: func(width int, plain bool) string {
			if !ok {
				return statLine(r.label, t.label, "—", countW, "metrics unavailable", t.dim, width, plain)
			}
			pct := fmt.Sprintf("%d%%", int(r.pct+0.5))
			return statLine(r.label, t.label, pct, countW, p.series(r.metric, graphRoom(width, countW), percentFloor), t.cyan, width, plain)
		}})
	}
	return out
}

// countEntry is one line of a list panel: a name, a value and its scale.
type countEntry struct {
	key, name string
	value     float64
	text      string // the value as shown
}

// listItems draws entries as " name  bar  value", the bar scaled to top, or
// to the largest value when top is 0.
func (p *pulseModel) listItems(entries []countEntry, top float64, barSt lipgloss.Style) []pulseItem {
	auto := top <= 0
	nameW, valW := 0, 0
	for _, e := range entries {
		if auto {
			top = max(top, e.value)
		}
		nameW = max(nameW, lipgloss.Width(e.name))
		valW = max(valW, lipgloss.Width(e.text))
	}
	nameW = min(nameW, pulseMaxName)
	var out []pulseItem
	for _, e := range entries {
		e := e
		out = append(out, pulseItem{key: e.key, filter: e.name, render: func(width int, plain bool) string {
			nw := min(nameW, max(width/2-2, 4))
			name := Truncate(e.name, nw)
			name += strings.Repeat(" ", max(nw-lipgloss.Width(name), 0))
			val := strings.Repeat(" ", max(valW-lipgloss.Width(e.text), 0)) + e.text
			bar := EighthBar(e.value, top, max(width-1-nw-2-2-valW-1, 0))
			if plain {
				return fit(" "+name+"  "+bar+"  "+val, width)
			}
			return fit(" "+p.theme.text.Render(name)+"  "+barSt.Render(bar)+"  "+val, width)
		}})
	}
	return out
}

// byCount sorts entries by value, largest first, then by name.
func byCount(entries []countEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].value != entries[j].value {
			return entries[i].value > entries[j].value
		}
		return entries[i].name < entries[j].name
	})
}

func (p *pulseModel) atespaceItems() []pulseItem {
	n := map[string]int{}
	for _, a := range p.view.Actors.Items {
		n[a.Atespace]++
	}
	if p.view.Atespace == "" {
		for _, s := range p.view.Atespaces.Items {
			if _, ok := n[s.Name]; !ok {
				n[s.Name] = 0
			}
		}
	}
	var entries []countEntry
	for name, c := range n {
		entries = append(entries, countEntry{key: name, name: Clean(name), value: float64(c), text: strconv.Itoa(c)})
	}
	byCount(entries)
	return p.listItems(entries, 0, p.theme.cyan)
}

func (p *pulseModel) templateItems() []pulseItem {
	n := map[substrate.Ref]int{}
	names := map[string]int{}
	for _, a := range p.view.Actors.Items {
		t := templateOf(a)
		if n[t] == 0 {
			names[t.Name]++
		}
		n[t]++
	}
	var entries []countEntry
	for ref, c := range n {
		name := ref.Name
		switch {
		case name == "":
			name = "—" // actors with no template
		case names[ref.Name] > 1:
			name = ref.String() // the same name in two atespaces
		}
		entries = append(entries, countEntry{key: ref.String(), name: Clean(name), value: float64(c), text: strconv.Itoa(c)})
	}
	byCount(entries)
	return p.listItems(entries, 0, p.theme.cyan)
}

// busiestItems rank workers by live CPU use when metrics are available, else
// by allocated actors over capacity.
func (p *pulseModel) busiestItems() []pulseItem {
	usage, live := p.usage()
	var entries []countEntry
	for _, w := range p.view.Workers.Items {
		e := countEntry{key: w.Name, name: Clean(w.Name)}
		switch {
		case live:
			u, ok := usage[w.Namespace+"/"+w.Pod]
			if !ok || w.Capacity.CPUMilli <= 0 {
				continue
			}
			e.value = float64(u.CPUMilli) * 100 / float64(w.Capacity.CPUMilli)
			e.text = fmt.Sprintf("%d%%", int(e.value+0.5))
		default:
			if w.Capacity.Actors > 0 {
				e.value = float64(w.Allocated.Actors) / float64(w.Capacity.Actors)
			}
			e.text = fmt.Sprintf("%d/%d", w.Allocated.Actors, w.Capacity.Actors)
		}
		entries = append(entries, e)
	}
	byCount(entries)
	top := 0.0 // the busiest worker
	if live {
		top = 100 // a percentage is drawn against all of it
	}
	return p.listItems(entries, top, p.theme.yellow)
}

// changeText is what an event says after the actor's name, plain.
func changeText(e substrate.Event) string {
	to := Glyph(e.To) + " " + e.To.String()
	switch e.Kind {
	case substrate.EventAdded:
		return "new · " + to
	case substrate.EventRemoved:
		return "removed · was " + e.From.String()
	case substrate.EventMoved:
		next := "—"
		if e.Assignment != nil {
			next = Clean(e.Assignment.Worker)
		}
		prev := Clean(e.PrevWorker)
		if prev == "" {
			prev = "—"
		}
		return "moved " + prev + " → " + next
	case substrate.EventCrashed:
		s := e.From.String() + " → " + to
		if msg := strings.TrimSpace(Clean(e.Message)); msg != "" {
			s += "  " + msg
		}
		return s
	}
	s := e.From.String() + " → " + to
	if a := e.Assignment; a != nil && (e.To == substrate.StateRunning || e.To == substrate.StateResuming) {
		s += "  on " + Clean(a.Pool) + "/" + Clean(a.Pod)
	}
	return s
}

// changeItems are the recent changes, newest first, with their age at now.
func (p *pulseModel) changeItems(now time.Time) []pulseItem {
	events := p.hist.Events()
	refW := 0
	for _, e := range events {
		refW = max(refW, lipgloss.Width(Clean(e.Actor.String())))
	}
	refW = min(refW, 2*pulseMaxName)
	var out []pulseItem
	for _, e := range events {
		e := e
		ref, text := Clean(e.Actor.String()), changeText(e)
		it := pulseItem{key: e.Actor.String() + "\x00" + strconv.FormatInt(e.At.UnixNano(), 10) + "\x00" + text, ref: e.Actor, filter: ref + " " + text}
		it.render = func(width int, plain bool) string {
			ago := formatAge(e.Age(now))
			ago += strings.Repeat(" ", max(4-len(ago), 0))
			rw := min(refW, max(width/2, 8))
			r := Truncate(ref, rw)
			r += strings.Repeat(" ", max(rw-lipgloss.Width(r), 0))
			line := " " + ago + "  " + r + "  " + text
			if plain {
				return fit(line, width)
			}
			st := p.theme.State(e.To)
			if e.Kind == substrate.EventRemoved {
				st = p.theme.dim
			}
			return fit(" "+p.theme.dim.Render(ago)+"  "+p.theme.text.Render(r)+"  "+st.Render(text), width)
		}
		out = append(out, it)
	}
	out = p.filtered(out)
	if len(out) == 0 {
		msg := "no matching changes"
		if p.filter == "" {
			msg = p.emptyFeed()
		}
		out = []pulseItem{{render: func(width int, plain bool) string {
			if plain {
				return Truncate(" "+msg, width)
			}
			return p.theme.dim.Render(Truncate(" "+msg, width))
		}}}
	}
	return out
}

// emptyFeed is the feed's text before any change: since when kates watched.
func (p *pulseModel) emptyFeed() string {
	since, ok := p.hist.Since()
	if !ok {
		return "no changes yet"
	}
	if p.hist.Rescoped() {
		return "no changes since the scope changed (" + since.Format("15:04") + ")"
	}
	return "no changes since kates started (" + since.Format("15:04") + ")"
}
