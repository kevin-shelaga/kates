package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// opsClient is the demo cluster recording every create, delete and publish
// call, and failing them with fail when it is set.
type opsClient struct {
	*demo.Cluster
	mu    *sync.Mutex
	calls *[]string
	fail  *error
}

func (c opsClient) record(format string, args ...any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	*c.calls = append(*c.calls, fmt.Sprintf(format, args...))
	return *c.fail
}

func (c opsClient) CreateActor(ctx context.Context, n substrate.NewActor) error {
	tag := ""
	if n.Tag != nil {
		tag = " tag " + n.Tag.String()
	}
	if err := c.record("create actor %s template %s%s", n.Ref, n.Template, tag); err != nil {
		return err
	}
	return c.Cluster.CreateActor(ctx, n)
}

func (c opsClient) DeleteActor(ctx context.Context, r substrate.Ref) error {
	if err := c.record("delete actor %s", r); err != nil {
		return err
	}
	return c.Cluster.DeleteActor(ctx, r)
}

func (c opsClient) CreateTemplate(ctx context.Context, manifest string) (substrate.Ref, error) {
	if err := c.record("create template\n%s", manifest); err != nil {
		return substrate.Ref{}, err
	}
	return c.Cluster.CreateTemplate(ctx, manifest)
}

func (c opsClient) DeleteTemplate(ctx context.Context, r substrate.Ref) error {
	if err := c.record("delete template %s", r); err != nil {
		return err
	}
	return c.Cluster.DeleteTemplate(ctx, r)
}

func (c opsClient) CreateAtespace(ctx context.Context, name string) error {
	if err := c.record("create atespace %s", name); err != nil {
		return err
	}
	return c.Cluster.CreateAtespace(ctx, name)
}

func (c opsClient) DeleteAtespace(ctx context.Context, name string) error {
	if err := c.record("delete atespace %s", name); err != nil {
		return err
	}
	return c.Cluster.DeleteAtespace(ctx, name)
}

func (c opsClient) CreateTag(ctx context.Context, n substrate.NewTag) error {
	if err := c.record("create tag %s actor %s published %v", n.Ref, n.Actor, n.Published); err != nil {
		return err
	}
	return c.Cluster.CreateTag(ctx, n)
}

func (c opsClient) SetTagPublished(ctx context.Context, r substrate.Ref, published bool) error {
	if err := c.record("publish tag %s %v", r, published); err != nil {
		return err
	}
	return c.Cluster.SetTagPublished(ctx, r, published)
}

func (c opsClient) DeleteTag(ctx context.Context, r substrate.Ref) error {
	if err := c.record("delete tag %s", r); err != nil {
		return err
	}
	return c.Cluster.DeleteTag(ctx, r)
}

func (c opsClient) CreateEgressPolicy(ctx context.Context, r substrate.Ref, manifest string) error {
	if err := c.record("create egress policy %s\n%s", r, manifest); err != nil {
		return err
	}
	return c.Cluster.CreateEgressPolicy(ctx, r, manifest)
}

func (c opsClient) UpdateEgressPolicy(ctx context.Context, r substrate.Ref, manifest string) error {
	if err := c.record("update egress policy %s\n%s", r, manifest); err != nil {
		return err
	}
	return c.Cluster.UpdateEgressPolicy(ctx, r, manifest)
}

func (c opsClient) DeleteEgressPolicy(ctx context.Context, r substrate.Ref) error {
	if err := c.record("delete egress policy %s", r); err != nil {
		return err
	}
	return c.Cluster.DeleteEgressPolicy(ctx, r)
}

func (c opsClient) CreateAccessPolicy(ctx context.Context, atespace, manifest string) error {
	if err := c.record("create access policy %q\n%s", atespace, manifest); err != nil {
		return err
	}
	return c.Cluster.CreateAccessPolicy(ctx, atespace, manifest)
}

func (c opsClient) UpdateAccessPolicy(ctx context.Context, atespace, manifest string) error {
	if err := c.record("update access policy %q\n%s", atespace, manifest); err != nil {
		return err
	}
	return c.Cluster.UpdateAccessPolicy(ctx, atespace, manifest)
}

func (c opsClient) DeleteAccessPolicy(ctx context.Context, atespace string) error {
	if err := c.record("delete access policy %q", atespace); err != nil {
		return err
	}
	return c.Cluster.DeleteAccessPolicy(ctx, atespace)
}

type opsHarness struct {
	actionHarness
	mu    *sync.Mutex
	calls *[]string
	fail  *error
}

func (h opsHarness) got() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), *h.calls...)
}

// newOpsApp is the demo app over an opsClient, on the Floor.
func newOpsApp(t *testing.T, readOnly bool) (appModel, opsHarness) {
	t.Helper()
	h := opsHarness{mu: &sync.Mutex{}, calls: &[]string{}, fail: new(error)}
	m, ah := newActionAppWith(t, func(c *demo.Cluster) substrate.Client {
		return opsClient{Cluster: c, mu: h.mu, calls: h.calls, fail: h.fail}
	}, readOnly)
	h.actionHarness = ah
	return m, h
}

func dialogOf(m appModel) string {
	switch {
	case m.form != nil:
		title, body := m.form.Dialog()
		return title + "\n" + body
	case m.del != nil:
		title, body := m.del.Dialog()
		return title + "\n" + body
	case m.publish != nil:
		title, body := m.publish.Dialog()
		return title + "\n" + body
	}
	return ""
}

// assertCaptures presses keys that are hotkeys elsewhere and checks the open
// dialog kept them all as text and nothing else happened.
func assertCaptures(t *testing.T, m appModel, h opsHarness) appModel {
	t.Helper()
	screen, res, scope := m.screen, m.table.res, m.cfg.Atespace
	for _, k := range []string{"q", "a", "w", "t", "s", "o", "g", "p", "y", "e", "l", "r", "v", "n", "/", ":", "?", "0", "1", "+", "ctrl+s", "ctrl+d"} {
		m = press(t, m, k)
		if (m.form == nil && m.del == nil) || m.input != nil || m.help || m.viewer != nil || m.confirm != nil ||
			m.screen != screen || m.table.res != res || m.cfg.Atespace != scope {
			t.Fatalf("%s acted with the dialog open", k)
		}
	}
	if got := h.got(); len(got) != 0 {
		t.Errorf("calls = %v", got)
	}
	if !strings.Contains(dialogOf(m), "qawtsogpyelrvn/:?01+") {
		t.Errorf("typed text not in the dialog:\n%s", dialogOf(m))
	}
	return m
}
