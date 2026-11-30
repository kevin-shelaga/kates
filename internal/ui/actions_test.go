package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// testClock is a settable clock shared by the demo cluster and the test.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// scheduled is a delayed message the app asked for.
type scheduled struct {
	d   time.Duration
	msg tea.Msg
}

type actionHarness struct {
	c     *demo.Cluster
	clock *testClock
	sched *[]scheduled
}

// newActionApp builds an app over a demo cluster with a settable clock. Delayed
// messages are recorded instead of fired, so commands can run synchronously.
func newActionApp(t *testing.T, readOnly bool, deny ...string) (appModel, actionHarness) {
	t.Helper()
	return newActionAppWith(t, nil, readOnly, deny...)
}

// newActionAppWith is newActionApp with the client optionally wrapped.
func newActionAppWith(t *testing.T, wrap func(*demo.Cluster) substrate.Client, readOnly bool, deny ...string) (appModel, actionHarness) {
	t.Helper()
	return newActionAppConfig(t, wrap, nil, readOnly, deny...)
}

// newActionAppConfig is newActionAppWith with the configuration optionally
// changed by mod before the app is built.
func newActionAppConfig(t *testing.T, wrap func(*demo.Cluster) substrate.Client, mod func(*Config, *demo.Cluster), readOnly bool, deny ...string) (appModel, actionHarness) {
	t.Helper()
	clk := &testClock{t: testNow}
	c := demo.New(demo.Options{Seed: 1, Now: clk.Now, Deny: deny})
	var client substrate.Client = c
	if wrap != nil {
		client = wrap(c)
	}
	cfg := Config{Client: client, Metrics: c, Logs: c, Context: "demo", Refresh: 2 * time.Second, NoColor: true, ReadOnly: readOnly}
	if mod != nil {
		mod(&cfg, c)
	}
	m := newAppModel(context.Background(), cfg)
	sched := &[]scheduled{}
	m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		*sched = append(*sched, scheduled{d, msg})
		return nil
	}
	m = settle(t, m, m.Init())
	m, _ = update(t, m, size(120, 40))
	m = toFloor(t, m)
	return m, actionHarness{c: c, clock: clk, sched: sched}
}

// toFloor opens the Floor with the command bar: these tests act on it, and
// the Pulse is the opening screen.
func toFloor(t *testing.T, m appModel) appModel {
	t.Helper()
	m = press(t, m, ":")
	m = typeText(t, m, "floor")
	m = press(t, m, "enter")
	if m.screen != screenFloor {
		t.Fatalf(":floor opened %v", m.screen)
	}
	return m
}

// settle runs cmd and every command its messages produce, synchronously.
// Log stream reads, which block until a line arrives, are not run.
func settle(t *testing.T, m appModel, cmd tea.Cmd) appModel {
	t.Helper()
	m, _ = settleLogs(t, m, cmd)
	return m
}

// settleLogs is settle that returns the commands a log stream message
// produced, unrun, so a test can run them once lines are waiting.
func settleLogs(t *testing.T, m appModel, cmds ...tea.Cmd) (appModel, []tea.Cmd) {
	t.Helper()
	var held []tea.Cmd
	queue := append([]tea.Cmd(nil), cmds...)
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case tea.QuitMsg:
			t.Fatal("unexpected quit")
		default:
			var next tea.Cmd
			m, next = update(t, m, msg)
			switch msg.(type) {
			case logStartedMsg, logBatchMsg:
				if next != nil {
					held = append(held, next)
				}
			default:
				queue = append(queue, next)
			}
		}
	}
	return m, held
}

// press sends keys one at a time, settling the commands each produces.
func press(t *testing.T, m appModel, keys ...string) appModel {
	t.Helper()
	for _, k := range keys {
		var cmd tea.Cmd
		m, cmd = update(t, m, key(k))
		m = settle(t, m, cmd)
	}
	return m
}

// typeText presses each character of s; a space is the space key.
func typeText(t *testing.T, m appModel, s string) appModel {
	t.Helper()
	for _, r := range s {
		k := string(r)
		if r == ' ' {
			k = "space"
		}
		m = press(t, m, k)
	}
	return m
}

// selectName moves right until the named actor is selected.
func selectName(t *testing.T, m appModel, name string) appModel {
	t.Helper()
	for i := 0; i <= len(m.floor.order); i++ {
		if a, ok := m.floor.Selected(); ok && a.Name == name {
			return m
		}
		m = press(t, m, "right")
	}
	t.Fatalf("could not select %q", name)
	return m
}

