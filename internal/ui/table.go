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

// resource is the kind of object a table lists.
type resource int

const (
	resActors resource = iota
	resWorkers
	resAtespaces
	resTemplates
	resPools
	resTags
	resForwards // kates's own port forwards
)

func (r resource) String() string {
	switch r {
	case resWorkers:
		return "workers"
	case resAtespaces:
		return "atespaces"
	case resTemplates:
		return "templates"
	case resPools:
		return "pools"
	case resTags:
		return "tags"
	case resForwards:
		return "portforwards"
	}
	return "actors"
}

const (
	columnGap = 2
	minColumn = 3
)

// tableRow is one row: its cells as cleaned plain text and the object behind it.
type tableRow struct {
	key   string          // Ref.String() for actors, templates, tags and pools, the name otherwise
	ref   substrate.Ref   // the object; only a Name for workers and atespaces; namespace/name for pools
	cells []string        // cleaned, unstyled
	actor substrate.Actor // actors only
}

// tableModel is a resource table.
type tableModel struct {
	res    resource
	theme  Theme
	marked func(substrate.Ref) bool // may be nil

	view      substrate.View
	filter    string
	workerKey string // actors only: limit to this worker
	shelf     string // actors only: limit to the Floor's "parked" or "crashed" shelf
	template  string // actors only: limit to actors of this template (its Ref.String())
	state     string // actors only: limit to actors in this state (its String())
	pool      string // workers only: limit to the workers of this pool (its Key())

	columns  []string
	stateCol int // index of the actors STATE column
	rows     []tableRow
	sel      int
	offset   int
}

func newTable(r resource) tableModel { return tableModel{res: r} }

// SetView rebuilds the rows from v, keeping only rows with a cell containing
// filter (case-insensitive) and, for actors, only actors on workerKey when it
// is set. The selection is kept by key, or stays at its index when its row is gone.
func (m *tableModel) SetView(v substrate.View, filter string, workerKey string) {
	prev, hadPrev := m.selectedRow()
	m.view, m.filter, m.workerKey = v, filter, workerKey
	var rows []tableRow
	switch m.res {
	case resWorkers:
		m.columns, rows = workerRows(v, m.pool)
	case resPools:
		m.columns, rows = poolRows(v)
	case resAtespaces:
		m.columns, rows = atespaceRows(v)
	case resTemplates:
		m.columns, rows = templateRows(v)
	case resTags:
		m.columns, rows = tagRows(v)
	case resForwards:
		m.columns, rows = forwardRows(v)
	default:
		m.columns, rows = actorRows(v, workerKey, m.shelf, m.template, m.state)
		m.stateCol = 1
		if v.Atespace == "" {
			m.stateCol = 2
		}
	}
	m.rows = filterRows(rows, filter)
	if hadPrev {
		for i, r := range m.rows {
			if r.key == prev.key {
				m.sel = i
			}
		}
	}
	m.sel = min(max(m.sel, 0), max(len(m.rows)-1, 0))
}

// Select selects the row with key, reporting whether there is one.
func (m *tableModel) Select(key string) bool {
	for i, r := range m.rows {
		if r.key == key {
			m.sel = i
			return true
		}
	}
	return false
}

// Move moves the selection by d rows, stopping at either end.
func (m *tableModel) Move(d int) {
	if len(m.rows) == 0 {
		return
	}
	m.sel = min(max(m.sel+d, 0), len(m.rows)-1)
}

func (m *tableModel) selectedRow() (tableRow, bool) {
	if m.sel < 0 || m.sel >= len(m.rows) {
		return tableRow{}, false
	}
	return m.rows[m.sel], true
}

// SelectedActor returns the selected actor of an actors table.
func (m *tableModel) SelectedActor() (substrate.Actor, bool) {
	r, ok := m.selectedRow()
	if !ok || m.res != resActors {
		return substrate.Actor{}, false
	}
	return r.actor, true
}

// onShelf reports whether a is on the Floor shelf named shelf, as BuildFloor
// places it.
func onShelf(a substrate.Actor, shelf string) bool {
	switch shelf {
	case "crashed":
		return a.State == substrate.StateCrashed
	case "parked":
		return a.State != substrate.StateCrashed && a.Assignment == nil
	}
	return true
}

