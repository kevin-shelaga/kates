package ui

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// opKind is a create, delete or publish kates sends for one object.
type opKind int

const (
	opCreate opKind = iota
	opDelete
	opPublish
	opUnpublish
)

var (
	opGerund = map[opKind]string{opCreate: "creating", opDelete: "deleting", opPublish: "publishing", opUnpublish: "unpublishing"}
	opPast   = map[opKind]string{opCreate: "created", opDelete: "deleted", opPublish: "published", opUnpublish: "unpublished"}
)

// opDoneMsg reports the outcome of an op.
type opDoneMsg struct {
	op   opKind
	kind substrate.Kind
	ref  substrate.Ref
	err  error
}

// startOp shows that op on ref is under way, "deleting support/foo…", and
// returns the command that makes the call once. The notice does not expire:
// the result replaces it.
func (m *appModel) startOp(op opKind, kind substrate.Kind, ref substrate.Ref, call func(context.Context) error) tea.Cmd {
	m.noticeSeq++
	m.floor.SetNotice(opGerund[op]+" "+objectName(kind, ref)+"…", false)
	ctx := m.ctx
	return func() tea.Msg {
		return opDoneMsg{op: op, kind: kind, ref: ref, err: call(ctx)}
	}
}

// handleOpDone shows the outcome and refreshes at once: an error stays until
// the next key; what was created is selected once the table shows it; a
// deleted atespace that was the scope leaves the scope at all.
func (m appModel) handleOpDone(msg opDoneMsg) (tea.Model, tea.Cmd) {
	if m.viewer != nil && m.viewer.ref == msg.ref && m.viewer.kind == msg.kind {
		m.viewer.Invalidate()
	}
	switch msg.kind {
	case substrate.KindTemplate:
		m.poller.RefreshTemplates()
	case substrate.KindTag:
		m.poller.RefreshTags()
	}
	if msg.err != nil {
		notice := m.setNotice(objectErrorNotice(msg.kind, msg.ref, msg.err), true)
		poll := m.pollNow()
		return m, tea.Batch(notice, poll)
	}
	if msg.op == opCreate && !isPolicy(msg.kind) {
		m.selectAfter = msg.ref.String()
	}
	notice := m.setNotice(opPast[msg.op]+" "+objectName(msg.kind, msg.ref), false)
	var scope tea.Cmd
	if msg.op == opDelete && msg.kind == substrate.KindAtespace && msg.ref.Name == m.cfg.Atespace {
		scope = m.setScope("")
	}
	poll := m.pollNow()
	return m, tea.Batch(notice, scope, poll)
}

// newKey handles n: the form or editor for a new object of the table shown.
func (m *appModel) newKey() tea.Cmd {
	if m.screen != screenTable {
		return m.setNotice(noticeNewWhere, false)
	}
	switch m.table.res {
	case resActors, resTemplates, resAtespaces, resTags:
	default:
		return m.setNotice(noticeNewWhere, false)
	}
	if m.cfg.ReadOnly {
		return m.setNotice("read-only mode", false)
	}
	switch m.table.res {
	case resActors:
		f := newActorForm(m.view, m.cfg.Atespace)
		m.form = &f
	case resTemplates:
		return m.newTemplate()
	case resAtespaces:
		f := newAtespaceForm()
		m.form = &f
	case resTags:
		f := newTagForm(m.view, m.cfg.Atespace)
		m.form = &f
	}
	return nil
}

// handleFormKey sends a key to the open form, and sends the form once it
// is confirmed.
func (m appModel) handleFormKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f, res := m.form.Update(msg)
	switch res {
	case resultPending:
		m.form = &f
		return m, nil
	case resultCancelled:
		m.form = nil
		return m, nil
	}
	m.form = nil
	c := m.cfg.Client
	switch f.kind {
	case formActor:
		ref := substrate.Ref{Atespace: f.value(actorAtespace), Name: f.value(fieldName)}
		n := substrate.NewActor{Ref: ref}
		n.Template, _ = substrate.ParseRef(f.value(actorTemplate), ref.Atespace)
		if t := f.value(actorTag); t != "" {
			tag, _ := substrate.ParseRef(t, ref.Atespace)
			n.Tag = &tag
		}
		cmd := m.startOp(opCreate, substrate.KindActor, ref, func(ctx context.Context) error { return c.CreateActor(ctx, n) })
		return m, cmd
	case formTag:
		ref := substrate.Ref{Atespace: f.value(tagAtespace), Name: f.value(fieldName)}
		pub, _ := parseTagScope(f.value(tagScope))
		n := substrate.NewTag{Ref: ref, Actor: f.value(tagActor), Published: pub}
		cmd := m.startOp(opCreate, substrate.KindTag, ref, func(ctx context.Context) error { return c.CreateTag(ctx, n) })
		return m, cmd
	case formForward:
		cmd := m.startForward(f)
		return m, cmd
	case formAtespace:
		name := f.value(fieldName)
		cmd := m.startOp(opCreate, substrate.KindAtespace, substrate.Ref{Name: name}, func(ctx context.Context) error { return c.CreateAtespace(ctx, name) })
		return m, cmd
	}
	return m, nil
}
