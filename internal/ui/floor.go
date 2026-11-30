package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

const (
	defaultFloorWidth  = 120
	defaultFloorHeight = 30
	barCells           = 5
	shelfLabelWidth    = 9  // "crashed  " and "parked   "
	minBoxInner        = 24 // narrowest a box is made to fit more boxes side by side
)

// cellPos is where an actor cell sits in the last rendered floor body.
type cellPos struct{ x, y int }

// floorModel is the Floor screen: worker boxes, the shelf and the selection.
type floorModel struct {
	theme  Theme
	view   substrate.View
	floor  Floor
	order  []substrate.Ref
	actors map[substrate.Ref]substrate.Actor

	sel    substrate.Ref
	hasSel bool
	marks  map[substrate.Ref]bool

	notice    string // the frame's notice line; the Floor stores it for every screen
	noticeErr bool

	// The layout of the last Fit, made in Update at the size render uses;
	// nil when stale. Rendering never writes these.
	width, height int
	cells         map[substrate.Ref]cellPos    // where each drawn actor is
	countKeys     map[substrate.Ref]string     // actor -> worker key of boxes drawn as counts
	groups        map[substrate.Ref]countGroup // actor -> the count stop it is drawn in, if any
}

// countGroup is a selection stop drawn as one count instead of one cell per
// actor: a collapsed shelf row or a worker box in count density.
type countGroup struct {
	label  string // "parked", "crashed", or the box's cleaned "pool / pod"
	worker string // the worker key, for a box
	n      int    // actors in it
}

// floorLayout is the Floor drawn at one size, with where everything sits.
type floorLayout struct {
	text      string
	cells     map[substrate.Ref]cellPos
	countKeys map[substrate.Ref]string
	groups    map[substrate.Ref]countGroup
}

func newFloorModel(t Theme) *floorModel {
	return &floorModel{theme: t, width: defaultFloorWidth, height: defaultFloorHeight}
}

// SetView replaces the view, keeping the selection by Ref. When the selected
// actor is gone, the next actor in the previous order that still exists is
// selected (or the previous one, failing that).
func (m *floorModel) SetView(v substrate.View, filter string) {
	oldOrder := m.order
	f := BuildFloor(v, filter)
	sort.SliceStable(f.Boxes, func(i, j int) bool {
		if f.Boxes[i].Title != f.Boxes[j].Title {
			return f.Boxes[i].Title < f.Boxes[j].Title
		}
		return f.Boxes[i].Key < f.Boxes[j].Key
	})
	m.view, m.floor = v, f
	m.order = Order(f)
	m.actors = make(map[substrate.Ref]substrate.Actor, len(v.Actors.Items))
	for _, a := range v.Actors.Items {
		m.actors[a.Ref] = a
	}
	m.cells = nil
	m.sel, m.hasSel = pickSelection(oldOrder, m.order, m.sel, m.hasSel)
	for r := range m.marks {
		if _, ok := m.actors[r]; !ok {
			delete(m.marks, r)
		}
	}
}

func pickSelection(oldOrder, newOrder []substrate.Ref, sel substrate.Ref, hasSel bool) (substrate.Ref, bool) {
	if len(newOrder) == 0 {
		return substrate.Ref{}, false
	}
	if !hasSel {
		return newOrder[0], true
	}
	if slices.Contains(newOrder, sel) {
		return sel, true
	}
	if i := slices.Index(oldOrder, sel); i >= 0 {
		for j := i + 1; j < len(oldOrder); j++ {
			if slices.Contains(newOrder, oldOrder[j]) {
				return oldOrder[j], true
			}
		}
		for j := i - 1; j >= 0; j-- {
			if slices.Contains(newOrder, oldOrder[j]) {
				return oldOrder[j], true
			}
		}
	}
	return newOrder[0], true
}

// SetNotice sets the notice line shown under the shelf; empty text clears it.
func (m *floorModel) SetNotice(text string, isErr bool) {
	m.notice, m.noticeErr = text, isErr
}

