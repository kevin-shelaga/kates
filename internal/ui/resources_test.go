package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func (p poolRecorder) SetPoolResources(ctx context.Context, ns, name string, old, new substrate.Compute) error {
	p.mu.Lock()
	*p.scales = append(*p.scales, fmt.Sprintf("resources %s/%s %v → %v", ns, name, old, new))
	p.mu.Unlock()
	if p.fail != nil {
		return p.fail
	}
	return p.Cluster.SetPoolResources(ctx, ns, name, old, new)
}

// openResources opens the resources dialog on the first pool.
func openResources(t *testing.T, m appModel) appModel {
	t.Helper()
	m = press(t, m, "o", "e")
	if m.resources == nil {
		t.Fatalf("e on a pool opened no dialog; notice %q", m.floor.notice)
	}
	return m
}

func resourcesText(m appModel) string {
	title, body := m.resources.Dialog()
	return title + "\n" + body
}

func TestResourcesDialog(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openResources(t, m)
	actors := 0
	for _, w := range m.view.Workers.Items {
		if w.Pool == "pool-a" {
			actors += actorsOn(w, m.view.Actors.Items)
		}
	}
	d := resourcesText(m)
	for _, s := range []string{
		"<Resources>",
		"Pool: ate-system/pool-a",
		"request", "limit",
		"CPU     [4▏",
		"[8 ",
		"Memory  [16Gi ",
		"[32Gi ",
		"All 3 workers in this pool will be replaced, about 1 at a time.",
		"Draining does not suspend actors",
		fmt.Sprintf("%d actors are running on these workers.", actors),
		"tab/↑↓ move · ctrl+u clear · enter apply · esc cancel",
	} {
		if !strings.Contains(d, s) {
			t.Errorf("dialog lacks %q:\n%s", s, d)
		}
	}
	if strings.Contains(d, "→") {
		t.Errorf("a change is listed before any edit:\n%s", d)
	}
	if out := m.render(); !strings.Contains(out, "Resources") || !strings.Contains(out, "Pool: ate-system/pool-a") {
		t.Errorf("dialog not drawn:\n%s", out)
	}
	m = press(t, m, "enter") // nothing changed
	if m.resources == nil || m.resources.confirming {
		t.Error("enter with nothing changed closed or advanced the dialog")
	}
	if len(h.calls()) != 0 {
		t.Errorf("calls = %v", h.calls())
	}
}

func TestResourcesFieldEditing(t *testing.T) {
	m, _ := newPoolApp(t, false, nil)
	m = openResources(t, m)
	m = press(t, m, "backspace")
	m = typeText(t, m, "6")
	m = press(t, m, "tab", "ctrl+u")
	m = typeText(t, m, "12")
	m = press(t, m, "tab", "tab") // memory limit
	m = press(t, m, "ctrl+u")
	d := resourcesText(m)
	for _, s := range []string{"CPU request: 4 → 6", "CPU limit: 8 → 12", "memory limit: 32Gi → unset", "Memory  [16Gi ", "[▏"} {
		if !strings.Contains(d, s) {
			t.Errorf("dialog lacks %q:\n%s", s, d)
		}
	}
	if strings.Contains(d, "memory request:") {
		t.Errorf("an unchanged field is listed:\n%s", d)
	}
	if got := m.resources.next(); got != (substrate.Compute{CPURequest: "6", CPULimit: "12", MemRequest: "16Gi"}) {
		t.Errorf("next = %+v", got)
	}
	// Navigation wraps both ways.
	for _, c := range []struct {
		key  string
		want int
	}{{"tab", 0}, {"shift+tab", 3}, {"up", 2}, {"down", 3}, {"down", 0}, {"up", 3}} {
		m = press(t, m, c.key)
		if m.resources.focus != c.want {
			t.Errorf("%s: focus %d, want %d", c.key, m.resources.focus, c.want)
		}
	}
	// Typing back the old value is no change.
	m = typeText(t, m, "32Gi")
	if strings.Contains(resourcesText(m), "memory limit:") {
		t.Errorf("a field typed back is listed:\n%s", resourcesText(m))
	}
}