// templateOf is the template a uses; a reference without an atespace names
// one in the actor's own atespace.
func templateOf(a substrate.Actor) substrate.Ref {
	t := a.Template
	if t.Atespace == "" {
		t.Atespace = a.Atespace
	}
	return t
}

func actorRows(v substrate.View, workerKey, shelf, template, state string) ([]string, []tableRow) {
	all := v.Atespace == ""
	cols := []string{"ACTOR"}
	if all {
		cols = append(cols, "ATESPACE")
	}
	cols = append(cols, "STATE", "WORKER", "TEMPLATE", "TPL-VER", "AGE")
	versions := map[substrate.Ref]int64{}
	for _, t := range v.Templates.Items {
		versions[t.Ref] = t.Version
	}
	forwarded := forwardedActors(v)
	var rows []tableRow
	for _, a := range v.Actors.Items {
		worker := "—"
		if a.Assignment != nil {
			worker = Clean(a.Assignment.Worker)
		}
		if workerKey != "" && (a.Assignment == nil || a.Assignment.Worker != workerKey) {
			continue
		}
		if !onShelf(a, shelf) {
			continue
		}
		if template != "" && templateOf(a).String() != template {
			continue
		}
		if state != "" && a.State.String() != state {
			continue
		}
		cells := []string{Clean(a.Name)}
		if forwarded[a.Ref] {
			cells[0] += " " + forwardMark
		}
		if all {
			cells = append(cells, Clean(a.Atespace))
		}
		cells = append(cells, Glyph(a.State)+" "+a.State.String(), worker, Clean(a.Template.Name), templateVersion(versions, a), age(v.Taken, a.Created))
		rows = append(rows, tableRow{key: a.Ref.String(), ref: a.Ref, cells: cells, actor: a})
	}
	return cols, rows
}

// poolKey is the key of the pool w belongs to.
func poolKey(w substrate.Worker) string { return w.Namespace + "/" + w.Pool }

// assignedPool is the key of the pool a's worker belongs to, or "".
func assignedPool(a substrate.Actor) string {
	if a.Assignment == nil {
		return ""
	}
	return a.Assignment.Namespace + "/" + a.Assignment.Pool
}

func workerRows(v substrate.View, pool string) ([]string, []tableRow) {
	cols := []string{"WORKER", "POOL", "NODE", "STATE", "ACTORS", "CPU", "MEM", "USAGE"}
	var usage map[string]substrate.Usage
	if len(v.Usage.Items) > 0 {
		usage = v.Usage.Items[0]
	}
	var rows []tableRow
	for _, w := range v.Workers.Items {
		if pool != "" && poolKey(w) != pool {
			continue
		}
		live := "—"
		if u, ok := usage[w.Namespace+"/"+w.Pod]; ok {
			live = formatCPU(u.CPUMilli) + " " + formatMem(u.MemBytes)
		}
		rows = append(rows, tableRow{key: w.Name, ref: substrate.Ref{Name: w.Name}, cells: []string{
			Clean(w.Name), Clean(w.Pool), Clean(w.Node), w.State.String(),
			fmt.Sprintf("%d/%d", w.Allocated.Actors, w.Capacity.Actors),
			formatCPU(w.Allocated.CPUMilli) + "/" + formatCPU(w.Capacity.CPUMilli),
			formatMem(w.Allocated.MemBytes) + "/" + formatMem(w.Capacity.MemBytes),
			live,
		}})
	}
	return cols, rows
}

func atespaceRows(v substrate.View) ([]string, []tableRow) {
	spaces := append([]substrate.Atespace(nil), v.Atespaces.Items...)
	sort.Slice(spaces, func(i, j int) bool { return spaces[i].Name < spaces[j].Name })
	n := map[string]int{}
	for _, a := range v.Actors.Items {
		n[a.Atespace]++
	}
	var rows []tableRow
	for _, s := range spaces {
		count := "—" // actors are scoped to another atespace
		if v.Atespace == "" || v.Atespace == s.Name {
			count = strconv.Itoa(n[s.Name])
		}
		rows = append(rows, tableRow{key: s.Name, ref: substrate.Ref{Name: s.Name}, cells: []string{Clean(s.Name), count, age(v.Taken, s.Created)}})
	}
	return []string{"ATESPACE", "ACTORS", "AGE"}, rows
}

