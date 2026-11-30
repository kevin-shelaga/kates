package ui

import (
	"slices"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func TestActorRowsShowTemplateVersion(t *testing.T) {
	tpl := substrate.Ref{Atespace: "support", Name: "web-frontend"}
	v := substrate.View{Atespace: "support"}
	v.Templates.Items = []substrate.Template{{Ref: tpl, Version: 7}}
	v.Actors.Items = []substrate.Actor{
		{Ref: substrate.Ref{Atespace: "support", Name: "known"}, Template: tpl},
		{Ref: substrate.Ref{Atespace: "support", Name: "bare"}, Template: substrate.Ref{Name: "web-frontend"}},
		{Ref: substrate.Ref{Atespace: "support", Name: "unknown"}, Template: substrate.Ref{Atespace: "support", Name: "gone"}},
	}
	cols, rows := actorRows(v, "", "", "", "")
	i := slices.Index(cols, "TPL-VER")
	if i < 0 || cols[i-1] != "TEMPLATE" {
		t.Fatalf("columns %v: want TPL-VER right after TEMPLATE", cols)
	}
	for n, want := range []string{"7", "7", "—"} {
		if got := rows[n].cells[i]; got != want {
			t.Errorf("%s: version %q, want %q", rows[n].cells[0], got, want)
		}
	}
}

func TestTemplateRowsShowVersion(t *testing.T) {
	v := substrate.View{}
	v.Templates.Items = []substrate.Template{{Ref: substrate.Ref{Atespace: "support", Name: "web-frontend"}, Version: 7}}
	cols, rows := templateRows(v)
	i := slices.Index(cols, "VERSION")
	if i < 0 || rows[0].cells[i] != "7" {
		t.Fatalf("columns %v cells %v", cols, rows[0].cells)
	}
}