// Selected returns the selected actor.
func (m *floorModel) Selected() (substrate.Actor, bool) {
	if !m.hasSel {
		return substrate.Actor{}, false
	}
	a, ok := m.actors[m.sel]
	return a, ok
}

// ToggleMark marks actor r for a bulk action, or unmarks it. The marks are
// shared by every screen.
func (m *floorModel) ToggleMark(r substrate.Ref) {
	if _, ok := m.actors[r]; !ok {
		return
	}
	if m.marks[r] {
		delete(m.marks, r)
		return
	}
	if m.marks == nil {
		m.marks = map[substrate.Ref]bool{}
	}
	m.marks[r] = true
}

// IsMarked reports whether r is marked.
func (m *floorModel) IsMarked(r substrate.Ref) bool { return m.marks[r] }

// ClearMarks unmarks every actor.
func (m *floorModel) ClearMarks() { m.marks = nil }

// SetMarks marks exactly refs.
func (m *floorModel) SetMarks(refs []substrate.Ref) {
	m.marks = nil
	for _, r := range refs {
		if m.marks == nil {
			m.marks = map[substrate.Ref]bool{}
		}
		m.marks[r] = true
	}
}

// Unmark unmarks r.
func (m *floorModel) Unmark(r substrate.Ref) { delete(m.marks, r) }

// Marked returns the marked actors in view order, including any the filter hides.
func (m *floorModel) Marked() []substrate.Actor {
	var out []substrate.Actor
	for _, a := range m.view.Actors.Items {
		if m.marks[a.Ref] {
			out = append(out, a)
		}
	}
	return out
}

// VisibleMarked returns the marked actors the Floor draws individually under
// its filter. An actor drawn only as part of a count is not visible: a bulk
// action leaves it out and says so.
func (m *floorModel) VisibleMarked() []substrate.Actor {
	cells, groups := m.drawn()
	var out []substrate.Actor
	for _, r := range m.order {
		_, drawn := cells[r]
		_, counted := groups[r]
		if m.marks[r] && drawn && !counted {
			out = append(out, m.actors[r])
		}
	}
	return out
}

// drawn returns the layout of the last Fit, or, when there is none, the
// layout at the last size, computed without storing it.
func (m *floorModel) drawn() (map[substrate.Ref]cellPos, map[substrate.Ref]countGroup) {
	if m.cells != nil {
		return m.cells, m.groups
	}
	l := m.layout(m.width, m.height)
	return l.cells, l.groups
}

// SelectedGroup returns the count stop the selection is on, if it is on one:
// then no single actor is drawn as selected, and no action may act on one.
func (m *floorModel) SelectedGroup() (countGroup, bool) {
	if !m.hasSel {
		return countGroup{}, false
	}
	_, groups := m.drawn()
	g, ok := groups[m.sel]
	return g, ok
}

// ensureLayout fits the floor at its last size when it has no layout.
func (m *floorModel) ensureLayout() {
	if m.cells == nil {
		m.Fit(m.width, m.height)
	}
}

// CountsWorker returns the worker whose box shows the selected actor as a
// count per state in the last layout, if it does.
func (m *floorModel) CountsWorker() (string, bool) {
	m.ensureLayout()
	if !m.hasSel {
		return "", false
	}
	k, ok := m.countKeys[m.sel]
	return k, ok
}

// Move moves the selection: dx steps through Order with wrap-around, dy moves
// to the nearest cell in the adjacent row of the last rendered layout.
func (m *floorModel) Move(dx, dy int) {
	m.ensureLayout()
	if !m.hasSel {
		return // nothing is drawn to move between
	}
	if dx != 0 {
		m.moveHorizontal(dx)
	}
	if dy != 0 {
		m.moveVertical(dy)
	}
}

// moveHorizontal steps through Order with wrap-around to the next actor drawn
// in the last rendered layout. Actors drawn together as one count (a box in
// count density, a collapsed shelf row) are one stop.
func (m *floorModel) moveHorizontal(dx int) {
	m.ensureLayout()
	n := len(m.order)
	i := max(slices.Index(m.order, m.sel), 0)
	cur, curDrawn := m.cells[m.sel]
	for step := 1; step < n; step++ {
		r := m.order[((i+dx*step)%n+n)%n]
		p, ok := m.cells[r]
		if !ok || (curDrawn && p == cur) {
			continue
		}
		m.sel = r
		return
	}
}

