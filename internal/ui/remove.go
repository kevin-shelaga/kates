package ui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// noticeDeleteWorkerWhere answers ctrl+d anywhere but the workers table.
const noticeDeleteWorkerWhere = "press w and select a worker to delete it"

// removeModel is the open delete-worker dialog: the worker and its pool as
// shown when it opened, and the name typed so far. It captures every key but
// ctrl+c.
type removeModel struct {
	worker substrate.Worker
	pool   substrate.Pool // Desired is the from
	input  string
}

// Update consumes a key press: enter confirms only when the worker's pod name
// was typed exactly (the pod name is readable; a worker's own name is its pod
// UID on a real cluster), and otherwise clears what was typed; esc cancels; every
// other key is text, as in the revert prompt.
func (r removeModel) Update(msg tea.KeyPressMsg) (removeModel, confirmResult) {
	switch msg.String() {
	case "esc":
		return r, resultCancelled
	case "enter":
		if r.worker.Pod != "" && r.input == r.worker.Pod {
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

// Dialog returns the dialog's title and text.
func (r removeModel) Dialog() (title, body string) {
	return "<Delete worker>", strings.Join([]string{
		fmt.Sprintf("Delete worker pod %s of pool %s?", Clean(r.worker.Pod), Clean(r.pool.Key())),
		fmt.Sprintf("Workers: %d → %d", r.pool.Desired, r.pool.Desired-1),
		"The pod is removed and the pool shrinks by one. This cannot be undone from kates.",
		"Type the pod name to confirm:",
		"> " + Clean(r.input) + "▏",
	}, "\n")
}

// actorsWord is "1 actor" or "n actors".
func actorsWord(n int) string {
	if n == 1 {
		return "1 actor"
	}
	return fmt.Sprintf("%d actors", n)
}

// actorsOn is how many actors w holds by actors: the larger of its reported
// allocation and the actors assigned to it, so a disagreement never makes it
// look emptier than it is.
func actorsOn(w substrate.Worker, actors []substrate.Actor) int {
	n := 0
	for _, a := range actors {
		if a.Assignment != nil && a.Assignment.Worker == w.Name {
			n++
		}
	}
	return max(n, int(w.Allocated.Actors))
}

// refusal is why a worker may not be deleted, as the notice says it.
type refusal string

func (r refusal) Error() string { return string(r) }

func busyRefusal(w substrate.Worker, n int) refusal {
	return refusal(fmt.Sprintf("%s has %s; suspend or move them first (enter lists them)", Clean(w.Name), actorsWord(n)))
}

func unconfirmedRefusal(w substrate.Worker, what string) refusal {
	return refusal(fmt.Sprintf("cannot confirm %s is empty: %s unavailable", Clean(w.Name), what))
}

// removeTarget is the worker ctrl+d deletes and its pool, judged from the
// current view. When there is none, why says so ("" = nothing selected).
func (m appModel) removeTarget() (w substrate.Worker, p substrate.Pool, why string, ok bool) {
	if m.screen != screenTable || m.table.res != resWorkers {
		return w, p, noticeDeleteWorkerWhere, false
	}
	if m.cfg.ReadOnly {
		return w, p, "read-only mode", false
	}
	r, sel := m.table.selectedRow()
	if !sel {
		return w, p, "", false
	}
	found := false
	for _, x := range m.view.Workers.Items {
		if x.Name == r.key {
			w, found = x, true
		}
	}
	v := m.view
	switch {
	case !found:
		return w, p, Clean(r.key) + " is gone", false
	case v.Down || v.Actors.Stale() || m.scopeLoading():
		return w, p, string(unconfirmedRefusal(w, "actors")), false
	case v.Workers.Stale():
		return w, p, string(unconfirmedRefusal(w, "workers")), false
	}
	if n := actorsOn(w, v.Actors.Items); n > 0 {
		return w, p, string(busyRefusal(w, n)), false
	}
	cannot := "cannot delete " + Clean(w.Name) + ": "
	if err := v.Pools.Err; err != nil {
		return w, p, cannot + unavailableText("pools", err, false), false
	}
	found = false
	for _, x := range v.Pools.Items {
		if x.Key() == poolKey(w) {
			p, found = x, true
		}
	}
	switch {
	case !found:
		return w, p, cannot + "no pool " + Clean(poolKey(w)) + " found", false
	case w.Pod == "":
		return w, p, cannot + "its pod is not known", false
	case p.Desired <= 0:
		return w, p, cannot + "pool " + Clean(p.Key()) + " has no desired worker", false
	}
	return w, p, "", true
}

// deleteWorker opens the delete-worker dialog for the selected worker.
func (m *appModel) deleteWorker() tea.Cmd {
	w, p, why, ok := m.removeTarget()
	if !ok {
		if why == "" {
			return nil
		}
		return m.setNotice(why, false)
	}
	m.remove = &removeModel{worker: w, pool: p}
	return nil
}

// handleRemoveKey sends a key to the open delete-worker dialog.
func (m appModel) handleRemoveKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	r, res := m.remove.Update(msg)
	switch res {
	case resultPending:
		m.remove = &r
		return m, nil
	case resultCancelled:
		m.remove = nil
		return m, nil
	}
	m.remove = nil
	// The notice does not expire: the result replaces it.
	m.noticeSeq++
	m.floor.SetNotice("deleting "+Clean(r.worker.Name)+"…", false)
	if m.cfg.Pools == nil {
		return m, func() tea.Msg { return removeDoneMsg{worker: r.worker, pool: r.pool, err: errNoPools} }
	}
	return m, runRemove(m.cfg.Client, m.cfg.Pools, r.worker, r.pool)
}

// removeDoneMsg reports the outcome of a delete-worker request.
type removeDoneMsg struct {
	worker substrate.Worker
	pool   substrate.Pool
	err    error
}

// runRemove checks once more, against fresh listings, that the worker is
// still there unchanged and holds no actor, then calls RemoveWorker once.
func runRemove(c substrate.Client, src substrate.PoolSource, w substrate.Worker, p substrate.Pool) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		err := recheckEmpty(ctx, c, w)
		if err == nil {
			err = src.RemoveWorker(ctx, p.Namespace, p.Name, w.Pod, p.Desired)
		}
		return removeDoneMsg{worker: w, pool: p, err: err}
	}
}

