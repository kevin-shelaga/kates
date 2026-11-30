package ui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// resourcesCell is how wide a value is drawn in the resources dialog.
const resourcesCell = 10

// resourcesModel is the open resources dialog: the CPU and memory requests
// and limits of each worker of pool, edited in four fields (in
// substrate.ComputeLabel's order) and confirmed by typing the pool's name.
// It captures every key but ctrl+c.
type resourcesModel struct {
	pool       substrate.Pool // as shown when the dialog opened: Compute is the old values
	fields     [4]string
	focus      int
	actors     string // how many actors the replacement affects, as a sentence
	confirming bool   // the values are chosen; the pool's name is being typed
	input      string // the name typed so far
}

func newResources(p substrate.Pool, actors string) resourcesModel {
	r := resourcesModel{pool: p, actors: actors}
	for i := range r.fields {
		r.fields[i] = p.Compute.Field(i)
	}
	return r
}

// next is the values as edited.
func (r resourcesModel) next() substrate.Compute {
	var c substrate.Compute
	for i, f := range r.fields {
		c = c.WithField(i, strings.TrimSpace(f))
	}
	return c
}

// problem is why the edited values cannot be sent, or "".
func (r resourcesModel) problem() string {
	if r.next() == r.pool.Compute {
		return ""
	}
	if err := substrate.CheckCompute(r.pool.Compute, r.next()); err != nil {
		return Clean(err.Error())
	}
	return ""
}

// Update consumes a key press. While the values are edited tab, shift+tab,
// ↑ and ↓ move between the fields, backspace and ctrl+u edit the focused
// one, enter accepts a valid change and esc cancels; every other key is text
// in the focused field. While the name is typed enter confirms only the
// pool's exact name, and otherwise clears what was typed.
func (r resourcesModel) Update(msg tea.KeyPressMsg) (resourcesModel, confirmResult) {
	k := msg.String()
	if k == "esc" {
		return r, resultCancelled
	}
	if r.confirming {
		switch k {
		case "enter":
			if r.input == r.pool.Name {
				return r, resultConfirmed
			}
			r.input = ""
		case "backspace":
			if s := []rune(r.input); len(s) > 0 {
				r.input = string(s[:len(s)-1])
			}
		default:
			r.input += msg.Text
		}
		return r, resultPending
	}
	f := &r.fields[r.focus]
	switch k {
	case "enter":
		if r.next() != r.pool.Compute && r.problem() == "" {
			r.confirming = true
		}
	case "tab", "down":
		r.focus = (r.focus + 1) % len(r.fields)
	case "shift+tab", "up":
		r.focus = (r.focus + len(r.fields) - 1) % len(r.fields)
	case "backspace":
		if s := []rune(*f); len(s) > 0 {
			*f = string(s[:len(s)-1])
		}
	case "ctrl+u":
		*f = ""
	default:
		*f += msg.Text
	}
	return r, resultPending
}

// cell draws field i, with the cursor when it is focused.
func (r resourcesModel) cell(i int) string {
	v := Clean(r.fields[i])
	if i == r.focus && !r.confirming {
		v += "▏"
	}
	v = Truncate(v, resourcesCell)
	return "[" + v + strings.Repeat(" ", max(resourcesCell-lipgloss.Width(v), 0)) + "]"
}

// Dialog returns the dialog's title and text.
func (r resourcesModel) Dialog() (title, body string) {
	pad := strings.Repeat(" ", resourcesCell+5)
	lines := []string{
		"Pool: " + Clean(r.pool.Key()),
		"",
		"        request" + pad[len("request"):] + "limit",
		"CPU     " + r.cell(0) + "   " + r.cell(1),
		"Memory  " + r.cell(2) + "   " + r.cell(3),
		"",
	}
	next := r.next()
	changed := false
	for i := range r.fields {
		was, now := r.pool.Compute.Field(i), next.Field(i)
		if was == now {
			continue
		}
		changed = true
		lines = append(lines, fmt.Sprintf("%s: %s → %s", substrate.ComputeLabel(i), orUnset(was), orUnset(now)))
	}
	if why := r.problem(); why != "" {
		lines = append(lines, why)
	}
	if changed {
		lines = append(lines, "")
	}
	lines = append(lines, rolloutText(r.pool.Desired))
	if r.actors != "" {
		lines = append(lines, r.actors)
	}
	lines = append(lines, "")
	if r.confirming {
		lines = append(lines, "Type the pool name to confirm:", "> "+Clean(r.input)+"▏")
	} else {
		lines = append(lines, "tab/↑↓ move · ctrl+u clear · enter apply · esc cancel")
	}
	return "<Resources>", strings.Join(lines, "\n")
}

