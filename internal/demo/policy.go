package demo

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// policyRec is an egress or access policy: everything but its metadata, as
// the manifest gave it, and the metadata the server keeps.
type policyRec struct {
	spec    map[string]any
	uid     string
	version int64
	created time.Time
}

// seedEgress are the demo's egress policies; the other actors have none.
var seedEgress = map[substrate.Ref]map[string]any{
	{Atespace: "support", Name: "frontend-0"}: {"rules": []any{
		map[string]any{"https": map[string]any{"hostnames": []any{"api.example.com", "*.cdn.example.com"}}},
		map[string]any{"http": map[string]any{"hostnames": []any{"status.example.com"}}},
	}},
	{Atespace: "research", Name: "builder-0"}: {"rules": []any{
		map[string]any{"tls_passthrough": map[string]any{"hostnames": []any{"registry.example"}}},
	}},
}

// seedAccess are the demo's access policies, "" being the global one;
// research has none.
var seedAccess = map[string]map[string]any{
	"": {"bindings": []any{
		map[string]any{"role": "viewer", "members": []any{"user:system:serviceaccount:ate-system:viewer"}},
	}},
	"support": {"bindings": []any{
		map[string]any{"role": "editor", "members": []any{"user:system:serviceaccount:support:editor"}},
		map[string]any{"role": "viewer", "members": []any{"user:system:serviceaccount:support:viewer"}},
	}},
}

// seedPolicies builds the seed policies; called from New.
func (c *Cluster) seedPolicies(t0 time.Time) {
	c.egress, c.access = map[substrate.Ref]*policyRec{}, map[string]*policyRec{}
	for ref, spec := range seedEgress {
		c.egress[ref] = &policyRec{spec: spec, uid: fakeUID("egress/" + ref.String()), version: 1, created: t0.Add(-6 * 24 * time.Hour)}
	}
	for scope, spec := range seedAccess {
		c.access[scope] = &policyRec{spec: spec, uid: fakeUID("access/" + scope), version: 2, created: t0.Add(-20 * 24 * time.Hour)}
	}
}

// policyYAML renders p with its metadata, in the protojson form with proto
// field names Describe uses.
func policyYAML(p *policyRec, atespace string) (string, error) {
	obj := map[string]any{"metadata": metadata(atespace, "default", p.uid, p.version, p.created)}
	for k, v := range p.spec {
		obj[k] = v
	}
	y, err := yaml.Marshal(obj)
	if err != nil {
		return "", &substrate.Error{Kind: substrate.ErrOther, Msg: err.Error()}
	}
	return string(y), nil
}

// policyManifest is a parsed policy manifest: its metadata and the rest.
type policyManifest struct {
	atespace, name, uid, version string
	spec                         map[string]any
}

// parsePolicy reads a manifest whose only top-level fields may be metadata
// and the given ones, as the strict parse kubectl ate makes refuses others.
func parsePolicy(manifest, kind string, fields ...string) (policyManifest, error) {
	var obj map[string]any
	if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
		return policyManifest{}, failed("invalid YAML: %v", err)
	}
	if obj == nil {
		return policyManifest{}, failed("manifest is empty")
	}
	out := policyManifest{spec: map[string]any{}}
	for k, v := range obj {
		if k == "metadata" {
			md, _ := v.(map[string]any)
			str := func(key string) string {
				if s, ok := md[key]; ok && s != nil {
					return fmt.Sprint(s)
				}
				return ""
			}
			out.atespace, out.name, out.uid, out.version = str("atespace"), str("name"), str("uid"), str("version")
			continue
		}
		known := false
		for _, f := range fields {
			known = known || f == k
		}
		if !known {
			return policyManifest{}, failed("invalid %s: unknown field %q", kind, k)
		}
		out.spec[k] = v
	}
	if out.name != "" && out.name != "default" {
		return policyManifest{}, failed("manifest metadata.name %q must be %q", out.name, "default")
	}
	return out, nil
}

// matches reports whether a manifest's preconditions are p's.
func (m policyManifest) matches(p *policyRec) bool {
	return m.uid == p.uid && m.version == strconv.FormatInt(p.version, 10)
}

func (m policyManifest) hasPreconditions() bool {
	return m.uid != "" && m.version != "" && m.version != "0"
}

// actorPolicy finds actor and its policy; callers hold c.mu.
func (c *Cluster) actorPolicy(actor substrate.Ref) (*policyRec, error) {
	if c.find(actor) == nil {
		return nil, &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("actor %q in atespace %q not found", actor.Name, actor.Atespace)}
	}
	return c.egress[actor], nil
}

// egressManifest parses an egress policy manifest and checks its metadata
// against actor, as kubectl ate does.
func egressManifest(manifest string, actor substrate.Ref) (policyManifest, error) {
	m, err := parsePolicy(manifest, "EgressPolicy", "rules")
	if err != nil {
		return m, err
	}
	if m.atespace != "" && m.atespace != actor.Atespace {
		return m, failed("manifest metadata.atespace %q does not match the actor's atespace %q", m.atespace, actor.Atespace)
	}
	return m, nil
}

// GetEgressPolicy implements substrate.Client.
func (c *Cluster) GetEgressPolicy(ctx context.Context, actor substrate.Ref) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_get_egress_policy"); err != nil {
		return "", false, err
	}
	c.advance()
	p, err := c.actorPolicy(actor)
	if err != nil || p == nil {
		return "", false, err
	}
	y, err := policyYAML(p, actor.Atespace)
	return y, err == nil, err
}