func stateOf(t *testing.T, c *demo.Cluster, name string) substrate.ActorState {
	t.Helper()
	actors, err := c.ListActors(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actors {
		if a.Name == name {
			return a.State
		}
	}
	t.Fatalf("no actor %q", name)
	return substrate.StateUnspecified
}

func lastPollInterval(t *testing.T, h actionHarness) (time.Duration, pollMsg) {
	t.Helper()
	for i := len(*h.sched) - 1; i >= 0; i-- {
		if pm, ok := (*h.sched)[i].msg.(pollMsg); ok {
			return (*h.sched)[i].d, pm
		}
	}
	t.Fatal("no poll scheduled")
	return 0, pollMsg{}
}

func TestAllowedMatrix(t *testing.T) {
	states := []substrate.ActorState{
		substrate.StateUnspecified, substrate.StateResuming, substrate.StateRunning, substrate.StateSuspending,
		substrate.StateSuspended, substrate.StateCrashed, substrate.StateDeleting, substrate.StateReverting,
	}
	allowed := map[Action][]substrate.ActorState{
		ActSuspend:  {substrate.StateRunning},
		ActResume:   {substrate.StateSuspended, substrate.StateResuming},
		ActRevert:   {substrate.StateRunning, substrate.StateCrashed, substrate.StateSuspended},
		ActLogs:     {substrate.StateRunning},
		ActDescribe: states,
	}
	whys := map[Action]string{
		ActSuspend: "suspend needs a running actor",
		ActResume:  "resume needs a suspended actor",
		ActRevert:  "revert needs a running, crashed or suspended actor",
		ActLogs:    "logs need a running actor",
	}
	for a, ok := range allowed {
		for _, s := range states {
			want := false
			for _, o := range ok {
				if o == s {
					want = true
				}
			}
			got, why := Allowed(a, s)
			if got != want {
				t.Errorf("Allowed(%v, %v) = %v, want %v", a, s, got, want)
			}
			switch {
			case got && why != "":
				t.Errorf("Allowed(%v, %v) allowed with why %q", a, s, why)
			case !got && why != whys[a]:
				t.Errorf("Allowed(%v, %v) why = %q, want %q", a, s, why, whys[a])
			}
		}
	}
}

func TestSuspendConfirmYes(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s")
	if m.confirm == nil {
		t.Fatal("no prompt after s")
	}
	if out := m.render(); !strings.Contains(out, "Suspend support/frontend-0? [y/N]") {
		t.Errorf("prompt not shown:\n%s", out)
	}
	m = press(t, m, "y")
	if m.confirm != nil {
		t.Error("prompt still open after y")
	}
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateSuspending {
		t.Errorf("state = %v, want SUSPENDING", got)
	}
	if out := m.render(); !strings.Contains(out, "suspending support/frontend-0…") {
		t.Errorf("no success notice:\n%s", out)
	}
	if a, _ := m.floor.Selected(); a.State != substrate.StateSuspending {
		t.Errorf("view not refreshed after action: selected %v is %v", a.Name, a.State)
	}
}

func TestSuspendConfirmNo(t *testing.T) {
	for _, cancel := range []string{"n", "esc"} {
		m, h := newActionApp(t, false)
		m = selectName(t, m, "frontend-0")
		m = press(t, m, "ctrl+s", cancel)
		if m.confirm != nil {
			t.Errorf("%s: prompt still open", cancel)
		}
		if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateRunning {
			t.Errorf("%s: state = %v, want RUNNING", cancel, got)
		}
	}
}

func TestConfirmCapturesKeys(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s", "right", "j", "?")
	if m.confirm == nil {
		t.Fatal("prompt closed by a non-answer key")
	}
	if a, _ := m.floor.Selected(); a.Name != "frontend-0" {
		t.Errorf("selection moved under prompt to %q", a.Name)
	}
	if m.help {
		t.Error("help opened under prompt")
	}
	m, cmd := update(t, m, key("q"))
	if cmd != nil {
		if _, ok := cmd().(tea.QuitMsg); ok {
			t.Error("q quit under prompt")
		}
	}
	_, cmd = update(t, m, key("ctrl+c"))
	if cmd == nil {
		t.Fatal("ctrl+c under prompt returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("ctrl+c under prompt does not quit")
	}
}

func TestResumeNoConfirm(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "archive-0")
	m = press(t, m, "r")
	if m.confirm != nil {
		t.Error("resume opened a prompt")
	}
	if got := stateOf(t, h.c, "archive-0"); got != substrate.StateResuming {
		t.Errorf("state = %v, want RESUMING", got)
	}
	if out := m.render(); !strings.Contains(out, "resuming support/archive-0…") {
		t.Errorf("no success notice:\n%s", out)
	}
}

func TestRevertNeedsExactName(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "v")
	if m.confirm == nil {
		t.Fatal("no prompt after v")
	}
	const prompt = "Revert support/frontend-0 to its latest snapshot? This discards current state. Type the actor name to confirm:"
	if got := m.confirm.Render(200); !strings.Contains(got, prompt) {
		t.Errorf("prompt = %q", got)
	}
	m = typeText(t, m, "frontend-1")
	m = press(t, m, "enter")
	if m.confirm == nil {
		t.Fatal("wrong name closed the prompt")
	}
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateRunning {
		t.Fatalf("wrong name: state = %v, want RUNNING", got)
	}
	m = typeText(t, m, "frontend-0")
	m = press(t, m, "enter")
	if m.confirm != nil {
		t.Error("prompt still open after exact name")
	}
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateReverting {
		t.Errorf("state = %v, want REVERTING", got)
	}
}