func TestResourcesValidation(t *testing.T) {
	for _, c := range []struct {
		name string
		keys []string // after the dialog opens on the CPU request
		text string
		want string
	}{
		{"syntax", []string{"ctrl+u"}, "2cores", `CPU request "2cores" is not a quantity (e.g. 500m, 2, 1.5)`},
		{"memory syntax", []string{"tab", "tab", "ctrl+u"}, "16GB", `memory request "16GB" is not a quantity (e.g. 512Mi, 8Gi)`},
		{"zero", []string{"ctrl+u"}, "0", "CPU request must be more than 0"},
		{"over the limit", []string{"ctrl+u"}, "9", "CPU request 9 is more than its limit 8"},
		{"memory over the limit", []string{"tab", "tab", "ctrl+u"}, "33Gi", "memory request 33Gi is more than its limit 32Gi"},
	} {
		m, h := newPoolApp(t, false, nil)
		m = openResources(t, m)
		m = press(t, m, c.keys...)
		m = typeText(t, m, c.text)
		if d := resourcesText(m); !strings.Contains(d, c.want) {
			t.Errorf("%s: dialog lacks %q:\n%s", c.name, c.want, d)
		}
		m = press(t, m, "enter")
		if m.resources == nil || m.resources.confirming || len(h.calls()) != 0 {
			t.Errorf("%s: enter on an invalid value: dialog %v, calls %v", c.name, m.resources, h.calls())
		}
	}
}

func TestResourcesConsequence(t *testing.T) {
	for _, c := range []struct {
		desired int32
		want    string
	}{
		{5, "All 5 workers in this pool will be replaced, about 1 at a time."},
		{15, "All 15 workers in this pool will be replaced, about 2 at a time."},
		{1, "The pool's 1 worker will be replaced."},
		{0, "The pool has no workers now; those it starts later get the new values."},
	} {
		r := newResources(substrate.Pool{Namespace: "ns", Name: "p", Desired: c.desired}, "")
		if _, b := r.Dialog(); !strings.Contains(b, c.want) {
			t.Errorf("%d: dialog lacks %q:\n%s", c.desired, c.want, b)
		}
	}
	v := substrate.View{
		Workers: substrate.Part[substrate.Worker]{Items: []substrate.Worker{
			{Name: "w1", Namespace: "ns", Pool: "p", Allocated: substrate.Resources{Actors: 3}},
			{Name: "w2", Namespace: "ns", Pool: "p"},
			{Name: "w3", Namespace: "ns", Pool: "q", Allocated: substrate.Resources{Actors: 5}},
		}},
		Actors: substrate.Part[substrate.Actor]{Items: []substrate.Actor{
			{Ref: substrate.Ref{Atespace: "x", Name: "1"}, Assignment: &substrate.Assignment{Worker: "w2", Namespace: "ns", Pool: "p"}},
		}},
	}
	p := substrate.Pool{Namespace: "ns", Name: "p"}
	if got := poolActorsLine(v, p, false); got != "4 actors are running on these workers." {
		t.Errorf("actors line = %q", got)
	}
	v.Workers.Items = v.Workers.Items[1:2]
	if got := poolActorsLine(v, p, false); got != "1 actor is running on these workers." {
		t.Errorf("actors line = %q", got)
	}
	if got := poolActorsLine(v, p, true); got != "How many actors run on these workers cannot be told: actors unavailable." {
		t.Errorf("loading: actors line = %q", got)
	}
	v.Workers.Err = &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "x"}
	if got := poolActorsLine(v, p, false); got != "How many actors run on these workers cannot be told: workers unavailable." {
		t.Errorf("stale workers: actors line = %q", got)
	}
}

