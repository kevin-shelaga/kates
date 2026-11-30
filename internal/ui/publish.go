package ui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// publishModel is the open <Publish tag> or <Unpublish tag> prompt: kubectl
// ate update tag --scope, which flips the tag's scope. It asks y/N and
// captures every key but ctrl+c.
type publishModel struct {
	tag     substrate.Tag
	publish bool // the change: true publishes
}

// Update consumes a key press: y confirms; n, enter and esc cancel; other
// keys do nothing.
func (p publishModel) Update(msg tea.KeyPressMsg) (publishModel, confirmResult) {
	switch msg.String() {
	case "y", "Y":
		return p, resultConfirmed
	case "n", "N", "enter", "esc":
		return p, resultCancelled
	}
	return p, resultPending
}

// Dialog returns the prompt's title and text.
func (p publishModel) Dialog() (title, body string) {
	ref, as := Clean(p.tag.Ref.String()), Clean(p.tag.Atespace)
	if p.publish {
		return "<Publish tag>", strings.Join([]string{
			fmt.Sprintf("Publish %s?", ref),
			"Actors in any atespace may then be created from it; it stays addressed through " + as + ".",
			"[y/N]",
		}, "\n")
	}
	return "<Unpublish tag>", strings.Join([]string{
		fmt.Sprintf("Unpublish %s?", ref),
		"Only actors in " + as + " may then be created from it.",
		"[y/N]",
	}, "\n")
}

// selectedTag is the tag highlighted in the tags table.
func (m appModel) selectedTag() (substrate.Tag, bool) {
	r, ok := m.table.selectedRow()
	if !ok || m.screen != screenTable || m.table.res != resTags {
		return substrate.Tag{}, false
	}
	for _, t := range m.view.Tags.Items {
		if t.Ref == r.ref {
			return t, true
		}
	}
	return substrate.Tag{}, false
}

// publishTag opens the publish prompt for the tag ref names.
func (m *appModel) publishTag(ref substrate.Ref) tea.Cmd {
	if m.cfg.ReadOnly {
		return m.setNotice("read-only mode", false)
	}
	var t substrate.Tag
	found := false
	for _, x := range m.view.Tags.Items {
		if x.Ref == ref {
			t, found = x, true
		}
	}
	switch {
	case !found:
		return m.setNotice(Clean(ref.String())+" is gone", false)
	case !t.Ready:
		// As the server refuses: a tag still being copied names nothing yet.
		return m.setNotice(Clean(ref.String())+" is still being created; its scope can change once it is ready", false)
	}
	m.publish = &publishModel{tag: t, publish: !t.Published}
	return nil
}

// handlePublishKey sends a key to the open publish prompt.
func (m appModel) handlePublishKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p, res := m.publish.Update(msg)
	switch res {
	case resultPending:
		m.publish = &p
		return m, nil
	case resultCancelled:
		m.publish = nil
		return m, nil
	}
	m.publish = nil
	op := opUnpublish
	if p.publish {
		op = opPublish
	}
	c, ref, to := m.cfg.Client, p.tag.Ref, p.publish
	cmd := m.startOp(op, substrate.KindTag, ref, func(ctx context.Context) error { return c.SetTagPublished(ctx, ref, to) })
	return m, cmd
}

// tagDeleteLines is what deleting t says, from the DeleteTag comment in
// ateapi.proto: the tag's snapshot copy is deleted, and actors created from
// it that were not suspended since still point at it.
func tagDeleteLines(v substrate.View, t substrate.Tag) []string {
	out := []string{
		"Deleting a tag releases its snapshot: the copy it owns is deleted from storage.",
		"Actors created from it that have not been suspended since still point at that snapshot and become unrecoverable. This cannot be undone.",
	}
	for _, tp := range v.Templates.Items {
		if tp.UID != "" && tp.UID == t.Name && tp.Atespace == t.Atespace {
			out = append(out, "It is the golden tag of template "+Clean(tp.Ref.String())+": new actors of that template start from it.")
		}
	}
	return out
}

// deleteTag opens <Delete tag> for the highlighted tag.
func (m *appModel) deleteTag() tea.Cmd {
	if m.cfg.ReadOnly {
		return m.setNotice("read-only mode", false)
	}
	t, ok := m.selectedTag()
	if !ok {
		return nil
	}
	scope := "It is for " + Clean(t.Atespace) + " only."
	if t.Published {
		scope = "It is published."
	}
	m.del = &deleteModel{kind: substrate.KindTag, ref: t.Ref, state: scope, lines: tagDeleteLines(m.view, t)}
	return nil
}
