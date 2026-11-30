package demo

import (
	"context"
	"fmt"
	"slices"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// deleteDuration is how long a demo actor stays DELETING.
const deleteDuration = 1500 * time.Millisecond

// failed is a refusal the server answers with FailedPrecondition,
// AlreadyExists or InvalidArgument: an error the UI shows as the server says it.
func failed(format string, args ...any) error {
	return &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf(format, args...)}
}

func (c *Cluster) hasAtespace(name string) bool {
	for _, s := range c.spaces {
		if s.Name == name {
			return true
		}
	}
	return false
}

func (c *Cluster) findTemplate(ref substrate.Ref) (substrate.Template, bool) {
	for _, t := range c.tpls {
		if t.Ref == ref {
			return t, true
		}
	}
	return substrate.Template{}, false
}

// CreateActor implements substrate.Client, refusing what the server
// refuses: a name in use, an atespace or template that does not exist, and
// a tag that is missing, not ready, not usable from the actor's atespace or
// taken under another template.
func (c *Cluster) CreateActor(ctx context.Context, n substrate.NewActor) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_create_actor"); err != nil {
		return err
	}
	if p := substrate.NameProblem("actor name", n.Name); p != "" {
		return failed("%s", p)
	}
	c.advance()
	if !c.hasAtespace(n.Atespace) {
		return failed("Atespace %s not found", n.Atespace)
	}
	if c.find(n.Ref) != nil {
		return failed("Actor %s already exists", n.Ref)
	}
	if _, ok := c.findTemplate(n.Template); !ok {
		return failed("actor template not found; ObjectRef: %s", n.Template)
	}
	snaps := 0
	if n.Tag != nil {
		tg := c.findTag(*n.Tag)
		switch {
		case tg == nil:
			return failed("Tag %s not found", *n.Tag)
		case !tg.Ready:
			return failed("Tag %s is still being created", *n.Tag)
		case !tg.Published && tg.Atespace != n.Atespace:
			return failed("Tag %s is not published and may initialize actors only in atespace %s", *n.Tag, tg.Atespace)
		case tg.template != n.Template:
			return failed("Tag %s was taken under another actor template", *n.Tag)
		}
		snaps = 1
	}
	now := c.now()
	c.actors = append(c.actors, &actorRec{version: 1, Actor: substrate.Actor{
		Ref:       n.Ref,
		UID:       fakeUID("actor/" + n.Ref.String() + "/" + now.String()),
		State:     substrate.StateSuspended,
		Template:  n.Template,
		Snapshots: snaps,
		Created:   now,
	}})
	return nil
}

// DeleteActor implements substrate.Client. The actor is DELETING for a
// moment, then gone with its worker released; deleting a DELETING actor
// again continues that delete, as the server's workflow does.
func (c *Cluster) DeleteActor(ctx context.Context, ref substrate.Ref) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_delete"); err != nil {
		return err
	}
	c.advance()
	a := c.find(ref)
	switch {
	case a == nil:
		return notFound(ref)
	case a.State == substrate.StateDeleting:
		return nil
	case a.State.Transitional():
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: fmt.Sprintf("actor %s is %s; try again", ref, a.State)}
	}
	a.State, a.remove, a.end = substrate.StateDeleting, true, c.now().Add(deleteDuration)
	a.version++
	return nil
}

// dropDeleted removes the actors whose delete has finished. Callers hold c.mu.
func (c *Cluster) dropDeleted() {
	c.actors = slices.DeleteFunc(c.actors, func(a *actorRec) bool {
		if a.gone {
			delete(c.egress, a.Ref) // a policy is nested under its actor
		}
		return a.gone
	})
}

// templateDoc is the part of a template manifest the demo reads.
type templateDoc struct {
	Metadata struct {
		Atespace string `json:"atespace"`
		Name     string `json:"name"`
	} `json:"metadata"`
	Containers []struct {
		Name  string `json:"name"`
		Image string `json:"image"`
	} `json:"containers"`
}

// CreateTemplate implements substrate.Client: the manifest's atespace and
// name, which must be new, and its containers' images.
func (c *Cluster) CreateTemplate(ctx context.Context, manifest string) (substrate.Ref, error) {
	var doc templateDoc
	if err := yaml.Unmarshal([]byte(manifest), &doc); err != nil {
		return substrate.Ref{}, failed("invalid YAML: %v", err)
	}
	ref := substrate.Ref{Atespace: doc.Metadata.Atespace, Name: doc.Metadata.Name}
	if ref.Atespace == "" {
		return ref, failed("the manifest names no atespace (metadata.atespace)")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_create_actor_template"); err != nil {
		return ref, err
	}
	if p := substrate.NameProblem("template name", ref.Name); p != "" {
		return ref, failed("%s", p)
	}
	if !c.hasAtespace(ref.Atespace) {
		return ref, failed("Atespace %s not found", ref.Atespace)
	}
	if _, ok := c.findTemplate(ref); ok {
		return ref, failed("ActorTemplate %s already exists", ref)
	}
	if len(doc.Containers) == 0 {
		return ref, failed("actor_template.containers: Required value")
	}
	t := substrate.Template{Ref: ref, UID: fakeUID("template/" + ref.String() + "/" + c.now().String()), Version: 1, Created: c.now()}
	for _, ct := range doc.Containers {
		t.Images = append(t.Images, ct.Image)
		t.Containers = append(t.Containers, ct.Name)
	}
	c.tpls = append(c.tpls, t)
	return ref, nil
}

// DeleteTemplate implements substrate.Client. As on the server, actors that
// use the template are not checked.
func (c *Cluster) DeleteTemplate(ctx context.Context, ref substrate.Ref) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_delete"); err != nil {
		return err
	}
	n := len(c.tpls)
	c.tpls = slices.DeleteFunc(c.tpls, func(t substrate.Template) bool { return t.Ref == ref })
	if len(c.tpls) == n {
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("ActorTemplate %s not found", ref)}
	}
	return nil
}

// CreateAtespace implements substrate.Client.
func (c *Cluster) CreateAtespace(ctx context.Context, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_create_atespace"); err != nil {
		return err
	}
	if p := substrate.NameProblem("atespace name", name); p != "" {
		return failed("%s", p)
	}
	if c.hasAtespace(name) {
		return failed("Atespace %s already exists", name)
	}
	c.spaces = append(c.spaces, substrate.Atespace{Name: name, Created: c.now()})
	return nil
}

// DeleteAtespace implements substrate.Client, refusing as the server does
// while actors, templates or tags remain in the atespace.
func (c *Cluster) DeleteAtespace(ctx context.Context, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_delete"); err != nil {
		return err
	}
	c.advance()
	if !c.hasAtespace(name) {
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("Atespace %s not found", name)}
	}
	used := slices.ContainsFunc(c.actors, func(a *actorRec) bool { return a.Atespace == name }) ||
		slices.ContainsFunc(c.tpls, func(t substrate.Template) bool { return t.Atespace == name }) ||
		slices.ContainsFunc(c.tags, func(t *tagRec) bool { return t.Atespace == name })
	if used {
		return failed("Atespace %s is not empty", name)
	}
	c.spaces = slices.DeleteFunc(c.spaces, func(s substrate.Atespace) bool { return s.Name == name })
	delete(c.access, name) // deleted with its atespace
	return nil
}
