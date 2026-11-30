package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func toTagsIn(t *testing.T, m appModel, atespace string) appModel {
	t.Helper()
	m = press(t, m, ":")
	m = typeText(t, m, "tags "+atespace)
	return press(t, m, "enter")
}

func TestNewTag(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = toTagsIn(t, m, "support")
	m = press(t, m, "n")
	if m.form == nil || m.form.kind != formTag {
		t.Fatalf("n opened %v", m.form)
	}
	d := dialogOf(m)
	for _, w := range []string{"<New tag>", "Atespace: support", "Actor:", "Scope:    atespace", "copies the external snapshot"} {
		if !strings.Contains(d, w) {
			t.Errorf("form lacks %q:\n%s", w, d)
		}
	}
	m = assertCaptures(t, m, h)
	m = press(t, m, "ctrl+u")
	m = typeText(t, m, "arch-2")
	m = press(t, m, "enter")
	if !strings.Contains(dialogOf(m), "actor is required") || len(h.got()) != 0 {
		t.Fatalf("no actor:\n%s", dialogOf(m))
	}
	m = press(t, m, "tab", "tab")
	m = typeText(t, m, "arc")
	if !strings.Contains(dialogOf(m), "→ archive-0") {
		t.Errorf("suspended actors not offered:\n%s", dialogOf(m))
	}
	m = press(t, m, "right", "tab", "ctrl+u")
	m = typeText(t, m, "global")
	if !strings.Contains(dialogOf(m), `invalid scope "global"; must be atespace or published`) {
		t.Errorf("bad scope:\n%s", dialogOf(m))
	}
	m = press(t, m, "ctrl+u")
	m = typeText(t, m, "pub")
	m = press(t, m, "right", "enter")
	want := []string{"create tag support/arch-2 actor archive-0 published true"}
	if got := h.got(); !slices.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	if r, ok := m.table.selectedRow(); m.floor.notice != "created support/arch-2" || !ok || r.key != "support/arch-2" {
		t.Errorf("notice %q selected %v", m.floor.notice, r.key)
	}
}

func TestNewTagOnlySuspendedActorsOffered(t *testing.T) {
	f := newTagForm(demoView(t), "support")
	f.focus = tagActor
	for _, c := range f.candidates() {
		if c != "archive-0" && c != "summarizer-1" {
			t.Errorf("offered %q", c)
		}
	}
}

func TestNewTagServerRefusalAndEsc(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = toTagsIn(t, m, "support")
	m = press(t, m, "n")
	m = typeText(t, m, "x")
	m = press(t, m, "tab", "tab")
	m = typeText(t, m, "frontend-0")
	m = press(t, m, "enter")
	if !m.floor.noticeErr || !strings.Contains(m.floor.notice, "only a suspended actor can be tagged") {
		t.Errorf("notice %q", m.floor.notice)
	}
	m = press(t, m, "n")
	m = typeText(t, m, "y")
	m = press(t, m, "esc")
	if m.form != nil || len(h.got()) != 1 {
		t.Errorf("esc: form %v calls %v", m.form != nil, h.got())
	}
}

func TestPublishToggle(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = toTagsIn(t, m, "support")
	m.table.Select("support/archive-nightly")
	if !hasHint(m, "e", "Publish") {
		t.Errorf("hints lack <e> Publish")
	}
	m = press(t, m, "e")
	if m.publish == nil || !strings.Contains(dialogOf(m), "<Publish tag>") || !strings.Contains(dialogOf(m), "any atespace") {
		t.Fatalf("e opened:\n%s", dialogOf(m))
	}
	for _, k := range []string{"q", "a", "g", "p", "e", "ctrl+d", "enter"} {
		m = press(t, m, k)
		if k != "enter" && m.publish == nil {
			t.Fatalf("%s closed the prompt", k)
		}
	}
	if m.publish != nil || len(h.got()) != 0 {
		t.Fatalf("enter: prompt %v calls %v", m.publish != nil, h.got())
	}
	m = press(t, m, "e", "y")
	if got := h.got(); !slices.Equal(got, []string{"publish tag support/archive-nightly true"}) {
		t.Fatalf("calls %v", got)
	}
	if m.floor.notice != "published support/archive-nightly" || !hasHint(m, "e", "Unpublish") {
		t.Errorf("notice %q hints %v", m.floor.notice, m.hints())
	}
	m = press(t, m, "e")
	if !strings.Contains(dialogOf(m), "<Unpublish tag>") {
		t.Fatalf("second e:\n%s", dialogOf(m))
	}
	m = press(t, m, "n")
	m = press(t, m, "e", "Y")
	if got := h.got(); len(got) != 2 || got[1] != "publish tag support/archive-nightly false" {
		t.Errorf("calls %v", got)
	}
}

