package ui

import (
	"github.com/kevin-shelaga/kates/internal/substrate"

	tea "charm.land/bubbletea/v2"
)

// logContainers are the containers shift+n steps through in the logs view: every
// container (""), then each container of the actor's template as the latest
// view lists it, then the runsc diagnostics, which kubectl ate logs actor
// shows only when -c names them.
func (m appModel) logContainers() []string {
	out := []string{""}
	if v := m.viewer; v != nil && v.hasActor {
		for _, t := range m.view.Templates.Items {
			if t.Ref != templateOf(v.actor) {
				continue
			}
			for _, c := range t.Containers {
				if c != "" && c != substrate.SandboxContainer {
					out = append(out, c)
				}
			}
		}
	}
	return append(out, substrate.SandboxContainer)
}

// cycleLogFilter handles shift+s (the next --source: all, containers,
// lifecycle) and shift+n (the next container) in the logs view, and restarts
// the stream with the new filter. Lifecycle events come from no container,
// so choosing lifecycle drops the container, and shift+n is refused under
// it, as kubectl ate refuses --source=lifecycle with --container.
func (m *appModel) cycleLogFilter(k string) tea.Cmd {
	v := m.viewer
	f := v.logFilter
	switch k {
	case "shift+s":
		f.Source = (f.Source + 1) % 3
		if f.Source == substrate.LogLifecycle {
			f.Container = ""
		}
	case "shift+n":
		if f.Source == substrate.LogLifecycle {
			return m.setNotice(substrate.ErrLifecycleContainer.Error(), false)
		}
		cs := m.logContainers()
		next := 0
		for i, c := range cs {
			if c == f.Container {
				next = (i + 1) % len(cs)
			}
		}
		f.Container = cs[next]
	}
	m.setLogFilter(f)
	return nil
}

// setLogFilter restarts the logs view's stream with f, when it changes.
func (m *appModel) setLogFilter(f substrate.LogFilter) {
	if v := m.viewer; f != v.logFilter {
		v.logFilter = f
		m.stopLogs() // syncLogs starts a stream with the new filter
	}
}