func TestResourcesConfirm(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openResources(t, m)
	m = press(t, m, "ctrl+u")
	m = typeText(t, m, "6")
	m = press(t, m, "tab", "ctrl+u")
	m = typeText(t, m, "12")
	m = press(t, m, "enter")
	if m.resources == nil || !m.resources.confirming {
		t.Fatal("a change did not ask for the name")
	}
	if d := resourcesText(m); !strings.Contains(d, "Type the pool name to confirm:") {
		t.Errorf("dialog:\n%s", d)
	}
	for _, wrong := range []string{"pool", "POOL-A", "ate-system/pool-a"} {
		m = typeText(t, m, wrong)
		m = press(t, m, "enter")
		if m.resources == nil || m.resources.input != "" {
			t.Fatalf("%q: dialog %+v", wrong, m.resources)
		}
	}
	if len(h.calls()) != 0 {
		t.Fatalf("a mismatched name applied: %v", h.calls())
	}
	m = typeText(t, m, "pool-a")
	m, cmd := update(t, m, key("enter"))
	if m.resources != nil {
		t.Fatal("the name did not close the dialog")
	}
	if m.floor.notice != "updating resources on ate-system/pool-a…" {
		t.Errorf("progress notice = %q", m.floor.notice)
	}
	m = settle(t, m, cmd)
	want := "resources ate-system/pool-a {4 8 16Gi 32Gi} → {6 12 16Gi 32Gi}"
	if got := h.calls(); len(got) != 1 || got[0] != want {
		t.Fatalf("calls = %v, want %q", got, want)
	}
	if want := "resources updated on ate-system/pool-a; workers are being replaced"; m.floor.notice != want || m.floor.noticeErr {
		t.Errorf("notice = %q (err %v), want %q", m.floor.notice, m.floor.noticeErr, want)
	}
	if p := m.view.Pools.Items; len(p) != 1 || p[0].Compute.CPURequest != "6" {
		t.Errorf("pools after = %+v, want listed again with the new values", p)
	}
	if !strings.Contains(m.render(), "6/12") {
		t.Errorf("the table does not show the new CPU:\n%s", m.render())
	}
	// The demo replaces the workers one at a time.
	m = press(t, m, "w")
	if w := workerOf(t, m, "pool-a-0"); w.State != substrate.WorkerDraining {
		t.Errorf("pool-a-0 = %v, want DRAINING", w.State)
	}
	h.clock.Advance(4 * time.Second)
	m = repoll(t, m)
	if w := workerOf(t, m, "pool-a-3"); w.State != substrate.WorkerUnavailable || w.Capacity.CPUMilli != 12000 {
		t.Errorf("replacement = %+v, want UNAVAILABLE with 12 CPUs", w)
	}
}

func TestResourcesEscAndMismatchCallNothing(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openResources(t, m)
	m = typeText(t, m, "0")
	m = press(t, m, "esc")
	if m.resources != nil {
		t.Fatal("esc did not close the dialog")
	}
	m = openResources(t, press(t, m, "esc"))
	m = typeText(t, m, "0") // 40
	m = press(t, m, "tab")
	m = typeText(t, m, "0") // 80
	m = press(t, m, "enter")
	m = typeText(t, m, "pool-a")
	m = press(t, m, "esc")
	if m.resources != nil || len(h.calls()) != 0 {
		t.Errorf("esc in the confirmation: dialog %v, calls %v", m.resources != nil, h.calls())
	}
}

func TestResourcesFailure(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&substrate.Error{Kind: substrate.ErrOther, Msg: "the API server refused the change: spec.template.resources: Invalid \x1b[31m"}, "ate-system/pool-a: the API server refused the change: spec.template.resources: Invalid"},
		{&substrate.Error{Kind: substrate.ErrAborted, Msg: "pool ate-system/pool-a changed since the last refresh"}, "ate-system/pool-a changed since the last refresh; try again"},
		{&substrate.Error{Kind: substrate.ErrPermission, Msg: "patching workerpools.ate.dev in ate-system is forbidden"}, "ate-system/pool-a: patching workerpools.ate.dev in ate-system is forbidden"},
	} {
		m, h := newPoolApp(t, false, c.err)
		m = openResources(t, m)
		m = press(t, m, "tab")
		m = typeText(t, m, "0")
		m = press(t, m, "enter")
		m = typeText(t, m, "pool-a")
		m = press(t, m, "enter")
		if len(h.calls()) != 1 {
			t.Errorf("calls = %v", h.calls())
		}
		if m.floor.notice != c.want || !m.floor.noticeErr {
			t.Errorf("notice = %q (err %v), want %q as an error", m.floor.notice, m.floor.noticeErr, c.want)
		}
	}
}