func TestRevertPromptBackspace(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "v")
	m = typeText(t, m, "frontend-00")
	m = press(t, m, "backspace", "enter")
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateReverting {
		t.Errorf("state = %v, want REVERTING", got)
	}
}

func TestDisallowedShowsWhy(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "archive-0")
	m = press(t, m, "ctrl+s")
	if m.confirm != nil {
		t.Error("prompt opened for a disallowed action")
	}
	if out := m.render(); !strings.Contains(out, "suspend needs a running actor (archive-0 is SUSPENDED)") {
		t.Errorf("no why notice:\n%s", out)
	}
}

func TestReadOnlyBlocks(t *testing.T) {
	m, h := newActionApp(t, true)
	m = selectName(t, m, "frontend-0")
	before := map[string]substrate.ActorState{}
	for _, n := range []string{"frontend-0", "archive-0"} {
		before[n] = stateOf(t, h.c, n)
	}
	for _, sel := range []string{"frontend-0", "archive-0"} {
		m = selectName(t, m, sel)
		for _, k := range []string{"ctrl+s", "r", "v", "space"} {
			m = press(t, m, k)
			if m.confirm != nil {
				t.Fatalf("%s on %s: prompt opened in read-only mode", k, sel)
			}
			if !strings.Contains(m.render(), "read-only mode") {
				t.Errorf("%s on %s: no read-only notice", k, sel)
			}
		}
	}
	if len(m.floor.Marked()) != 0 {
		t.Error("space marked an actor in read-only mode")
	}
	for n, s := range before {
		if got := stateOf(t, h.c, n); got != s {
			t.Errorf("%s: state %v, want %v", n, got, s)
		}
	}
}

func TestBulkSuspend(t *testing.T) {
	m, h := newActionApp(t, false)
	names := []string{"frontend-0", "builder-0", "router-1"}
	for _, n := range names {
		m = selectName(t, m, n)
		m = press(t, m, "space")
	}
	if got := len(m.floor.Marked()); got != 3 {
		t.Fatalf("marked %d, want 3", got)
	}
	m = press(t, m, "ctrl+s")
	if m.confirm == nil {
		t.Fatal("no prompt")
	}
	if got := m.confirm.Render(120); !strings.Contains(got, "Suspend 3 actors? [y/N]") {
		t.Errorf("prompt = %q", got)
	}
	m = press(t, m, "y")
	for _, n := range names {
		if got := stateOf(t, h.c, n); got != substrate.StateSuspending {
			t.Errorf("%s: state %v, want SUSPENDING", n, got)
		}
	}
	if got := len(m.floor.Marked()); got != 0 {
		t.Errorf("marks not cleared: %d", got)
	}
	if out := m.render(); !strings.Contains(out, "suspending 3 actors…") {
		t.Errorf("no bulk notice:\n%s", out)
	}
}

func TestSpaceTogglesAndEscClearsMarks(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "space", "space")
	if got := len(m.floor.Marked()); got != 0 {
		t.Errorf("space twice left %d marks", got)
	}
	m = press(t, m, "space")
	m = selectName(t, m, "builder-0")
	m = press(t, m, "space")
	if got := len(m.floor.Marked()); got != 2 {
		t.Fatalf("marked %d, want 2", got)
	}
	m = press(t, m, "esc")
	if got := len(m.floor.Marked()); got != 0 {
		t.Errorf("esc left %d marks", got)
	}
}

