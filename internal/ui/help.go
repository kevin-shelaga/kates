package ui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/kevin-shelaga/kates/internal/version"
)

// helpSection is a titled group of keys in the help.
type helpSection struct {
	title string
	keys  [][2]string
}

var helpSections = []helpSection{
	{"move", [][2]string{
		{"←↓↑→ / h j k", "move the selection; on the Pulse, between panels and rows"},
		{"tab / shift+tab", "Pulse: the next or previous panel"},
		{"enter", "drill into a Pulse panel or row; open the selected row"},
		{"esc", "close a view, clear marks or the filter, or go back"},
	}},
	{"actors", [][2]string{
		{"ctrl+s", "suspend actor or the marked ones (y/n; m: async or sync)"},
		{"r / v", "resume; revert to latest snapshot (type the name)"},
		{"l", "stream a running actor's logs, full screen"},
		{"e", "edit actor ($VISUAL, $EDITOR, vi); pool: CPU and memory"},
		{"x / shift+f", "the actor's egress policy; port-forward to the actor"},
		{"space", "mark actor for a bulk action"},
	}},
	{"tables", [][2]string{
		{"y", "YAML of the selected actor, or of the selected row"},
		{"n", "new actor, atespace or tag (form), template (editor)"},
		{"ctrl+d", "actor, template, atespace, tag: delete (type the name)"},
		{"ctrl+d", "workers table: delete an empty worker (type the name)"},
		{"x", "atespaces table: the atespace's access policy"},
		{"e", "tags table: publish or unpublish the tag (y/n)"},
		{"+ / - / =", "pools table: set the pool's replicas (scale up or down)"},
	}},
	{"views", [][2]string{
		{"↑↓ pgup/pgdn", "YAML or logs: scroll; logs: g G top, end; ←→ sideways"},
		{"s w t f", "logs: autoscroll; wrap; timestamps; full screen"},
		{"0 1 2-6 m c", "logs: tail; head; since 1m-1h; mark; copy (OSC 52)"},
		{"shift+c ctrl+s", "logs: clear; save to a file; shift+s/n: source, -c"},
		{"e / n / ctrl+d", "policy view: edit; create (editor); delete (type name)"},
	}},
	{"screens", [][2]string{
		{"p", "the Pulse, the home screen"},
		{"a w t s o g", "actors, workers, templates, atespaces, pools or tags"},
		{"/", "filter the current screen (esc in the input clears it)"},
		{":", "pulse floor actors workers pools templates tags atespaces"},
		{":access / :pf", "global access policy; port forwards (ctrl+d stops one)"},
		{"  tab / →", "accept the dimmed suggestion; ↑↓ earlier commands"},
		{":actors <n>", "actors, templates or tags of atespace n; all or - for all"},
		{":atespace <n>", "show the atespace named n"},
		{"0 / 1-9 / ? / q", "all atespaces; atespace n; toggle this help; quit, ctrl+c"},
	}},
}

const helpKeyColumn = 17

// helpTitle is the help dialog's title.
const helpTitle = "<Help>"

// helpBody is the help dialog's text: the version line, then the keys by
// section, each line short enough not to wrap in an 80-column dialog, and
// few enough to fit a 40-row terminal.
func helpBody() string {
	lines := []string{version.String(), ""}
	for _, sec := range helpSections {
		lines = append(lines, sec.title)
		for _, k := range sec.keys {
			pad := strings.Repeat(" ", max(helpKeyColumn-lipgloss.Width(k[0]), 1))
			lines = append(lines, "  "+k[0]+pad+k[1])
		}
	}
	return strings.Join(lines, "\n")
}
