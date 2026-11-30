package ui

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// modeClient records the mode of every suspend.
type modeClient struct {
	*demo.Cluster
	mu    *sync.Mutex
	modes *[]substrate.SuspendMode
}

func (c modeClient) SuspendActor(ctx context.Context, r substrate.Ref, mode substrate.SuspendMode) error {
	c.mu.Lock()
	*c.modes = append(*c.modes, mode)
	c.mu.Unlock()
	return c.Cluster.SuspendActor(ctx, r, mode)
}

func TestSuspendDialogMode(t *testing.T) {
	for _, tc := range []struct {
		keys []string
		want substrate.SuspendMode
		mark string
	}{
		{nil, substrate.SuspendAsync, "(•) async: return once the snapshot is on the worker's node, and upload it in the background"},
		{[]string{"m"}, substrate.SuspendSync, "(•) sync: return once the snapshot is in object storage"},
		{[]string{"m", "tab"}, substrate.SuspendAsync, "(•) async"},
	} {
		mu, modes := &sync.Mutex{}, &[]substrate.SuspendMode{}
		m, _ := newActionAppWith(t, func(c *demo.Cluster) substrate.Client { return modeClient{c, mu, modes} }, false)
		m = selectName(t, m, "frontend-0")
		m = press(t, m, "ctrl+s")
		m = press(t, m, tc.keys...)
		if m.confirm == nil {
			t.Fatalf("%v closed the dialog", tc.keys)
		}
		_, body := m.confirm.Dialog()
		if !strings.Contains(body, tc.mark) || !strings.Contains(body, "m switches the mode") {
			t.Errorf("%v: dialog lacks %q:\n%s", tc.keys, tc.mark, body)
		}
		m = press(t, m, "y")
		if len(*modes) != 1 || (*modes)[0] != tc.want {
			t.Errorf("%v: suspended with %v, want %v", tc.keys, *modes, tc.want)
		}
	}
}

func TestRevertIgnoresModeKey(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "v", "m")
	if m.confirm == nil || m.confirm.input != "m" || m.confirm.mode != substrate.SuspendAsync {
		t.Fatalf("m in the revert prompt: %+v", m.confirm)
	}
}
