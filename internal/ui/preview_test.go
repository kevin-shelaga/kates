package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/demo"
)

func TestHeaderShowsPreview(t *testing.T) {
	for _, on := range []bool{false, true} {
		m, _ := newActionAppConfig(t, nil, func(c *Config, _ *demo.Cluster) { c.Preview = on }, false)
		full := ansi.Strip(m.render())
		if got := strings.Contains(full, "demo [RW] [preview]"); got != on {
			t.Errorf("preview %v: full header shows it %v:\n%s", on, got, full)
		}
		m, _ = update(t, m, size(79, 23))
		if got := strings.Contains(ansi.Strip(m.header(79)), "preview"); got != on {
			t.Errorf("preview %v: one-line header shows it %v: %q", on, got, m.header(79))
		}
	}
}