func hasHint(m appModel, k, label string) bool {
	for _, h := range m.hints() {
		if h.Key == k && h.Label == label {
			return true
		}
	}
	return false
}

func TestPublishPendingRefused(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = toTagsIn(t, m, "support")
	v := m.view
	v.Tags.Items = append([]substrate.Tag(nil), v.Tags.Items...)
	for i := range v.Tags.Items {
		v.Tags.Items[i].Ready = false
	}
	m, _ = update(t, m, viewMsg{view: v})
	m = press(t, m, "e")
	if m.publish != nil || !strings.Contains(m.floor.notice, "is still being created") || len(h.got()) != 0 {
		t.Errorf("prompt %v notice %q", m.publish != nil, m.floor.notice)
	}
}

func TestDeleteTag(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = toTagsIn(t, m, "support")
	m.table.Select("support/summarizer-v1")
	m = press(t, m, "ctrl+d")
	d := dialogOf(m)
	for _, w := range []string{"<Delete tag>", "Delete tag support/summarizer-v1?", "It is published.", "releases its snapshot", "become unrecoverable", "Type the tag name to confirm:"} {
		if !strings.Contains(d, w) {
			t.Errorf("dialog lacks %q:\n%s", w, d)
		}
	}
	m = assertCaptures(t, m, h)
	m = press(t, m, "esc", "ctrl+d")
	m = typeText(t, m, "summarizer")
	m = press(t, m, "enter")
	if len(h.got()) != 0 {
		t.Fatalf("partial name accepted: %v", h.got())
	}
	m = typeText(t, m, "summarizer-v1")
	m = press(t, m, "enter")
	if got := h.got(); !slices.Equal(got, []string{"delete tag support/summarizer-v1"}) {
		t.Fatalf("calls %v", got)
	}
	if m.floor.notice != "deleted support/summarizer-v1" || m.table.Select("support/summarizer-v1") {
		t.Errorf("notice %q", m.floor.notice)
	}
	*h.fail = &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_delete"}
	m.table.Select("support/archive-nightly")
	m = press(t, m, "ctrl+d")
	m = typeText(t, m, "archive-nightly")
	m = press(t, m, "enter")
	if !m.floor.noticeErr || m.floor.notice != "support/archive-nightly: denied: missing can_delete" {
		t.Errorf("notice %q", m.floor.notice)
	}
}

func TestTagOpsReadOnly(t *testing.T) {
	m, h := newOpsApp(t, true)
	m = toTagsIn(t, m, "support")
	for _, k := range []string{"n", "e", "ctrl+d"} {
		m = press(t, m, k)
		if m.form != nil || m.del != nil || m.publish != nil || m.floor.notice != "read-only mode" {
			t.Errorf("%s: notice %q", k, m.floor.notice)
		}
	}
	for _, hn := range m.hints() {
		if (hn.Key == "n" || hn.Key == "e" || hn.Key == "ctrl+d") && hn.Enabled {
			t.Errorf("<%s> enabled in read-only mode", hn.Key)
		}
	}
	if len(h.got()) != 0 {
		t.Errorf("calls %v", h.got())
	}
}
