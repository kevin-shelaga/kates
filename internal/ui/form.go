package ui

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// formKind is what a form creates.
type formKind int

const (
	formActor formKind = iota
	formAtespace
	formTag
	formForward // <Port forward>: not a create, a local listener
)

// Field indexes of each form.
const (
	fieldName = 0

	actorAtespace = 1
	actorTemplate = 2
	actorTag      = 3

	tagAtespace = 1
	tagActor    = 2
	tagScope    = 3

	forwardAddress = 0
	forwardPorts   = 1
)

// formLabelWidth is the width labels are padded to.
const formLabelWidth = 10

// formField is one labelled text field.
type formField struct {
	label    string
	value    string
	optional bool
}

// formModel is an open "new" form: a few text fields, completion from the
// objects the view showed when it opened, and the problem that keeps it
// from being sent. It captures every key but ctrl+c.
type formModel struct {
	kind   formKind
	fields []formField
	focus  int
	tried  bool // enter was pressed: say what is missing

	target substrate.Ref // a port forward's actor
	ns     string        // Substrate's system namespace, where a port forward's certificate is requested

	templates []substrate.Ref // completion for an actor's template
	tags      []substrate.Tag // completion for an actor's tag
	suspended []substrate.Ref // completion for the actor a tag is taken from
}

// newActorForm is the <New actor> form: name, atespace (the scope), the
// template and the optional tag, as kubectl ate create actor takes them.
func newActorForm(v substrate.View, scope string) formModel {
	f := formModel{kind: formActor, fields: []formField{
		{label: "Name"}, {label: "Atespace", value: scope}, {label: "Template"}, {label: "Tag", optional: true},
	}}
	for _, t := range v.Templates.Items {
		f.templates = append(f.templates, t.Ref)
	}
	f.tags = append(f.tags, v.Tags.Items...)
	return f
}

// newForwardForm is the <Port forward> dialog for actor: the local address
// and the [local-port:]remote-port mappings, with kubectl ate proxy actor's
// defaults (--address 127.0.0.1; 8000:80 when no port is given).
func newForwardForm(actor substrate.Ref, systemNamespace string) formModel {
	return formModel{kind: formForward, target: actor, ns: systemNamespace, focus: forwardPorts, fields: []formField{
		{label: "Address", value: substrate.DefaultProxyAddress},
		{label: "Ports", value: substrate.PortMapping{Local: substrate.DefaultProxyLocalPort, Remote: substrate.DefaultActorPort}.String()},
	}}
}

// mappings are the <Port forward> dialog's ports, parsed as kubectl ate
// proxy actor parses its arguments.
func (f formModel) mappings() ([]substrate.PortMapping, error) {
	return substrate.ParsePortMappings(strings.Fields(f.value(forwardPorts)))
}

// newAtespaceForm is the <New atespace> form: its name.
func newAtespaceForm() formModel {
	return formModel{kind: formAtespace, fields: []formField{{label: "Name"}}}
}

// newTagForm is the <New tag> form: the tag's name, its atespace (the
// scope), the suspended actor whose snapshot it copies and its scope, as
// kubectl ate create tag takes them.
func newTagForm(v substrate.View, scope string) formModel {
	f := formModel{kind: formTag, fields: []formField{
		{label: "Name"}, {label: "Atespace", value: scope}, {label: "Actor"}, {label: "Scope", value: "atespace"},
	}}
	for _, a := range v.Actors.Items {
		if a.State == substrate.StateSuspended {
			f.suspended = append(f.suspended, a.Ref)
		}
	}
	return f
}

func (f formModel) value(i int) string { return strings.TrimSpace(f.fields[i].value) }

// title is the dialog's title.
func (f formModel) title() string {
	switch f.kind {
	case formAtespace:
		return "<New atespace>"
	case formTag:
		return "<New tag>"
	case formForward:
		return "<Port forward>"
	}
	return "<New actor>"
}

// problem is why the form cannot be sent, or "". Missing values are named
// only once enter was pressed; a malformed one at once.
func (f formModel) problem() string {
	missing := func(p string) string {
		if strings.HasSuffix(p, " is required") && !f.tried {
			return ""
		}
		return p
	}
	if f.kind == formForward {
		if f.value(forwardAddress) == "" {
			return missing("address is required")
		}
		if _, err := f.mappings(); err != nil {
			return err.Error()
		}
		return ""
	}
	if p := substrate.NameProblem(f.nameWord(), f.value(fieldName)); p != "" {
		return missing(p)
	}
	switch f.kind {
	case formActor:
		as := f.value(actorAtespace)
		if p := substrate.NameProblem("atespace", as); p != "" {
			return missing(p)
		}
		if f.value(actorTemplate) == "" {
			return missing("template is required")
		}
		if _, err := substrate.ParseRef(f.value(actorTemplate), as); err != nil {
			return err.Error()
		}
		if t := f.value(actorTag); t != "" {
			if _, err := substrate.ParseRef(t, as); err != nil {
				return err.Error()
			}
		}
	case formTag:
		if p := substrate.NameProblem("atespace", f.value(tagAtespace)); p != "" {
			return missing(p)
		}
		if p := substrate.NameProblem("actor", f.value(tagActor)); p != "" {
			return missing(p)
		}
		if _, err := parseTagScope(f.value(tagScope)); err != nil {
			return err.Error()
		}
	}
	return ""
}

