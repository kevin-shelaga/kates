package ui

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// updateRecorder records UpdateActor calls and can fail them.
type updateRecorder struct {
	*demo.Cluster
	mu    *sync.Mutex
	calls *[]string // "atespace/name\n<yaml>"
	fail  error
}

func (u updateRecorder) UpdateActor(ctx context.Context, r substrate.Ref, y string) error {
	u.mu.Lock()
	*u.calls = append(*u.calls, r.String()+"\n"+y)
	u.mu.Unlock()
	if u.fail != nil {
		return u.fail
	}
	return u.Cluster.UpdateActor(ctx, r, y)
}

// fakeEditor stands in for the editor: it records the file it was given,
// checks it, and rewrites it with change.
type fakeEditor struct {
	t      *testing.T
	paths  []string
	change func(string) string // nil leaves the file alone
	err    error               // the editor's exit error
}

func (e *fakeEditor) run(path string, done func(error) tea.Msg) tea.Cmd {
	e.paths = append(e.paths, path)
	return func() tea.Msg {
		st, err := os.Stat(path)
		if err != nil {
			e.t.Fatalf("editor started without its file: %v", err)
		}
		if mode := st.Mode().Perm(); mode != 0o600 || !strings.HasSuffix(path, ".yaml") {
			e.t.Errorf("temp file %s mode %o, want a private .yaml file", path, mode)
		}
		if e.change != nil {
			b, _ := os.ReadFile(path)
			if err := os.WriteFile(path, []byte(e.change(string(b))), 0o600); err != nil {
				e.t.Fatal(err)
			}
		}
		return done(e.err)
	}
}

type editHarness struct {
	ed    *fakeEditor
	calls *[]string
	dir   string
	h     actionHarness
}

func newEditApp(t *testing.T, readOnly bool, fail error) (appModel, *editHarness) {
	t.Helper()
	calls := &[]string{}
	m, h := newActionAppWith(t, func(c *demo.Cluster) substrate.Client {
		return updateRecorder{Cluster: c, mu: &sync.Mutex{}, calls: calls, fail: fail}
	}, readOnly)
	eh := &editHarness{ed: &fakeEditor{t: t}, calls: calls, dir: t.TempDir(), h: h}
	m.edit, m.tempDir = eh.ed.run, eh.dir
	return m, eh
}

func (eh *editHarness) assertNoTempFiles(t *testing.T) {
	t.Helper()
	es, err := os.ReadDir(eh.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 0 {
		t.Errorf("temp files left behind: %v", es)
	}
}

func TestEditUnchangedCallsNothing(t *testing.T) {
	m, eh := newEditApp(t, false, nil)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "e")
	if len(eh.ed.paths) != 1 {
		t.Fatalf("editor started %d times", len(eh.ed.paths))
	}
	if len(*eh.calls) != 0 {
		t.Errorf("unchanged YAML sent: %v", *eh.calls)
	}
	if m.floor.notice != "edit cancelled: no changes" {
		t.Errorf("notice %q", m.floor.notice)
	}
	eh.assertNoTempFiles(t)
}

func TestEditEditorFailsCallsNothing(t *testing.T) {
	m, eh := newEditApp(t, false, nil)
	eh.ed.change = func(s string) string { return s + "# edited\n" }
	eh.ed.err = errors.New("exit status 1")
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "e")
	if len(*eh.calls) != 0 || m.floor.notice != "edit cancelled: no changes" {
		t.Errorf("calls %v notice %q", *eh.calls, m.floor.notice)
	}
	eh.assertNoTempFiles(t)
}

func TestEditChangedUpdatesOnce(t *testing.T) {
	m, eh := newEditApp(t, false, nil)
	eh.ed.change = func(s string) string { return strings.Replace(s, "name: archiver", "name: summarizer", 1) }
	m = selectName(t, m, "archive-0")
	m = press(t, m, "e")
	if len(*eh.calls) != 1 {
		t.Fatalf("UpdateActor called %d times", len(*eh.calls))
	}
	ref, y, _ := strings.Cut((*eh.calls)[0], "\n")
	if ref != "support/archive-0" || !strings.Contains(y, "name: summarizer") || strings.Contains(y, "name: archiver") {
		t.Errorf("update %s with:\n%s", ref, y)
	}
	if m.floor.notice != "updated support/archive-0" {
		t.Errorf("notice %q", m.floor.notice)
	}
	if a, _ := m.floor.Selected(); a.Template.Name != "summarizer" {
		t.Errorf("the view was not refreshed: template %v", a.Template)
	}
	eh.assertNoTempFiles(t)
}

func TestEditFromActorsTableAndYAMLView(t *testing.T) {
	m, eh := newEditApp(t, false, nil)
	eh.ed.change = func(s string) string { return strings.Replace(s, "name: web-router", "name: web-frontend", 1) }
	m = selectName(t, m, "router-1")
	m = press(t, m, "enter", "e")
	if len(*eh.calls) != 1 || !strings.HasPrefix((*eh.calls)[0], "support/router-1\n") {
		t.Fatalf("from the table: %v", *eh.calls)
	}
	m = press(t, m, "y")
	if !slices.ContainsFunc(m.hints(), func(h hint) bool { return h.Key == "e" && h.Enabled }) {
		t.Error("no enabled <e> hint in an actor's YAML view")
	}
	eh.ed.change = func(s string) string { return strings.Replace(s, "name: web-frontend", "name: web-router", 1) }
	m = press(t, m, "e")
	if len(*eh.calls) != 2 || !strings.HasPrefix((*eh.calls)[1], "support/router-1\n") {
		t.Fatalf("from the YAML view: %v", *eh.calls)
	}
	if m.viewer == nil || !strings.Contains(m.viewer.text, "name: web-router") {
		t.Errorf("YAML view not refreshed after the edit:\n%s", m.render())
	}
	eh.assertNoTempFiles(t)
}

