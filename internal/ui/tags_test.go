package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func TestTagsTableRows(t *testing.T) {
	out := newTestTable(resTags, demoView(t), "", "").Render(140, 30)
	head := lineWith(t, out, "SNAPSHOT")
	for _, want := range []string{"NAME", "ATESPACE", "SCOPE", "STATE", "SOURCE", "SNAPSHOT", "AGE"} {
		if !strings.Contains(head, want) {
			t.Errorf("header %q lacks %s", head, want)
		}
	}
	row := lineWith(t, out, "summarizer-v1")
	for _, want := range []string{"support", "published", "Ready", "summarizer-1", "gs://snapshots.example", "d"} {
		if !strings.Contains(row, want) {
			t.Errorf("summarizer-v1 row %q lacks %q", row, want)
		}
	}
	if row := lineWith(t, out, "archive-nightly"); !strings.Contains(row, "atespace") || !strings.Contains(row, "archive-0") {
		t.Errorf("archive-nightly row %q", row)
	}
}

func TestTagsTablePendingSourceElsewhereAndHostileText(t *testing.T) {
	v := demoView(t)
	v.Tags.Items = []substrate.Tag{
		{Ref: substrate.Ref{Atespace: "support", Name: "half\x1b[2J"}, Source: substrate.Ref{Atespace: "research", Name: "x\x07"}},
	}
	tb := newTestTable(resTags, v, "", "")
	if len(tb.rows) != 1 {
		t.Fatalf("rows %+v", tb.rows)
	}
	c := tb.rows[0].cells
	if c[3] != "Pending" || c[5] != "—" || c[4] != "research/x" {
		t.Errorf("cells %q", c)
	}
	if out := tb.Render(120, 10); strings.ContainsAny(ansi.Strip(out), "\x1b\x07") {
		t.Errorf("control characters reached the screen: %q", out)
	}
}

func TestShortURI(t *testing.T) {
	for in, want := range map[string]string{
		"gs://b/t": "gs://b/t",
		"gs://snapshots.example/atespaces/support/tags/0b5c9e1a-uid/snapshot": "gs://snapshots.example/…/snapshot",
		"no-scheme-but-very-long-indeed-more-than-forty-cells-long":           "no-scheme-but-very-long-indeed-more-than-forty-cells-long",
	} {
		if got := shortURI(in); got != want {
			t.Errorf("shortURI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTagsTableError(t *testing.T) {
	v := demoView(t)
	v.Tags = substrate.Part[substrate.Tag]{Err: &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_list_tags"}}
	out := newTestTable(resTags, v, "", "").Render(120, 10)
	if !strings.Contains(out, "tags unavailable: permission denied (can_list_tags)") {
		t.Errorf("denied tags:\n%s", out)
	}
	if out := newTestTable(resTemplates, v, "", "").Render(120, 10); strings.Contains(out, "unavailable") {
		t.Errorf("templates table shows the tags error:\n%s", out)
	}
}

func TestTagsKeyAndCommands(t *testing.T) {
	for _, keys := range [][]string{{"g"}, {":", "t", "a", "g", "s", "enter"}, {":", "t", "a", "g", "enter"}, {":", "t", "g", "enter"}} {
		m, _ := newActionApp(t, false)
		m = press(t, m, keys...)
		if m.screen != screenTable || m.table.res != resTags || len(m.table.rows) != 3 {
			t.Errorf("%v: screen %v res %v rows %d", keys, m.screen, m.table.res, len(m.table.rows))
		}
		if !strings.Contains(m.render(), "tags[3]") {
			t.Errorf("%v: title lacks tags[3]:\n%s", keys, m.render())
		}
	}
}

func TestTagsCommandWithAtespace(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, ":")
	m = typeText(t, m, "tags research")
	m = press(t, m, "enter")
	if m.cfg.Atespace != "research" || m.table.res != resTags {
		t.Fatalf("scope %q res %v", m.cfg.Atespace, m.table.res)
	}
	if len(m.table.rows) != 1 || m.table.rows[0].key != "research/scanner-base" {
		t.Errorf("rows %+v", m.table.rows)
	}
	m = press(t, m, ":")
	m = typeText(t, m, "tag all")
	m = press(t, m, "enter")
	if m.cfg.Atespace != "" || len(m.table.rows) != 3 {
		t.Errorf("all: scope %q rows %d", m.cfg.Atespace, len(m.table.rows))
	}
}

func TestTagsCommandCompletion(t *testing.T) {
	if got := completion("ta", nil); got != "tags" {
		t.Errorf("completion(ta) = %q", got)
	}
	if got := completion("tags r", []string{"research", "support"}); got != "tags research" {
		t.Errorf("completion(tags r) = %q", got)
	}
	if got := completion("tg s", []string{"research", "support"}); got != "tg support" {
		t.Errorf("completion(tg s) = %q", got)
	}
}

func TestTagYAML(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, "g", "y")
	if m.viewer == nil || m.viewer.kind != substrate.KindTag {
		t.Fatalf("y on a tag opened %+v", m.viewer)
	}
	if out := m.render(); !strings.Contains(out, "TAG_SCOPE") {
		t.Errorf("tag YAML not shown:\n%s", out)
	}
}

func TestAtespaceYAML(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, "s", "y")
	if m.viewer == nil || m.viewer.kind != substrate.KindAtespace {
		t.Fatalf("y on an atespace opened %+v", m.viewer)
	}
	if out := m.render(); !strings.Contains(out, "name: research") {
		t.Errorf("atespace YAML not shown:\n%s", out)
	}
}

func TestHelpFitsWithoutWrapping(t *testing.T) {
	inner := maxDialogWidth - 4
	for _, l := range strings.Split(helpBody(), "\n") {
		if w := len([]rune(l)); w > inner {
			t.Errorf("help line is %d cells, more than %d: %q", w, inner, l)
		}
	}
}

func TestPulseCountsTags(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, "p")
	for _, sz := range [][2]int{{120, 40}, {80, 24}} {
		m, _ = update(t, m, size(sz[0], sz[1]))
		if out := m.render(); !strings.Contains(out, "tags 3 · 1 published") {
			t.Errorf("%dx%d Pulse lacks the tag counts:\n%s", sz[0], sz[1], out)
		}
	}
	v := m.view
	v.Tags = substrate.Part[substrate.Tag]{Err: &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_list_tags"}}
	m, _ = update(t, m, viewMsg{view: v})
	if out := m.render(); strings.Contains(out, "tags 3") || !strings.Contains(out, "actors") {
		t.Errorf("denied tags still counted:\n%s", out)
	}
}

func TestCompactHeaderCountsTagsOnPulse(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = press(t, m, "p")
	m, _ = update(t, m, size(79, 20))
	if h := m.header(m.width); !strings.Contains(h, "3 tags") {
		t.Errorf("compact header %q lacks the tag count", h)
	}
}
