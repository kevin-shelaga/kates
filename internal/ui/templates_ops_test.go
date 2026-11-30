package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// newTemplateApp is newOpsApp with a fake editor.
func newTemplateApp(t *testing.T, readOnly bool) (appModel, opsHarness, *fakeEditor, string) {
	t.Helper()
	m, h := newOpsApp(t, readOnly)
	ed := &fakeEditor{t: t}
	dir := t.TempDir()
	m.edit, m.tempDir = ed.run, dir
	return m, h, ed, dir
}

func noTempFiles(t *testing.T, dir string) {
	t.Helper()
	(&editHarness{dir: dir}).assertNoTempFiles(t)
}

// toTemplatesIn scopes to atespace and opens the templates table.
func toTemplatesIn(t *testing.T, m appModel, atespace string) appModel {
	t.Helper()
	m = press(t, m, ":")
	m = typeText(t, m, "templates "+atespace)
	return press(t, m, "enter")
}

func TestNewTemplateFromTheHighlightedOne(t *testing.T) {
	m, h, ed, dir := newTemplateApp(t, false)
	m = toTemplatesIn(t, m, "support")
	if !m.table.Select("support/web-router") {
		t.Fatal("no web-router row")
	}
	var starter string
	ed.change = func(s string) string {
		starter = s
		return strings.Replace(s, "name: web-router", "name: web-router-2", 1)
	}
	m = press(t, m, "n")
	if len(ed.paths) != 1 {
		t.Fatalf("editor started %d times", len(ed.paths))
	}
	for _, w := range []string{"# New actor template", "atespace: support", "name: web-router", "image: registry.example/web-router@sha256:"} {
		if !strings.Contains(starter, w) {
			t.Errorf("starter lacks %q:\n%s", w, starter)
		}
	}
	for _, no := range []string{"uid:", "version:", "create_time:", "status:"} {
		if strings.Contains(starter, no) {
			t.Errorf("starter keeps %q:\n%s", no, starter)
		}
	}
	got := h.got()
	if len(got) != 1 || !strings.HasPrefix(got[0], "create template\n") || !strings.Contains(got[0], "name: web-router-2") {
		t.Fatalf("calls %q", got)
	}
	if m.floor.notice != "created support/web-router-2" || !m.table.Select("support/web-router-2") {
		t.Errorf("notice %q; listed %v", m.floor.notice, m.table.Select("support/web-router-2"))
	}
	noTempFiles(t, dir)
}

func TestNewTemplateSkeleton(t *testing.T) {
	m, h, ed, _ := newTemplateApp(t, false)
	m = toTemplatesIn(t, m, "research")
	m = press(t, m, "/")
	m = typeText(t, m, "nothing-matches")
	m = press(t, m, "enter")
	var starter string
	ed.change = func(s string) string { starter = s; return s }
	m = press(t, m, "n")
	for _, w := range []string{"atespace: research", "name: my-template", "containers:", "image:", "cpu_millicores:", "memory_bytes:"} {
		if !strings.Contains(starter, w) {
			t.Errorf("skeleton lacks %q:\n%s", w, starter)
		}
	}
	if m.floor.notice != noticeCreateCancelled || len(h.got()) != 0 {
		t.Errorf("unchanged: notice %q calls %v", m.floor.notice, h.got())
	}
}

func TestNewTemplateCancelled(t *testing.T) {
	for name, change := range map[string]func(string) string{
		"emptied":       func(string) string { return "" },
		"only comments": func(string) string { return "# nothing\n\n" },
	} {
		m, h, ed, dir := newTemplateApp(t, false)
		m = toTemplatesIn(t, m, "support")
		ed.change = change
		m = press(t, m, "n")
		if m.floor.notice != noticeCreateCancelled || len(h.got()) != 0 {
			t.Errorf("%s: notice %q calls %v", name, m.floor.notice, h.got())
		}
		noTempFiles(t, dir)
	}
	m, h, ed, _ := newTemplateApp(t, false)
	m = toTemplatesIn(t, m, "support")
	ed.change = func(s string) string { return s + "\n" }
	ed.err = errTestEditor
	m = press(t, m, "n")
	if m.floor.notice != noticeCreateCancelled || len(h.got()) != 0 {
		t.Errorf("editor failed: notice %q calls %v", m.floor.notice, h.got())
	}
}

var errTestEditor = &substrate.Error{Msg: "editor exited 1"}

func TestNewTemplateServerRefusal(t *testing.T) {
	m, h, ed, _ := newTemplateApp(t, false)
	m = toTemplatesIn(t, m, "support")
	m.table.Select("support/web-router")
	// Unchanged name: the server says the name is in use.
	ed.change = func(s string) string { return s + "# edited\n" }
	m = press(t, m, "n")
	if len(h.got()) != 1 || !m.floor.noticeErr || !strings.Contains(m.floor.notice, "ActorTemplate support/web-router already exists") {
		t.Errorf("calls %d notice %q", len(h.got()), m.floor.notice)
	}
	// No atespace in the manifest.
	m, h, ed, _ = newTemplateApp(t, false)
	m = toTemplatesIn(t, m, "support")
	ed.change = func(string) string { return "metadata:\n  name: x\ncontainers: []\n" }
	m = press(t, m, "n")
	if !m.floor.noticeErr || !strings.Contains(m.floor.notice, "names no atespace") {
		t.Errorf("notice %q", m.floor.notice)
	}
}

