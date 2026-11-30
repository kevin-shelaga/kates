package ui

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// countingForwarder is the demo forwarder, counting the tunnels it opened
// and the ones closed.
type countingForwarder struct {
	substrate.PortForwarder
	mu             sync.Mutex
	opened, closed int
}

type countedTunnel struct {
	substrate.Tunnel
	f    *countingForwarder
	once sync.Once
}

func (t *countedTunnel) Close() error {
	t.once.Do(func() {
		t.f.mu.Lock()
		t.f.closed++
		t.f.mu.Unlock()
	})
	return t.Tunnel.Close()
}

func (f *countingForwarder) Forward(ctx context.Context, a substrate.Ref, addr string, m substrate.PortMapping) (substrate.Tunnel, error) {
	t, err := f.PortForwarder.Forward(ctx, a, addr, m)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.opened++
	f.mu.Unlock()
	return &countedTunnel{Tunnel: t, f: f}, nil
}

func newForwardApp(t *testing.T, readOnly bool) (appModel, *countingForwarder) {
	t.Helper()
	cf := &countingForwarder{}
	m, _ := newActionAppConfig(t, nil, func(cfg *Config, c *demo.Cluster) {
		cf.PortForwarder = c.Forwarder()
		cfg.Forwards = cf
	}, readOnly)
	return m, cf
}

func TestPortForwardDialogAndTable(t *testing.T) {
	m, cf := newForwardApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "F")
	if m.form == nil || m.form.kind != formForward {
		t.Fatalf("shift+f opened %v", m.form)
	}
	d := dialogOf(m)
	for _, w := range []string{"<Port forward>", "Address:  127.0.0.1", "Ports:    8000:80", "to support/frontend-0 through Substrate's router, resuming the actor if it is suspended", "podcertificaterequests in ate-system", "enter start"} {
		if !strings.Contains(d, w) {
			t.Errorf("dialog lacks %q:\n%s", w, d)
		}
	}
	m = press(t, m, "enter")
	if m.form != nil || cf.opened != 1 || m.floor.noticeErr || m.floor.notice != "forwarding 127.0.0.1:8000 → support/frontend-0:80; :pf lists port forwards" {
		t.Fatalf("start: form %v opened %d notice %q", m.form, cf.opened, m.floor.notice)
	}
	out := screenText(m)
	if !strings.Contains(out, "⇄ 127.0.0.1:8000") || !strings.Contains(out, "crash · ⇄ 1") {
		t.Errorf("no forward shown on the Floor or in the header:\n%s", out)
	}

	// The same local port again: the listener's error, and nothing opened.
	m = press(t, m, "F", "enter")
	if !m.floor.noticeErr || !strings.Contains(m.floor.notice, "port forward to support/frontend-0 failed: listen tcp 127.0.0.1:8000: bind: address already in use") {
		t.Errorf("busy port: %q", m.floor.notice)
	}
	// Several mappings at once, as kubectl ate proxy actor takes them.
	m = press(t, m, "F", "ctrl+u")
	m = typeText(t, m, "8001:80 9090")
	m = press(t, m, "enter")
	if cf.opened != 3 || !strings.Contains(m.floor.notice, "127.0.0.1:8001 → support/frontend-0:80, 127.0.0.1:9090 → support/frontend-0:9090") {
		t.Fatalf("two mappings: opened %d notice %q", cf.opened, m.floor.notice)
	}

	m = press(t, m, "enter") // the actors table
	if r, ok := m.table.selectedRow(); !ok || !strings.HasSuffix(r.cells[0], "frontend-0 ⇄") {
		t.Errorf("actors row %v lacks the forward mark", r.cells)
	}
	m = press(t, m, ":")
	m = typeText(t, m, "pf")
	m = press(t, m, "enter")
	if m.screen != screenTable || m.table.res != resForwards || len(m.table.rows) != 3 {
		t.Fatalf(":pf: %v %v %d rows", m.screen, m.table.res, len(m.table.rows))
	}
	out = screenText(m)
	for _, w := range []string{"portforwards[3]", "ACTOR", "ADDRESS", "PORT", "CONNS", "STATUS", "127.0.0.1:9090", "Listening", "0/0", "<ctrl+d> Stop"} {
		if !strings.Contains(out, w) {
			t.Errorf("table lacks %q:\n%s", w, out)
		}
	}
	m = press(t, m, "ctrl+d")
	if len(m.table.rows) != 2 || cf.closed != 1 || m.floor.notice != "stopped port forward 127.0.0.1:8000 → support/frontend-0:80" {
		t.Fatalf("ctrl+d: %d rows, %d closed, notice %q", len(m.table.rows), cf.closed, m.floor.notice)
	}
	m.quit()
	if cf.closed != 3 {
		t.Errorf("quit closed %d of 3 forwards", cf.closed)
	}
}

func TestPortForwardDialogRefusesBadPorts(t *testing.T) {
	m, cf := newForwardApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "F", "ctrl+u")
	m = typeText(t, m, "8000:")
	m = press(t, m, "enter")
	if m.form == nil || !strings.Contains(dialogOf(m), `invalid remote port in "8000:": must be 1-65535`) || cf.opened != 0 {
		t.Fatalf("bad port: %v\n%s", cf.opened, dialogOf(m))
	}
	m = press(t, m, "up", "ctrl+u", "enter")
	if !strings.Contains(dialogOf(m), "address is required") {
		t.Errorf("no address:\n%s", dialogOf(m))
	}
	m = press(t, m, "esc")
	if m.form != nil || cf.opened != 0 {
		t.Error("esc did not cancel")
	}
}

func TestPortForwardRefusedReadOnlyAndWhereNoActor(t *testing.T) {
	m, cf := newForwardApp(t, true)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "F")
	if m.form != nil || m.floor.notice != "read-only mode" || hintNamed(m, "shift+f").Enabled {
		t.Errorf("read-only: form %v notice %q", m.form, m.floor.notice)
	}
	m, cf = newForwardApp(t, false)
	m = press(t, m, "w", "F")
	if m.form != nil || m.floor.notice != noticeForwardWhere {
		t.Errorf("workers: form %v notice %q", m.form, m.floor.notice)
	}
	m = press(t, m, "p", "F")
	if m.form != nil || m.floor.notice != pulsePickNotice {
		t.Errorf("pulse: form %v notice %q", m.form, m.floor.notice)
	}
	if cf.opened != 0 {
		t.Errorf("%d opened", cf.opened)
	}
	m = press(t, m, ":")
	m = typeText(t, m, "portforwards")
	m = press(t, m, "enter")
	if !strings.Contains(screenText(m), "no port forwards — shift+f on an actor starts one") {
		t.Errorf("empty table:\n%s", screenText(m))
	}
}

func TestPortForwardUnavailable(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "F")
	if m.form != nil || m.floor.notice != "port forwarding is not available" {
		t.Errorf("no forwarder: form %v notice %q", m.form, m.floor.notice)
	}
}
