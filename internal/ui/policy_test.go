package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// newPolicyApp is newOpsApp with a fake editor, on the Floor.
func newPolicyApp(t *testing.T, readOnly bool) (appModel, opsHarness, *fakeEditor, string) {
	t.Helper()
	return newTemplateApp(t, readOnly)
}

func screenText(m appModel) string { return ansi.Strip(m.render()) }

func TestEgressPolicyViewFromTheFloorAndTable(t *testing.T) {
	for _, onTable := range []bool{false, true} {
		m, _, _, _ := newPolicyApp(t, false)
		m = selectName(t, m, "frontend-0")
		if onTable {
			m = press(t, m, "enter")
		}
		m = press(t, m, "x")
		if m.viewer == nil || m.viewer.kind != substrate.KindEgressPolicy || m.viewer.ref.String() != "support/frontend-0" {
			t.Fatalf("table %v: x opened %+v", onTable, m.viewer)
		}
		out := screenText(m)
		for _, w := range []string{"egress-policy(support/frontend-0)", "api.example.com", "name: default", "<e> Edit", "<ctrl+d> Delete", "egress-policy>"} {
			if !strings.Contains(out, w) {
				t.Errorf("table %v: view lacks %q:\n%s", onTable, w, out)
			}
		}
		m = press(t, m, "esc")
		if m.viewer != nil {
			t.Errorf("esc kept the view")
		}
	}
}

func TestEgressPolicyNoneAndCreate(t *testing.T) {
	m, h, ed, dir := newPolicyApp(t, false)
	m = selectName(t, m, "router-0")
	m = press(t, m, "x")
	out := screenText(m)
	for _, w := range []string{"Actor support/router-0 has no egress policy.", "denies all of its outbound traffic", "n creates one"} {
		if !strings.Contains(out, w) {
			t.Errorf("view lacks %q:\n%s", w, out)
		}
	}
	if hintNamed(m, "e").Enabled || !hintNamed(m, "n").Enabled || hintNamed(m, "ctrl+d").Enabled {
		t.Errorf("hints for no policy: %+v", m.hints())
	}
	// Unchanged: cancelled, nothing sent.
	m = press(t, m, "n")
	if len(h.got()) != 0 || m.floor.notice != noticeCreateCancelled {
		t.Fatalf("unchanged starter: calls %v notice %q", h.got(), m.floor.notice)
	}
	var starter string
	ed.change = func(s string) string {
		starter = s
		return strings.Replace(s, "api.example.com", "status.example.com", 1)
	}
	m = press(t, m, "n")
	if !strings.Contains(starter, "# New egress policy for actor support/router-0") || !strings.Contains(starter, "rules:") {
		t.Errorf("starter:\n%s", starter)
	}
	got := h.got()
	if len(got) != 1 || !strings.HasPrefix(got[0], "create egress policy support/router-0\n") || !strings.Contains(got[0], "status.example.com") {
		t.Fatalf("calls %v", got)
	}
	if m.floor.notice != "created egress policy of support/router-0" {
		t.Errorf("notice %q", m.floor.notice)
	}
	if out := screenText(m); !strings.Contains(out, "status.example.com") || strings.Contains(out, "has no egress policy") {
		t.Errorf("view not refreshed after create:\n%s", out)
	}
	m = press(t, m, "n")
	if !strings.Contains(m.floor.notice, "exists; e edits it") || len(h.got()) != 1 {
		t.Errorf("n with a policy: notice %q calls %v", m.floor.notice, h.got())
	}
	noTempFiles(t, dir)
}

