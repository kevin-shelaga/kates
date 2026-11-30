package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// Action is something an operator can do to an actor.
type Action int

const (
	ActSuspend Action = iota
	ActResume
	ActRevert
	ActLogs
	ActDescribe
)

// Allowed reports whether an actor in state s supports action a. When it does
// not, why explains what the action needs, e.g. "suspend needs a running
// actor"; callers append " (<name> is <STATE>)".
//
// Revert follows the RevertActor rpc comment in ateapi.proto: crashed or
// running actors, or suspended actors with a node-local snapshot. Whether a
// snapshot is node-local is not known here, so every SUSPENDED actor is
// offered and the server rejects the ones without one.
func Allowed(a Action, s substrate.ActorState) (ok bool, why string) {
	switch a {
	case ActSuspend:
		if s == substrate.StateRunning {
			return true, ""
		}
		return false, "suspend needs a running actor"
	case ActResume:
		// RESUMING is allowed: the server's resume continues an interrupted
		// one from where it stopped, so this is how a stuck actor is retried.
		if s == substrate.StateSuspended || s == substrate.StateResuming {
			return true, ""
		}
		return false, "resume needs a suspended actor"
	case ActRevert:
		switch s {
		case substrate.StateRunning, substrate.StateCrashed, substrate.StateSuspended:
			return true, ""
		}
		return false, "revert needs a running, crashed or suspended actor"
	case ActLogs:
		if s == substrate.StateRunning {
			return true, ""
		}
		return false, "logs need a running actor"
	}
	return true, ""
}

// whyNot is the full explanation shown when a is not allowed for actor x.
func whyNot(why string, x substrate.Actor) string {
	return fmt.Sprintf("%s (%s is %s)", why, x.Name, x.State)
}

type confirmResult int

const (
	resultPending confirmResult = iota
	resultConfirmed
	resultCancelled
)

// confirmModel is an open confirmation prompt. Suspend asks y/N, with m
// switching its mode; revert asks for the actor's name to be typed exactly.
type confirmModel struct {
	action  Action
	targets []substrate.Actor
	input   string
	hidden  int                   // marked actors a bulk suspend leaves out because they are not shown
	mode    substrate.SuspendMode // suspend only: async, kubectl ate's default, or sync
}

// newConfirm opens a prompt for a on targets. Revert uses only the first target.
func newConfirm(a Action, targets []substrate.Actor) confirmModel {
	if a == ActRevert && len(targets) > 1 {
		targets = targets[:1]
	}
	return confirmModel{action: a, targets: targets}
}

// Update consumes a key press. Every key is captured while the prompt is open.
func (c confirmModel) Update(msg tea.Msg) (confirmModel, confirmResult) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return c, resultPending
	}
	if k.String() == "esc" {
		return c, resultCancelled
	}
	if c.action != ActRevert {
		switch k.String() {
		case "y", "Y":
			return c, resultConfirmed
		case "n", "N", "enter":
			return c, resultCancelled
		case "m", "tab":
			if c.action == ActSuspend {
				c.mode = 1 - c.mode // async <-> sync
			}
		}
		return c, resultPending
	}
	switch k.String() {
	case "enter":
		if len(c.targets) > 0 && c.input == c.targets[0].Name {
			return c, resultConfirmed
		}
		c.input = ""
	case "backspace":
		if r := []rune(c.input); len(r) > 0 {
			c.input = string(r[:len(r)-1])
		}
	default:
		c.input += k.Text
	}
	return c, resultPending
}

// Render draws the prompt, wrapped to width.
func (c confirmModel) Render(width int) string {
	s := strings.Join(c.sentences(), " ")
	if c.isRevert() {
		s += " " + Clean(c.input)
	}
	return ansi.Wrap(s, max(width, 1), "")
}

// Dialog returns the prompt as a dialog: its title and its text, with the
// typed name on a line of its own for revert, and the mode for suspend. The
// wording is Render's.
func (c confirmModel) Dialog() (title, body string) {
	if c.isRevert() {
		return "<Revert>", strings.Join(c.sentences(), "\n") + "\n> " + Clean(c.input) + "▏"
	}
	body = strings.Join(c.sentences(), " ")
	if c.action == ActSuspend {
		body += "\n\n" + strings.Join(suspendModeLines(c.mode), "\n")
	}
	return "<Suspend>", body
}

// suspendModeLines say what each suspend mode does, the chosen one marked,
// in the words of kubectl ate suspend actor --mode's help
// (cmd/kubectl-ate/internal/cmd/actor.go).
func suspendModeLines(mode substrate.SuspendMode) []string {
	mark := func(m substrate.SuspendMode) string {
		if m == mode {
			return "(•) "
		}
		return "( ) "
	}
	return []string{
		mark(substrate.SuspendAsync) + "async: return once the snapshot is on the worker's node, and upload it in the background",
		mark(substrate.SuspendSync) + "sync: return once the snapshot is in object storage",
		"m switches the mode",
	}
}