func templateRows(v substrate.View) ([]string, []tableRow) {
	n := map[substrate.Ref]int{}
	for _, a := range v.Actors.Items {
		n[templateOf(a)]++
	}
	var rows []tableRow
	for _, t := range v.Templates.Items {
		image := "—"
		if len(t.Images) > 0 {
			image = shortImage(Clean(t.Images[0]))
			if len(t.Images) > 1 {
				image += fmt.Sprintf(" +%d", len(t.Images)-1)
			}
		}
		rows = append(rows, tableRow{key: t.Ref.String(), ref: t.Ref, cells: []string{
			Clean(t.Name), Clean(t.Atespace), strconv.FormatInt(t.Version, 10), image, strconv.Itoa(n[t.Ref]), age(v.Taken, t.Created),
		}})
	}
	return []string{"NAME", "ATESPACE", "VERSION", "IMAGE", "ACTORS", "AGE"}, rows
}

// tagRows lists the tags: whether each is published (usable from any
// atespace) or for its own atespace only, whether its snapshot copy is ready,
// the actor it was taken from and the snapshot it names.
func tagRows(v substrate.View) ([]string, []tableRow) {
	var rows []tableRow
	for _, t := range v.Tags.Items {
		scope, state, snap := "atespace", "Pending", "—"
		if t.Published {
			scope = "published"
		}
		if t.Ready {
			state = "Ready"
		}
		if t.Snapshot != "" {
			snap = shortURI(Clean(t.Snapshot))
		}
		source := Clean(t.Source.Name)
		if t.Source.Atespace != "" && t.Source.Atespace != t.Atespace {
			source = Clean(t.Source.String())
		}
		if source == "" {
			source = "—"
		}
		rows = append(rows, tableRow{key: t.Ref.String(), ref: t.Ref, cells: []string{
			Clean(t.Name), Clean(t.Atespace), scope, state, source, snap, age(v.Taken, t.Created),
		}})
	}
	return []string{"NAME", "ATESPACE", "SCOPE", "STATE", "SOURCE", "SNAPSHOT", "AGE"}, rows
}

// shortURI shortens a snapshot URI longer than maxURI cells to its scheme
// and bucket, "…", and its last path element, which names the snapshot.
func shortURI(s string) string {
	const maxURI = 40
	if lipgloss.Width(s) <= maxURI {
		return s
	}
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		return s
	}
	bucket, path, ok := strings.Cut(rest, "/")
	last := path[strings.LastIndexByte(path, '/')+1:]
	if !ok || last == "" || last == path {
		return s
	}
	return scheme + "://" + bucket + "/…/" + last
}

// poolRows lists the WorkerPools with the Substrate workers registered for
// each (active/total) and the actors on them.
func poolRows(v substrate.View) ([]string, []tableRow) {
	active, total, actors := map[string]int{}, map[string]int{}, map[string]int{}
	for _, w := range v.Workers.Items {
		total[poolKey(w)]++
		if w.State == substrate.WorkerActive {
			active[poolKey(w)]++
		}
	}
	for _, a := range v.Actors.Items {
		if k := assignedPool(a); k != "" {
			actors[k]++
		}
	}
	var rows []tableRow
	for _, p := range v.Pools.Items {
		k := p.Key()
		sandbox := "—"
		if len(p.SandboxClasses) > 0 {
			sandbox = Clean(strings.Join(p.SandboxClasses, ","))
		}
		image := "—"
		if p.Image != "" {
			image = shortImage(Clean(p.Image))
		}
		rows = append(rows, tableRow{key: k, ref: substrate.Ref{Atespace: p.Namespace, Name: p.Name}, cells: []string{
			Clean(p.Name), Clean(p.Namespace), strconv.Itoa(int(p.Desired)),
			fmt.Sprintf("%d/%d", p.Ready, p.Desired),
			fmt.Sprintf("%d/%d", active[k], total[k]),
			strconv.Itoa(actors[k]),
			requestLimit(p.Compute.CPURequest, p.Compute.CPULimit),
			requestLimit(p.Compute.MemRequest, p.Compute.MemLimit),
			sandbox, image, age(v.Taken, p.Created),
		}})
	}
	return []string{"POOL", "NAMESPACE", "DESIRED", "READY", "WORKERS", "ACTORS", "CPU", "MEM", "SANDBOX", "IMAGE", "AGE"}, rows
}