func TestBulkSkipsNotAllowed(t *testing.T) {
	m, h := newActionApp(t, false)
	for _, n := range []string{"frontend-0", "archive-0", "builder-0"} {
		m = selectName(t, m, n)
		m = press(t, m, "space")
	}
	m = press(t, m, "ctrl+s")
	if m.confirm == nil {
		t.Fatal("no prompt")
	}
	if got := m.confirm.Render(120); !strings.Contains(got, "Suspend 2 actors? [y/N]") {
		t.Errorf("prompt = %q", got)
	}
	m = press(t, m, "y")
	if got := stateOf(t, h.c, "archive-0"); got != substrate.StateSuspended {
		t.Errorf("archive-0: state %v, want SUSPENDED", got)
	}
}

func TestBulkNoneAllowed(t *testing.T) {
	m, _ := newActionApp(t, false)
	for _, n := range []string{"archive-0", "scanner-0"} {
		m = selectName(t, m, n)
		m = press(t, m, "space")
	}
	m = press(t, m, "ctrl+s")
	if m.confirm != nil {
		t.Error("prompt opened with no suspendable marks")
	}
	if out := m.render(); !strings.Contains(out, "no marked actor can be suspended") {
		t.Errorf("no notice:\n%s", out)
	}
}

func TestPermissionDeniedNotice(t *testing.T) {
	m, h := newActionApp(t, false, "can_suspend")
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s", "y")
	if out := m.render(); !strings.Contains(out, "denied: missing can_suspend") {
		t.Errorf("no denied notice:\n%s", out)
	}
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateRunning {
		t.Errorf("state = %v, want RUNNING", got)
	}
}

func TestAbortedNotice(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s")
	if err := h.c.SuspendActor(context.Background(), substrate.Ref{Atespace: "support", Name: "frontend-0"}, substrate.SuspendAsync); err != nil {
		t.Fatal(err)
	}
	m = press(t, m, "y")
	if out := m.render(); !strings.Contains(out, "frontend-0 changed since the last refresh; try again") {
		t.Errorf("no aborted notice:\n%s", out)
	}
}

func TestConfirmClosesWhenTargetVanishes(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s")
	if m.confirm == nil {
		t.Fatal("no prompt")
	}
	v := m.view
	var kept []substrate.Actor
	for _, a := range v.Actors.Items {
		if a.Name != "frontend-0" {
			kept = append(kept, a)
		}
	}
	v.Actors.Items = kept
	m, _ = update(t, m, viewMsg{view: v})
	if m.confirm != nil {
		t.Error("prompt still open")
	}
	if out := m.render(); !strings.Contains(out, "frontend-0 is gone") {
		t.Errorf("no gone notice:\n%s", out)
	}
}

func TestFastPollDuringTransition(t *testing.T) {
	m, h := newActionApp(t, false)
	if d, _ := lastPollInterval(t, h); d != 2*time.Second {
		t.Fatalf("idle interval %v, want 2s", d)
	}
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s", "y")
	d, pm := lastPollInterval(t, h)
	if d != 500*time.Millisecond {
		t.Errorf("interval during SUSPENDING = %v, want 500ms", d)
	}
	h.clock.Advance(2 * time.Second)
	m, cmd := update(t, m, pm)
	m = settle(t, m, cmd)
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateSuspended {
		t.Fatalf("state = %v, want SUSPENDED", got)
	}
	if d, _ := lastPollInterval(t, h); d != 2*time.Second {
		t.Errorf("interval once SUSPENDED = %v, want 2s", d)
	}
}

func TestStalePollTickIgnored(t *testing.T) {
	m, h := newActionApp(t, false)
	_, stale := lastPollInterval(t, h)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s", "y")
	if _, cmd := update(t, m, stale); cmd != nil {
		t.Error("a tick scheduled before the action started another poll")
	}
}

func TestNoticeClears(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "archive-0")

	m = press(t, m, "ctrl+s")
	if m.floor.notice == "" {
		t.Fatal("no notice")
	}
	m = press(t, m, "left")
	if m.floor.notice != "" {
		t.Errorf("notice %q survived a key press", m.floor.notice)
	}

	m = selectName(t, m, "archive-0")
	m = press(t, m, "ctrl+s")
	var clear tea.Msg
	for _, s := range *h.sched {
		if s.d == 6*time.Second {
			clear = s.msg
		}
	}
	if clear == nil {
		t.Fatal("no 6s clear scheduled")
	}
	m, _ = update(t, m, clear)
	if m.floor.notice != "" {
		t.Errorf("notice %q survived its timer", m.floor.notice)
	}
}

