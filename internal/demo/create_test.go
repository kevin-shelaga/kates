package demo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func refOf(as, n string) substrate.Ref { return substrate.Ref{Atespace: as, Name: n} }

func TestCreateActor(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	n := substrate.NewActor{Ref: refOf("support", "foo"), Template: refOf("support", "web-frontend")}
	if err := c.CreateActor(ctx, n); err != nil {
		t.Fatal(err)
	}
	a := get(t, c, n.Ref)
	if a.State != substrate.StateSuspended || a.Template != n.Template || a.Assignment != nil || a.UID == "" {
		t.Errorf("created %+v", a)
	}
	tag := refOf("support", "summarizer-v1")
	if err := c.CreateActor(ctx, substrate.NewActor{Ref: refOf("support", "sum-2"), Template: refOf("support", "summarizer"), Tag: &tag}); err != nil {
		t.Errorf("from a tag: %v", err)
	}
	// A published tag may seed an actor in another atespace.
	if err := c.CreateActor(ctx, substrate.NewActor{Ref: refOf("research", "sum-3"), Template: refOf("support", "summarizer"), Tag: &tag}); err != nil {
		t.Errorf("published tag elsewhere: %v", err)
	}
}

func TestCreateActorRefusals(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	private := refOf("support", "archive-nightly")
	missing := refOf("support", "nope")
	for _, tc := range []struct {
		n    substrate.NewActor
		want string
	}{
		{substrate.NewActor{Ref: refOf("support", "frontend-0"), Template: refOf("support", "web-frontend")}, "already exists"},
		{substrate.NewActor{Ref: refOf("nowhere", "x"), Template: refOf("support", "web-frontend")}, "Atespace nowhere not found"},
		{substrate.NewActor{Ref: refOf("support", "x"), Template: refOf("support", "nope")}, "actor template not found"},
		{substrate.NewActor{Ref: refOf("support", "Bad"), Template: refOf("support", "web-frontend")}, "invalid actor name"},
		{substrate.NewActor{Ref: refOf("support", "x"), Template: refOf("support", "archiver"), Tag: &missing}, "Tag support/nope not found"},
		{substrate.NewActor{Ref: refOf("research", "x"), Template: refOf("support", "archiver"), Tag: &private}, "not published"},
		{substrate.NewActor{Ref: refOf("support", "x"), Template: refOf("support", "web-frontend"), Tag: &private}, "another actor template"},
	} {
		err := c.CreateActor(ctx, tc.n)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: err %v, want %q", tc.n, err, tc.want)
		}
	}
	d, _ := newTest("can_create_actor")
	if err := d.CreateActor(ctx, substrate.NewActor{Ref: refOf("support", "x"), Template: refOf("support", "archiver")}); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied: %v", err)
	}
}

func TestDeleteActor(t *testing.T) {
	c, ck := newTest()
	ctx := context.Background()
	ref := refOf("support", "frontend-0")
	w := get(t, c, ref).Assignment.Worker
	before := workerByName(t, c, w).Allocated.Actors
	if err := c.DeleteActor(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if s := get(t, c, ref).State; s != substrate.StateDeleting {
		t.Fatalf("state %v, want DELETING", s)
	}
	// Again while DELETING: the delete continues.
	if err := c.DeleteActor(ctx, ref); err != nil {
		t.Errorf("re-drive: %v", err)
	}
	ck.Advance(2 * time.Second)
	actors, _ := c.ListActors(ctx, "support")
	for _, a := range actors {
		if a.Ref == ref {
			t.Fatalf("still listed: %+v", a)
		}
	}
	if after := workerByName(t, c, w).Allocated.Actors; after != before-1 {
		t.Errorf("worker holds %d actors, want %d", after, before-1)
	}
	if err := c.DeleteActor(ctx, ref); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("deleted twice: %v", err)
	}
	// The tag taken from an actor outlives it.
	if err := c.DeleteActor(ctx, refOf("support", "summarizer-1")); err != nil {
		t.Fatal(err)
	}
	ck.Advance(2 * time.Second)
	tags, _ := c.ListTags(ctx, "support")
	found := false
	for _, tg := range tags {
		found = found || tg.Name == "summarizer-v1"
	}
	if !found {
		t.Error("deleting the source actor removed its tag")
	}
}

