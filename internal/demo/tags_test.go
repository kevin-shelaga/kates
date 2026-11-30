package demo

import (
	"context"
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func TestSeedTagsMatchActors(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	all, err := c.ListTags(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 3 {
		t.Fatalf("%d tags", len(all))
	}
	published := 0
	for _, tg := range all {
		src := get(t, c, tg.Source)
		if src.State != substrate.StateSuspended || src.Atespace != tg.Atespace {
			t.Errorf("tag %v was taken from %v, which is %v in %s", tg.Ref, src.Ref, src.State, src.Atespace)
		}
		if !tg.Ready || tg.Snapshot == "" || tg.UID == "" || tg.Created.IsZero() {
			t.Errorf("tag %+v", tg)
		}
		if tg.Published {
			published++
		}
	}
	if published == 0 || published == len(all) {
		t.Errorf("%d of %d tags published; want some of each", published, len(all))
	}
	scoped, _ := c.ListTags(ctx, "research")
	for _, tg := range scoped {
		if tg.Atespace != "research" {
			t.Errorf("research listing has %v", tg.Ref)
		}
	}
	if len(scoped) == 0 || len(scoped) >= len(all) {
		t.Errorf("research has %d of %d tags", len(scoped), len(all))
	}
	d, _ := newTest("can_list_tags")
	if _, err := d.ListTags(ctx, ""); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied: %v", err)
	}
}

func TestDescribeTag(t *testing.T) {
	c, _ := newTest()
	y, err := c.Describe(context.Background(), substrate.KindTag, substrate.Ref{Atespace: "support", Name: "summarizer-v1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"name: summarizer-v1", "scope: TAG_SCOPE_PUBLISHED", "snapshot_uri: gs://", "name: summarizer-1"} {
		if !strings.Contains(y, w) {
			t.Errorf("yaml lacks %q:\n%s", w, y)
		}
	}
	if _, err := c.Describe(context.Background(), substrate.KindTag, substrate.Ref{Atespace: "support", Name: "nope"}); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("nope: %v", err)
	}
}

func TestTemplatesHaveUIDs(t *testing.T) {
	c, _ := newTest()
	ts, _ := c.ListTemplates(context.Background(), "")
	seen := map[string]bool{}
	for _, tp := range ts {
		if tp.UID == "" || seen[tp.UID] {
			t.Errorf("template %v uid %q", tp.Ref, tp.UID)
		}
		seen[tp.UID] = true
	}
}

func TestTagOperations(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	ref := substrate.Ref{Atespace: "support", Name: "arch-2"}
	if err := c.CreateTag(ctx, substrate.NewTag{Ref: ref, Actor: "archive-0"}); err != nil {
		t.Fatal(err)
	}
	find := func() (substrate.Tag, bool) {
		ts, _ := c.ListTags(ctx, "support")
		for _, tg := range ts {
			if tg.Ref == ref {
				return tg, true
			}
		}
		return substrate.Tag{}, false
	}
	if tg, ok := find(); !ok || tg.Published || tg.Source.Name != "archive-0" {
		t.Fatalf("created %+v %v", tg, ok)
	}
	if err := c.SetTagPublished(ctx, ref, true); err != nil {
		t.Fatal(err)
	}
	if tg, _ := find(); !tg.Published {
		t.Error("not published")
	}
	if err := c.DeleteTag(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(); ok {
		t.Error("still listed")
	}
	for _, err := range []error{c.DeleteTag(ctx, ref), c.SetTagPublished(ctx, ref, false)} {
		if substrate.KindOf(err) != substrate.ErrNotFound {
			t.Errorf("gone tag: %v", err)
		}
	}
}

func TestCreateTagRefusals(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	for _, tc := range []struct {
		n    substrate.NewTag
		want string
	}{
		{substrate.NewTag{Ref: substrate.Ref{Atespace: "support", Name: "summarizer-v1"}, Actor: "archive-0"}, "already exists"},
		{substrate.NewTag{Ref: substrate.Ref{Atespace: "support", Name: "x"}, Actor: "nope"}, "Actor support/nope not found"},
		{substrate.NewTag{Ref: substrate.Ref{Atespace: "support", Name: "x"}, Actor: "frontend-0"}, "only a suspended actor"},
		{substrate.NewTag{Ref: substrate.Ref{Atespace: "support", Name: "X"}, Actor: "archive-0"}, "invalid tag name"},
	} {
		if err := c.CreateTag(ctx, tc.n); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want %q", tc.n, err, tc.want)
		}
	}
	d, _ := newTest("can_create_tag", "can_update", "can_delete")
	r := substrate.Ref{Atespace: "support", Name: "summarizer-v1"}
	for _, err := range []error{d.CreateTag(ctx, substrate.NewTag{Ref: substrate.Ref{Atespace: "support", Name: "y"}, Actor: "archive-0"}), d.SetTagPublished(ctx, r, false), d.DeleteTag(ctx, r)} {
		if substrate.KindOf(err) != substrate.ErrPermission {
			t.Errorf("denied: %v", err)
		}
	}
}