func TestNoticeTimerDoesNotClearNewerNotice(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "archive-0")
	m = press(t, m, "ctrl+s")
	first := (*h.sched)[len(*h.sched)-1].msg
	m = press(t, m, "l")
	m, _ = update(t, m, first)
	if m.floor.notice != "logs need a running actor (archive-0 is SUSPENDED)" {
		t.Errorf("notice = %q, want the newer one kept", m.floor.notice)
	}
}

func TestKeyHints(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "archive-0")
	out := m.render()
	for _, h := range []string{"<ctrl+s> Suspend", "<r> Resume", "<v> Revert", "<l> Logs", "<y> YAML", "<space> Mark", "<?> Help", "<q> Quit"} {
		if !strings.Contains(out, h) {
			t.Errorf("NO_COLOR hint %q not legible:\n%s", h, out)
		}
	}

	th := NewTheme(false)
	f := newFloorModel(th)
	f.SetView(demoView(t), "")
	for i := 0; i <= len(f.order); i++ {
		if a, _ := f.Selected(); a.Name == "archive-0" {
			break
		}
		f.Move(1, 0)
	}
	sel, ok := f.Selected()
	hints := renderHeader(th, frameInfo{}, actionHints(sel, ok, f.VisibleMarked(), false), 200)
	dim := th.dim
	for _, h := range []string{"<ctrl+s> Suspend", "<l> Logs"} {
		if !strings.Contains(hints, dim.Render(h)) {
			t.Errorf("%s not dimmed for SUSPENDED: %q", h, hints)
		}
	}
	for _, h := range []string{"<r> Resume", "<v> Revert", "<y> YAML", "<space> Mark"} {
		if strings.Contains(hints, dim.Render(h)) {
			t.Errorf("%s dimmed for SUSPENDED: %q", h, hints)
		}
	}

	hints = renderHeader(th, frameInfo{}, actionHints(sel, ok, f.VisibleMarked(), true), 200)
	for _, h := range []string{"<ctrl+s> Suspend", "<r> Resume", "<v> Revert", "<space> Mark"} {
		if !strings.Contains(hints, dim.Render(h)) {
			t.Errorf("%s not dimmed in read-only mode: %q", h, hints)
		}
	}

	// The app passes read-only mode to the hints it shows.
	ro, _ := newActionApp(t, true)
	ro = selectName(t, ro, "frontend-0")
	for _, h := range ro.hints() {
		switch h.Key {
		case "ctrl+s", "r", "v", "space":
			if h.Enabled {
				t.Errorf("read-only app: <%s> enabled", h.Key)
			}
		}
	}
}

func TestMarkedCellHighlighted(t *testing.T) {
	m, _ := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "space")
	a, _ := m.floor.Selected()
	m = press(t, m, "right")
	plain := Glyph(a.State) + " " + a.Name
	if got := m.floor.styleCell(a, plain); got == plain {
		t.Errorf("marked cell not highlighted: %q", got)
	}
	m = press(t, m, "left", "space", "right")
	if got := m.floor.styleCell(a, plain); got != plain {
		t.Errorf("unmarked cell still highlighted: %q", got)
	}
}

// scriptedClient fails SuspendActor for the named actors.
type scriptedClient struct {
	*demo.Cluster
	errs map[string]error
}

func (c scriptedClient) SuspendActor(ctx context.Context, r substrate.Ref, mode substrate.SuspendMode) error {
	if err, ok := c.errs[r.Name]; ok {
		return err
	}
	return c.Cluster.SuspendActor(ctx, r, mode)
}