func (c confirmModel) isRevert() bool { return c.action == ActRevert && len(c.targets) > 0 }

// sentences is the prompt's text, cleaned, one sentence per element.
func (c confirmModel) sentences() []string {
	switch {
	case c.isRevert():
		return []string{
			fmt.Sprintf("Revert %s to its latest snapshot?", Clean(c.targets[0].Ref.String())),
			"This discards current state.",
			"Type the actor name to confirm:",
		}
	case len(c.targets) == 1:
		return []string{fmt.Sprintf("Suspend %s?%s [y/N]", Clean(c.targets[0].Ref.String()), c.hiddenNote())}
	}
	return []string{fmt.Sprintf("Suspend %d actors?%s [y/N]", len(c.targets), c.hiddenNote())}
}

// hiddenNote discloses marked actors a bulk suspend leaves out.
func (c confirmModel) hiddenNote() string {
	switch {
	case c.hidden == 1:
		return " (1 marked actor is hidden and not included)"
	case c.hidden > 1:
		return fmt.Sprintf(" (%d marked actors are hidden and not included)", c.hidden)
	}
	return ""
}

// Targets returns the refs the prompt acts on.
func (c confirmModel) Targets() []substrate.Ref {
	refs := make([]substrate.Ref, len(c.targets))
	for i, a := range c.targets {
		refs[i] = a.Ref
	}
	return refs
}

// actionDoneMsg reports the outcome of runAction.
type actionDoneMsg struct {
	action Action
	refs   []substrate.Ref
	ok     bool
	failed map[substrate.Ref]error
}

// runAction calls the client for each ref in turn; a suspend uses mode.
func runAction(c substrate.Client, a Action, refs []substrate.Ref, mode substrate.SuspendMode) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		failed := map[substrate.Ref]error{}
		for _, r := range refs {
			var err error
			switch a {
			case ActSuspend:
				err = c.SuspendActor(ctx, r, mode)
			case ActResume:
				err = c.ResumeActor(ctx, r)
			case ActRevert:
				err = c.RevertActor(ctx, r)
			default:
				err = fmt.Errorf("action %d cannot be run", a)
			}
			if err != nil {
				failed[r] = err
			}
		}
		return actionDoneMsg{action: a, refs: refs, ok: len(failed) == 0, failed: failed}
	}
}

var gerunds = map[Action]string{ActSuspend: "suspending", ActResume: "resuming", ActRevert: "reverting"}

// progressNotice is the notice for an action on refs that the server is
// working on: "suspending support/frontend-0…", "suspending 3 actors…".
func progressNotice(a Action, refs []substrate.Ref) string {
	if len(refs) == 1 {
		return gerunds[a] + " " + Clean(refs[0].String()) + "…"
	}
	return fmt.Sprintf("%s %d actors…", gerunds[a], len(refs))
}

// resultNotice is the notice for a finished action and whether it is an
// error. A success keeps the progress wording: the server accepted the
// request and the actor is now changing state.
func resultNotice(m actionDoneMsg) (string, bool) {
	if m.ok {
		return progressNotice(m.action, m.refs), false
	}
	if len(m.refs) == 1 {
		return errorNotice(m.refs[0], m.failed[m.refs[0]]), true
	}
	var parts []string
	for _, r := range m.refs {
		if err, ok := m.failed[r]; ok {
			parts = append(parts, Clean(r.String())+" "+failureReason(err))
		}
	}
	return fmt.Sprintf("%d of %d failed: %s", len(m.failed), len(m.refs), strings.Join(parts, "; ")), true
}

// errorNotice is the notice for a single failed action on r, which it names
// as atespace/name: two atespaces may each have an actor of that name.
func errorNotice(r substrate.Ref, err error) string {
	if substrate.KindOf(err) == substrate.ErrAborted {
		return Clean(r.String()) + " changed since the last refresh; try again"
	}
	return Clean(r.String()) + ": " + failureReason(err)
}

// failureReason says why an action failed, without naming the actor.
func failureReason(err error) string {
	switch substrate.KindOf(err) {
	case substrate.ErrPermission:
		var e *substrate.Error
		if errors.As(err, &e) && e.Permission != "" {
			return "denied: missing " + Clean(e.Permission)
		}
	case substrate.ErrAborted:
		return "changed since the last refresh"
	}
	return strings.TrimSpace(Clean(err.Error()))
}
