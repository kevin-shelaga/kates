package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// Notices for create and delete keys where they do nothing.
const (
	noticeNewWhere    = "press n on the actors, templates, atespaces or tags table"
	noticeTablesFirst = "open a table and select a row first: a w t s g"
)

// deleteModel is the open <Delete …> dialog: the object, the consequence of
// deleting it in plain words, and the name typed so far. Like the revert and
// delete-worker prompts, it confirms only the object's exact name. It
// captures every key but ctrl+c.
type deleteModel struct {
	kind  substrate.Kind
	ref   substrate.Ref
	state string   // what the object is now, as a sentence; may be ""
	lines []string // the consequence
	input string
	// question replaces "Delete <kind> <ref>?" and typed names what the
	// name to type is, for a policy, whose name is its actor's or
	// atespace's; both "" for other objects.
	question, typed string
}

// Update consumes a key press: enter confirms only when the name was typed
// exactly, and otherwise clears what was typed; esc cancels; every other key
// is text.
func (d deleteModel) Update(msg tea.KeyPressMsg) (deleteModel, confirmResult) {
	switch msg.String() {
	case "esc":
		return d, resultCancelled
	case "enter":
		if d.ref.Name != "" && d.input == d.ref.Name {
			return d, resultConfirmed
		}
		d.input = ""
	case "backspace":
		if s := []rune(d.input); len(s) > 0 {
			d.input = string(s[:len(s)-1])
		}
	default:
		d.input += msg.Text
	}
	return d, resultPending
}

// Dialog returns the dialog's title and text.
func (d deleteModel) Dialog() (title, body string) {
	noun, typed := d.kind.String(), d.typed
	if typed == "" {
		typed = noun
	}
	q := d.question
	if q == "" {
		q = fmt.Sprintf("Delete %s %s?", noun, Clean(d.ref.String()))
	}
	lines := []string{q}
	if d.state != "" {
		lines = append(lines, Clean(d.state))
	}
	lines = append(lines, d.lines...)
	lines = append(lines, "", "Type the "+typed+" name to confirm:", "> "+Clean(d.input)+"▏")
	return "<Delete " + noun + ">", strings.Join(lines, "\n")
}

// actorDeleteLines is what deleting a says, from the server's delete
// workflow (cmd/ateapi/internal/controlapi/workflow_delete.go): the workload
// is terminated, volumes detached and deleted, the worker released, and
// everything the actor wrote to object storage collected, but not a tag's
// copy.
func actorDeleteLines(a substrate.Actor) []string {
	var out []string
	switch {
	case a.State == substrate.StateDeleting:
		out = append(out, "Its delete already started; this runs it again from where it stopped.")
	case a.Assignment != nil:
		out = append(out, "Its workload is terminated and its worker released; its volumes are detached and deleted.")
	default:
		out = append(out, "Its volumes are deleted.")
	}
	return append(out, "The snapshots it wrote are deleted from storage; tags keep their own copies. This cannot be undone.")
}

// deleteKey handles ctrl+d: the worker, actor, template, atespace or tag
// the screen points at.
func (m *appModel) deleteKey() tea.Cmd {
	switch {
	case m.screen == screenPulse:
		return m.setNotice(noticeTablesFirst, false)
	case m.screen == screenTable && m.table.res == resWorkers:
		return m.deleteWorker()
	case m.screen == screenFloor || m.onActorsTable():
		return m.deleteActor()
	case m.table.res == resTemplates:
		return m.deleteTemplate()
	case m.table.res == resAtespaces:
		return m.deleteAtespace()
	case m.table.res == resTags:
		return m.deleteTag()
	case m.table.res == resForwards:
		return m.stopForward()
	}
	return m.setNotice(noticeDeleteWorkerWhere, false)
}

// deleteActor opens <Delete actor> for the selected actor: on the Floor
// only one with a drawn cell, which the count-stop rule checked before.
func (m *appModel) deleteActor() tea.Cmd {
	a, ok := m.selectedActor()
	switch {
	case m.cfg.ReadOnly:
		return m.setNotice("read-only mode", false)
	case !ok:
		return nil
	}
	state := "It is " + a.State.String() + "."
	if a.Assignment != nil {
		state = fmt.Sprintf("It is %s on %s.", a.State, Clean(a.Assignment.Worker))
	}
	m.del = &deleteModel{kind: substrate.KindActor, ref: a.Ref, state: state, lines: actorDeleteLines(a)}
	return nil
}

// handleDeleteKey sends a key to the open delete dialog.
func (m appModel) handleDeleteKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	d, res := m.del.Update(msg)
	switch res {
	case resultPending:
		m.del = &d
		return m, nil
	case resultCancelled:
		m.del = nil
		return m, nil
	}
	m.del = nil
	c, ref := m.cfg.Client, d.ref
	var call func(context.Context) error
	switch d.kind {
	case substrate.KindActor:
		call = func(ctx context.Context) error { return c.DeleteActor(ctx, ref) }
	case substrate.KindTemplate:
		call = deleteTemplateCall(c, ref)
	case substrate.KindAtespace:
		call = deleteAtespaceCall(c, ref.Name)
	case substrate.KindTag:
		call = func(ctx context.Context) error { return c.DeleteTag(ctx, ref) }
	case substrate.KindEgressPolicy:
		call = func(ctx context.Context) error { return c.DeleteEgressPolicy(ctx, ref) }
	case substrate.KindAccessPolicy:
		call = func(ctx context.Context) error { return c.DeleteAccessPolicy(ctx, ref.Name) }
	default:
		return m, nil
	}
	cmd := m.startOp(opDelete, d.kind, ref, call)
	return m, cmd
}

// deleteGone reports whether the delete dialog's object is no longer in v,
// judged only from a listing that worked.
func deleteGone(d *deleteModel, v substrate.View) bool {
	switch d.kind {
	case substrate.KindActor:
		return v.Actors.Err == nil && !hasRef(v.Actors.Items, d.ref, func(a substrate.Actor) substrate.Ref { return a.Ref })
	case substrate.KindAtespace:
		return v.Atespaces.Err == nil && !hasRef(v.Atespaces.Items, d.ref, func(a substrate.Atespace) substrate.Ref { return substrate.Ref{Name: a.Name} })
	case substrate.KindTag:
		return v.Tags.Err == nil && v.Tags.At.After(time.Time{}) && !hasRef(v.Tags.Items, d.ref, func(t substrate.Tag) substrate.Ref { return t.Ref })
	case substrate.KindTemplate:
		return v.Templates.Err == nil && v.Templates.At.After(time.Time{}) && !hasRef(v.Templates.Items, d.ref, func(t substrate.Template) substrate.Ref { return t.Ref })
	}
	return false
}

func hasRef[T any](items []T, r substrate.Ref, ref func(T) substrate.Ref) bool {
	for _, it := range items {
		if ref(it) == r {
			return true
		}
	}
	return false
}