func TestBulkPartialFailure(t *testing.T) {
	wrap := func(c *demo.Cluster) substrate.Client {
		return scriptedClient{c, map[string]error{
			"builder-0": &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_suspend"},
			"router-1":  &substrate.Error{Kind: substrate.ErrAborted, Msg: "conflict"},
		}}
	}
	m, h := newActionAppWith(t, wrap, false)
	for _, n := range []string{"frontend-0", "builder-0", "router-1"} {
		m = selectName(t, m, n)
		m = press(t, m, "space")
	}
	m = press(t, m, "ctrl+s", "y")
	n := m.floor.notice
	for _, want := range []string{"2 of 3 failed: ", "builder-0 denied: missing can_suspend", "router-1 changed since the last refresh"} {
		if !strings.Contains(n, want) {
			t.Errorf("notice %q lacks %q", n, want)
		}
	}
	if !m.floor.noticeErr {
		t.Error("partial failure not shown as an error")
	}
	var marked []string
	for _, a := range m.floor.Marked() {
		marked = append(marked, a.Name)
	}
	slices.Sort(marked)
	if !slices.Equal(marked, []string{"builder-0", "router-1"}) {
		t.Errorf("marked = %v, want the failed actors only", marked)
	}
	if got := stateOf(t, h.c, "frontend-0"); got != substrate.StateSuspending {
		t.Errorf("frontend-0: state %v, want SUSPENDING", got)
	}
}

func TestHelpOpenIgnoresActionKeys(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "archive-0")
	m = press(t, m, "?", "r", "ctrl+s", "v", "space", "right", "l")
	if got := stateOf(t, h.c, "archive-0"); got != substrate.StateSuspended {
		t.Errorf("r under help: state %v, want SUSPENDED", got)
	}
	if m.confirm != nil {
		t.Error("prompt opened under help")
	}
	if len(m.floor.Marked()) != 0 {
		t.Error("space marked under help")
	}
	if a, _ := m.floor.Selected(); a.Name != "archive-0" {
		t.Errorf("selection moved under help to %q", a.Name)
	}
	if m.floor.notice != "" {
		t.Errorf("notice %q set under help", m.floor.notice)
	}
	m = press(t, m, "esc")
	if m.help {
		t.Error("esc did not close help")
	}
}

func TestServerTextIsCleaned(t *testing.T) {
	if got := errorNotice(substrate.Ref{Name: "a"}, errors.New("x\x1b[2Jy")); got != "a: xy" {
		t.Errorf("errorNotice = %q", got)
	}
	evil := substrate.Actor{Ref: substrate.Ref{Atespace: "ns\x1b[H", Name: "task\x1b[2J"}, State: substrate.StateRunning}
	for _, c := range []confirmModel{newConfirm(ActSuspend, []substrate.Actor{evil}), newConfirm(ActRevert, []substrate.Actor{evil})} {
		c, _ = c.Update(key("x"))
		c.input += "\x1b[2J"
		if got := c.Render(200); strings.Contains(got, "\x1b") {
			t.Errorf("prompt contains ESC: %q", got)
		}
	}
	m := newTestApp(t, func(cfg *Config) { cfg.Context = "ctx\x1b[2J"; cfg.Atespace = "ns\x07" })
	if h := m.header(120); strings.Contains(h, "\x1b[2J") || strings.Contains(h, "\x07") {
		t.Errorf("header contains control text: %q", h)
	}
}

func TestCrashMessageEscapesStripped(t *testing.T) {
	v := demoView(t)
	for i, a := range v.Actors.Items {
		if a.State == substrate.StateCrashed {
			v.Actors.Items[i].CrashMessage = "boom\x1b[2J\x1b[H"
			v.Actors.Items[i].Template.Name = "tmpl\x1b[5m"
		}
	}
	for _, noColor := range []bool{true, false} {
		f := newFloorModel(NewTheme(noColor))
		f.SetView(v, "")
		for i := 0; i <= len(f.order); i++ {
			if a, _ := f.Selected(); a.State == substrate.StateCrashed {
				break
			}
			f.Move(1, 0)
		}
		out := f.Render(120, 30)
		if strings.Contains(out, "\x1b[2J") || strings.Contains(out, "\x1b[H") || strings.Contains(out, "\x1b[5m") {
			t.Errorf("noColor=%v: floor contains injected escapes:\n%q", noColor, out)
		}
		if !strings.Contains(out, "boom") {
			t.Errorf("noColor=%v: crash message missing", noColor)
		}
		if !noColor {
			th := NewTheme(false)
			if want := th.red.Render("boom"); !strings.Contains(out, want) {
				t.Errorf("colour lost: %q not in output", want)
			}
			// The key hints moved from the Floor body to the frame's header.
			sel, ok := f.Selected()
			if want, h := th.dim.Render("<l> Logs"), renderHeader(th, frameInfo{}, actionHints(sel, ok, nil, false), 200); !strings.Contains(h, want) {
				t.Errorf("colour lost: %q not in the header", want)
			}
		}
	}
}

