package ui

import (
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// TestLogsSourceAndContainer checks shift+s and shift+n in the logs view: each change
// restarts the stream with kubectl ate's --source and -c, shown in the title.
func TestLogsSourceAndContainer(t *testing.T) {
	src := &fakeLogs{}
	m := newLogsApp(t, src)
	m, _ = openLogs(t, m, "frontend-0")
	if f := src.last(t).filter; f != (substrate.LogFilter{}) {
		t.Fatalf("first stream filter %+v, want kubectl ate's default", f)
	}
	if title := m.panelTitle(); !strings.Contains(title, "· source all") || strings.Contains(title, "-c ") {
		t.Errorf("title %q", title)
	}
	steps := []struct {
		key   string
		want  substrate.LogFilter
		title string
	}{
		{"S", substrate.LogFilter{Source: substrate.LogContainers}, "source containers"},
		{"N", substrate.LogFilter{Source: substrate.LogContainers, Container: "main"}, "source containers · -c main"},
		{"N", substrate.LogFilter{Source: substrate.LogContainers, Container: "sidecar-1"}, "-c sidecar-1"},
		{"N", substrate.LogFilter{Source: substrate.LogContainers, Container: "_sandbox"}, "-c _sandbox"},
		{"N", substrate.LogFilter{Source: substrate.LogContainers}, "source containers"},
		{"N", substrate.LogFilter{Source: substrate.LogContainers, Container: "main"}, "-c main"},
		// Lifecycle events come from no container: the container goes.
		{"S", substrate.LogFilter{Source: substrate.LogLifecycle}, "source lifecycle"},
		{"S", substrate.LogFilter{}, "source all"},
	}
	for _, st := range steps {
		before := src.last(t)
		m, _ = pressLogs(t, m, st.key)
		s := src.last(t)
		if s == before || !cancelled(before) {
			t.Fatalf("%s: stream not restarted", st.key)
		}
		if s.filter != st.want {
			t.Errorf("%s: filter %+v, want %+v", st.key, s.filter, st.want)
		}
		if title := m.panelTitle(); !strings.Contains(title, st.title) {
			t.Errorf("%s: title %q lacks %q", st.key, title, st.title)
		}
	}
	m, _ = pressLogs(t, m, "S")
	m, _ = pressLogs(t, m, "S") // lifecycle
	n := src.count()
	m, _ = pressLogs(t, m, "N")
	if src.count() != n || !strings.Contains(m.floor.notice, "lifecycle events are not emitted by a container") {
		t.Errorf("c under lifecycle: %d streams, notice %q", src.count()-n, m.floor.notice)
	}
	if h := hintNamed(m, "shift+n"); h.Enabled {
		t.Error("<shift+n> Container enabled under lifecycle")
	}
}

func hintNamed(m appModel, k string) hint {
	for _, h := range m.hints() {
		if h.Key == k {
			return h
		}
	}
	return hint{}
}