// CreateEgressPolicy implements substrate.Client.
func (c *Cluster) CreateEgressPolicy(ctx context.Context, actor substrate.Ref, manifest string) error {
	m, err := egressManifest(manifest, actor)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_create_egress_policy"); err != nil {
		return err
	}
	c.advance()
	p, err := c.actorPolicy(actor)
	switch {
	case err != nil:
		return err
	case p != nil:
		return failed("EgressPolicy already exists")
	}
	c.egress[actor] = &policyRec{spec: m.spec, uid: fakeUID("egress/" + actor.String() + "/" + c.now().String()), version: 1, created: c.now()}
	return nil
}

// UpdateEgressPolicy implements substrate.Client.
func (c *Cluster) UpdateEgressPolicy(ctx context.Context, actor substrate.Ref, manifest string) error {
	m, err := egressManifest(manifest, actor)
	if err != nil {
		return err
	}
	if !m.hasPreconditions() {
		return failed("manifest for actor %q in atespace %q lacks the metadata.uid and metadata.version preconditions its YAML shows", actor.Name, actor.Atespace)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_update_egress_policy"); err != nil {
		return err
	}
	c.advance()
	p, err := c.actorPolicy(actor)
	switch {
	case err != nil:
		return err
	case p == nil:
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("actor %q in atespace %q has no egress policy to update", actor.Name, actor.Atespace)}
	case !m.matches(p):
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: "EgressPolicy version conflict"}
	}
	p.spec, p.version = m.spec, p.version+1
	return nil
}

// DeleteEgressPolicy implements substrate.Client.
func (c *Cluster) DeleteEgressPolicy(ctx context.Context, actor substrate.Ref) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_delete_egress_policy"); err != nil {
		return err
	}
	c.advance()
	p, err := c.actorPolicy(actor)
	switch {
	case err != nil:
		return err
	case p == nil:
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("actor %q in atespace %q has no egress policy", actor.Name, actor.Atespace)}
	}
	delete(c.egress, actor)
	return nil
}

// scopeName is an access policy's scope in kubectl ate's words.
func scopeName(atespace string) string {
	if atespace == "" {
		return "global"
	}
	return fmt.Sprintf("atespace %q", atespace)
}

// scopePolicy finds the scope and its policy; callers hold c.mu.
func (c *Cluster) scopePolicy(atespace string) (*policyRec, error) {
	if atespace != "" && !c.hasAtespace(atespace) {
		return nil, &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("atespace %q not found", atespace)}
	}
	return c.access[atespace], nil
}

// accessManifest parses an access policy manifest: its atespace is always
// empty, as kubectl ate requires.
func accessManifest(manifest string) (policyManifest, error) {
	m, err := parsePolicy(manifest, "AccessPolicy", "bindings")
	if err != nil {
		return m, err
	}
	if m.atespace != "" {
		return m, failed("manifest metadata.atespace must be empty, got %q; the policy's scope is the one it was opened for", m.atespace)
	}
	return m, nil
}

// GetAccessPolicy implements substrate.Client.
func (c *Cluster) GetAccessPolicy(ctx context.Context, atespace string) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_get_access_policy"); err != nil {
		return "", false, err
	}
	p, err := c.scopePolicy(atespace)
	if err != nil || p == nil {
		return "", false, err
	}
	y, err := policyYAML(p, "")
	return y, err == nil, err
}

// CreateAccessPolicy implements substrate.Client.
func (c *Cluster) CreateAccessPolicy(ctx context.Context, atespace, manifest string) error {
	m, err := accessManifest(manifest)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_create_access_policy"); err != nil {
		return err
	}
	p, err := c.scopePolicy(atespace)
	switch {
	case err != nil:
		return err
	case p != nil:
		return failed("%s already has an access policy", scopeName(atespace))
	}
	c.access[atespace] = &policyRec{spec: m.spec, uid: fakeUID("access/" + atespace + "/" + c.now().String()), version: 1, created: c.now()}
	return nil
}

// UpdateAccessPolicy implements substrate.Client.
func (c *Cluster) UpdateAccessPolicy(ctx context.Context, atespace, manifest string) error {
	m, err := accessManifest(manifest)
	if err != nil {
		return err
	}
	if !m.hasPreconditions() {
		return failed("manifest for the %s access policy lacks the metadata.uid and metadata.version preconditions its YAML shows", scopeName(atespace))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_update_access_policy"); err != nil {
		return err
	}
	p, err := c.scopePolicy(atespace)
	switch {
	case err != nil:
		return err
	case p == nil:
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("%s has no access policy to update", scopeName(atespace))}
	case !m.matches(p):
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: "AccessPolicy version conflict"}
	}
	p.spec, p.version = m.spec, p.version+1
	return nil
}

// DeleteAccessPolicy implements substrate.Client.
func (c *Cluster) DeleteAccessPolicy(ctx context.Context, atespace string) error {
	if atespace == "" {
		return substrate.ErrGlobalAccessPolicy
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.denied("can_delete_access_policy"); err != nil {
		return err
	}
	p, err := c.scopePolicy(atespace)
	switch {
	case err != nil:
		return err
	case p == nil:
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("%s has no access policy", scopeName(atespace))}
	}
	delete(c.access, atespace)
	return nil
}