// requestLimit is a resource's "request/limit", "—" for an unset side and
// "—" alone when neither is set.
func requestLimit(request, limit string) string {
	if request == "" && limit == "" {
		return "—"
	}
	side := func(s string) string {
		if s == "" {
			return "—"
		}
		return Clean(s)
	}
	return side(request) + "/" + side(limit)
}

// templateVersion is the current version of the template a uses, or "—" when
// that template is not in the listing (deleted, or not readable).
func templateVersion(versions map[substrate.Ref]int64, a substrate.Actor) string {
	if n, ok := versions[templateOf(a)]; ok {
		return strconv.FormatInt(n, 10)
	}
	return "—"
}

// shortImage cuts a sha256 digest in an image reference to its first 12
// hex digits, as container tools show it, so the column keeps the "+N".
func shortImage(s string) string {
	const mark = "@sha256:"
	i := strings.Index(s, mark)
	if i < 0 || len(s) <= i+len(mark)+12 {
		return s
	}
	return s[:i+len(mark)+12]
}

func filterRows(rows []tableRow, filter string) []tableRow {
	if filter == "" {
		return rows
	}
	f := strings.ToLower(filter)
	var out []tableRow
	for _, r := range rows {
		for _, c := range r.cells {
			if strings.Contains(strings.ToLower(c), f) {
				out = append(out, r)
				break
			}
		}
	}
	return out
}

func age(now, created time.Time) string {
	if now.IsZero() || created.IsZero() {
		return "—"
	}
	return formatAge(now.Sub(created))
}

// formatCPU renders millicores as whole cores when exact, else as "750m".
func formatCPU(milli int64) string {
	if milli%1000 == 0 {
		return strconv.FormatInt(milli/1000, 10)
	}
	return strconv.FormatInt(milli, 10) + "m"
}

// formatMem renders bytes in the largest binary unit of at least one, e.g. "2.5Gi".
func formatMem(b int64) string {
	for _, u := range []struct {
		size int64
		name string
	}{{1 << 30, "Gi"}, {1 << 20, "Mi"}, {1 << 10, "Ki"}} {
		if b >= u.size {
			if b%u.size == 0 {
				return strconv.FormatInt(b/u.size, 10) + u.name
			}
			return strconv.FormatFloat(float64(b)/float64(u.size), 'f', 1, 64) + u.name
		}
	}
	return strconv.FormatInt(b, 10) + "B"
}

// Render draws the table in at most height lines no wider than width.
func (m *tableModel) Render(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	return strings.Join(m.renderTable(width, height), "\n")
}

// sortMark follows the column the rows are sorted by: the first.
const sortMark = "↑"

// renderTable draws the header row and the rows that fit; the frame's panel
// title names the table.
func (m *tableModel) renderTable(width, height int) []string {
	cols := append([]string(nil), m.columns...)
	if len(cols) > 0 {
		cols[0] += sortMark
	}
	widths := columnWidths(cols, m.rows, width)
	lines := []string{m.theme.header.Render(joinCells(cols, widths, nil))}
	if len(m.rows) == 0 {
		// Wrapped, not cut: a failure's reason and hint must stay readable.
		// The hint starts a line of its own.
		text := strings.Replace(Clean(m.emptyText()), " — "+scopeHint+" · ", "\n"+scopeHint+"\n", 1)
		for _, l := range strings.Split(ansi.Wrap(text, max(width, 1), ""), "\n") {
			lines = append(lines, m.theme.dim.Render(Truncate(l, width)))
		}
	}
	visible := max(height-len(lines), 0)
	if m.sel < m.offset {
		m.offset = m.sel
	}
	if visible > 0 && m.sel >= m.offset+visible {
		m.offset = m.sel - visible + 1
	}
	m.offset = max(min(m.offset, len(m.rows)-visible), 0)
	for i := m.offset; i < len(m.rows) && i < m.offset+visible; i++ {
		lines = append(lines, m.renderRow(i, widths, width))
	}
	lines = lines[:min(len(lines), height)]
	for i, l := range lines {
		lines[i] = fit(l, width)
	}
	return lines
}