// twinClient adds a running research/frontend-0, a twin of support/frontend-0,
// and records the refs the mutating calls receive instead of acting.
type twinClient struct {
	*demo.Cluster
	calls *[]substrate.Ref
}

func (c twinClient) ListActors(ctx context.Context, atespace string) ([]substrate.Actor, error) {
	out, err := c.Cluster.ListActors(ctx, atespace)
	if err != nil || (atespace != "" && atespace != "research") {
		return out, err
	}
	for _, a := range out {
		if a.Ref == (substrate.Ref{Atespace: "support", Name: "frontend-0"}) || atespace == "research" {
			twin := a
			twin.Ref = substrate.Ref{Atespace: "research", Name: "frontend-0"}
			twin.State = substrate.StateRunning
			if a.Assignment != nil {
				as := *a.Assignment
				twin.Assignment = &as
			}
			return append(out, twin), nil
		}
	}
	return out, nil
}

func (c twinClient) SuspendActor(_ context.Context, r substrate.Ref, _ substrate.SuspendMode) error {
	*c.calls = append(*c.calls, r)
	return nil
}

// selectRef moves right until the actor r is selected.
func selectRef(t *testing.T, m appModel, r substrate.Ref) appModel {
	t.Helper()
	for i := 0; i <= len(m.floor.order); i++ {
		if a, ok := m.floor.Selected(); ok && a.Ref == r {
			return m
		}
		m = press(t, m, "right")
	}
	t.Fatalf("could not select %v", r)
	return m
}

func TestSameNameInTwoAtespacesIsDistinguished(t *testing.T) {
	var calls []substrate.Ref
	m, _ := newActionAppWith(t, func(c *demo.Cluster) substrate.Client { return twinClient{c, &calls} }, false)
	for _, r := range []substrate.Ref{{Atespace: "support", Name: "frontend-0"}, {Atespace: "research", Name: "frontend-0"}} {
		m = selectRef(t, m, r)
		if out := m.render(); !strings.Contains(out, "▸ "+r.String()+" ") {
			t.Errorf("%v: summary does not name the atespace:\n%s", r, out)
		}
		m = press(t, m, "ctrl+s")
		if out := m.render(); !strings.Contains(out, "Suspend "+r.String()+"? [y/N]") {
			t.Errorf("%v: dialog does not name the atespace:\n%s", r, out)
		}
		m = press(t, m, "y")
		if len(calls) == 0 || calls[len(calls)-1] != r {
			t.Fatalf("%v: client received %v", r, calls)
		}
		if n := m.floor.notice; n != "suspending "+r.String()+"…" {
			t.Errorf("%v: notice = %q", r, n)
		}
	}
	if len(calls) != 2 {
		t.Errorf("calls = %v, want one per actor", calls)
	}

	// The gone notice names the atespace too.
	m = selectRef(t, m, substrate.Ref{Atespace: "support", Name: "frontend-0"})
	m = press(t, m, "ctrl+s")
	v := m.view
	v.Actors.Items = slices.DeleteFunc(slices.Clone(v.Actors.Items), func(a substrate.Actor) bool {
		return a.Ref == substrate.Ref{Atespace: "support", Name: "frontend-0"}
	})
	m, _ = update(t, m, viewMsg{view: v})
	if n := m.floor.notice; n != "support/frontend-0 is gone" {
		t.Errorf("gone notice = %q", n)
	}
}