// orUnset is v, cleaned, or "unset".
func orUnset(v string) string {
	if v == "" {
		return "unset"
	}
	return Clean(v)
}

// rolloutText says what a change of a pool's resources does to its desired
// workers. The controller rolls the pool's Deployment with maxSurge 0 and
// maxUnavailable 10% (at least one pod) and a 60-minute termination grace;
// a terminating worker sends its actors SIGTERM and kills them after 30
// minutes, and an actor still on a worker whose pod is gone is CRASHED.
func rolloutText(desired int32) string {
	const drain = " Draining does not suspend actors: each worker sends its actors SIGTERM, stops them after 30 minutes and is gone within 60; actors still on it then become CRASHED."
	switch {
	case desired <= 0:
		return "The pool has no workers now; those it starts later get the new values."
	case desired == 1:
		return "The pool's 1 worker will be replaced." + drain
	}
	batch := max((desired+9)/10, 1)
	return fmt.Sprintf("All %d workers in this pool will be replaced, about %d at a time.", desired, batch) + drain
}

// poolActorsLine says how many actors are on the workers of p in v: for each
// worker the larger of its reported allocation and the actors assigned to
// it. loading reports that the view's actors are of a previous scope.
func poolActorsLine(v substrate.View, p substrate.Pool, loading bool) string {
	const cannot = "How many actors run on these workers cannot be told: "
	switch {
	case v.Down || v.Actors.Stale() || loading:
		return cannot + "actors unavailable."
	case v.Workers.Stale():
		return cannot + "workers unavailable."
	}
	n := 0
	for _, w := range v.Workers.Items {
		if poolKey(w) == p.Key() {
			n += actorsOn(w, v.Actors.Items)
		}
	}
	if n == 1 {
		return "1 actor is running on these workers."
	}
	return fmt.Sprintf("%d actors are running on these workers.", n)
}

// editPool opens the resources dialog for the pool ref names.
func (m *appModel) editPool(ref substrate.Ref) tea.Cmd {
	if m.cfg.ReadOnly {
		return m.setNotice("read-only mode", false)
	}
	key := ref.Atespace + "/" + ref.Name
	for _, p := range m.view.Pools.Items {
		if p.Key() == key {
			r := newResources(p, poolActorsLine(m.view, p, m.scopeLoading()))
			m.resources = &r
			return nil
		}
	}
	return m.setNotice(Clean(key)+" is gone", false)
}

// resourcesDoneMsg reports the outcome of a SetPoolResources.
type resourcesDoneMsg struct {
	pool substrate.Pool
	err  error
}

// runResources calls SetPoolResources once.
func runResources(src substrate.PoolSource, p substrate.Pool, next substrate.Compute) tea.Cmd {
	return func() tea.Msg {
		return resourcesDoneMsg{pool: p, err: src.SetPoolResources(context.Background(), p.Namespace, p.Name, p.Compute, next)}
	}
}

// resourcesNotice is the notice for a finished SetPoolResources and whether
// it is an error.
func resourcesNotice(m resourcesDoneMsg) (string, bool) {
	key := substrate.Ref{Atespace: m.pool.Namespace, Name: m.pool.Name}
	if m.err != nil {
		return errorNotice(key, m.err), true
	}
	return "resources updated on " + Clean(key.String()) + "; workers are being replaced", false
}

// handleResourcesKey sends a key to the open resources dialog.
func (m appModel) handleResourcesKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	r, res := m.resources.Update(msg)
	switch res {
	case resultPending:
		m.resources = &r
		return m, nil
	case resultCancelled:
		m.resources = nil
		return m, nil
	}
	m.resources = nil
	// The notice does not expire: the result replaces it.
	m.noticeSeq++
	m.floor.SetNotice("updating resources on "+Clean(r.pool.Key())+"…", false)
	if m.cfg.Pools == nil {
		return m, func() tea.Msg { return resourcesDoneMsg{pool: r.pool, err: errNoPools} }
	}
	return m, runResources(m.cfg.Pools, r.pool, r.next())
}