func TestEgressPolicyEdit(t *testing.T) {
	m, h, ed, dir := newPolicyApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "x")
	var opened string
	ed.change = func(s string) string {
		opened = s
		return strings.Replace(s, "status.example.com", "health.example.com", 1)
	}
	m = press(t, m, "e")
	if !strings.Contains(opened, "uid:") || !strings.Contains(opened, `version: "1"`) {
		t.Errorf("editor did not get the preconditions:\n%s", opened)
	}
	got := h.got()
	if len(got) != 1 || !strings.HasPrefix(got[0], "update egress policy support/frontend-0\n") || !strings.Contains(got[0], "health.example.com") {
		t.Fatalf("calls %v", got)
	}
	if m.floor.notice != "updated egress policy of support/frontend-0" {
		t.Errorf("notice %q", m.floor.notice)
	}
	if out := screenText(m); !strings.Contains(out, "health.example.com") || !strings.Contains(out, `version: "2"`) {
		t.Errorf("view not refreshed:\n%s", out)
	}
	// Edited again from the same, now stale, YAML: the server's conflict.
	ed.change = func(string) string { return opened }
	m = press(t, m, "e")
	if !m.floor.noticeErr || !strings.Contains(m.floor.notice, "egress policy of support/frontend-0 changed since it was read") {
		t.Errorf("conflict notice %q", m.floor.notice)
	}
	noTempFiles(t, dir)
}

func TestEgressPolicyDelete(t *testing.T) {
	m, h, _, _ := newPolicyApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "x", "ctrl+d")
	d := dialogOf(m)
	for _, w := range []string{"<Delete egress policy>", "Delete the egress policy of actor support/frontend-0?", "denies all of the actor's outbound traffic", "within about 5 seconds", "Type the actor name to confirm:"} {
		if !strings.Contains(d, w) {
			t.Errorf("dialog lacks %q:\n%s", w, d)
		}
	}
	// Every key is the dialog's: the view under it is not touched.
	for _, k := range []string{"q", "e", "n", "x", "esc"} {
		if k == "esc" {
			break
		}
		m = press(t, m, k)
		if m.del == nil || m.viewer == nil || m.viewer.kind != substrate.KindEgressPolicy || len(h.got()) != 0 {
			t.Fatalf("%s acted with the dialog open", k)
		}
	}
	m = press(t, m, "enter") // a wrong name clears the input
	m = typeText(t, m, "frontend-0")
	m = press(t, m, "enter")
	if got := h.got(); !slices.Equal(got, []string{"delete egress policy support/frontend-0"}) {
		t.Fatalf("calls %v", got)
	}
	if m.floor.notice != "deleted egress policy of support/frontend-0" || !strings.Contains(screenText(m), "has no egress policy") {
		t.Errorf("notice %q\n%s", m.floor.notice, screenText(m))
	}
	m = press(t, m, "ctrl+d")
	if m.del != nil || !strings.Contains(m.floor.notice, "does not exist") {
		t.Errorf("ctrl+d with no policy: %v %q", m.del, m.floor.notice)
	}
}

func TestPolicyKeysReadOnly(t *testing.T) {
	m, h, ed, _ := newPolicyApp(t, true)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "x")
	if m.viewer == nil || !strings.Contains(screenText(m), "api.example.com") {
		t.Fatal("read-only mode cannot read the egress policy")
	}
	for _, k := range []string{"e", "n", "ctrl+d"} {
		m = press(t, m, k)
		if m.del != nil || len(ed.paths) != 0 || m.floor.notice != "read-only mode" {
			t.Errorf("%s in read-only mode: dialog %v editor %d notice %q", k, m.del, len(ed.paths), m.floor.notice)
		}
		if hintNamed(m, k).Enabled {
			t.Errorf("<%s> enabled in read-only mode", k)
		}
	}
	if len(h.got()) != 0 {
		t.Errorf("calls %v", h.got())
	}
}

func TestPolicyKeyWhereItDoesNothing(t *testing.T) {
	m, _, _, _ := newPolicyApp(t, false)
	m = press(t, m, "w", "x")
	if m.viewer != nil || m.floor.notice != noticePolicyWhere {
		t.Errorf("x on workers: %v %q", m.viewer, m.floor.notice)
	}
	m = press(t, m, "p", "x")
	if m.viewer != nil || m.floor.notice != pulsePickNotice {
		t.Errorf("x on the Pulse: %v %q", m.viewer, m.floor.notice)
	}
}