func TestActionNoticesNameTheAtespace(t *testing.T) {
	r := substrate.Ref{Atespace: "support", Name: "frontend-0"}
	for _, c := range []struct {
		msg  actionDoneMsg
		want string
	}{
		{actionDoneMsg{action: ActResume, refs: []substrate.Ref{r}, ok: true}, "resuming support/frontend-0…"},
		{actionDoneMsg{action: ActRevert, refs: []substrate.Ref{r}, ok: true}, "reverting support/frontend-0…"},
		{actionDoneMsg{action: ActSuspend, refs: []substrate.Ref{r}, failed: map[substrate.Ref]error{r: &substrate.Error{Kind: substrate.ErrAborted}}}, "support/frontend-0 changed since the last refresh; try again"},
		{actionDoneMsg{action: ActSuspend, refs: []substrate.Ref{r}, failed: map[substrate.Ref]error{r: &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_suspend"}}}, "support/frontend-0: denied: missing can_suspend"},
		{actionDoneMsg{action: ActSuspend, refs: []substrate.Ref{r, {Atespace: "research", Name: "frontend-0"}}, failed: map[substrate.Ref]error{r: &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_suspend"}}}, "1 of 2 failed: support/frontend-0 denied: missing can_suspend"},
	} {
		if got, _ := resultNotice(c.msg); got != c.want {
			t.Errorf("notice = %q, want %q", got, c.want)
		}
	}
}

func TestErrorNoticeStaysUntilKey(t *testing.T) {
	m, h := newActionApp(t, false, "can_suspend")
	m = selectName(t, m, "frontend-0")
	before := len(*h.sched)
	m = press(t, m, "ctrl+s", "y")
	if !m.floor.noticeErr || !strings.Contains(m.floor.notice, "denied: missing can_suspend") {
		t.Fatalf("notice = %q (err %v)", m.floor.notice, m.floor.noticeErr)
	}
	for _, s := range (*h.sched)[before:] {
		if c, ok := s.msg.(clearNoticeMsg); ok && c.seq == m.noticeSeq {
			t.Errorf("an error notice is set to expire after %v", s.d)
		}
	}
	m, _ = update(t, m, clearNoticeMsg{seq: m.noticeSeq})
	if m.floor.notice == "" {
		t.Error("an error notice expired on a timer")
	}
	m = press(t, m, "right")
	if m.floor.notice != "" {
		t.Errorf("notice %q survived a key press", m.floor.notice)
	}
}

func TestInfoNoticeStillExpires(t *testing.T) {
	m, h := newActionApp(t, false)
	m = selectName(t, m, "frontend-0")
	m = press(t, m, "ctrl+s", "y")
	if m.floor.noticeErr || m.floor.notice == "" {
		t.Fatalf("notice = %q (err %v)", m.floor.notice, m.floor.noticeErr)
	}
	var clear tea.Msg
	for _, s := range *h.sched {
		if c, ok := s.msg.(clearNoticeMsg); ok && c.seq == m.noticeSeq && s.d == 6*time.Second {
			clear = c
		}
	}
	if clear == nil {
		t.Fatal("no 6s expiry for an info notice")
	}
	m, _ = update(t, m, clear)
	if m.floor.notice != "" {
		t.Errorf("info notice %q survived its timer", m.floor.notice)
	}
}

func TestProgressNoticeBeforeAction(t *testing.T) {
	for _, c := range []struct {
		name, keys, want string
		marks            []string
	}{
		{"frontend-0", "ctrl+s y", "suspending support/frontend-0…", nil},
		{"archive-0", "r", "resuming support/archive-0…", nil},
		{"frontend-0", "v frontend-0 enter", "reverting support/frontend-0…", nil},
		{"frontend-0", "ctrl+s y", "suspending 2 actors…", []string{"frontend-0", "builder-0"}},
	} {
		m, h := newActionApp(t, false)
		for _, n := range c.marks {
			m = selectName(t, m, n)
			m = press(t, m, "space")
		}
		m = selectName(t, m, c.name)
		before := stateOf(t, h.c, c.name)
		keys := strings.Fields(c.keys)
		for _, k := range keys[:len(keys)-1] {
			if len(k) > 1 && k != "enter" && k != "ctrl+s" {
				m = typeText(t, m, k)
			} else {
				m = press(t, m, k)
			}
		}
		m, cmd := update(t, m, key(keys[len(keys)-1]))
		if m.floor.notice != c.want || m.floor.noticeErr {
			t.Errorf("%s: notice before the action ran = %q, want %q", c.keys, m.floor.notice, c.want)
		}
		if got := stateOf(t, h.c, c.name); got != before {
			t.Fatalf("%s: the action ran before its command did (%v)", c.keys, got)
		}
		m = settle(t, m, cmd)
		if got := stateOf(t, h.c, c.name); got == before {
			t.Errorf("%s: the action did not run", c.keys)
		}
		if m.floor.notice != c.want {
			t.Errorf("%s: result notice = %q", c.keys, m.floor.notice)
		}
	}
}

func TestProgressNoticeReplacedByFailure(t *testing.T) {
	m, _ := newActionApp(t, false, "can_resume")
	m = selectName(t, m, "archive-0")
	m, cmd := update(t, m, key("r"))
	if m.floor.notice != "resuming support/archive-0…" {
		t.Fatalf("notice = %q", m.floor.notice)
	}
	m = settle(t, m, cmd)
	if !m.floor.noticeErr || m.floor.notice != "support/archive-0: denied: missing can_resume" {
		t.Errorf("notice = %q (err %v)", m.floor.notice, m.floor.noticeErr)
	}
}
