package ui

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// Notices for the policy key where it does nothing.
const noticePolicyWhere = "press x on an actor (its egress policy) or an atespace (its access policy); :access for the global one"

// isPolicy reports whether kind is an egress or an access policy.
func isPolicy(kind substrate.Kind) bool {
	return kind == substrate.KindEgressPolicy || kind == substrate.KindAccessPolicy
}

// objectName names an object in a notice: its ref, cleaned, or for a
// policy what it belongs to: "egress policy of support/frontend-0",
// "access policy of support", "global access policy".
func objectName(kind substrate.Kind, ref substrate.Ref) string {
	switch kind {
	case substrate.KindEgressPolicy:
		return "egress policy of " + Clean(ref.String())
	case substrate.KindAccessPolicy:
		if ref.Name == "" {
			return "global access policy"
		}
		return "access policy of " + Clean(ref.Name)
	}
	return Clean(ref.String())
}

// objectErrorNotice is errorNotice for any object, a policy named as
// objectName names it.
func objectErrorNotice(kind substrate.Kind, ref substrate.Ref, err error) string {
	if !isPolicy(kind) {
		return errorNotice(ref, err)
	}
	if substrate.KindOf(err) == substrate.ErrAborted {
		// The uid and version preconditions no longer match the stored policy.
		return objectName(kind, ref) + " changed since it was read; e edits the current one"
	}
	return objectName(kind, ref) + ": " + failureReason(err)
}

// policyKey handles x: the selected actor's egress policy on the Floor and
// the actors table, the highlighted atespace's access policy on the
// atespaces table, full screen.
func (m *appModel) policyKey() tea.Cmd {
	switch {
	case m.screen == screenFloor || m.onActorsTable():
		a, ok := m.selectedActor()
		if !ok {
			return nil
		}
		m.openView(viewYAML, substrate.KindEgressPolicy, a.Ref)
	case m.screen == screenTable && m.table.res == resAtespaces:
		r, ok := m.table.selectedRow()
		if !ok {
			return nil
		}
		m.openView(viewYAML, substrate.KindAccessPolicy, substrate.Ref{Name: r.key})
	default:
		return m.setNotice(noticePolicyWhere, false)
	}
	return nil
}

// policyMissingLines is what a policy view says when there is none: what
// that means, from the plugin's get commands and the Substrate guides, and
// the key that creates one.
func policyMissingLines(kind substrate.Kind, ref substrate.Ref) []string {
	if kind == substrate.KindEgressPolicy {
		// kubectl-ate egress_policy.go: "No policy is a valid state, not a
		// failure: the gateway denies all egress"; docs/guides/egress-traffic.md:
		// DNS queries from an actor without a policy are answered NXDOMAIN.
		return []string{
			"Actor " + Clean(ref.String()) + " has no egress policy.",
			"The egress gateway denies all of its outbound traffic, DNS lookups included.",
			"",
			"n creates one in the editor.",
		}
	}
	// kubectl-ate access_policy.go: "No policy is a valid state, not a
	// failure: it grants nothing."
	scope := "Atespace " + Clean(ref.Name) + " has no access policy: it grants no roles there; roles granted globally still apply."
	if ref.Name == "" {
		scope = "There is no global access policy: it grants no global roles; the server's bootstrap owners keep owner."
	}
	return []string{scope, "", "n creates one in the editor."}
}

// policyEditable reports whether the open policy view can act: it shows a
// result, and m is not read-only. It returns the notice to show when not.
func (m *appModel) policyEditable() (string, bool) {
	v := m.viewer
	switch {
	case m.cfg.ReadOnly:
		return "read-only mode", false
	case v == nil || !v.policy():
		return "", false
	case !v.loaded:
		return "the policy is still loading", false
	case v.err != nil:
		return "the policy could not be read", false
	}
	return "", true
}