func TestResourcesFromTheYAMLView(t *testing.T) {
	m, _ := newPoolApp(t, false, nil)
	m = press(t, m, "o", "y", "e")
	if m.resources == nil || m.viewer == nil {
		t.Fatalf("e in a pool's YAML: dialog %v, viewer %v, notice %q", m.resources != nil, m.viewer != nil, m.floor.notice)
	}
	m = press(t, m, "esc")
	if m.resources != nil || m.viewer == nil {
		t.Error("esc closed more than the dialog")
	}
}

func TestResourcesReadOnly(t *testing.T) {
	m, h := newPoolApp(t, true, nil)
	m = press(t, m, "o", "e")
	if m.resources != nil || m.floor.notice != "read-only mode" {
		t.Errorf("e in read-only mode: dialog %v, notice %q", m.resources != nil, m.floor.notice)
	}
	for _, hn := range m.hints() {
		if hn.Key == "e" && hn.Enabled {
			t.Error("<e> enabled in read-only mode")
		}
	}
	m = press(t, m, "y", "e")
	if m.resources != nil || m.floor.notice != "read-only mode" {
		t.Errorf("e in the YAML view in read-only mode: dialog %v, notice %q", m.resources != nil, m.floor.notice)
	}
	if len(h.calls()) != 0 {
		t.Errorf("calls = %v", h.calls())
	}
	rw, _ := newPoolApp(t, false, nil)
	rw = press(t, rw, "o")
	found := false
	for _, hn := range rw.hints() {
		found = found || (hn.Key == "e" && hn.Label == "Resources" && hn.Enabled)
	}
	if !found || !strings.Contains(rw.render(), "<e> Resources") {
		t.Errorf("<e> Resources not offered on the pools table:\n%s", rw.render())
	}
}

func TestResourcesDialogCapturesKeys(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openResources(t, m)
	m = press(t, m, "ctrl+u")
	for _, k := range []string{"q", "a", "w", "o", "p", "y", "e", "l", "+", "-", "=", "/", ":", "?", "s", "t", "1"} {
		var cmd tea.Cmd
		m, cmd = update(t, m, key(k))
		if cmd != nil {
			if _, quit := cmd().(tea.QuitMsg); quit {
				t.Fatalf("%s quit with the dialog open", k)
			}
		}
		if m.resources == nil || m.input != nil || m.help || m.viewer != nil || m.scale != nil || m.table.res != resPools {
			t.Fatalf("%s acted with the dialog open", k)
		}
	}
	if got := m.resources.fields[0]; got != "qawopyel+-=/:?st1" {
		t.Errorf("field = %q, want every key as text", got)
	}
	for _, k := range []string{"ctrl+s", "ctrl+d", "left", "right"} {
		m = press(t, m, k)
		if m.resources == nil || m.remove != nil || m.confirm != nil {
			t.Fatalf("%s acted with the dialog open", k)
		}
	}
	if len(h.calls()) != 0 {
		t.Errorf("calls = %v", h.calls())
	}
}

func TestResourcesKeyOffThePoolsTable(t *testing.T) {
	m, _ := newPoolApp(t, false, nil)
	m = press(t, m, "t", "e")
	if m.resources != nil || m.floor.notice != noticeTemplatesEdit {
		t.Errorf("e on a template: dialog %v, notice %q", m.resources != nil, m.floor.notice)
	}
	m = press(t, m, "w", "e")
	if m.resources != nil || m.floor.notice != noticeOnlyActors {
		t.Errorf("e on a worker: dialog %v, notice %q", m.resources != nil, m.floor.notice)
	}
	m = press(t, m, "p", "e")
	if m.resources != nil || m.floor.notice != pulsePickNotice {
		t.Errorf("e on the Pulse: dialog %v, notice %q", m.resources != nil, m.floor.notice)
	}
}

func TestResourcesDialogTooSmall(t *testing.T) {
	m, h := newPoolApp(t, false, nil)
	m = openResources(t, m)
	m, _ = update(t, m, size(50, 10))
	m = press(t, m, "enter", "q", "x")
	if m.resources == nil || len(h.calls()) != 0 || m.resources.fields[0] != "4" {
		t.Errorf("a key acted on a dialog that cannot be seen: open %v, calls %v", m.resources != nil, h.calls())
	}
	m = press(t, m, "esc")
	if m.resources != nil {
		t.Error("esc did not close the dialog on a small screen")
	}
}