func TestDeleteActorRefusals(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	ref := refOf("support", "frontend-1")
	if err := c.SuspendActor(ctx, ref, substrate.SuspendAsync); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteActor(ctx, ref); substrate.KindOf(err) != substrate.ErrAborted {
		t.Errorf("delete while SUSPENDING: %v", err)
	}
	d, _ := newTest("can_delete")
	if err := d.DeleteActor(ctx, ref); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied: %v", err)
	}
}

const demoManifest = `metadata:
  atespace: support
  name: web-v2
containers:
- name: main
  image: registry.example/web:2
`

func TestCreateAndDeleteTemplate(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	ref, err := c.CreateTemplate(ctx, demoManifest)
	if err != nil || ref != refOf("support", "web-v2") {
		t.Fatalf("ref %v err %v", ref, err)
	}
	ts, _ := c.ListTemplates(ctx, "support")
	found := false
	for _, tp := range ts {
		found = found || (tp.Ref == ref && len(tp.Images) == 1 && tp.UID != "")
	}
	if !found {
		t.Fatalf("not listed: %+v", ts)
	}
	if _, err := c.CreateTemplate(ctx, demoManifest); err == nil || !strings.Contains(err.Error(), "ActorTemplate support/web-v2 already exists") {
		t.Errorf("again: %v", err)
	}
	// The server does not check actors that use a template; neither does the demo.
	if err := c.DeleteTemplate(ctx, refOf("support", "web-frontend")); err != nil {
		t.Errorf("delete in use: %v", err)
	}
	if err := c.DeleteTemplate(ctx, refOf("support", "web-frontend")); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("delete twice: %v", err)
	}
}

func TestCreateTemplateRefusals(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	for manifest, want := range map[string]string{
		"metadata:\n  name: x\n":                                    "names no atespace",
		"metadata:\n  atespace: nowhere\n  name: x\n":               "Atespace nowhere not found",
		"metadata:\n  atespace: support\n  name: x\n":               "containers: Required value",
		"metadata:\n  atespace: support\n  name: X\ncontainers: []": "invalid template name",
	} {
		if _, err := c.CreateTemplate(ctx, manifest); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", manifest, err, want)
		}
	}
	d, _ := newTest("can_create_actor_template", "can_delete")
	if _, err := d.CreateTemplate(ctx, demoManifest); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied create: %v", err)
	}
	if err := d.DeleteTemplate(ctx, refOf("support", "archiver")); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied delete: %v", err)
	}
}

func TestCreateAndDeleteAtespace(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	if err := c.CreateAtespace(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateAtespace(ctx, "team"); err == nil || !strings.Contains(err.Error(), "Atespace team already exists") {
		t.Errorf("again: %v", err)
	}
	if err := c.CreateAtespace(ctx, "Team"); err == nil || !strings.Contains(err.Error(), "invalid atespace name") {
		t.Errorf("bad name: %v", err)
	}
	if err := c.DeleteAtespace(ctx, "support"); err == nil || err.Error() != "Atespace support is not empty" {
		t.Errorf("not empty: %v", err)
	}
	if err := c.DeleteAtespace(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteAtespace(ctx, "team"); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("twice: %v", err)
	}
	// A template or tag alone keeps an atespace from being deleted.
	_ = c.CreateAtespace(ctx, "tpl-only")
	if _, err := c.CreateTemplate(ctx, "metadata:\n  atespace: tpl-only\n  name: t\ncontainers:\n- image: x\n"); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteAtespace(ctx, "tpl-only"); err == nil {
		t.Error("deleted with a template in it")
	}
	d, _ := newTest("can_create_atespace", "can_delete")
	if err := d.CreateAtespace(ctx, "x"); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied create: %v", err)
	}
	if err := d.DeleteAtespace(ctx, "x"); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied delete: %v", err)
	}
}
