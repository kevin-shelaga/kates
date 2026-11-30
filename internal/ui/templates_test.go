package ui

import (
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func TestTemplatesTableRows(t *testing.T) {
	out := newTestTable(resTemplates, demoView(t), "", "").Render(140, 30)
	head := lineWith(t, out, "IMAGE")
	for _, want := range []string{"NAME", "ATESPACE", "IMAGE", "ACTORS", "AGE"} {
		if !strings.Contains(head, want) {
			t.Errorf("header %q lacks %s", head, want)
		}
	}
	row := lineWith(t, out, "web-frontend")
	if !strings.Contains(row, "support") || !strings.Contains(row, "registry.example/web-frontend") || !strings.Contains(row, "+1") {
		t.Errorf("web-frontend row %q lacks atespace, first image or +1", row)
	}
	if !strings.Contains(row, " 3 ") {
		t.Errorf("web-frontend row %q does not count its 3 actors", row)
	}
	if row := lineWith(t, out, "builder"); !strings.Contains(row, " 3 ") || strings.Contains(row, "+") {
		t.Errorf("builder row %q", row)
	}
}

func TestTemplateActorCount(t *testing.T) {
	v := demoView(t)
	v.Actors.Items = append(v.Actors.Items,
		// A template reference without an atespace is the actor's own atespace.
		substrate.Actor{Ref: substrate.Ref{Atespace: "support", Name: "x"}, Template: substrate.Ref{Name: "archiver"}},
		// Same name, other atespace: not this template.
		substrate.Actor{Ref: substrate.Ref{Atespace: "research", Name: "y"}, Template: substrate.Ref{Atespace: "research", Name: "archiver"}},
	)
	tb := newTestTable(resTemplates, v, "", "")
	for _, r := range tb.rows {
		if r.key == "support/archiver" && r.cells[4] != "2" {
			t.Errorf("support/archiver ACTORS = %q, want 2", r.cells[4])
		}
	}
}

func TestTemplatesTableFilterAndError(t *testing.T) {
	tb := newTestTable(resTemplates, demoView(t), "build", "")
	if len(tb.rows) != 1 || tb.rows[0].key != "research/builder" {
		t.Errorf("filtered rows = %+v", tb.rows)
	}
	v := demoView(t)
	v.Templates = substrate.Part[substrate.Template]{Err: &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_list_actor_templates"}}
	out := newTestTable(resTemplates, v, "", "").Render(120, 10)
	if !strings.Contains(out, "templates unavailable: permission denied (can_list_actor_templates)") {
		t.Errorf("denied templates:\n%s", out)
	}
	// The other tables do not notice.
	if out := newTestTable(resActors, v, "", "").Render(120, 10); strings.Contains(out, "unavailable") {
		t.Errorf("actors table shows the templates error:\n%s", out)
	}
}

func TestTemplatesCommandAndEnter(t *testing.T) {
	for _, c := range []string{"templates", "template", "tpl"} {
		m, _ := newActionApp(t, false)
		m = press(t, m, ":")
		m = typeText(t, m, c)
		m = press(t, m, "enter")
		if m.screen != screenTable || m.table.res != resTemplates {
			t.Fatalf(":%s: screen %v res %v", c, m.screen, m.table.res)
		}
	}
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "templates")
	m = press(t, m, "enter")
	if !strings.Contains(m.render(), "templates[") {
		t.Errorf("panel title:\n%s", m.render())
	}
	if !m.table.Select("support/web-frontend") {
		t.Fatal("no web-frontend row")
	}
	m = press(t, m, "enter")
	if !m.onActorsTable() || m.table.template != "support/web-frontend" {
		t.Fatalf("enter: res %v template %q", m.table.res, m.table.template)
	}
	if len(m.table.rows) != 3 {
		t.Errorf("%d rows, want the 3 web-frontend actors", len(m.table.rows))
	}
	for _, r := range m.table.rows {
		if r.actor.Template.Name != "web-frontend" {
			t.Errorf("row %v uses %v", r.actor.Ref, r.actor.Template)
		}
	}
	if c := m.crumbs(); c[len(c)-1] != "actors support/web-frontend" {
		t.Errorf("crumbs = %v", c)
	}
	m = press(t, m, "esc")
	if m.table.res != resTemplates {
		t.Errorf("esc: res %v, want templates", m.table.res)
	}
	m = press(t, m, ":")
	m = typeText(t, m, "actors")
	m = press(t, m, "enter")
	if !m.onActorsTable() || m.table.template != "" {
		t.Errorf(":actors kept the template limit %q", m.table.template)
	}
}

func TestShortImage(t *testing.T) {
	for in, want := range map[string]string{
		"r.example/a@sha256:0123456789abcdef0123": "r.example/a@sha256:0123456789ab",
		"r.example/a:1.2":                         "r.example/a:1.2",
		"r.example/a@sha256:0123":                 "r.example/a@sha256:0123",
	} {
		if got := shortImage(in); got != want {
			t.Errorf("shortImage(%q) = %q, want %q", in, got, want)
		}
	}
}
