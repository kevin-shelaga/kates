package ui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// atespaceContents says what the view shows in atespace name, as "8 actors,
// 5 templates, 2 tags", or "" when it shows nothing there. Actors count
// only when the scope includes the atespace.
func atespaceContents(v substrate.View, name string) string {
	var parts []string
	count := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	n := 0
	for _, a := range v.Actors.Items {
		if a.Atespace == name {
			n++
		}
	}
	count(n, "actor", "actors")
	n = 0
	for _, t := range v.Templates.Items {
		if t.Atespace == name {
			n++
		}
	}
	count(n, "template", "templates")
	n = 0
	for _, t := range v.Tags.Items {
		if t.Atespace == name {
			n++
		}
	}
	count(n, "tag", "tags")
	return strings.Join(parts, ", ")
}

// deleteAtespace opens <Delete atespace> for the highlighted atespace,
// refusing while the view shows actors, templates or tags in it: the
// server deletes only an empty atespace.
func (m *appModel) deleteAtespace() tea.Cmd {
	if m.cfg.ReadOnly {
		return m.setNotice("read-only mode", false)
	}
	r, ok := m.table.selectedRow()
	if !ok {
		return nil
	}
	name := Clean(r.key)
	if what := atespaceContents(m.view, r.key); what != "" {
		return m.setNotice(fmt.Sprintf("atespace %s holds %s; delete them first", name, what), false)
	}
	lines := []string{"Its access policy and role bindings are deleted with it. This cannot be undone."}
	if v := m.view; v.Atespace != "" && v.Atespace != r.key {
		lines = append(lines, "Its actors are not listed in this scope; the server refuses unless it is empty.")
	} else {
		lines = append(lines, "The server refuses unless it is empty.")
	}
	if r.key == m.cfg.Atespace {
		lines = append(lines, "It is the current scope; the scope becomes all.")
	}
	m.del = &deleteModel{kind: substrate.KindAtespace, ref: substrate.Ref{Name: r.key}, lines: lines}
	return nil
}

// deleteAtespaceCall is the call <Delete atespace> makes.
func deleteAtespaceCall(c substrate.Client, name string) func(context.Context) error {
	return func(ctx context.Context) error { return c.DeleteAtespace(ctx, name) }
}
