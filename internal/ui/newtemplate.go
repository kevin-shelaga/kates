package ui

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"sigs.k8s.io/yaml"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// noticeCreateCancelled answers an editor that left the starter manifest
// unchanged or empty.
const noticeCreateCancelled = "create cancelled"

// templateHeader opens every starter manifest. Comments are not sent.
const templateHeader = `# New actor template: one ateapi.ActorTemplate in its protojson form, as
# kubectl ate create actor-template -f reads it. Its atespace and name come
# from metadata; the atespace must exist. Templates cannot be updated and a
# name in use is refused, so give it a new name.
# Save to create it; leave it unchanged or empty to cancel.
`

// templateSkeleton is the starter manifest when no template is highlighted:
// the fields the API requires (metadata with its atespace, a container, cpu
// and memory limits), shaped like the module's example manifests.
func templateSkeleton(atespace string) string {
	return templateHeader + `metadata:
  atespace: ` + atespace + `
  name: my-template
containers:
- name: main
  image: registry.example/app:latest
resources:
  limits:
    cpu_millicores: 1000
    memory_bytes: 536870912 # 512Mi
`
}

// serverFields are the metadata fields the server assigns, which a
// starter manifest leaves out.
var serverFields = []string{"uid", "version", "create_time", "update_time", "delete_time", "createTime", "updateTime", "deleteTime"}

// templateStarter is a template's YAML as a starter manifest: without its
// status and server-assigned metadata.
func templateStarter(text string) (string, error) {
	var obj map[string]any
	if err := yaml.Unmarshal([]byte(text), &obj); err != nil {
		return "", err
	}
	delete(obj, "status")
	if md, ok := obj["metadata"].(map[string]any); ok {
		for _, k := range serverFields {
			delete(md, k)
		}
	}
	out, err := yaml.Marshal(obj)
	if err != nil {
		return "", err
	}
	return templateHeader + string(out), nil
}

// blankManifest reports whether text holds nothing but comments and space.
func blankManifest(text string) bool {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			return false
		}
	}
	return true
}

// newTemplateReadyMsg reports that a starter manifest was written to path.
type newTemplateReadyMsg struct {
	path, orig string
	err        error
}

// newTemplateEditedMsg reports that the editor on a starter manifest exited.
type newTemplateEditedMsg struct {
	path, orig string
	err        error
}

// newTemplate opens the editor on a starter manifest: the highlighted
// template's, or the skeleton.
func (m *appModel) newTemplate() tea.Cmd {
	scope := m.cfg.Atespace
	if names := m.atespaceNames(); scope == "" && len(names) > 0 {
		scope = names[0]
	}
	if scope == "" {
		scope = "<atespace>"
	}
	r, ok := m.table.selectedRow()
	m.noticeSeq++
	m.floor.SetNotice("opening a new template in the editor…", false)
	c, ctx, dir := m.cfg.Client, m.ctx, m.tempDir
	return func() tea.Msg {
		text := templateSkeleton(scope)
		if ok {
			y, err := c.Describe(ctx, substrate.KindTemplate, r.ref)
			if err == nil {
				text, err = templateStarter(y)
			}
			if err != nil {
				return newTemplateReadyMsg{err: fmt.Errorf("%s: %w", r.ref, err)}
			}
		}
		path, err := writeTemp(dir, text)
		return newTemplateReadyMsg{path: path, orig: text, err: err}
	}
}

func (m appModel) handleNewTemplateReady(msg newTemplateReadyMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		cmd := m.setNotice(strings.TrimSpace(Clean(msg.err.Error())), true)
		return m, cmd
	}
	done := func(err error) tea.Msg { return newTemplateEditedMsg{path: msg.path, orig: msg.orig, err: err} }
	return m, m.edit(msg.path, done)
}

// handleNewTemplateEdited reads the manifest, removes the file, and sends
// it once when the editor succeeded and left something new in it.
func (m appModel) handleNewTemplateEdited(msg newTemplateEditedMsg) (tea.Model, tea.Cmd) {
	b, err := os.ReadFile(msg.path)
	_ = os.Remove(msg.path)
	if msg.err != nil || err != nil || string(b) == msg.orig || blankManifest(string(b)) {
		cmd := m.setNotice(noticeCreateCancelled, false)
		return m, cmd
	}
	m.noticeSeq++
	m.floor.SetNotice("creating the template…", false)
	c, ctx, text := m.cfg.Client, m.ctx, string(b)
	return m, func() tea.Msg {
		ref, err := c.CreateTemplate(ctx, text)
		return opDoneMsg{op: opCreate, kind: substrate.KindTemplate, ref: ref, err: err}
	}
}

// templateUsers are the actors in v that use template t, its golden actor
// (named after its UID, deleted with it) aside.
func templateUsers(v substrate.View, t substrate.Template) int {
	n := 0
	for _, a := range v.Actors.Items {
		if templateOf(a) == t.Ref && (t.UID == "" || a.Name != t.UID) {
			n++
		}
	}
	return n
}

// deleteTemplate opens <Delete template> for the highlighted template,
// refusing while actors in the view use it.
func (m *appModel) deleteTemplate() tea.Cmd {
	if m.cfg.ReadOnly {
		return m.setNotice("read-only mode", false)
	}
	r, ok := m.table.selectedRow()
	if !ok {
		return nil
	}
	var t substrate.Template
	found := false
	for _, x := range m.view.Templates.Items {
		if x.Ref == r.ref {
			t, found = x, true
		}
	}
	v, name := m.view, Clean(r.ref.String())
	switch {
	case !found:
		return m.setNotice(name+" is gone", false)
	case v.Down || v.Actors.Err != nil || m.scopeLoading():
		return m.setNotice("cannot confirm "+name+" is unused: actors unavailable", false)
	}
	if n := templateUsers(v, t); n > 0 {
		verb := "use"
		if n == 1 {
			verb = "uses"
		}
		return m.setNotice(fmt.Sprintf("%s %s %s; delete or repoint them first (enter lists them)", actorsWord(n), verb, name), false)
	}
	lines := []string{
		"Its golden actor and golden tag, the snapshot new actors start from, are deleted with it. This cannot be undone.",
	}
	if v.Atespace != "" {
		lines = append(lines, "No actor in "+Clean(v.Atespace)+" uses it; actors of other atespaces are not shown here, and the server does not check.")
	}
	m.del = &deleteModel{kind: substrate.KindTemplate, ref: t.Ref, state: fmt.Sprintf("Version %d.", t.Version), lines: lines}
	return nil
}

// deleteTemplateCall is the call <Delete template> makes.
func deleteTemplateCall(c substrate.Client, ref substrate.Ref) func(context.Context) error {
	return func(ctx context.Context) error { return c.DeleteTemplate(ctx, ref) }
}
