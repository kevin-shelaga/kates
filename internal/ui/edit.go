package ui

import (
	"io"
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// Notices for an edit that cannot or did not happen.
const (
	noticeNoChanges     = "edit cancelled: no changes"
	noticeOnlyActors    = "only actors can be edited"
	noticeTemplatesEdit = "templates cannot be edited: Substrate v1 has no update call for them"
)

// editReadyMsg reports that an actor's or a policy's YAML was written to
// path for editing.
type editReadyMsg struct {
	kind substrate.Kind
	ref  substrate.Ref
	path string
	orig string
	err  error
}

// editorDoneMsg reports that the editor exited, with its error.
type editorDoneMsg struct {
	kind substrate.Kind
	ref  substrate.Ref
	path string
	orig string
	err  error
}

// editDoneMsg reports the outcome of the update.
type editDoneMsg struct {
	kind substrate.Kind
	ref  substrate.Ref
	err  error
}

// editorCommand is the editor for path: $VISUAL, else $EDITOR, else vi. The
// value may carry arguments, as in "code -w".
func editorCommand(getenv func(string) string, path string) *exec.Cmd {
	fields := strings.Fields(getenv("VISUAL"))
	if len(fields) == 0 {
		fields = strings.Fields(getenv("EDITOR"))
	}
	if len(fields) == 0 {
		fields = []string{"vi"}
	}
	return exec.Command(fields[0], append(fields[1:], path)...)
}

// execEditor returns the function that suspends the UI and runs the editor
// on path, its stderr going to stderr (nil: the process's stderr).
func execEditor(stderr io.Writer) func(string, func(error) tea.Msg) tea.Cmd {
	return func(path string, done func(error) tea.Msg) tea.Cmd {
		c := editorCommand(os.Getenv, path)
		if stderr != nil {
			c.Stderr = stderr
		}
		return tea.ExecProcess(c, tea.ExecCallback(done))
	}
}

// editTarget is what e edits: the actor of the open YAML view, else what y
// would show.
func (m appModel) editTarget() (substrate.Kind, substrate.Ref, bool) {
	if v := m.viewer; v != nil {
		return v.kind, v.ref, v.mode == viewYAML
	}
	return m.yamlTarget()
}

// startEdit begins editing the target actor: its YAML is fetched and written
// to a private temp file, and editReadyMsg starts the editor on it.
func (m *appModel) startEdit() tea.Cmd {
	kind, ref, ok := m.editTarget()
	switch {
	case !ok:
		return nil
	case kind == substrate.KindTemplate:
		return m.setNotice(noticeTemplatesEdit, false)
	case kind == substrate.KindPool:
		return m.editPool(ref)
	case kind == substrate.KindTag:
		return m.publishTag(ref)
	case kind == substrate.KindEgressPolicy || kind == substrate.KindAccessPolicy:
		return m.editPolicy(kind, ref)
	case kind != substrate.KindActor:
		return m.setNotice(noticeOnlyActors, false)
	case m.cfg.ReadOnly:
		return m.setNotice("read-only mode", false)
	}
	m.noticeSeq++
	m.floor.SetNotice("opening "+Clean(ref.String())+" in the editor…", false)
	c, ctx, dir := m.cfg.Client, m.ctx, m.tempDir
	return func() tea.Msg {
		text, err := c.Describe(ctx, substrate.KindActor, ref)
		if err != nil {
			return editReadyMsg{kind: substrate.KindActor, ref: ref, err: err}
		}
		path, err := writeTemp(dir, text)
		return editReadyMsg{kind: substrate.KindActor, ref: ref, path: path, orig: text, err: err}
	}
}

// writeTemp writes text to a new 0600 .yaml file in dir ("" = the system
// temp directory). On failure no file is left behind.
func writeTemp(dir, text string) (string, error) {
	f, err := os.CreateTemp(dir, "kates-edit-*.yaml")
	if err != nil {
		return "", err
	}
	path := f.Name()
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.WriteString(text)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func (m appModel) handleEditReady(msg editReadyMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		cmd := m.setNotice(objectErrorNotice(msg.kind, msg.ref, msg.err), true)
		return m, cmd
	}
	done := func(err error) tea.Msg {
		return editorDoneMsg{kind: msg.kind, ref: msg.ref, path: msg.path, orig: msg.orig, err: err}
	}
	return m, m.edit(msg.path, done)
}

// handleEditorDone reads the edited file, removes it, and sends the YAML to
// the server when the editor succeeded and changed it.
func (m appModel) handleEditorDone(msg editorDoneMsg) (tea.Model, tea.Cmd) {
	b, err := os.ReadFile(msg.path)
	_ = os.Remove(msg.path)
	if msg.err != nil || err != nil || string(b) == msg.orig {
		cmd := m.setNotice(noticeNoChanges, false)
		return m, cmd
	}
	m.noticeSeq++
	m.floor.SetNotice("updating "+objectName(msg.kind, msg.ref)+"…", false)
	c, ctx, kind, ref, text := m.cfg.Client, m.ctx, msg.kind, msg.ref, string(b)
	return m, func() tea.Msg {
		var err error
		switch kind {
		case substrate.KindEgressPolicy:
			err = c.UpdateEgressPolicy(ctx, ref, text)
		case substrate.KindAccessPolicy:
			err = c.UpdateAccessPolicy(ctx, ref.Name, text)
		default:
			err = c.UpdateActor(ctx, ref, text)
		}
		return editDoneMsg{kind: kind, ref: ref, err: err}
	}
}

func (m appModel) handleEditDone(msg editDoneMsg) (tea.Model, tea.Cmd) {
	if m.viewer != nil && m.viewer.ref == msg.ref && m.viewer.kind == msg.kind {
		m.viewer.Invalidate() // after a failure too: the YAML shows what won
	}
	if msg.err != nil {
		cmd := m.setNotice(objectErrorNotice(msg.kind, msg.ref, msg.err), true)
		return m, cmd
	}
	notice := m.setNotice("updated "+objectName(msg.kind, msg.ref), false)
	poll := m.pollNow()
	return m, tea.Batch(notice, poll)
}