// Fit lays the floor out at width×height and keeps the selection on an actor
// drawn there: when the selected actor is not drawn it selects the first one
// that is, and when none is drawn it selects nothing. The app calls it after
// every update on the Floor, so no action can reach an actor the screen does
// not show.
func (m *floorModel) Fit(width, height int) {
	l := m.layout(width, height)
	m.width, m.height = width, height
	m.cells, m.countKeys, m.groups = l.cells, l.countKeys, l.groups
	if _, ok := m.cells[m.sel]; ok && m.hasSel {
		return
	}
	m.sel, m.hasSel = substrate.Ref{}, false
	for _, r := range m.order {
		if _, ok := m.cells[r]; ok {
			m.sel, m.hasSel = r, true
			return
		}
	}
}

func (m *floorModel) moveVertical(dy int) {
	m.ensureLayout()
	cur, ok := m.cells[m.sel]
	if !ok {
		return
	}
	var rows []int
	for _, p := range m.cells {
		if !slices.Contains(rows, p.y) {
			rows = append(rows, p.y)
		}
	}
	sort.Ints(rows)
	target := slices.Index(rows, cur.y) + dy
	if target < 0 || target >= len(rows) {
		return
	}
	y := rows[target]
	best, bestDist := substrate.Ref{}, -1
	for _, r := range m.order { // order breaks ties
		p, ok := m.cells[r]
		if !ok || p.y != y {
			continue
		}
		if d := abs(p.x - cur.x); bestDist < 0 || d < bestDist {
			best, bestDist = r, d
		}
	}
	if bestDist >= 0 {
		m.sel = best
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// Render draws the floor body: boxes, shelf and the selected actor's summary.
// No line is wider than width; boxes shrink or are cut to fit height. It
// changes nothing: Fit stores the same layout from Update.
func (m *floorModel) Render(width, height int) string { return m.layout(width, height).text }

// layout draws the floor at width×height and records where each actor sits.
func (m *floorModel) layout(width, height int) floorLayout {
	l := floorLayout{cells: map[substrate.Ref]cellPos{}, countKeys: map[substrate.Ref]string{}, groups: map[substrate.Ref]countGroup{}}

	// The shelf gets about a third of the height, so worker boxes and the
	// summary line always have room however many actors are parked.
	shelf, shelfCells, shelfGroups := m.renderShelf(width, max(height/3, 2))
	var tail []string
	tail = append(tail, shelf...)
	if err := m.view.Actors.Err; err != nil && len(m.view.Actors.Items) > 0 {
		// The actors drawn are the last list that could be read.
		tail = append(tail, m.theme.yellow.Render(Truncate(unavailableText("actors", err, m.view.Atespace == "")+"; showing the last list", width)))
	}
	if m.floor.Notice != "" {
		tail = append(tail, m.theme.yellow.Render(Truncate(m.floor.Notice, width)))
	}

	boxLines, boxCells, countKeys := m.renderBoxes(width, height-len(tail)-1) // one line for the summary
	for r, p := range boxCells {
		l.cells[r] = p
	}
	for _, b := range m.floor.Boxes {
		for _, a := range b.Actors {
			if k, ok := countKeys[a.Ref]; ok {
				if _, drawn := boxCells[a.Ref]; drawn {
					l.countKeys[a.Ref] = k
					l.groups[a.Ref] = countGroup{label: Clean(b.Title), worker: b.Key, n: len(b.Actors)}
				}
			}
		}
	}
	for r, p := range shelfCells {
		l.cells[r] = cellPos{p.x, p.y + len(boxLines)}
	}
	for r, g := range shelfGroups {
		l.groups[r] = g
	}

	lines := append(append(boxLines, tail...), m.summary(width, l.groups))
	for i, line := range lines {
		if lipgloss.Width(line) > width {
			lines[i] = fit(line, width)
		}
	}
	l.text = strings.Join(lines, "\n")
	return l
}

// actionHints are the hints for the actor keys given the selected actor, the
// marked actors and read-only mode.
func actionHints(sel substrate.Actor, hasSel bool, marked []substrate.Actor, readOnly bool) []hint {
	allowed := func(a Action) bool {
		if !hasSel {
			return false
		}
		ok, _ := Allowed(a, sel.State)
		return ok
	}
	suspend := allowed(ActSuspend)
	if len(marked) > 0 {
		suspend = len(suspendable(marked)) > 0
	}
	mut := !readOnly
	return []hint{
		{"ctrl+s", "Suspend", mut && suspend},
		{"r", "Resume", mut && allowed(ActResume)},
		{"v", "Revert", mut && allowed(ActRevert)},
		{"l", "Logs", allowed(ActLogs)},
		{"y", "YAML", hasSel},
		{"e", "Edit", mut && hasSel},
		{"space", "Mark", mut && hasSel},
		{"ctrl+d", "Delete", mut && hasSel},
		{"x", "Egress", hasSel},
		{"shift+f", "Port-Forward", mut && hasSel},
	}
}

// suspendable returns the actors that can be suspended.
func suspendable(actors []substrate.Actor) []substrate.Actor {
	var out []substrate.Actor
	for _, a := range actors {
		if ok, _ := Allowed(ActSuspend, a.State); ok {
			out = append(out, a)
		}
	}
	return out
}

// renderedBox is one box drawn at a given inner width.
type renderedBox struct {
	lines  []string
	width  int
	cells  map[substrate.Ref]cellPos // relative to the box's top-left corner
	counts bool                      // actors drawn as a count per state
}

// renderBoxes packs boxes left to right, wrapping rows, into at most area
// lines. It also returns, for each actor in a box drawn as counts, that box's
// worker key.
func (m *floorModel) renderBoxes(width, area int) ([]string, map[substrate.Ref]cellPos, map[substrate.Ref]string) {
	if area <= 0 || len(m.floor.Boxes) == 0 {
		return nil, nil, nil
	}
	layout := func(maxInner, budget int) ([]string, map[substrate.Ref]cellPos, map[substrate.Ref]string) {
		boxes := make([]renderedBox, len(m.floor.Boxes))
		counts := map[substrate.Ref]string{}
		for i, b := range m.floor.Boxes {
			boxes[i] = m.renderBox(b, maxInner, budget)
			if boxes[i].counts {
				for _, a := range b.Actors {
					counts[a.Ref] = b.Key
				}
			}
		}
		lines, cells := packBoxes(boxes, width)
		return lines, cells, counts
	}
	// Boxes as wide as their content first, fewer actor rows each until they
	// fit; then narrower boxes, k to a row, so more fit side by side.
	for k := 1; k <= len(m.floor.Boxes); k++ {
		maxInner := (width-(k-1))/k - 4
		if k > 1 && maxInner < minBoxInner {
			break
		}
		maxInner = max(maxInner, 1)
		for budget := max(area-3, 1); budget >= 1; budget-- {
			if lines, cells, counts := layout(maxInner, budget); len(lines) <= area {
				return lines, cells, counts
			}
		}
	}
	lines, cells, counts := layout(max(width-4, 1), 1)
	// Still too tall: cut, and say so on the last line kept.
	lines = lines[:area]
	lines[area-1] = m.theme.dim.Render(Truncate("… more workers below; enlarge the terminal", width))
	for r, p := range cells {
		if p.y >= area-1 {
			delete(cells, r)
		}
	}
	return lines, cells, counts
}

func packBoxes(boxes []renderedBox, width int) ([]string, map[substrate.Ref]cellPos) {
	var lines []string
	cells := map[substrate.Ref]cellPos{}
	for i := 0; i < len(boxes); {
		// take as many boxes as fit on this row (at least one)
		j, x := i, 0
		for j < len(boxes) {
			w := boxes[j].width
			if j > i {
				w++
			}
			if j > i && x+w > width {
				break
			}
			x += w
			j++
		}
		row := boxes[i:j]
		h := 0
		for _, b := range row {
			h = max(h, len(b.lines))
		}
		top := len(lines)
		for y := 0; y < h; y++ {
			var sb strings.Builder
			for k, b := range row {
				if k > 0 {
					sb.WriteString(" ")
				}
				if y < len(b.lines) {
					sb.WriteString(b.lines[y])
				} else {
					sb.WriteString(strings.Repeat(" ", b.width))
				}
			}
			lines = append(lines, strings.TrimRight(sb.String(), " "))
		}
		off := 0
		for _, b := range row {
			for r, p := range b.cells {
				cells[r] = cellPos{off + p.x, top + p.y}
			}
			off += b.width + 1
		}
		i = j
	}
	return lines, cells
}

// renderBox draws one worker box no wider than maxInner+4, with at most
// rowBudget rows of actor cells.
func (m *floorModel) renderBox(b Box, maxInner, rowBudget int) renderedBox {
	title := Clean(b.Title)
	stats := ""
	if b.Worker != nil {
		title += " · " + b.Worker.State.String()
		stats = statsLine(*b.Worker)
	}
	nameW := 0
	for _, a := range b.Actors {
		nameW = max(nameW, min(lipgloss.Width(Clean(a.Name)), maxNameCells))
	}
	nameCell := 1 + 1 + nameW + 2
	// A full cell per actor, trailing gap included, matches ChooseDensity's
	// arithmetic so a box at its natural width holds every name on one row.
	natural := max(lipgloss.Width(title), lipgloss.Width(stats), len(b.Actors)*nameCell, 1)
	inner := min(natural, maxInner)

	var content []string
	if stats != "" {
		content = append(content, Truncate(stats, inner))
	}
	rel := map[substrate.Ref]cellPos{}
	counts := false
	if len(b.Actors) > 0 {
		switch ChooseDensity(b.Actors, inner, rowBudget) {
		case DensityNames:
			content = m.flowCells(content, rel, b.Actors, inner, nameCell, 2, func(a substrate.Actor) string {
				name := Truncate(a.Name, nameW)
				return Glyph(a.State) + " " + name + strings.Repeat(" ", nameW-lipgloss.Width(name))
			})
		case DensityGlyphs:
			content = m.flowCells(content, rel, b.Actors, inner, 2, 1, func(a substrate.Actor) string {
				return Glyph(a.State)
			})
		default:
			counts = true
			selected := false
			for _, a := range b.Actors {
				rel[a.Ref] = cellPos{0, len(content)}
				selected = selected || (m.hasSel && a.Ref == m.sel)
			}
			text := m.counts(b.Actors)
			if selected { // the selection is somewhere in this count
				text = m.theme.selected.Render(m.plainCounts(b.Actors))
			}
			content = append(content, fit(text, inner))
		}
	}
	if len(content) == 0 {
		content = append(content, "")
	}

	t := Truncate(title, inner)
	lines := []string{"┌ " + t + " " + strings.Repeat("─", inner-lipgloss.Width(t)) + "┐"}
	for _, c := range content {
		lines = append(lines, "│ "+c+strings.Repeat(" ", max(inner-lipgloss.Width(c), 0))+" │")
	}
	lines = append(lines, "└"+strings.Repeat("─", inner+2)+"┘")
	for r, p := range rel {
		rel[r] = cellPos{p.x + 2, p.y + 1}
	}
	return renderedBox{lines: lines, width: inner + 4, cells: rel, counts: counts}
}

// flowCells lays actors out in cells of width cell (the last gap cells of
// which are spacing); a row of k cells is k*cell-gap wide, which never exceeds
// inner because ChooseDensity counts a full cell for every actor.
func (m *floorModel) flowCells(content []string, rel map[substrate.Ref]cellPos, actors []substrate.Actor, inner, cell, gap int, text func(substrate.Actor) string) []string {
	perRow := max(inner/cell, 1)
	sep := strings.Repeat(" ", gap)
	for start := 0; start < len(actors); start += perRow {
		row := actors[start:min(start+perRow, len(actors))]
		parts := make([]string, len(row))
		for k, a := range row {
			parts[k] = m.styleCell(a, text(a))
			rel[a.Ref] = cellPos{k * cell, len(content)}
		}
		content = append(content, strings.Join(parts, sep))
	}
	return content
}

var markedStyle = lipgloss.NewStyle().Underline(true).Bold(true)

func (m *floorModel) styleCell(a substrate.Actor, s string) string {
	selected := m.hasSel && a.Ref == m.sel
	switch {
	case selected && m.marks[a.Ref]:
		return m.theme.selected.Inherit(markedStyle).Render(s)
	case selected:
		return m.theme.selected.Render(s)
	case m.marks[a.Ref]:
		return markedStyle.Render(s)
	}
	g := Glyph(a.State)
	return m.theme.State(a.State).Render(g) + strings.TrimPrefix(s, g)
}

var countOrder = []substrate.ActorState{
	substrate.StateRunning, substrate.StateResuming, substrate.StateSuspending,
	substrate.StateReverting, substrate.StateDeleting, substrate.StateSuspended,
	substrate.StateCrashed, substrate.StateUnspecified,
}

// counts is a count per state, "● 212  ◐ 3", each glyph in its state's colour.
func (m *floorModel) counts(actors []substrate.Actor) string {
	return m.countText(actors, func(s substrate.ActorState, g string) string { return m.theme.State(s).Render(g) })
}

// plainCounts is counts without styling, for drawing it selected.
func (m *floorModel) plainCounts(actors []substrate.Actor) string {
	return m.countText(actors, func(_ substrate.ActorState, g string) string { return g })
}

func (m *floorModel) countText(actors []substrate.Actor, glyph func(substrate.ActorState, string) string) string {
	n := map[substrate.ActorState]int{}
	for _, a := range actors {
		n[a.State]++
	}
	var parts []string
	for _, s := range countOrder {
		if n[s] > 0 {
			parts = append(parts, glyph(s, Glyph(s))+fmt.Sprintf(" %d", n[s]))
		}
	}
	return strings.Join(parts, "  ")
}

func statsLine(w substrate.Worker) string {
	return fmt.Sprintf("actors %d/%d  cpu %s %d%%  mem %s %d%%",
		w.Allocated.Actors, w.Capacity.Actors,
		Bar(w.Allocated.CPUMilli, w.Capacity.CPUMilli, barCells), percent(w.Allocated.CPUMilli, w.Capacity.CPUMilli),
		Bar(w.Allocated.MemBytes, w.Capacity.MemBytes, barCells), percent(w.Allocated.MemBytes, w.Capacity.MemBytes))
}

func percent(used, total int64) int64 {
	if total <= 0 {
		return 0
	}
	return used * 100 / total
}

// collapsedHint follows the count on a shelf row too long to draw in full.
const collapsedHint = " — enter to list"

// renderShelf draws the crashed and parked rows in at most budget lines
// (never fewer than one per row), wrapping cells onto continuation lines
// indented under the first cell. While the rows need more lines than budget,
// the longest is collapsed to a count per state, "parked   ○ 400 — enter to
// list"; its actors all sit at that count's position.
func (m *floorModel) renderShelf(width, budget int) ([]string, map[substrate.Ref]cellPos, map[substrate.Ref]countGroup) {
	rows := []struct {
		label  string
		actors []substrate.Actor
	}{{"crashed", m.floor.Crashed}, {"parked", m.floor.Parked}}
	full := make([][]string, len(rows))
	fullCells := make([]map[substrate.Ref]cellPos, len(rows))
	for i, row := range rows {
		full[i], fullCells[i] = m.shelfRow(row.label, row.actors, width)
	}
	collapsed := make([]bool, len(rows))
	for {
		used, longest := 0, -1
		for i := range rows {
			if collapsed[i] {
				used++
				continue
			}
			used += len(full[i])
			if len(full[i]) > 1 && (longest < 0 || len(full[i]) > len(full[longest])) {
				longest = i
			}
		}
		if used <= budget || longest < 0 {
			break
		}
		collapsed[longest] = true
	}

	cells := map[substrate.Ref]cellPos{}
	groups := map[substrate.Ref]countGroup{}
	var lines []string
	for i, row := range rows {
		top := len(lines)
		if !collapsed[i] {
			for r, p := range fullCells[i] {
				cells[r] = cellPos{p.x, top + p.y}
			}
			lines = append(lines, full[i]...)
			continue
		}
		selected := false
		for _, a := range row.actors {
			cells[a.Ref] = cellPos{shelfLabelWidth, top}
			groups[a.Ref] = countGroup{label: row.label, n: len(row.actors)}
			selected = selected || (m.hasSel && a.Ref == m.sel)
		}
		count := m.counts(row.actors)
		if selected {
			count = m.theme.selected.Render(m.plainCounts(row.actors))
		}
		label := row.label + strings.Repeat(" ", shelfLabelWidth-len(row.label))
		lines = append(lines, fit(label+count+m.theme.dim.Render(collapsedHint), width))
	}
	return lines, cells, groups
}

// shelfRow draws one shelf row in full: every actor's glyph and name.
func (m *floorModel) shelfRow(label string, actors []substrate.Actor, width int) ([]string, map[substrate.Ref]cellPos) {
	cells := map[substrate.Ref]cellPos{}
	label += strings.Repeat(" ", shelfLabelWidth-len(label))
	if len(actors) == 0 {
		return []string{label + m.theme.dim.Render("none")}, cells
	}
	var lines []string
	avail := max(width-shelfLabelWidth, 3)
	line, x := label, 0
	for _, a := range actors {
		text := Glyph(a.State) + " " + Truncate(a.Name, min(maxNameCells, avail-2))
		w := lipgloss.Width(text)
		if x > 0 && x+2+w > avail {
			lines = append(lines, line)
			line, x = strings.Repeat(" ", shelfLabelWidth), 0
		}
		if x > 0 {
			line += "  "
			x += 2
		}
		cells[a.Ref] = cellPos{shelfLabelWidth + x, len(lines)}
		line += m.styleCell(a, text)
		x += w
	}
	return append(lines, line), cells
}

// summary is the one-line description of the selected actor or, when the
// selection is a count stop in groups, of that group: it never names one
// actor the screen does not draw.
func (m *floorModel) summary(width int, groups map[substrate.Ref]countGroup) string {
	if g, ok := groups[m.sel]; ok && m.hasSel {
		return fit(fmt.Sprintf("▸ %d %s actors — press enter to list", g.n, g.label), width)
	}
	a, ok := m.Selected()
	if !ok {
		if err := m.view.Actors.Err; err != nil && len(m.view.Actors.Items) == 0 {
			return m.theme.red.Render(Truncate(unavailableText("actors", err, m.view.Atespace == ""), width))
		}
		if len(m.order) > 0 {
			// There are actors, but none has room to be drawn.
			return Truncate("no actor fits here — enlarge the terminal, or :actors to list", width)
		}
		if len(m.view.Actors.Items) == 0 {
			scope := m.view.Atespace
			if scope == "" {
				scope = "any atespace"
			}
			return Truncate("no actors in "+scope, width)
		}
		return Truncate("no matching actors", width)
	}
	parts := []string{"▸ " + Clean(a.Ref.String()), m.theme.State(a.State).Render(a.State.String()), "tmpl " + Clean(a.Template.Name)}
	switch {
	case a.State == substrate.StateCrashed:
		msg := Clean(a.CrashMessage)
		if msg == "" {
			msg = "crashed"
		}
		parts = append(parts, m.theme.red.Render(msg))
	case a.Assignment != nil:
		parts = append(parts, "on "+Clean(a.Assignment.Pool+"/"+a.Assignment.Pod))
	}
	if !a.Created.IsZero() && !m.view.Taken.IsZero() {
		parts = append(parts, formatAge(m.view.Taken.Sub(a.Created)))
	}
	if fw := actorForwards(m.view, a.Ref); fw != "" {
		parts = append(parts, m.theme.cyan.Render(fw))
	}
	return fit(strings.Join(parts, "  "), width)
}

// formatAge renders a duration as a short age: 42s, 5m, 3h, 2d.
func formatAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(int(d/time.Second), 0))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}