func TestAccessPolicyViews(t *testing.T) {
	m, h, ed, _ := newPolicyApp(t, false)
	m = press(t, m, "s")
	if !m.table.Select("support") {
		t.Fatal("no support row")
	}
	m = press(t, m, "x")
	out := screenText(m)
	for _, w := range []string{"access-policy(support)", "role: editor", "user:system:serviceaccount:support:editor", "<ctrl+d> Delete"} {
		if !strings.Contains(out, w) {
			t.Errorf("support view lacks %q:\n%s", w, out)
		}
	}
	m = press(t, m, "ctrl+d")
	for _, w := range []string{"<Delete access policy>", "Delete the access policy of atespace support?", "lose them from their next call", "global access policy", "Type the atespace name to confirm:"} {
		if !strings.Contains(dialogOf(m), w) {
			t.Errorf("dialog lacks %q:\n%s", w, dialogOf(m))
		}
	}
	m = typeText(t, m, "support")
	m = press(t, m, "enter")
	if got := h.got(); !slices.Equal(got, []string{`delete access policy "support"`}) {
		t.Fatalf("calls %v", got)
	}
	if !strings.Contains(screenText(m), "Atespace support has no access policy") {
		t.Errorf("after delete:\n%s", screenText(m))
	}
	ed.change = func(s string) string { return strings.Replace(s, "<namespace>:<name>", "support:viewer", 1) }
	m = press(t, m, "n")
	if got := h.got(); len(got) != 2 || !strings.HasPrefix(got[1], `create access policy "support"`+"\n") || !strings.Contains(got[1], "user:system:serviceaccount:support:viewer") {
		t.Fatalf("create: %v", got)
	}
	m = press(t, m, "esc")

	// The global policy, from the command bar: edited, never deleted.
	m = press(t, m, ":")
	m = typeText(t, m, "accesspolicy")
	m = press(t, m, "enter")
	if m.viewer == nil || m.viewer.kind != substrate.KindAccessPolicy || m.viewer.ref.Name != "" {
		t.Fatalf(":accesspolicy opened %+v", m.viewer)
	}
	if out := screenText(m); !strings.Contains(out, "access-policy(global)") || !strings.Contains(out, "role: viewer") {
		t.Errorf("global view:\n%s", out)
	}
	if hintNamed(m, "ctrl+d").Enabled {
		t.Error("<ctrl+d> offered for the global policy")
	}
	m = press(t, m, "ctrl+d")
	if m.del != nil || !strings.Contains(m.floor.notice, "update it with no bindings instead") {
		t.Errorf("global ctrl+d: %v %q", m.del, m.floor.notice)
	}
	ed.change = func(s string) string { return strings.Replace(s, "role: viewer", "role: owner", 1) }
	m = press(t, m, "e")
	if got := h.got(); len(got) != 3 || !strings.HasPrefix(got[2], `update access policy ""`) || !strings.Contains(got[2], "role: owner") {
		t.Fatalf("global update: %v", got)
	}
	if m.floor.notice != "updated global access policy" {
		t.Errorf("notice %q", m.floor.notice)
	}
}

func TestAccessCommandAliases(t *testing.T) {
	for _, w := range []string{"access", "accesspolicy", "access-policy"} {
		l, err := parseCommand(w)
		if err != nil || l.cmd != "access" {
			t.Errorf("%s: %+v %v", w, l, err)
		}
	}
	if got := completion("acc", nil); got != "access" {
		t.Errorf("completion of acc = %q", got)
	}
}

func TestPolicyServerRefusal(t *testing.T) {
	m, h, ed, _ := newPolicyApp(t, false)
	m = selectName(t, m, "router-0")
	m = press(t, m, "x")
	*h.fail = errors.New("permission denied (can_create_egress_policy)")
	ed.change = func(s string) string { return s + "\n" }
	m = press(t, m, "n")
	if !m.floor.noticeErr || !strings.Contains(m.floor.notice, "egress policy of support/router-0: permission denied") {
		t.Errorf("notice %q", m.floor.notice)
	}
}