// editPolicy begins editing the policy the view shows, as startEdit does
// for an actor: its YAML, metadata.uid and metadata.version included, is
// fetched again and written to a private temp file for the editor.
func (m *appModel) editPolicy(kind substrate.Kind, ref substrate.Ref) tea.Cmd {
	if why, ok := m.policyEditable(); !ok {
		return m.setNoticeIf(why)
	}
	if m.viewer.missing {
		return m.setNotice(objectName(kind, ref)+" does not exist; n creates it", false)
	}
	m.noticeSeq++
	m.floor.SetNotice("opening the "+objectName(kind, ref)+" in the editor…", false)
	c, ctx, dir := m.cfg.Client, m.ctx, m.tempDir
	return func() tea.Msg {
		text, ok, err := getPolicy(ctx, c, kind, ref)
		if err == nil && !ok {
			err = &substrate.Error{Kind: substrate.ErrNotFound, Msg: "it was deleted; n creates it"}
		}
		if err != nil {
			return editReadyMsg{kind: kind, ref: ref, err: err}
		}
		path, err := writeTemp(dir, text)
		return editReadyMsg{kind: kind, ref: ref, path: path, orig: text, err: err}
	}
}

// setNoticeIf shows text, unless it is "".
func (m *appModel) setNoticeIf(text string) tea.Cmd {
	if text == "" {
		return nil
	}
	return m.setNotice(text, false)
}

// getPolicy reads the policy of kind for ref.
func getPolicy(ctx context.Context, c substrate.Client, kind substrate.Kind, ref substrate.Ref) (string, bool, error) {
	if kind == substrate.KindEgressPolicy {
		return c.GetEgressPolicy(ctx, ref)
	}
	return c.GetAccessPolicy(ctx, ref.Name)
}

// egressStarter is the manifest n opens for a new egress policy: one rule,
// shaped as the plugin's example manifests, for the operator to replace.
func egressStarter(actor substrate.Ref) string {
	return `# New egress policy for actor ` + Clean(actor.String()) + `: one ateapi.EgressPolicy in its
# protojson form, as kubectl ate create egress-policy -f reads it. Its
# metadata may be left out. Traffic that no rule allows is denied. Rules are
# http, https (intercepted by the gateway) or tls_passthrough, each with
# hostnames and optional ports, e.g.
#   - http: {hostnames: ["*"], ports: {all: {}}}
# Save to create it; leave it unchanged or empty to cancel.
rules:
- https:
    hostnames:
    - api.example.com
`
}

// accessStarter is the manifest n opens for a new access policy, with the
// plugin's manifest help (cmd/kubectl-ate/internal/cmd/access_policy.go).
func accessStarter(atespace string) string {
	scope, roles := "atespace "+Clean(atespace), "owner, editor or viewer"
	if atespace == "" {
		scope, roles = "the global scope", "owner or viewer"
	}
	return `# New access policy for ` + scope + `: one ateapi.AccessPolicy in its
# protojson form, as kubectl ate create access-policy -f reads it. Its
# metadata may be left out. Members are principals with a "user:" prefix,
# e.g. "user:system:serviceaccount:team-a:alice"; roles are ` + roles + `.
# Save to create it; leave it unchanged or empty to cancel.
bindings:
- role: viewer
  members:
  - user:system:serviceaccount:<namespace>:<name>
`
}

// newPolicyReadyMsg reports that a starter policy manifest was written to
// path.
type newPolicyReadyMsg struct {
	kind       substrate.Kind
	ref        substrate.Ref
	path, orig string
	err        error
}

// newPolicyEditedMsg reports that the editor on a starter policy exited.
type newPolicyEditedMsg struct {
	kind       substrate.Kind
	ref        substrate.Ref
	path, orig string
	err        error
}