func TestNewTemplateReadOnly(t *testing.T) {
	m, h, ed, _ := newTemplateApp(t, true)
	m = toTemplatesIn(t, m, "support")
	m = press(t, m, "n")
	if len(ed.paths) != 0 || m.floor.notice != "read-only mode" || len(h.got()) != 0 {
		t.Errorf("editor %v notice %q calls %v", ed.paths, m.floor.notice, h.got())
	}
}

func TestDeleteTemplateInUseRefused(t *testing.T) {
	m, h, _, _ := newTemplateApp(t, false)
	m = toTemplatesIn(t, m, "support")
	m.table.Select("support/web-frontend")
	m = press(t, m, "ctrl+d")
	if want := "3 actors use support/web-frontend; delete or repoint them first (enter lists them)"; m.del != nil || m.floor.notice != want {
		t.Errorf("dialog %v notice %q, want %q", m.del != nil, m.floor.notice, want)
	}
	m.table.Select("support/archiver")
	m = press(t, m, "ctrl+d")
	if want := "1 actor uses support/archiver; delete or repoint them first (enter lists them)"; m.floor.notice != want {
		t.Errorf("notice %q, want %q", m.floor.notice, want)
	}
	// enter lists them.
	m = press(t, m, "enter")
	if m.table.res != resActors || len(m.table.rows) != 1 || m.table.rows[0].actor.Name != "archive-0" {
		t.Errorf("enter: %v rows %+v", m.table.res, m.table.rows)
	}
	if len(h.got()) != 0 {
		t.Errorf("calls %v", h.got())
	}
}

func TestDeleteTemplateIgnoresItsGoldenActor(t *testing.T) {
	v := demoView(t)
	tp := v.Templates.Items[0]
	v.Actors.Items = []substrate.Actor{{Ref: substrate.Ref{Atespace: tp.Atespace, Name: tp.UID}, Template: tp.Ref}}
	if n := templateUsers(v, tp); n != 0 {
		t.Errorf("golden actor counted: %d", n)
	}
}

func TestDeleteTemplate(t *testing.T) {
	m, h, _, _ := newTemplateApp(t, false)
	// Free support/archiver of its one actor.
	if err := h.c.DeleteActor(t.Context(), substrate.Ref{Atespace: "support", Name: "archive-0"}); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(2e9)
	m = toTemplatesIn(t, m, "support")
	m.table.Select("support/archiver")
	m = press(t, m, "ctrl+d")
	if m.del == nil || m.del.kind != substrate.KindTemplate {
		t.Fatalf("no dialog; notice %q", m.floor.notice)
	}
	d := dialogOf(m)
	for _, w := range []string{"<Delete template>", "Delete template support/archiver?", "golden actor and golden tag", "actors of other atespaces are not shown", "Type the template name to confirm:"} {
		if !strings.Contains(d, w) {
			t.Errorf("dialog lacks %q:\n%s", w, d)
		}
	}
	m = assertCaptures(t, m, h)
	m = press(t, m, "esc", "ctrl+d")
	m = typeText(t, m, "Archiver")
	m = press(t, m, "enter")
	if m.del == nil || len(h.got()) != 0 {
		t.Fatalf("wrong case: dialog %v calls %v", m.del != nil, h.got())
	}
	m = typeText(t, m, "archiver")
	m = press(t, m, "enter")
	if got := h.got(); !slices.Equal(got, []string{"delete template support/archiver"}) {
		t.Fatalf("calls %v", got)
	}
	if m.floor.notice != "deleted support/archiver" || m.table.Select("support/archiver") {
		t.Errorf("notice %q; still listed %v", m.floor.notice, m.table.Select("support/archiver"))
	}
}

func TestDeleteTemplateServerRefusalAndReadOnly(t *testing.T) {
	m, h, _, _ := newTemplateApp(t, false)
	*h.fail = &substrate.Error{Kind: substrate.ErrAborted, Msg: "concurrent update conflict, please retry"}
	m = toTemplatesIn(t, m, "research")
	m.table.Select("research/releaser")
	if err := h.c.DeleteActor(t.Context(), substrate.Ref{Atespace: "research", Name: "release-0"}); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(2e9)
	m = settle(t, m, m.pollNow())
	m = press(t, m, "ctrl+d")
	m = typeText(t, m, "releaser")
	m = press(t, m, "enter")
	if !m.floor.noticeErr || m.floor.notice != "research/releaser changed since the last refresh; try again" {
		t.Errorf("notice %q", m.floor.notice)
	}
	ro, rh, _, _ := newTemplateApp(t, true)
	ro = toTemplatesIn(t, ro, "support")
	ro = press(t, ro, "ctrl+d")
	if ro.del != nil || ro.floor.notice != "read-only mode" || len(rh.got()) != 0 {
		t.Errorf("read-only: dialog %v notice %q", ro.del != nil, ro.floor.notice)
	}
}