// nameWord names the form's name field in a problem.
func (f formModel) nameWord() string {
	switch f.kind {
	case formAtespace:
		return "atespace name"
	case formTag:
		return "tag name"
	}
	return "actor name"
}

// parseTagScope reads a tag scope as kubectl ate's --scope flag does, with
// its wording: true for published.
func parseTagScope(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "atespace":
		return false, nil
	case "published":
		return true, nil
	}
	return false, fmt.Errorf("invalid scope %q; must be atespace or published", v)
}

// candidates are the completions of the focused field.
func (f formModel) candidates() []string {
	// rel names r relative to the atespace field: a bare name when it is
	// in that atespace.
	rel := func(r substrate.Ref, as string) string {
		if r.Atespace == as {
			return r.Name
		}
		return r.String()
	}
	var out []string
	switch {
	case f.kind == formActor && f.focus == actorTemplate:
		as := f.value(actorAtespace)
		for _, r := range f.templates {
			out = append(out, rel(r, as))
		}
	case f.kind == formActor && f.focus == actorTag:
		as := f.value(actorAtespace)
		for _, t := range f.tags {
			if t.Atespace == as || t.Published {
				out = append(out, rel(t.Ref, as))
			}
		}
	case f.kind == formTag && f.focus == tagActor:
		for _, r := range f.suspended {
			if r.Atespace == f.value(tagAtespace) {
				out = append(out, r.Name)
			}
		}
	case f.kind == formTag && f.focus == tagScope:
		out = []string{"atespace", "published"}
	}
	// Names in the field's own atespace first, then the others.
	sort.SliceStable(out, func(i, j int) bool {
		return !strings.Contains(out[i], "/") && strings.Contains(out[j], "/")
	})
	return out
}

// suggestion is the completion of the focused field's text, or "".
func (f formModel) suggestion() string {
	v := f.fields[f.focus].value
	if v == "" {
		return ""
	}
	for _, c := range f.candidates() {
		if strings.HasPrefix(c, v) && c != v {
			return c
		}
	}
	return ""
}

// Update consumes a key press: tab, shift+tab, ↑ and ↓ move between the
// fields; → accepts the completion; backspace and ctrl+u edit; enter sends
// the form when nothing is wrong with it, from any field; esc cancels. Every
// other key is text in the focused field.
func (f formModel) Update(msg tea.KeyPressMsg) (formModel, confirmResult) {
	fl := &f.fields[f.focus]
	switch msg.String() {
	case "esc":
		return f, resultCancelled
	case "enter":
		f.tried = true
		if f.problem() == "" {
			return f, resultConfirmed
		}
	case "tab", "down":
		f.focus = (f.focus + 1) % len(f.fields)
	case "shift+tab", "up":
		f.focus = (f.focus + len(f.fields) - 1) % len(f.fields)
	case "right":
		if s := f.suggestion(); s != "" {
			fl.value = s
		}
	case "backspace":
		if r := []rune(fl.value); len(r) > 0 {
			fl.value = string(r[:len(r)-1])
		}
	case "ctrl+u":
		fl.value = ""
	case "space":
		// Names have no spaces; a port forward takes several mappings.
		if f.kind == formForward && f.focus == forwardPorts {
			fl.value += " "
		}
	default:
		fl.value += msg.Text
	}
	return f, resultPending
}

// Dialog returns the form's title and text.
func (f formModel) Dialog() (title, body string) {
	var lines []string
	for i, fl := range f.fields {
		v := Clean(fl.value)
		if i == f.focus {
			v += "▏"
		} else if v == "" && fl.optional {
			v = "(optional)"
		}
		label := fl.label + ":"
		lines = append(lines, label+strings.Repeat(" ", max(formLabelWidth-lipgloss.Width(label), 1))+v)
	}
	lines = append(lines, "")
	if s := f.suggestion(); s != "" {
		lines = append(lines, "→ "+Clean(s))
	}
	if p := f.problem(); p != "" {
		lines = append(lines, Clean(p))
	}
	lines = append(lines, f.help()...)
	return f.title(), strings.Join(lines, "\n")
}

// help is what the form does, and its keys.
func (f formModel) help() []string {
	var what string
	switch f.kind {
	case formActor:
		what = "The actor is created SUSPENDED; r resumes it. Template and tag are <name> in the actor's atespace or <atespace>/<name>; without a tag it starts from the template's golden snapshot."
	case formTag:
		what = "The tag copies the external snapshot the suspended actor holds; deleting or suspending the actor later does not touch it. Scope: atespace, or published for every atespace."
	case formAtespace:
		what = "An atespace holds actors, templates and tags."
	case formForward:
		// cmd/kubectl-ate/internal/cmd/proxy.go: its help and defaults.
		return []string{
			"Forwards local TCP ports to " + Clean(f.target.String()) + " through Substrate's router, resuming the actor if it is suspended. Ports: [local-port:]remote-port …, local 0 or none for a free port.",
			"It runs until stopped on :portforwards or kates quits, and needs permission to create, get and delete podcertificaterequests in " + Clean(f.ns) + ".",
			"",
			"tab/↑↓ move · ctrl+u clear · enter start · esc cancel",
		}
	}
	return []string{what, "", "tab/↑↓ move · → complete · ctrl+u clear · enter create · esc cancel"}
}