func TestEditRenameRefused(t *testing.T) {
	m, eh := newEditApp(t, false, nil)
	eh.ed.change = func(s string) string { return strings.Replace(s, "name: frontend-0", "name: frontend-9", 1) }
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "e")
	if m.floor.notice != "support/frontend-0: cannot rename or move an actor" || !m.floor.noticeErr {
		t.Errorf("notice %q (error %v)", m.floor.notice, m.floor.noticeErr)
	}
	if len(*eh.calls) != 1 {
		t.Errorf("UpdateActor calls %d; the client is what refuses a rename", len(*eh.calls))
	}
	eh.assertNoTempFiles(t)
}

func TestEditErrorsAreCleanedAndPersistent(t *testing.T) {
	m, eh := newEditApp(t, false, &substrate.Error{Kind: substrate.ErrAborted, Msg: "version"})
	eh.ed.change = func(s string) string { return s + "# x\n" }
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "e")
	if m.floor.notice != "support/frontend-0 changed since the last refresh; try again" || !m.floor.noticeErr {
		t.Errorf("aborted: notice %q", m.floor.notice)
	}
	m, eh = newEditApp(t, false, errors.New("bad \x1b[2Jthing"))
	eh.ed.change = func(s string) string { return s + "# x\n" }
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "e")
	if m.floor.notice != "support/frontend-0: bad thing" {
		t.Errorf("other: notice %q", m.floor.notice)
	}
	eh.assertNoTempFiles(t)
}

func TestEditFetchFails(t *testing.T) {
	m, eh := newEditApp(t, false, nil)
	m.cfg.Client = failingDescribe{eh.h.c}
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "e")
	if len(eh.ed.paths) != 0 || !strings.Contains(m.floor.notice, "boom") || strings.Contains(m.floor.notice, "\x1b") {
		t.Errorf("editor %v notice %q", eh.ed.paths, m.floor.notice)
	}
	eh.assertNoTempFiles(t)
}

func TestEditOnlyActors(t *testing.T) {
	m, eh := newEditApp(t, false, nil)
	for _, tc := range []struct{ cmd, want string }{
		{"templates", "templates cannot be edited: Substrate v1 has no update call for them"},
		{"workers", "only actors can be edited"},
		{"atespaces", "only actors can be edited"},
	} {
		m = press(t, m, ":")
		m = typeText(t, m, tc.cmd)
		m = press(t, m, "enter", "e")
		if m.floor.notice != tc.want {
			t.Errorf("%s: notice %q, want %q", tc.cmd, m.floor.notice, tc.want)
		}
		m = press(t, m, "y", "e")
		if m.floor.notice != tc.want {
			t.Errorf("%s YAML view: notice %q, want %q", tc.cmd, m.floor.notice, tc.want)
		}
		m = press(t, m, "esc")
	}
	if len(eh.ed.paths) != 0 || len(*eh.calls) != 0 {
		t.Errorf("editor %v calls %v", eh.ed.paths, *eh.calls)
	}
}

func TestEditReadOnly(t *testing.T) {
	m, eh := newEditApp(t, true, nil)
	m = selectName(t, m, "frontend-0")
	for _, h := range m.hints() {
		if h.Key == "e" && h.Enabled {
			t.Error("<e> enabled in read-only mode")
		}
	}
	m = press(t, m, "e")
	if m.floor.notice != "read-only mode" {
		t.Errorf("notice %q", m.floor.notice)
	}
	m = press(t, m, "y", "e")
	if m.floor.notice != "read-only mode" {
		t.Errorf("YAML view: notice %q", m.floor.notice)
	}
	if len(eh.ed.paths) != 0 || len(*eh.calls) != 0 {
		t.Errorf("editor %v calls %v", eh.ed.paths, *eh.calls)
	}
}

func TestEditorCommand(t *testing.T) {
	for _, tc := range []struct {
		visual, editor string
		want           []string
	}{
		{"", "", []string{"vi", "/tmp/x.yaml"}},
		{"", "nano", []string{"nano", "/tmp/x.yaml"}},
		{"code -w", "nano", []string{"code", "-w", "/tmp/x.yaml"}},
		{"  ", "emacs -nw ", []string{"emacs", "-nw", "/tmp/x.yaml"}},
	} {
		env := map[string]string{"VISUAL": tc.visual, "EDITOR": tc.editor}
		c := editorCommand(func(k string) string { return env[k] }, "/tmp/x.yaml")
		if !slices.Equal(c.Args, tc.want) {
			t.Errorf("VISUAL=%q EDITOR=%q: args %v, want %v", tc.visual, tc.editor, c.Args, tc.want)
		}
	}
}
