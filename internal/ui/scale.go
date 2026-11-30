package ui

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

const (
	// noticeScaleWhere answers +, - and = anywhere but the pools table.
	noticeScaleWhere = "press o and select a pool to scale it"
	// noticeScaleOnWorker answers +, - and = on the workers table.
	noticeScaleOnWorker = "press o for pools to scale one"
)

// scalePlan is what lowering a pool's replicas could remove, judged from a
// view: only a registered worker known to hold no actor is removable.
type scalePlan struct {
	// empty are the removable workers in the order they are removed: those
	// not yet ACTIVE first (the newest, in practice), then by pod name, the
	// last first, so the choice is deterministic.
	empty []substrate.Worker
	// registered counts the pool's registered workers that are not
	// draining: the rest of its desired pods cannot be seen.
	registered int32
	// unknown names the listing that could not be read ("actors",
	// "workers" or "pools"); "" when the plan is known.
	unknown string
}

// planScale judges pool p from v. loading reports that the view's actors are
// of a previous scope.
func planScale(v substrate.View, p substrate.Pool, loading bool) scalePlan {
	var plan scalePlan
	switch {
	case v.Down || v.Actors.Stale() || loading:
		plan.unknown = "actors"
	case v.Workers.Stale():
		plan.unknown = "workers"
	case v.Pools.Stale():
		plan.unknown = "pools"
	}
	for _, w := range v.Workers.Items {
		if poolKey(w) != p.Key() || w.State == substrate.WorkerDraining {
			continue // another pool's, or its pod is already going
		}
		plan.registered++
		if w.Pod != "" && actorsOn(w, v.Actors.Items) == 0 {
			plan.empty = append(plan.empty, w)
		}
	}
	sort.SliceStable(plan.empty, func(i, j int) bool {
		a, b := plan.empty[i], plan.empty[j]
		if (a.State == substrate.WorkerActive) != (b.State == substrate.WorkerActive) {
			return b.State == substrate.WorkerActive
		}
		return a.Pod > b.Pod
	})
	if plan.unknown != "" {
		plan.empty = nil
	}
	return plan
}

// scaleDownRefusal is why n workers of p may not be removed under plan, or
// "" when they may.
func scaleDownRefusal(p substrate.Pool, plan scalePlan, n int) string {
	key := Clean(p.Key())
	switch {
	case plan.unknown != "":
		return "cannot confirm the workers of " + key + " are empty: " + plan.unknown + " unavailable"
	case len(plan.empty) < n:
		return fmt.Sprintf("%s has %s; removing %d needs %d (suspend actors first)", key, emptyWord(len(plan.empty)), n, n)
	}
	return ""
}

// emptyWord is "1 empty worker" or "n empty workers".
func emptyWord(n int) string {
	if n == 1 {
		return "1 empty worker"
	}
	return fmt.Sprintf("%d empty workers", n)
}

// workersWord is "1 worker" or "n workers".
func workersWord(n int) string {
	if n == 1 {
		return "1 worker"
	}
	return fmt.Sprintf("%d workers", n)
}

// prefill is the count key k opens the scale dialog with: one more for +,
// one fewer for - (never below 0), the current count for =.
func prefill(k string, desired int32) int32 {
	switch k {
	case "+":
		return min(desired+1, substrate.MaxReplicas)
	case "-":
		return max(desired-1, 0)
	}
	return desired
}

// scaleModel is the open scale dialog: the pool's desired replica count, to
// be set from pool.Desired to the count typed. Raising it by at most
// substrate.ConfirmScaleStep is confirmed with enter; a larger increase and
// any decrease then ask for the pool's name. It captures every key but
// ctrl+c.
type scaleModel struct {
	pool       substrate.Pool // as shown when the dialog opened: Desired is the from
	plan       scalePlan      // what a decrease removes, judged when it opened
	text       string         // the count typed: digits only, "" or 0..MaxReplicas
	fresh      bool           // the next digit replaces the count instead of extending it
	confirming bool           // the count is chosen; the pool's name is being typed
	input      string         // the name typed so far
}

func newScale(p substrate.Pool, to int32, plan scalePlan) scaleModel {
	return scaleModel{pool: p, plan: plan, text: strconv.Itoa(int(to)), fresh: true}
}

// to is the count entered, when there is one.
func (s scaleModel) to() (int32, bool) {
	n, err := strconv.Atoi(s.text)
	if err != nil || n < 0 || n > substrate.MaxReplicas {
		return 0, false
	}
	return int32(n), true
}

// refusal is why the entered count may not be set, or "".
func (s scaleModel) refusal() string {
	to, ok := s.to()
	if !ok || to >= s.pool.Desired {
		return ""
	}
	return scaleDownRefusal(s.pool, s.plan, int(s.pool.Desired-to))
}

