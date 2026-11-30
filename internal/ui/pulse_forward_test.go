package ui

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// TestPulseShowsForwardsAndPreview checks the Pulse names kates's port
// forwards and --preview in the changes feed's title, at 80×24, without
// changing its layout.
func TestPulseShowsForwardsAndPreview(t *testing.T) {
	m, h := newPulseApp(t, pulseOpts{w: 80, h: 24})
	for range 40 {
		m = pollAfter(t, m, h, 2*time.Second)
	}
	before := m.pulse.layout(m.width-2, m.layout().inner())

	m.cfg.Preview, m.pulse.preview = true, true
	m.fwds = substrate.NewForwards(demo.New(demo.Options{Seed: 1}).Forwarder(), nil)
	if _, err := m.fwds.Start(context.Background(), substrate.Ref{Atespace: "support", Name: "frontend-0"}, "127.0.0.1", []substrate.PortMapping{{Local: 8000, Remote: 80}}); err != nil {
		t.Fatal(err)
	}
	m = pollAfter(t, m, h, 2*time.Second)
	out := ansi.Strip(m.render())
	checkFits(t, "pulse", m.render(), 80, 24)
	if !strings.Contains(out, "recent changes · ⇄ 1 port forward · preview on") {
		t.Errorf("feed title lacks the forward and preview:\n%s", out)
	}
	if after := m.pulse.layout(m.width-2, m.layout().inner()); !reflect.DeepEqual(before, after) {
		t.Errorf("layout changed:\n%v\n%v", before, after)
	}
	if len(*h.calls) != 0 {
		t.Errorf("the Pulse made calls: %v", *h.calls)
	}
}