// recheckEmpty refuses unless fresh listings show w as it was, with no actor
// in any atespace.
func recheckEmpty(ctx context.Context, c substrate.Client, w substrate.Worker) error {
	if c == nil {
		return unconfirmedRefusal(w, "workers")
	}
	workers, err := c.ListWorkers(ctx)
	if err != nil {
		return unconfirmedRefusal(w, "workers")
	}
	var now substrate.Worker
	found := false
	for _, x := range workers {
		if x.Name == w.Name {
			now, found = x, true
		}
	}
	switch {
	case !found:
		return refusal(Clean(w.Name) + " is gone")
	case now.Pod != w.Pod || now.Namespace != w.Namespace || now.Pool != w.Pool:
		return refusal(Clean(w.Name) + " changed since the last refresh; try again")
	}
	actors, err := c.ListActors(ctx, "")
	if err != nil {
		return unconfirmedRefusal(w, "actors")
	}
	if n := actorsOn(now, actors); n > 0 {
		return busyRefusal(w, n)
	}
	return nil
}

// removeNotice is the notice for a finished delete-worker request and
// whether it is an error.
func removeNotice(m removeDoneMsg) (string, bool) {
	if r, ok := m.err.(refusal); ok {
		return string(r), true
	}
	if m.err != nil {
		return Clean(m.worker.Name) + ": " + strings.TrimSpace(Clean(m.err.Error())), true
	}
	return fmt.Sprintf("deleting %s; %s %d → %d", Clean(m.worker.Name), Clean(m.pool.Key()), m.pool.Desired, m.pool.Desired-1), false
}