// removed are the workers the entered count removes, in order.
func (s scaleModel) removed() []substrate.Worker {
	to, ok := s.to()
	if !ok || to >= s.pool.Desired || s.refusal() != "" {
		return nil
	}
	return s.plan.empty[:s.pool.Desired-to]
}

// needsName reports whether the entered count is confirmed by typing the
// pool's name.
func (s scaleModel) needsName() bool {
	to, _ := s.to()
	return to < s.pool.Desired || to-s.pool.Desired > substrate.ConfirmScaleStep
}

// Update consumes a key press. While the count is edited a digit,
// backspace, ↑ or ↓ changes it, enter accepts a change that may be made and
// esc cancels; every other key does nothing. While the name is typed enter
// confirms only the pool's exact name, and otherwise clears what was typed;
// every other key but esc is text.
func (s scaleModel) Update(msg tea.KeyPressMsg) (scaleModel, confirmResult) {
	k := msg.String()
	if k == "esc" {
		return s, resultCancelled
	}
	if s.confirming {
		switch k {
		case "enter":
			if s.input == s.pool.Name {
				return s, resultConfirmed
			}
			s.input = ""
		case "backspace":
			if r := []rune(s.input); len(r) > 0 {
				s.input = string(r[:len(r)-1])
			}
		default:
			s.input += msg.Text
		}
		return s, resultPending
	}
	switch k {
	case "enter":
		to, ok := s.to()
		switch {
		case !ok || to == s.pool.Desired || s.refusal() != "":
		case s.needsName():
			s.confirming = true
		default:
			return s, resultConfirmed
		}
	case "up", "down":
		n, ok := s.to()
		if !ok {
			n = s.pool.Desired
		}
		if k == "up" {
			n = min(n+1, substrate.MaxReplicas)
		} else {
			n = max(n-1, 0)
		}
		s.text, s.fresh = strconv.Itoa(int(n)), true
	case "backspace":
		if s.text != "" {
			s.text = s.text[:len(s.text)-1]
		}
		s.fresh = false
	case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9":
		next := s.text + k
		if s.fresh || s.text == "0" {
			next = k
		}
		if n, err := strconv.Atoi(next); err == nil && n <= substrate.MaxReplicas {
			s.text, s.fresh = next, false
		}
	}
	return s, resultPending
}

// Dialog returns the dialog's title and text.
func (s scaleModel) Dialog() (title, body string) {
	from := s.pool.Desired
	to, ok := s.to()
	target, meaning := "?", ""
	if ok {
		target = strconv.Itoa(int(to))
		switch {
		case to > from:
			meaning = workersWord(int(to-from)) + " will be added"
		case to < from:
			meaning = workersWord(int(from-to)) + " will be removed"
			if why := s.refusal(); why != "" {
				meaning = why
			}
		default:
			meaning = "no change"
		}
	}
	lines := []string{
		"Pool: " + Clean(s.pool.Key()),
		fmt.Sprintf("Replicas: [%s]   %d → %s", s.text, from, target),
		meaning,
	}
	if gone := s.removed(); len(gone) > 0 {
		pods := make([]string, len(gone))
		for i, w := range gone {
			pods[i] = Clean(w.Pod)
		}
		lines = append(lines, "Removing: "+strings.Join(pods, ", "))
	}
	if ok && to < from && s.plan.unknown == "" && s.plan.registered < from {
		lines = append(lines, fmt.Sprintf("%d of %d desired workers are registered and not draining; the others cannot be checked and do not count as empty.", s.plan.registered, from))
	}
	lines = append(lines, "")
	if s.confirming {
		lines = append(lines, "Type the pool name to confirm:", "> "+Clean(s.input)+"▏")
	} else {
		lines = append(lines, fmt.Sprintf("↑↓ or type 0-%d · enter scale · esc cancel", substrate.MaxReplicas))
	}
	return "<Scale pool>", strings.Join(lines, "\n")
}

// scaleDoneMsg reports the outcome of a scale: up when pods is nil, down
// removing pods otherwise.
type scaleDoneMsg struct {
	pool     substrate.Pool
	from, to int32
	pods     []string
	err      error
}

// runScaleUp calls ScalePool once.
func runScaleUp(src substrate.PoolSource, p substrate.Pool, to int32) tea.Cmd {
	return func() tea.Msg {
		return scaleDoneMsg{pool: p, from: p.Desired, to: to, err: src.ScalePool(context.Background(), p.Namespace, p.Name, p.Desired, to)}
	}
}

// runScaleDown checks once more, against fresh listings, that each chosen
// worker is still there unchanged and holds no actor, then calls
// ScaleDownPool once.
func runScaleDown(c substrate.Client, src substrate.PoolSource, p substrate.Pool, chosen []substrate.Worker) tea.Cmd {
	pods := make([]string, len(chosen))
	for i, w := range chosen {
		pods[i] = w.Pod
	}
	to := p.Desired - int32(len(chosen))
	return func() tea.Msg {
		ctx := context.Background()
		err := recheckScaleDown(ctx, c, p, chosen)
		if err == nil {
			err = src.ScaleDownPool(ctx, p.Namespace, p.Name, p.Desired, pods)
		}
		return scaleDoneMsg{pool: p, from: p.Desired, to: to, pods: pods, err: err}
	}
}

