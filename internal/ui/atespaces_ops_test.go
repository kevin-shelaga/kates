package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func TestNewAtespace(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = press(t, m, "s", "n")
	if m.form == nil || m.form.kind != formAtespace || !strings.Contains(dialogOf(m), "<New atespace>") {
		t.Fatalf("n opened %v", m.form)
	}
	m = assertCaptures(t, m, h)
	m = press(t, m, "ctrl+u", "enter")
	if !strings.Contains(dialogOf(m), "atespace name is required") || len(h.got()) != 0 {
		t.Errorf("empty:\n%s", dialogOf(m))
	}
	m = typeText(t, m, "Team")
	if !strings.Contains(dialogOf(m), `invalid atespace name "Team"`) {
		t.Errorf("bad name:\n%s", dialogOf(m))
	}
	m = press(t, m, "enter")
	if m.form == nil || len(h.got()) != 0 {
		t.Fatal("an invalid name was sent")
	}
	m = press(t, m, "ctrl+u")
	m = typeText(t, m, "team")
	m = press(t, m, "enter")
	if got := h.got(); !slices.Equal(got, []string{"create atespace team"}) {
		t.Fatalf("calls %v", got)
	}
	if r, ok := m.table.selectedRow(); m.floor.notice != "created team" || !ok || r.key != "team" {
		t.Errorf("notice %q selected %v", m.floor.notice, r.key)
	}
	// Again: the server's refusal.
	m = press(t, m, "n")
	m = typeText(t, m, "team")
	m = press(t, m, "enter")
	if !m.floor.noticeErr || !strings.Contains(m.floor.notice, "Atespace team already exists") {
		t.Errorf("notice %q", m.floor.notice)
	}
}

func TestNewAtespaceEsc(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = press(t, m, "s", "n")
	m = typeText(t, m, "team")
	m = press(t, m, "esc")
	if m.form != nil || len(h.got()) != 0 {
		t.Errorf("esc: form %v calls %v", m.form != nil, h.got())
	}
}

func TestDeleteAtespaceNotEmptyRefused(t *testing.T) {
	m, h := newOpsApp(t, false)
	m = press(t, m, "s")
	m.table.Select("support")
	m = press(t, m, "ctrl+d")
	if want := "atespace support holds 8 actors, 4 templates, 2 tags; delete them first"; m.del != nil || m.floor.notice != want {
		t.Errorf("dialog %v notice %q, want %q", m.del != nil, m.floor.notice, want)
	}
	if len(h.got()) != 0 {
		t.Errorf("calls %v", h.got())
	}
}

func TestDeleteAtespaceServerRefusal(t *testing.T) {
	m, h := newOpsApp(t, false)
	// Scoped to research, support's contents are not all listed: the
	// server's refusal is what the operator sees.
	m = press(t, m, ":")
	m = typeText(t, m, "atespace research")
	m = press(t, m, "enter", "s")
	m.table.Select("support")
	m = press(t, m, "ctrl+d")
	if m.del == nil {
		t.Fatalf("no dialog; notice %q", m.floor.notice)
	}
	if d := dialogOf(m); !strings.Contains(d, "not listed in this scope") || !strings.Contains(d, "access policy") {
		t.Errorf("dialog:\n%s", d)
	}
	m = typeText(t, m, "support")
	m = press(t, m, "enter")
	if got := h.got(); !slices.Equal(got, []string{"delete atespace support"}) {
		t.Fatalf("calls %v", got)
	}
	if !m.floor.noticeErr || m.floor.notice != "support: Atespace support is not empty" {
		t.Errorf("notice %q", m.floor.notice)
	}
}

func TestDeleteScopedAtespaceScopesToAll(t *testing.T) {
	m, h := newOpsApp(t, false)
	if err := h.c.CreateAtespace(t.Context(), "team"); err != nil {
		t.Fatal(err)
	}
	m = press(t, m, ":")
	m = typeText(t, m, "atespace team")
	m = press(t, m, "enter", "s")
	if m.cfg.Atespace != "team" || !m.table.Select("team") {
		t.Fatalf("scope %q", m.cfg.Atespace)
	}
	m = press(t, m, "ctrl+d")
	if !strings.Contains(dialogOf(m), "the scope becomes all") {
		t.Errorf("dialog:\n%s", dialogOf(m))
	}
	for _, typed := range []string{"tea", "Team", "teams"} {
		m = typeText(t, m, typed)
		m = press(t, m, "enter")
		if len(h.got()) != 0 {
			t.Fatalf("%q was accepted", typed)
		}
	}
	m = typeText(t, m, "team")
	m = press(t, m, "enter")
	if got := h.got(); !slices.Equal(got, []string{"delete atespace team"}) {
		t.Fatalf("calls %v", got)
	}
	if m.cfg.Atespace != "" || m.floor.notice != "deleted team" || m.table.Select("team") {
		t.Errorf("scope %q notice %q", m.cfg.Atespace, m.floor.notice)
	}
}

func TestAtespaceOpsReadOnly(t *testing.T) {
	m, h := newOpsApp(t, true)
	m = press(t, m, "s")
	for _, k := range []string{"n", "ctrl+d"} {
		m = press(t, m, k)
		if m.form != nil || m.del != nil || m.floor.notice != "read-only mode" {
			t.Errorf("%s: notice %q", k, m.floor.notice)
		}
	}
	if len(h.got()) != 0 {
		t.Errorf("calls %v", h.got())
	}
	_ = substrate.KindAtespace
}
