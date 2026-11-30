package demo

import (
	"context"
	"fmt"
	"hash/fnv"
	"slices"
	"time"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// seedTag is a tag the demo starts with: taken from a suspended seed actor.
type seedTag struct {
	space, name, actor string
	published          bool
}

var seedTags = []seedTag{
	{"support", "summarizer-v1", "summarizer-1", true},
	{"support", "archive-nightly", "archive-0", false},
	{"research", "scanner-base", "scanner-0", false},
}

// tagRec is a tag and its metadata.version.
type tagRec struct {
	substrate.Tag
	template substrate.Ref // the template of the actor it was taken from
	version  int64
}

// fakeUID is a stable UUID-shaped string for what, so seeding tags and
// template UIDs draws nothing from the cluster's random source.
func fakeUID(what string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(what))
	v := h.Sum64()
	return fmt.Sprintf("%08x-%04x-4%03x-a%03x-%012x", uint32(v>>32), uint16(v>>16), uint16(v)&0xfff, uint16(v>>4)&0xfff, v&0xffffffffffff)
}

// snapshotURI is where a tag's own copy of a snapshot lives.
func snapshotURI(r substrate.Ref) string {
	return "gs://snapshots.example/atespaces/" + r.Atespace + "/tags/" + r.Name
}

// seedTagRecs builds the seed tags; callers hold c.mu or are New.
func (c *Cluster) seedTagRecs(t0 time.Time) {
	for i, s := range seedTags {
		ref := substrate.Ref{Atespace: s.space, Name: s.name}
		src := substrate.Ref{Atespace: s.space, Name: s.actor}
		var tpl substrate.Ref
		if a := c.find(src); a != nil {
			tpl = a.Template
		}
		c.tags = append(c.tags, &tagRec{version: 1, template: tpl, Tag: substrate.Tag{
			Ref: ref, UID: fakeUID("tag/" + ref.String()), Published: s.published, Ready: true,
			Source: src, Snapshot: snapshotURI(ref), Created: t0.Add(-time.Duration(3+i) * 24 * time.Hour),
		}})
	}
}

func (c *Cluster) findTag(ref substrate.Ref) *tagRec {
	for _, t := range c.tags {
		if t.Ref == ref {
			return t
		}
	}
	return nil
}

// ListTags implements substrate.Client.
func (c *Cluster) ListTags(ctx context.Context, atespace string) ([]substrate.Tag, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_list_tags"); err != nil {
		return nil, err
	}
	out := []substrate.Tag{}
	for _, t := range c.tags {
		if atespace == "" || t.Atespace == atespace {
			out = append(out, t.Tag)
		}
	}
	return out, nil
}

// tagObject renders t in the shape of the API's Tag in its protojson form.
func tagObject(t *tagRec) map[string]any {
	scope := "TAG_SCOPE_ATESPACE"
	if t.Published {
		scope = "TAG_SCOPE_PUBLISHED"
	}
	state := "SNAPSHOT_STORAGE_STATE_PENDING"
	if t.Ready {
		state = "SNAPSHOT_STORAGE_STATE_COMPLETED"
	}
	return map[string]any{
		"metadata":     metadata(t.Atespace, t.Name, t.UID, t.version, t.Created),
		"scope":        scope,
		"source_actor": map[string]any{"atespace": t.Source.Atespace, "name": t.Source.Name},
		"status": map[string]any{
			"actor_template_uid": fakeUID("template/" + t.template.String()),
			"snapshot": map[string]any{
				"fidelity": "SNAPSHOT_FIDELITY_MEMORY",
				"durable_snapshot": map[string]any{
					"state":  state,
					"object": map[string]any{"snapshot_uri": t.Snapshot},
				},
			},
		},
	}
}

// CreateTag implements substrate.Client, refusing what the server refuses:
// a name in use and an actor that is missing or not SUSPENDED.
func (c *Cluster) CreateTag(ctx context.Context, n substrate.NewTag) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_create_tag"); err != nil {
		return err
	}
	if p := substrate.NameProblem("tag name", n.Name); p != "" {
		return failed("%s", p)
	}
	c.advance()
	src := substrate.Ref{Atespace: n.Atespace, Name: n.Actor}
	a := c.find(src)
	switch {
	case c.findTag(n.Ref) != nil:
		return failed("Tag %s already exists", n.Ref)
	case a == nil:
		return failed("Actor %s not found", src)
	case a.State != substrate.StateSuspended:
		return failed("Actor %s is %s; only a suspended actor can be tagged", src, a.State)
	}
	c.tags = append(c.tags, &tagRec{version: 1, template: a.Template, Tag: substrate.Tag{
		Ref: n.Ref, UID: fakeUID("tag/" + n.Ref.String() + "/" + c.now().String()), Published: n.Published, Ready: true,
		Source: src, Snapshot: snapshotURI(n.Ref), Created: c.now(),
	}})
	return nil
}

// SetTagPublished implements substrate.Client.
func (c *Cluster) SetTagPublished(ctx context.Context, ref substrate.Ref, published bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_update"); err != nil {
		return err
	}
	t := c.findTag(ref)
	switch {
	case t == nil:
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("Tag %s not found", ref)}
	case !t.Ready:
		return failed("Tag %s is still being created", ref)
	}
	t.Published = published
	t.version++
	return nil
}

// DeleteTag implements substrate.Client.
func (c *Cluster) DeleteTag(ctx context.Context, ref substrate.Ref) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_delete"); err != nil {
		return err
	}
	n := len(c.tags)
	c.tags = slices.DeleteFunc(c.tags, func(t *tagRec) bool { return t.Ref == ref })
	if len(c.tags) == n {
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("Tag %s not found", ref)}
	}
	return nil
}