// recheckScaleDown refuses unless fresh listings show each chosen worker as
// it was, not draining, with no actor in any atespace.
func recheckScaleDown(ctx context.Context, c substrate.Client, p substrate.Pool, chosen []substrate.Worker) error {
	unconfirmed := func(what string) error {
		return refusal(scaleDownRefusal(p, scalePlan{unknown: what}, len(chosen)))
	}
	if c == nil {
		return unconfirmed("workers")
	}
	workers, err := c.ListWorkers(ctx)
	if err != nil {
		return unconfirmed("workers")
	}
	actors, err := c.ListActors(ctx, "")
	if err != nil {
		return unconfirmed("actors")
	}
	for _, w := range chosen {
		var now substrate.Worker
		found := false
		for _, x := range workers {
			if x.Name == w.Name {
				now, found = x, true
			}
		}
		switch {
		case !found:
			return refusal(Clean(w.Name) + " is gone; nothing was changed")
		case now.Pod != w.Pod || now.Namespace != w.Namespace || now.Pool != w.Pool || now.State == substrate.WorkerDraining:
			return refusal(Clean(w.Name) + " changed since the last refresh; try again")
		}
		if n := actorsOn(now, actors); n > 0 {
			return refusal(fmt.Sprintf("%s has %s now; nothing was changed (suspend actors first)", Clean(w.Name), actorsWord(n)))
		}
	}
	return nil
}

// scaleNotice is the notice for a finished scale and whether it is an error.
func scaleNotice(m scaleDoneMsg) (string, bool) {
	key := substrate.Ref{Atespace: m.pool.Namespace, Name: m.pool.Name}
	if r, ok := m.err.(refusal); ok {
		return string(r), true
	}
	if m.err != nil {
		return errorNotice(key, m.err), true
	}
	s := fmt.Sprintf("scaled %s %d → %d", Clean(key.String()), m.from, m.to)
	if len(m.pods) > 0 {
		pods := make([]string, len(m.pods))
		for i, p := range m.pods {
			pods[i] = Clean(p)
		}
		s = fmt.Sprintf("scaling %s %d → %d; removing %s", Clean(key.String()), m.from, m.to, strings.Join(pods, ", "))
	}
	return s, false
}

// selectedPool is the pool of the selected row of the pools table. When
// there is none, why says so ("" = nothing selected).
func (m appModel) selectedPool() (p substrate.Pool, why string, ok bool) {
	r, sel := m.table.selectedRow()
	if !sel {
		return p, "", false
	}
	for _, x := range m.view.Pools.Items {
		if x.Key() == r.key {
			return x, "", true
		}
	}
	return p, Clean(r.key) + " is gone", false
}

// scaleKey opens the scale dialog for +, - or = on the pools table.
func (m *appModel) scaleKey(k string) tea.Cmd {
	switch {
	case m.screen == screenTable && m.table.res == resWorkers:
		return m.setNotice(noticeScaleOnWorker, false)
	case m.screen != screenTable || m.table.res != resPools:
		return m.setNotice(noticeScaleWhere, false)
	case m.cfg.ReadOnly:
		return m.setNotice("read-only mode", false)
	}
	p, why, ok := m.selectedPool()
	if !ok {
		if why == "" {
			return nil
		}
		return m.setNotice(why, false)
	}
	to := prefill(k, p.Desired)
	plan := planScale(m.view, p, m.scopeLoading())
	if to < p.Desired {
		if why := scaleDownRefusal(p, plan, int(p.Desired-to)); why != "" {
			return m.setNotice(why, false)
		}
	}
	s := newScale(p, to, plan)
	m.scale = &s
	return nil
}

// handleScaleKey sends a key to the open scale dialog.
func (m appModel) handleScaleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s, res := m.scale.Update(msg)
	switch res {
	case resultPending:
		m.scale = &s
		return m, nil
	case resultCancelled:
		m.scale = nil
		return m, nil
	}
	m.scale = nil
	to, _ := s.to()
	// The notice does not expire: the result replaces it.
	m.noticeSeq++
	m.floor.SetNotice(fmt.Sprintf("scaling %s %d → %d…", Clean(s.pool.Key()), s.pool.Desired, to), false)
	if m.cfg.Pools == nil {
		return m, func() tea.Msg { return scaleDoneMsg{pool: s.pool, from: s.pool.Desired, to: to, err: errNoPools} }
	}
	if to < s.pool.Desired {
		return m, runScaleDown(m.cfg.Client, m.cfg.Pools, s.pool, s.removed())
	}
	return m, runScaleUp(m.cfg.Pools, s.pool, to)
}