func (m *tableModel) emptyText() string {
	var err error
	switch m.res {
	case resActors:
		err = m.view.Actors.Err
	case resWorkers:
		err = m.view.Workers.Err
	case resAtespaces:
		err = m.view.Atespaces.Err
	case resTemplates:
		err = m.view.Templates.Err
	case resPools:
		err = m.view.Pools.Err
	case resTags:
		err = m.view.Tags.Err
	case resForwards:
		if m.filter == "" {
			return "no port forwards — shift+f on an actor starts one"
		}
	}
	switch {
	case m.filter != "":
		return "no matching " + m.res.String()
	case err != nil:
		return unavailableText(m.res.String(), err, m.view.Atespace == "")
	}
	return "no " + m.res.String()
}

// scopeHint is added to a denied actor list in the all-atespaces scope: an
// identity granted one atespace can still list that one.
const scopeHint = "try -a <atespace> or :atespace <name>"

// unavailableText says why a list could not be read, e.g. "actors
// unavailable: permission denied (can_list_actors)", cleaned.
//
// For a denied actor list in the all-atespaces scope the hint comes first,
// "actors unavailable — try -a <atespace> or :atespace <name> · <reason>",
// so cutting the line to the screen loses the end of the server's text,
// never the hint.
func unavailableText(noun string, err error, allScope bool) string {
	reason := strings.TrimSpace(Clean(err.Error()))
	if noun == "actors" && allScope && substrate.KindOf(err) == substrate.ErrPermission {
		return noun + " unavailable — " + scopeHint + " · " + reason
	}
	return noun + " unavailable: " + reason
}

// renderRow draws row i; the selected row is highlighted across width.
func (m *tableModel) renderRow(i int, widths []int, width int) string {
	r := m.rows[i]
	selected := i == m.sel
	marked := m.res == resActors && m.marked != nil && m.marked(r.actor.Ref)
	if selected {
		line := fit(joinCells(r.cells, widths, nil), width)
		line += strings.Repeat(" ", max(width-lipgloss.Width(line), 0))
		if marked {
			return m.theme.selected.Inherit(markedStyle).Render(line)
		}
		return m.theme.selected.Render(line)
	}
	if marked {
		return markedStyle.Render(joinCells(r.cells, widths, nil))
	}
	st := m.theme.State(r.actor.State)
	return joinCells(r.cells, widths, func(col int, s string) string {
		if m.res == resActors && col == m.stateCol {
			return st.Render(s)
		}
		return m.theme.text.Render(s)
	})
}

// columnWidths fits each column to its widest cell, then narrows the widest
// columns until the row fits width.
func columnWidths(cols []string, rows []tableRow, width int) []int {
	w := make([]int, len(cols))
	for i, c := range cols {
		w[i] = lipgloss.Width(c)
	}
	for _, r := range rows {
		for i, c := range r.cells {
			w[i] = max(w[i], lipgloss.Width(c))
		}
	}
	total := columnGap * max(len(w)-1, 0)
	for _, n := range w {
		total += n
	}
	for total > width {
		widest := 0
		for i := range w {
			if w[i] > w[widest] {
				widest = i
			}
		}
		if w[widest] <= minColumn {
			break
		}
		w[widest]--
		total--
	}
	return w
}

// joinCells pads each cell to its column and joins them; style, if set, styles
// a padded cell after truncation.
func joinCells(cells []string, widths []int, style func(col int, s string) string) string {
	parts := make([]string, len(cells))
	for i, c := range cells {
		c = Truncate(c, widths[i])
		c += strings.Repeat(" ", max(widths[i]-lipgloss.Width(c), 0))
		if style != nil {
			c = style(i, c)
		}
		parts[i] = c
	}
	return strings.TrimRight(strings.Join(parts, strings.Repeat(" ", columnGap)), " ")
}