// newPolicy handles n in a policy view that shows there is none: the
// editor on a starter manifest, then the create call once.
func (m *appModel) newPolicy() tea.Cmd {
	if why, ok := m.policyEditable(); !ok {
		return m.setNoticeIf(why)
	}
	v := m.viewer
	if !v.missing {
		return m.setNotice(objectName(v.kind, v.ref)+" exists; e edits it", false)
	}
	kind, ref := v.kind, v.ref
	text := accessStarter(ref.Name)
	if kind == substrate.KindEgressPolicy {
		text = egressStarter(ref)
	}
	m.noticeSeq++
	m.floor.SetNotice("opening a new "+kind.String()+" in the editor…", false)
	dir := m.tempDir
	return func() tea.Msg {
		path, err := writeTemp(dir, text)
		return newPolicyReadyMsg{kind: kind, ref: ref, path: path, orig: text, err: err}
	}
}

func (m appModel) handleNewPolicyReady(msg newPolicyReadyMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		cmd := m.setNotice(strings.TrimSpace(Clean(msg.err.Error())), true)
		return m, cmd
	}
	done := func(err error) tea.Msg {
		return newPolicyEditedMsg{kind: msg.kind, ref: msg.ref, path: msg.path, orig: msg.orig, err: err}
	}
	return m, m.edit(msg.path, done)
}

// handleNewPolicyEdited reads the manifest, removes the file, and creates
// the policy once when the editor succeeded and left something new in it.
func (m appModel) handleNewPolicyEdited(msg newPolicyEditedMsg) (tea.Model, tea.Cmd) {
	b, err := os.ReadFile(msg.path)
	_ = os.Remove(msg.path)
	if msg.err != nil || err != nil || string(b) == msg.orig || blankManifest(string(b)) {
		cmd := m.setNotice(noticeCreateCancelled, false)
		return m, cmd
	}
	c, kind, ref, text := m.cfg.Client, msg.kind, msg.ref, string(b)
	call := func(ctx context.Context) error { return c.CreateAccessPolicy(ctx, ref.Name, text) }
	if kind == substrate.KindEgressPolicy {
		call = func(ctx context.Context) error { return c.CreateEgressPolicy(ctx, ref, text) }
	}
	cmd := m.startOp(opCreate, kind, ref, call)
	return m, cmd
}

// deletePolicy handles ctrl+d in a policy view: <Delete egress policy> or
// <Delete access policy>, confirmed by typing the actor's or atespace's
// name. The global access policy is never offered: kubectl ate delete
// access-policy takes only an atespace.
func (m *appModel) deletePolicy() tea.Cmd {
	v := m.viewer
	if v != nil && v.kind == substrate.KindAccessPolicy && v.ref.Name == "" {
		return m.setNotice(substrate.ErrGlobalAccessPolicy.Error(), false)
	}
	if why, ok := m.policyEditable(); !ok {
		return m.setNoticeIf(why)
	}
	if v.missing {
		return m.setNotice(objectName(v.kind, v.ref)+" does not exist", false)
	}
	d := &deleteModel{kind: v.kind, ref: v.ref}
	if v.kind == substrate.KindEgressPolicy {
		d.question, d.typed = fmt.Sprintf("Delete the egress policy of actor %s?", Clean(v.ref.String())), "actor"
		// kubectl-ate egress_policy.go: without a policy "the gateway denies
		// all egress"; docs/guides/egress-traffic.md: a policy deleted while
		// the actor runs applies to its DNS within about 5 seconds.
		d.lines = []string{
			"Without a policy the egress gateway denies all of the actor's outbound traffic, DNS lookups included.",
			"A running actor loses its access within about 5 seconds. Its rules are not kept anywhere.",
		}
	} else {
		d.question, d.typed = fmt.Sprintf("Delete the access policy of atespace %s?", Clean(v.ref.Name)), "atespace"
		// docs/guides/authorization.md: roles inherit from the global scope,
		// bootstrap owners always hold owner, and changes take effect on the
		// next call.
		d.lines = []string{
			"Every role it grants in the atespace is removed: its members lose them from their next call.",
			"Roles granted by the global access policy, and the server's bootstrap owners, are not affected. Its bindings are not kept anywhere.",
		}
	}
	m.del = d
	return nil
}
