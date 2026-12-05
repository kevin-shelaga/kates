package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
	"github.com/kevin-shelaga/kates/internal/version"
)

const (
	minWidth       = 60
	minHeight      = 12
	defaultRefresh = 2 * time.Second
	noticeTTL      = 6 * time.Second
	logBatch       = 200 // most log lines delivered in one message
	// The Pulse keeps this many samples of each series and this many changes.
	historySamples = 120
	historyEvents  = 200
)

// Config configures the application.
type Config struct {
	Client   substrate.Client
	Metrics  substrate.MetricsSource // may be nil
	Logs     substrate.LogSource     // may be nil
	Pools    substrate.PoolSource    // may be nil: pools are unavailable
	Forwards substrate.PortForwarder // may be nil: port forwarding is unavailable
	// SystemNamespace is Substrate's namespace, named in the port-forward
	// dialog; "" is ate-system.
	SystemNamespace string
	Context         string // kube context name for the header; "demo" in demo mode
	Atespace        string
	Refresh         time.Duration
	ReadOnly        bool
	Preview         bool // calls carry Ate-Preview-Allowed: true; shown in the header
	NoColor         bool
	Stderr          io.Writer // the editor's stderr; nil = the process's stderr
}

// Run starts the UI on the alternate screen and blocks until the user quits
// or ctx is cancelled.
func Run(ctx context.Context, cfg Config) error {
	m := newAppModel(ctx, cfg)
	defer m.fwds.CloseAll() // also when ctx ends the program, or on a panic
	p := tea.NewProgram(m, tea.WithContext(ctx))
	_, err := p.Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}

// IsPanic reports whether err from Run says the UI recovered from a panic;
// the panic and its trace were then printed to stderr.
func IsPanic(err error) bool { return errors.Is(err, tea.ErrProgramPanic) }

// viewMsg delivers a freshly polled view.
type viewMsg struct{ view substrate.View }

// noticeMsg sets the notice line; isErr styles it as an error.
type noticeMsg struct {
	text  string
	isErr bool
}

// pollMsg asks for the next poll; one whose gen is not the latest is ignored.
type pollMsg struct{ gen int }

// clockMsg is the UI's one-second tick: the header compares the latest
// view's age with the clock, so a poll that never returns shows as stale.
type clockMsg struct{}

// clockTick is how often clockMsg arrives.
const clockTick = time.Second

// clearNoticeMsg clears the notice if no newer notice replaced it.
type clearNoticeMsg struct{ seq int }

// describeMsg delivers a Describe result for the viewer's ver.
type describeMsg struct {
	seq  int
	ver  int
	text string
	err  error
	none bool // a policy view: there is no policy
}

// logStartedMsg delivers the result of opening a log stream.
type logStartedMsg struct {
	seq int
	ch  <-chan substrate.LogLine
	err error
}

// logBatchMsg delivers the lines read from a log stream; closed reports that
// the stream ended. One whose seq is not the latest is from a cancelled stream.
type logBatchMsg struct {
	seq    int
	lines  []substrate.LogLine
	closed bool
}

type screen int

const (
	screenFloor screen = iota
	screenTable
	screenPulse
)

func (s screen) String() string {
	switch s {
	case screenTable:
		return "table"
	case screenPulse:
		return "pulse"
	}
	return "floor"
}

type appModel struct {
	ctx    context.Context
	cfg    Config
	theme  Theme
	poller *substrate.Poller
	floor  *floorModel
	pulse  *pulseModel
	hist   *substrate.History  // what the Pulse graphs: every view since start
	fwds   *substrate.Forwards // the port forwards started, for the life of the process

	view    substrate.View
	hasView bool
	screen  screen
	base    screen       // the Pulse or the Floor: where Esc from the first table returns
	table   tableModel   // the table shown when screen is screenTable
	back    []tableModel // tables Esc returns to before the base screen
	filter  string       // filter of the current screen
	input   *inputModel  // open command bar or filter input, or nil

	cmdHistory []string // command bar lines run this session, oldest first
	help       bool
	confirm    *confirmModel   // open prompt, or nil
	scale      *scaleModel     // open scale dialog, or nil
	resources  *resourcesModel // open resources dialog, or nil
	remove     *removeModel    // open delete-worker dialog, or nil
	form       *formModel      // open <New …> form, or nil
	del        *deleteModel    // open <Delete …> dialog, or nil
	publish    *publishModel   // open <Publish tag> prompt, or nil
	// selectAfter is the key of a created row to select once a table shows it.
	selectAfter string
	viewer      *viewerModel // open full-screen YAML or logs view, or nil

	descSeq     int  // generation of the latest describe request
	descPending bool // a describe for the viewer's descVer is running
	descVer     int  // the viewer's ver that request is for

	logSeq    int           // generation of the latest log stream
	logOn     bool          // a stream for logRef was started and not cancelled
	logLive   bool          // that stream has not ended
	seenRef   substrate.Ref // the logs view's actor at the last syncLogs
	seenState substrate.ActorState
	logRef    substrate.Ref   // the actor the stream is about
	logCtx    context.Context // the stream's context
	logCh     <-chan substrate.LogLine
	logCancel context.CancelFunc // cancels the stream
	quitting  bool               // quit was requested: start no stream

	pollGen   int  // generation of the scheduled poll tick
	polling   bool // a poll started by pollMsg or pollNow is running
	pollAgain bool // poll again as soon as the running poll returns
	noticeSeq int
	ticking   bool // the clock tick has been started

	// now is the clock the header ages the latest view by; tests replace it.
	now func() time.Time

	// after delivers msg once d has passed; tests replace it.
	after func(d time.Duration, msg tea.Msg) tea.Cmd
	// readLogs reads the next batch of a log stream; Snapshot replaces it.
	readLogs func(ctx context.Context, ch <-chan substrate.LogLine, seq int) tea.Cmd
	// edit runs the editor on path and delivers done's message when it
	// exits; tests replace it, so no test starts a real editor.
	edit    func(path string, done func(error) tea.Msg) tea.Cmd
	tempDir string // where edits are written; "" = the system temp directory

	width, height int
}

func tickAfter(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

func newAppModel(ctx context.Context, cfg Config) appModel {
	if cfg.Refresh <= 0 {
		cfg.Refresh = defaultRefresh
	}
	theme := NewTheme(cfg.NoColor)
	floor := newFloorModel(theme)
	hist := substrate.NewHistory(historySamples, historyEvents)
	return appModel{
		ctx:   ctx,
		cfg:   cfg,
		theme: theme,
		poller: substrate.NewPoller(cfg.Client, cfg.Metrics, substrate.PollerOptions{
			Refresh:  cfg.Refresh,
			Atespace: cfg.Atespace,
			Pools:    cfg.Pools,
		}),
		floor:    floor,
		hist:     hist,
		fwds:     substrate.NewForwards(cfg.Forwards, time.Now),
		pulse:    newPulseModel(theme, hist, cfg.Metrics != nil, cfg.Preview),
		screen:   screenPulse,
		base:     screenPulse,
		after:    tickAfter,
		readLogs: readLogs,
		edit:     execEditor(cfg.Stderr),
		now:      time.Now,
	}
}

func (m appModel) pollCmd() tea.Cmd {
	ctx, p := m.ctx, m.poller
	return func() tea.Msg { return viewMsg{view: p.Poll(ctx)} }
}

// Init starts polling and asks the terminal for its background colour, which
// picks the theme for a dark or a light background.
func (m appModel) Init() tea.Cmd { return tea.Batch(m.pollCmd(), tea.RequestBackgroundColor) }

// setTheme replaces the theme everywhere a screen keeps a copy of it.
func (m *appModel) setTheme(t Theme) {
	m.theme, m.floor.theme, m.pulse.theme = t, t, t
	if m.viewer != nil {
		m.viewer.theme = t
	}
}

// pollNow polls at once (after the running poll, if any) and cancels the
// scheduled tick, so there is only ever one poll loop.
func (m *appModel) pollNow() tea.Cmd {
	m.pollGen++
	if m.polling {
		m.pollAgain = true
		return nil
	}
	m.polling = true
	return m.pollCmd()
}

// setNotice shows a notice and schedules its removal. An error notice does
// not expire: it stays until the next key press, so it cannot be missed.
func (m *appModel) setNotice(text string, isErr bool) tea.Cmd {
	m.noticeSeq++
	m.floor.SetNotice(text, isErr)
	if isErr {
		return nil
	}
	return m.after(noticeTTL, clearNoticeMsg{seq: m.noticeSeq})
}

func (m appModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	am := next.(appModel)
	am.fitFloor()
	am.fitPulse()
	describe := am.describeIfNeeded()
	logs := am.syncLogs()
	return am, tea.Batch(cmd, describe, logs)
}

// fitFloor lays the Floor out at the size render will draw it, moving the
// selection onto a drawn actor when it is not on one.
func (m *appModel) fitFloor() {
	if m.screen != screenFloor || !m.hasView || m.scopeLoading() {
		return
	}
	if f := m.layout(); f.header > 0 {
		m.floor.Fit(m.width-2, f.inner())
	}
}

// fitPulse lays the Pulse out at the size render draws it, so navigation
// moves between the panels and rows on screen.
func (m *appModel) fitPulse() {
	if m.screen != screenPulse || !m.hasView || m.scopeLoading() {
		return
	}
	if f := m.layout(); f.header > 0 {
		m.pulse.Fit(m.width-2, f.inner())
	}
}

func (m appModel) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		m.setTheme(newTheme(m.cfg.NoColor, msg.IsDark()))
	case viewMsg:
		return m.handleView(msg)
	case pollMsg:
		if msg.gen != m.pollGen {
			return m, nil
		}
		m.polling = true
		return m, m.pollCmd()
	case actionDoneMsg:
		if msg.action == ActSuspend {
			for _, r := range msg.refs {
				if _, failed := msg.failed[r]; !failed {
					m.floor.Unmark(r) // failed ones stay marked for a retry
				}
			}
		}
		// Mutate m in separate statements before returning it: Go leaves the
		// order of evaluating m and a call that changes m unspecified.
		if m.viewer != nil && slices.Contains(msg.refs, m.viewer.ref) {
			m.viewer.Invalidate() // the YAML shows the actor as it was
		}
		text, isErr := resultNotice(msg)
		notice := m.setNotice(text, isErr)
		poll := m.pollNow()
		return m, tea.Batch(notice, poll)
	case scaleDoneMsg:
		// Pools are listed again at once, whatever the outcome: on success
		// the new desired count shows, on a conflict the one that won.
		m.poller.RefreshPools()
		text, isErr := scaleNotice(msg)
		notice := m.setNotice(text, isErr)
		poll := m.pollNow()
		return m, tea.Batch(notice, poll)
	case resourcesDoneMsg:
		// The new values show at once, or the ones that won.
		m.poller.RefreshPools()
		text, isErr := resourcesNotice(msg)
		notice := m.setNotice(text, isErr)
		poll := m.pollNow()
		return m, tea.Batch(notice, poll)
	case removeDoneMsg:
		// As after a scale: the new desired count, or the one that won.
		m.poller.RefreshPools()
		text, isErr := removeNotice(msg)
		notice := m.setNotice(text, isErr)
		poll := m.pollNow()
		return m, tea.Batch(notice, poll)
	case opDoneMsg:
		return m.handleOpDone(msg)
	case newTemplateReadyMsg:
		return m.handleNewTemplateReady(msg)
	case newTemplateEditedMsg:
		return m.handleNewTemplateEdited(msg)
	case forwardDoneMsg:
		return m.handleForwardDone(msg)
	case newPolicyReadyMsg:
		return m.handleNewPolicyReady(msg)
	case newPolicyEditedMsg:
		return m.handleNewPolicyEdited(msg)
	case noticeMsg:
		cmd := m.setNotice(msg.text, msg.isErr)
		return m, cmd
	case clockMsg:
		// The frame is redrawn with the header's new age, and port forwards
		// with their counts as of now.
		if len(m.view.Forwards) > 0 {
			m.applyView()
		}
		return m, m.after(clockTick, clockMsg{})
	case clearNoticeMsg:
		if msg.seq == m.noticeSeq && !m.floor.noticeErr {
			m.floor.SetNotice("", false)
		}
	case describeMsg:
		if msg.seq == m.descSeq {
			m.descPending = false
			switch {
			case m.viewer != nil && m.viewer.policy():
				m.viewer.SetPolicy(msg.ver, msg.text, !msg.none, msg.err)
			case m.viewer != nil:
				m.viewer.SetDescribe(msg.ver, msg.text, msg.err)
			}
		}
	case editReadyMsg:
		return m.handleEditReady(msg)
	case editorDoneMsg:
		return m.handleEditorDone(msg)
	case editDoneMsg:
		return m.handleEditDone(msg)
	case logStartedMsg:
		return m.handleLogStarted(msg)
	case logBatchMsg:
		return m.handleLogBatch(msg)
	case logSavedMsg:
		return m.handleLogSaved(msg)
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m appModel) handleView(msg viewMsg) (tea.Model, tea.Cmd) {
	m.polling = false
	var cmds []tea.Cmd
	// A view polled under a previous scope is never shown: its actors are
	// not the ones the header names.
	if msg.view.Atespace == m.cfg.Atespace {
		m.view, m.hasView = msg.view, true
		m.hist.Observe(msg.view) // once per view, not per frame
		m.applyView()
		if m.selectAfter != "" && m.screen == screenTable && m.table.Select(m.selectAfter) {
			m.selectAfter = ""
		}
	}
	if m.del != nil && !m.scopeLoading() && deleteGone(m.del, msg.view) {
		cmds = append(cmds, m.setNotice(Clean(m.del.ref.String())+" is gone", false))
		m.del = nil
	}
	if m.confirm != nil && !m.scopeLoading() {
		present := map[substrate.Ref]bool{}
		for _, a := range msg.view.Actors.Items {
			present[a.Ref] = true
		}
		for _, r := range m.confirm.Targets() {
			if !present[r] {
				m.confirm = nil
				cmds = append(cmds, m.setNotice(Clean(r.String())+" is gone", false))
				break
			}
		}
	}
	if m.remove != nil && msg.view.Workers.Err == nil {
		gone := true
		for _, w := range msg.view.Workers.Items {
			gone = gone && w.Name != m.remove.worker.Name
		}
		if gone {
			cmds = append(cmds, m.setNotice(Clean(m.remove.worker.Name)+" is gone", false))
			m.remove = nil
		}
	}
	if msg.view.Pools.Err == nil {
		present := map[string]bool{}
		for _, p := range msg.view.Pools.Items {
			present[p.Key()] = true
		}
		if m.scale != nil && !present[m.scale.pool.Key()] {
			cmds = append(cmds, m.setNotice(Clean(m.scale.pool.Key())+" is gone", false))
			m.scale = nil
		}
		if m.resources != nil && !present[m.resources.pool.Key()] {
			cmds = append(cmds, m.setNotice(Clean(m.resources.pool.Key())+" is gone", false))
			m.resources = nil
		}
	}
	if !m.ticking {
		m.ticking = true
		cmds = append(cmds, m.after(clockTick, clockMsg{}))
	}
	if m.pollAgain {
		m.pollAgain, m.polling = false, true
		cmds = append(cmds, m.pollCmd())
	} else {
		m.pollGen++
		cmds = append(cmds, m.after(m.poller.Interval(msg.view), pollMsg{gen: m.pollGen}))
	}
	return m, tea.Batch(cmds...)
}

func (m appModel) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k == "ctrl+c" {
		cmd := m.quit()
		return m, cmd
	}
	if m.layout().header == 0 {
		// The screen shows only "terminal too small": no key may act on what
		// cannot be seen. q quits, and esc cancels an open dialog, input or
		// help; a dialog stays open, unconfirmable, until the size is restored.
		dialog := m.confirm != nil || m.scale != nil || m.resources != nil || m.remove != nil || m.form != nil || m.del != nil || m.publish != nil
		switch {
		case k == "esc" && (dialog || m.input != nil || m.help):
		case k == "q" && !dialog && m.input == nil:
			cmd := m.quit()
			return m, cmd
		default:
			return m, nil
		}
	}
	m.floor.SetNotice("", false)
	if m.confirm != nil {
		return m.handleConfirmKey(msg)
	}
	if m.scale != nil {
		return m.handleScaleKey(msg)
	}
	if m.resources != nil {
		return m.handleResourcesKey(msg)
	}
	if m.remove != nil {
		return m.handleRemoveKey(msg)
	}
	if m.form != nil {
		return m.handleFormKey(msg)
	}
	if m.del != nil {
		return m.handleDeleteKey(msg)
	}
	if m.publish != nil {
		return m.handlePublishKey(msg)
	}
	if m.input != nil {
		return m.handleInputKey(msg)
	}
	if m.help {
		switch k {
		case "q":
			cmd := m.quit()
			return m, cmd
		case "?", "esc":
			m.help = false
		}
		return m, nil
	}
	if m.viewer != nil {
		return m.handleViewerKey(k)
	}
	if k == "F" {
		k = "shift+f" // as k9s writes it
	}
	if m.screen == screenFloor && countStopKeys[k] {
		if g, ok := m.floor.SelectedGroup(); ok {
			// A count stands for many actors and draws none of them: act on
			// one only after picking it from the list.
			cmd := m.setNotice(fmt.Sprintf("%d actors here; press enter to list and pick one", g.n), false)
			return m, cmd
		}
		if _, ok := m.floor.Selected(); !ok {
			// No actor is drawn as selected, so there is none to act on.
			cmd := m.setNotice("no actor is selected", false)
			return m, cmd
		}
	}
	if m.screen == screenPulse && k == "ctrl+d" {
		// The Pulse shows counts: there is nothing on it to delete.
		cmd := m.setNotice(noticeTablesFirst, false)
		return m, cmd
	}
	if m.screen == screenPulse && countStopKeys[k] {
		// The Pulse shows counts, not actors: there is none to act on.
		cmd := m.setNotice(pulsePickNotice, false)
		return m, cmd
	}
	var cmd tea.Cmd
	switch k {
	case "q":
		cmd := m.quit()
		return m, cmd
	case "p":
		m.goPulse()
	case "tab", "shift+tab":
		if m.screen == screenPulse {
			m.pulse.Cycle(map[string]int{"tab": 1, "shift+tab": -1}[k])
		}
	case "?":
		m.help = !m.help
	case ":":
		m.input = &inputModel{kind: inputCommand, hist: len(m.cmdHistory)}
	case "/":
		m.input = &inputModel{kind: inputFilter, text: m.filter}
	case "0":
		cmd = m.setScope("")
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		// The same path as 0 and :atespace, for the header's numbered list.
		if names := m.atespaceNames(); names != nil {
			if i := int(k[0] - '1'); i < len(names) {
				cmd = m.setScope(names[i])
			}
		}
	case "left", "h":
		switch m.screen {
		case screenFloor:
			m.floor.Move(-1, 0)
		case screenPulse:
			m.pulse.Move(-1, 0)
		}
	case "right":
		switch m.screen {
		case screenFloor:
			m.floor.Move(1, 0)
		case screenPulse:
			m.pulse.Move(1, 0)
		}
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "a", "w", "t", "s", "o", "g":
		// One-key shortcuts for the :actors, :workers, :templates,
		// :atespaces, :pools and :tags commands.
		cmd = m.runCommand(map[string]string{"a": "actors", "w": "workers", "t": "templates", "s": "atespaces", "o": "pools", "g": "tags"}[k])
	case "l":
		cmd = m.openLogs()
	case "y":
		cmd = m.openYAML()
	case "e":
		cmd = m.startEdit()
	case "x":
		cmd = m.policyKey()
	case "shift+f":
		cmd = m.forwardKey()
	case "+", "-", "=":
		cmd = m.scaleKey(k)
	case "ctrl+d":
		cmd = m.deleteKey()
	case "n":
		cmd = m.newKey()
	case "enter":
		cmd = m.enter()
	case "esc":
		switch m.screen {
		case screenFloor:
			m.floor.ClearMarks()
		case screenPulse:
			if m.filter != "" {
				m.filter = ""
				m.applyView()
			}
		default:
			m.goBack()
		}
	case "ctrl+s", "r", "v", "space":
		if m.screen == screenFloor || m.onActorsTable() {
			return m.handleAction(k)
		}
	}
	return m, cmd
}

// pulsePickNotice answers an actor key on the Pulse.
const pulsePickNotice = "pick an actor first: press a"

// countStopKeys are the actor keys refused while the Floor's selection is a
// count stop (a collapsed shelf row or a box in count density), and always
// on the Pulse.
var countStopKeys = map[string]bool{"ctrl+s": true, "r": true, "v": true, "space": true, "l": true, "y": true, "e": true, "ctrl+d": true, "x": true, "shift+f": true}

// handleViewerKey handles a key while a full-screen YAML or logs view is
// open: it scrolls, follows or closes the view; other keys do nothing.
func (m appModel) handleViewerKey(k string) (tea.Model, tea.Cmd) {
	v, rows := m.viewer, m.viewerRows()
	if v.mode == viewLogs {
		return m.handleLogsKey(k)
	}
	switch k {
	case "q":
		cmd := m.quit()
		return m, cmd
	case "?":
		m.help = true
	case "esc":
		m.viewer = nil // the screen below is as it was left
	case "up", "k", "down", "j":
		v.Scroll(map[string]int{"up": -1, "k": -1, "down": 1, "j": 1}[k], rows)
	case "pgup", "pgdown":
		v.ScrollPages(map[string]int{"pgup": -1, "pgdown": 1}[k], rows)
	case "e":
		if v.mode == viewYAML {
			cmd := m.startEdit()
			return m, cmd
		}
	case "n":
		if v.policy() {
			cmd := m.newPolicy()
			return m, cmd
		}
	case "ctrl+d":
		if v.policy() {
			cmd := m.deletePolicy()
			return m, cmd
		}
	}
	return m, nil
}

// handleInputKey sends a key to the open command bar or filter input, which
// captures every key but ctrl+c.
func (m appModel) handleInputKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	in := *m.input
	k := msg.String()
	if in.kind == inputCommand {
		switch k {
		case "enter":
			m.input = nil
			if t := strings.TrimSpace(in.text); t != "" && (len(m.cmdHistory) == 0 || m.cmdHistory[len(m.cmdHistory)-1] != t) {
				m.cmdHistory = append(m.cmdHistory, t)
			}
			cmd := m.runCommand(in.text)
			return m, cmd
		case "backspace":
			if in.text == "" {
				m.input = nil // as k9s: backspace on an empty prompt closes it
				return m, nil
			}
		case "tab", "right":
			if full := completion(in.text, m.atespaceNames()); full != "" {
				in.text = full
			}
			m.input = &in
			return m, nil
		case "up", "down":
			m.input = m.walkHistory(in, k == "up")
			return m, nil
		case "ctrl+u":
			in.text = ""
			m.input = &in
			return m, nil
		case "ctrl+w":
			in.text = deleteWord(in.text)
			m.input = &in
			return m, nil
		}
	}
	switch k {
	case "esc":
		m.input = nil
		if in.kind == inputFilter {
			m.filter = ""
			m.applyView()
		}
		return m, nil
	case "enter":
		m.input = nil
		return m, nil
	case "backspace":
		if r := []rune(in.text); len(r) > 0 {
			in.text = string(r[:len(r)-1])
		}
	case "space":
		in.text += " "
	default:
		in.text += msg.Text
	}
	if in.kind == inputCommand {
		in.hist = len(m.cmdHistory) // typing leaves the history
	}
	m.input = &in
	if in.kind == inputFilter && in.text != m.filter {
		m.filter = in.text
		m.applyView()
	}
	return m, nil
}

// walkHistory shows the previous (up) or next command of this session in
// the command bar; past the newest it shows what was being typed.
func (m appModel) walkHistory(in inputModel, up bool) *inputModel {
	n := len(m.cmdHistory)
	if in.hist > n || in.hist < 0 {
		in.hist = n
	}
	switch {
	case up && in.hist > 0:
		if in.hist == n {
			in.draft = in.text
		}
		in.hist--
		in.text = m.cmdHistory[in.hist]
	case !up && in.hist < n:
		in.hist++
		in.text = in.draft
		if in.hist < n {
			in.text = m.cmdHistory[in.hist]
		}
	}
	return &in
}

// commandSuggestion is the dimmed completion the open command bar shows.
func (m appModel) commandSuggestion() string {
	if m.input == nil || m.input.kind != inputCommand {
		return ""
	}
	return suggestion(m.input.text, m.atespaceNames())
}

// runCommand runs a command bar line.
func (m *appModel) runCommand(text string) tea.Cmd {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	line, err := parseCommand(text)
	if err != nil {
		return m.setNotice(Clean(err.Error()), false)
	}
	var scope tea.Cmd
	if line.hasArg {
		// ":actors <atespace>" as k9s's ":pods <namespace>": scope, then list.
		scope = m.setScope(line.arg)
	}
	switch line.cmd {
	case "q":
		return m.quit()
	case "floor":
		m.goFloor()
	case "pulse":
		m.goPulse()
	case "actors":
		if !m.onActorsTable() || m.table.workerKey != "" || m.table.shelf != "" || m.table.template != "" || m.table.state != "" {
			m.openActors("")
		}
	case "workers":
		if m.screen != screenTable || m.table.res != resWorkers || m.table.pool != "" {
			m.openTable(newTable(resWorkers))
		}
	case "pools":
		if m.screen != screenTable || m.table.res != resPools {
			m.openTable(newTable(resPools))
		}
	case "templates":
		if m.screen != screenTable || m.table.res != resTemplates {
			m.openTable(newTable(resTemplates))
		}
	case "atespaces":
		if m.screen != screenTable || m.table.res != resAtespaces {
			m.openTable(newTable(resAtespaces))
		}
	case "tags":
		if m.screen != screenTable || m.table.res != resTags {
			m.openTable(newTable(resTags))
		}
	case "access":
		m.openView(viewYAML, substrate.KindAccessPolicy, substrate.Ref{})
	case "portforwards":
		if m.screen != screenTable || m.table.res != resForwards {
			m.openTable(newTable(resForwards))
		}
	}
	return scope
}

// onActorsTable reports whether the actors table is shown.
func (m appModel) onActorsTable() bool {
	return m.screen == screenTable && m.table.res == resActors
}

// selectedActor is the actor the action keys act on.
func (m appModel) selectedActor() (substrate.Actor, bool) {
	if m.screen == screenTable {
		return m.table.SelectedActor()
	}
	return m.floor.Selected()
}

func (m *appModel) move(d int) {
	switch m.screen {
	case screenFloor:
		m.floor.Move(0, d)
	case screenPulse:
		m.pulse.Move(0, d)
	default:
		m.table.Move(d)
	}
}

// applyView passes the view, with the port forwards as of now, and the
// current filter to the screens.
func (m *appModel) applyView() {
	m.view.Forwards = m.fwds.List()
	floorFilter := ""
	if m.screen == screenFloor {
		floorFilter = m.filter
	}
	m.floor.SetView(m.view, floorFilter)
	pulseFilter := ""
	if m.screen == screenPulse {
		pulseFilter = m.filter
	}
	m.pulse.SetView(m.view, pulseFilter)
	if m.screen == screenTable {
		m.table.SetView(m.view, m.filter, m.table.workerKey)
	}
	if m.viewer != nil {
		m.viewer.SetView(m.view)
	}
}

// openTable shows t, keeping the table on screen (if any) for Esc.
func (m *appModel) openTable(t tableModel) {
	if m.screen == screenTable {
		m.back = append(m.back, m.table)
	}
	t.theme, t.marked = m.theme, m.floor.IsMarked
	m.screen, m.table, m.filter = screenTable, t, ""
	m.applyView()
}

// openActors opens the actors table limited to workerKey (when set),
// selecting the Floor's selected actor when coming from the Floor.
func (m *appModel) openActors(workerKey string) {
	sel, ok := m.floor.Selected()
	fromFloor := m.screen == screenFloor
	t := newTable(resActors)
	t.workerKey = workerKey
	m.openTable(t)
	if fromFloor && ok {
		m.table.Select(sel.Ref.String())
	}
}

// goBack returns to the previous table, or to the screen the first table
// was opened from: the Pulse or the Floor.
func (m *appModel) goBack() {
	if n := len(m.back); n > 0 {
		m.table, m.back = m.back[n-1], m.back[:n-1]
	} else {
		m.screen = m.base
	}
	m.filter = ""
	m.applyView()
}

func (m *appModel) goFloor() {
	m.screen, m.base, m.back, m.filter = screenFloor, screenFloor, nil, ""
	m.applyView()
}

// goBase returns to the Pulse or the Floor, whichever the tables were
// opened from.
func (m *appModel) goBase() {
	if m.base == screenFloor {
		m.goFloor()
	} else {
		m.goPulse()
	}
}

func (m *appModel) goPulse() {
	m.screen, m.base, m.back, m.filter = screenPulse, screenPulse, nil, ""
	m.applyView()
}

// enter opens what the selection points at.
func (m *appModel) enter() tea.Cmd {
	switch {
	case m.screen == screenPulse:
		return m.drillPulse()
	case m.screen == screenFloor:
		if key, ok := m.floor.CountsWorker(); ok {
			m.openActors(key)
		} else if g, ok := m.floor.SelectedGroup(); ok {
			t := newTable(resActors)
			t.shelf = g.label
			m.openTable(t)
		} else if _, ok := m.floor.Selected(); ok {
			m.openActors("")
		}
	case m.table.res == resWorkers:
		if r, ok := m.table.selectedRow(); ok {
			m.openActors(r.key)
		}
	case m.table.res == resTemplates:
		if r, ok := m.table.selectedRow(); ok {
			t := newTable(resActors)
			t.template = r.key
			m.openTable(t)
		}
	case m.table.res == resAtespaces:
		if r, ok := m.table.selectedRow(); ok {
			m.goBase()
			return m.setScope(r.key)
		}
	case m.table.res == resPools:
		if r, ok := m.table.selectedRow(); ok {
			t := newTable(resWorkers)
			t.pool = r.key
			m.openTable(t)
		}
	}
	return nil
}

// drillPulse opens what the Pulse's focused panel and row stand for, as
// enter on a k9s Pulse does.
func (m *appModel) drillPulse() tea.Cmd {
	tg, ok := m.pulse.Target()
	if !ok {
		return nil
	}
	switch tg.panel {
	case panelActors:
		t := newTable(resActors)
		t.state = tg.key
		m.openTable(t)
	case panelWorkers, panelCapacity:
		m.openTable(newTable(resWorkers))
	case panelAtespaces:
		cmd := m.setScope(tg.key)
		m.openActors("")
		return cmd
	case panelTemplates:
		t := newTable(resActors)
		t.template = tg.key
		m.openTable(t)
	case panelBusiest:
		m.openActors(tg.key)
	case panelChanges:
		present := false
		for _, a := range m.view.Actors.Items {
			present = present || a.Ref == tg.ref
		}
		if !present {
			return m.setNotice(Clean(tg.ref.String())+" is gone", false)
		}
		m.openActors("")
		m.table.Select(tg.ref.String())
	}
	return nil
}

// quit stops the log stream, closes every port forward and quits.
func (m *appModel) quit() tea.Cmd {
	m.quitting = true
	m.stopLogs()
	m.fwds.CloseAll()
	return tea.Quit
}

// logsShown reports whether the full-screen logs view is open.
func (m appModel) logsShown() bool {
	return m.viewer != nil && m.viewer.mode == viewLogs
}

// openView opens a full-screen view of an object over the current screen.
func (m *appModel) openView(mode viewerMode, kind substrate.Kind, ref substrate.Ref) {
	v := newViewer(mode, kind, ref, m.theme)
	v.noLogs = m.cfg.Logs == nil
	v.SetView(m.view)
	m.viewer = v
}

// openLogs shows the selected actor's logs full screen and starts its
// stream; the actor must be RUNNING.
func (m *appModel) openLogs() tea.Cmd {
	sel, ok := m.selectedActor()
	if !ok {
		return nil
	}
	if allowed, why := Allowed(ActLogs, sel.State); !allowed {
		return m.setNotice(whyNot(why, sel), false)
	}
	m.stopLogs() // syncLogs starts a fresh stream
	m.openView(viewLogs, substrate.KindActor, sel.Ref)
	return nil
}

// yamlTarget is what y shows: the selected actor on the Floor and the
// actors table, the highlighted row on the other tables.
func (m appModel) yamlTarget() (substrate.Kind, substrate.Ref, bool) {
	if m.screen == screenFloor {
		a, ok := m.floor.Selected()
		return substrate.KindActor, a.Ref, ok
	}
	if m.table.res == resForwards {
		return 0, substrate.Ref{}, false // a forward is kates's own, with no YAML
	}
	r, ok := m.table.selectedRow()
	kind := map[resource]substrate.Kind{
		resActors: substrate.KindActor, resTemplates: substrate.KindTemplate,
		resWorkers: substrate.KindWorker, resAtespaces: substrate.KindAtespace,
		resPools: substrate.KindPool, resTags: substrate.KindTag,
	}[m.table.res]
	return kind, r.ref, ok
}

// openYAML shows the YAML of what y points at, full screen.
func (m *appModel) openYAML() tea.Cmd {
	kind, ref, ok := m.yamlTarget()
	if !ok {
		return nil
	}
	m.openView(viewYAML, kind, ref)
	return nil
}

// syncLogs runs a log stream exactly while the logs view is open for a
// RUNNING actor: it cancels the stream when the view closes or the scope
// changes, and starts one when the view needs it. A stream that ended is
// restarted, after a separator line, only when a view shows its actor going
// from not RUNNING to RUNNING, or when l is pressed.
func (m *appModel) syncLogs() tea.Cmd {
	shown := m.logsShown() && m.viewer.hasActor && !m.scopeLoading() && !m.quitting
	if m.logOn && (!shown || m.viewer.ref != m.logRef) {
		m.stopLogs()
	}
	if !m.logsShown() {
		return nil
	}
	a, ok := m.viewer.actor, m.viewer.hasActor
	wasRef, wasState := m.seenRef, m.seenState
	if ok {
		m.seenRef, m.seenState = a.Ref, a.State
	}
	if !shown || m.cfg.Logs == nil || !ok || a.State != substrate.StateRunning {
		return nil
	}
	switch {
	case !m.logOn:
		m.viewer.resetLogs()
	case !m.logLive && wasRef == a.Ref && wasState != substrate.StateRunning:
		m.viewer.noteLog("— stream restarted —")
	default:
		return nil
	}
	m.logSeq++
	ctx, cancel := context.WithCancel(m.ctx)
	m.logOn, m.logLive, m.logRef, m.logCtx, m.logCancel = true, true, a.Ref, ctx, cancel
	src, seq, filter := m.cfg.Logs, m.logSeq, m.viewer.logFilter
	return func() tea.Msg {
		ch, err := src.ActorLogs(ctx, a, filter)
		return logStartedMsg{seq: seq, ch: ch, err: err}
	}
}

// endLogs releases a stream that ended; the view keeps its lines.
func (m *appModel) endLogs() {
	if m.logCancel != nil {
		m.logCancel()
	}
	m.logLive, m.logCtx, m.logCancel, m.logCh = false, nil, nil, nil
}

// stopLogs cancels the log stream; messages it still delivers are dropped.
func (m *appModel) stopLogs() {
	if m.logCancel != nil {
		m.logCancel()
	}
	m.logSeq++
	m.logOn, m.logLive, m.logCtx, m.logCancel, m.logCh = false, false, nil, nil, nil
}

func (m appModel) handleLogStarted(msg logStartedMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.logSeq || !m.logsShown() {
		return m, nil
	}
	if msg.err != nil {
		m.viewer.appendLog(substrate.LogLine{Err: msg.err})
		m.endLogs()
		return m, nil
	}
	m.logCh = msg.ch
	return m, m.readLogs(m.logCtx, m.logCh, msg.seq)
}

func (m appModel) handleLogBatch(msg logBatchMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.logSeq || !m.logsShown() {
		return m, nil
	}
	for _, l := range msg.lines {
		m.viewer.appendLog(l)
	}
	if msg.closed {
		if !m.viewer.logEnded() {
			m.viewer.appendLog(substrate.LogLine{Err: errStreamClosed})
		}
		m.endLogs()
		return m, nil
	}
	return m, m.readLogs(m.logCtx, m.logCh, msg.seq)
}

// readLogs waits for the next line of ch, then takes the lines already
// waiting, up to logBatch, so a chatty stream costs one message per batch.
func readLogs(ctx context.Context, ch <-chan substrate.LogLine, seq int) tea.Cmd {
	return func() tea.Msg {
		var lines []substrate.LogLine
		select {
		case l, ok := <-ch:
			if !ok {
				return logBatchMsg{seq: seq, closed: true}
			}
			lines = append(lines, l)
		case <-ctx.Done():
			return logBatchMsg{seq: seq, closed: true}
		}
		for len(lines) < logBatch {
			select {
			case l, ok := <-ch:
				if !ok {
					return logBatchMsg{seq: seq, lines: lines, closed: true}
				}
				lines = append(lines, l)
			default:
				return logBatchMsg{seq: seq, lines: lines}
			}
		}
		return logBatchMsg{seq: seq, lines: lines}
	}
}

// setScope scopes actors to one atespace ("" = all) and polls at once.
func (m *appModel) setScope(atespace string) tea.Cmd {
	if atespace == m.cfg.Atespace {
		return nil
	}
	m.cfg.Atespace = atespace
	m.poller.SetAtespace(atespace)
	// Drop the old scope's actors and marks; every screen shows a loading
	// state until a view for the new scope arrives.
	m.view.Actors = substrate.Part[substrate.Actor]{}
	m.hist.Reset(atespace) // the graphs and changes start again for the new scope
	m.floor.ClearMarks()
	m.applyView()
	return m.pollNow()
}

// scopeLoading reports whether the scope changed and no view for the new
// scope has arrived yet.
func (m appModel) scopeLoading() bool {
	return m.hasView && m.view.Atespace != m.cfg.Atespace
}

// visibleMarked returns the marked actors among the current screen's rows,
// after its filter and any worker limit.
func (m appModel) visibleMarked() []substrate.Actor {
	if m.screen == screenFloor {
		return m.floor.VisibleMarked()
	}
	var out []substrate.Actor
	for _, r := range m.table.rows {
		if m.table.res == resActors && m.floor.IsMarked(r.actor.Ref) {
			out = append(out, r.actor)
		}
	}
	return out
}

// describeIfNeeded fetches the YAML view's object when the view has no
// current YAML for it and no request for it is under way.
func (m *appModel) describeIfNeeded() tea.Cmd {
	v := m.viewer
	if v == nil || !v.needsDescribe() {
		return nil
	}
	if m.descPending && m.descVer == v.ver {
		return nil
	}
	m.descSeq++ // a result of any earlier request is now dropped
	m.descPending, m.descVer = true, v.ver
	c, pools, ctx, seq, ver, kind, ref := m.cfg.Client, m.cfg.Pools, m.ctx, m.descSeq, v.ver, v.kind, v.ref
	return func() tea.Msg {
		var text string
		var err error
		ok := true
		switch {
		case kind == substrate.KindEgressPolicy:
			text, ok, err = c.GetEgressPolicy(ctx, ref)
		case kind == substrate.KindAccessPolicy:
			text, ok, err = c.GetAccessPolicy(ctx, ref.Name)
		case kind != substrate.KindPool:
			text, err = c.Describe(ctx, kind, ref)
		case pools == nil:
			err = errNoPools
		default:
			// A pool's ref is its namespace and name.
			text, err = pools.DescribePool(ctx, ref.Atespace, ref.Name)
		}
		return describeMsg{seq: seq, ver: ver, text: text, err: err, none: !ok}
	}
}

// handleAction handles the mutating keys on the Floor and the actors table.
func (m appModel) handleAction(k string) (tea.Model, tea.Cmd) {
	if m.cfg.ReadOnly {
		cmd := m.setNotice("read-only mode", false)
		return m, cmd
	}
	if k == "ctrl+s" {
		if all := m.floor.Marked(); len(all) > 0 {
			// Only marks the operator can see are acted on.
			visible := m.visibleMarked()
			if len(visible) == 0 {
				cmd := m.setNotice("marked actors are hidden; clear the filter or press esc to clear marks", false)
				return m, cmd
			}
			targets := suspendable(visible)
			if len(targets) == 0 {
				cmd := m.setNotice("no marked actor can be suspended", false)
				return m, cmd
			}
			c := newConfirm(ActSuspend, targets)
			c.hidden = len(all) - len(visible)
			m.confirm = &c
			return m, nil
		}
	}
	sel, ok := m.selectedActor()
	if !ok {
		return m, nil
	}
	if k == "space" {
		m.floor.ToggleMark(sel.Ref)
		return m, nil
	}
	a := map[string]Action{"ctrl+s": ActSuspend, "r": ActResume, "v": ActRevert}[k]
	if ok, why := Allowed(a, sel.State); !ok {
		cmd := m.setNotice(whyNot(why, sel), false)
		return m, cmd
	}
	if a == ActResume {
		cmd := m.startAction(a, []substrate.Ref{sel.Ref}, substrate.SuspendAsync)
		return m, cmd
	}
	c := newConfirm(a, []substrate.Actor{sel})
	m.confirm = &c
	return m, nil
}

// handleConfirmKey sends a key to the open prompt, which captures every key.
func (m appModel) handleConfirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	c, res := m.confirm.Update(msg)
	switch res {
	case resultPending:
		m.confirm = &c
		return m, nil
	case resultCancelled:
		m.confirm = nil
		return m, nil
	}
	m.confirm = nil
	if all := m.floor.Marked(); c.action == ActSuspend && len(all) > 0 {
		// A suspend with marks acted on the visible ones: keep its targets
		// marked, and unmark each one that succeeds when the result arrives.
		// Hidden marks were not acted on and stay marked.
		keep := c.Targets()
		visible := map[substrate.Ref]bool{}
		for _, a := range m.visibleMarked() {
			visible[a.Ref] = true
		}
		for _, a := range all {
			if !visible[a.Ref] {
				keep = append(keep, a.Ref)
			}
		}
		m.floor.SetMarks(keep)
	}
	cmd := m.startAction(c.action, c.Targets(), c.mode)
	return m, cmd
}

// startAction shows that the action is under way, "suspending
// support/frontend-0…", and returns the command that runs it; a suspend runs
// in mode. The notice does not expire: the result notice replaces it when
// the server answers.
func (m *appModel) startAction(a Action, refs []substrate.Ref, mode substrate.SuspendMode) tea.Cmd {
	m.noticeSeq++
	m.floor.SetNotice(progressNotice(a, refs), false)
	return runAction(m.cfg.Client, a, refs, mode)
}

func (m appModel) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "kates"
	return v
}

// render returns the full screen as text: exactly height lines, none wider
// than width.
func (m appModel) render() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	f := m.drawLayout()
	if f.header == 0 {
		return Truncate("terminal too small (need 60x12)", m.width)
	}
	var lines []string
	switch {
	case f.full:
	case f.header == 1:
		lines = append(lines, m.header(m.width))
	default:
		lines = append(lines, strings.Split(renderHeader(m.theme, m.frameInfo(), m.hints(), m.width), "\n")...)
	}
	if f.prompt > 0 {
		lines = append(lines, m.input.Render(m.theme, m.width, m.commandSuggestion()))
	}
	lines = append(lines, strings.Split(renderPanel(m.theme, m.panelTitle(), m.panelBody(m.width-2, f.inner()), m.width, f.panel), "\n")...)
	if f.hints > 0 {
		lines = append(lines, renderHintLine(m.theme, m.hints(), m.width))
	}
	if !f.full {
		lines = append(lines, renderCrumbs(m.theme, m.crumbs(), m.width))
	}
	lines = append(lines, m.noticeLine(m.width))
	switch {
	case m.confirm != nil:
		title, body := m.confirm.Dialog()
		lines = overlayDialog(m.theme, lines, title, body, m.width, m.height)
	case m.scale != nil:
		title, body := m.scale.Dialog()
		lines = overlayDialog(m.theme, lines, title, body, m.width, m.height)
	case m.resources != nil:
		title, body := m.resources.Dialog()
		lines = overlayDialog(m.theme, lines, title, body, m.width, m.height)
	case m.remove != nil:
		title, body := m.remove.Dialog()
		lines = overlayDialog(m.theme, lines, title, body, m.width, m.height)
	case m.form != nil:
		title, body := m.form.Dialog()
		lines = overlayDialog(m.theme, lines, title, body, m.width, m.height)
	case m.del != nil:
		title, body := m.del.Dialog()
		lines = overlayDialog(m.theme, lines, title, body, m.width, m.height)
	case m.publish != nil:
		title, body := m.publish.Dialog()
		lines = overlayDialog(m.theme, lines, title, body, m.width, m.height)
	case m.help:
		lines = overlayDialog(m.theme, lines, helpTitle, helpBody(), m.width, m.height)
	}
	return strings.Join(lines, "\n")
}

// layout is the frame's row budget for the current screen size, as the
// screens under a view are laid out.
func (m appModel) layout() frame { return frameLayout(m.width, m.height, m.input != nil) }

// drawLayout is the row budget render draws with: layout, or the whole
// terminal for a logs view in full screen.
func (m appModel) drawLayout() frame {
	f := m.layout()
	if m.logsShown() && m.viewer.logFull {
		f = f.fullScreen(m.height)
	}
	return f
}

// viewerRows is how many lines a full-screen view shows with the current
// screen size: the layout render uses, computed without rendering.
func (m appModel) viewerRows() int { return m.drawLayout().inner() }

// logPane is the logs view's size for its lines: the panel's inner width,
// and its height under the indicator bar.
func (m appModel) logPane() (width, height int) {
	return max(m.width-2, 1), max(m.viewerRows()-1, 1)
}

// panelBody is what the panel shows, in width×height cells.
func (m appModel) panelBody(width, height int) string {
	switch {
	case !m.hasView:
		return Truncate("connecting…", width)
	case m.scopeLoading():
		return Truncate("loading "+m.scopeName()+"…", width)
	case m.viewer != nil:
		return m.viewer.Render(width, height)
	case m.screen == screenTable:
		return m.table.Render(width, height)
	case m.screen == screenPulse:
		return m.pulse.Render(width, height, m.now())
	}
	return m.floor.Render(width, height)
}

// scopeName is the scope for display: the cleaned atespace, or "all".
func (m appModel) scopeName() string {
	if s := Clean(m.cfg.Atespace); s != "" {
		return s
	}
	return "all"
}

// panelTitle is the panel's title for the current screen.
func (m appModel) panelTitle() string {
	if m.viewer != nil {
		return m.viewer.Title()
	}
	if m.screen == screenFloor {
		return panelTitle("floor", m.scopeName(), len(m.floor.order), m.filter)
	}
	if m.screen == screenPulse {
		s := "pulse(" + m.scopeName() + ")"
		if f := Clean(m.filter); f != "" {
			s += " </" + f + ">"
		}
		return s
	}
	if m.table.res == resActors {
		return panelTitle("actors", m.scopeName(), len(m.table.rows), m.filter)
	}
	return panelTitle(m.table.res.String(), "", len(m.table.rows), m.filter)
}

// crumbs is the navigation stack: the Pulse or the Floor, then each table
// Esc returns to.
func (m appModel) crumbs() []string {
	out := []string{m.base.String()}
	if m.screen == screenTable {
		out = append(out, m.tableCrumbs()...)
	}
	if m.viewer != nil {
		out = append(out, m.viewer.word())
	}
	return out
}

// tableCrumbs are the crumbs of the tables Esc returns to, then the shown one.
func (m appModel) tableCrumbs() []string {
	var out []string
	for _, t := range append(append([]tableModel(nil), m.back...), m.table) {
		c := t.res.String()
		if t.res == resActors && t.workerKey != "" {
			c += " " + t.workerKey
		}
		if t.res == resActors && t.shelf != "" {
			c += " " + t.shelf
		}
		if t.res == resActors && t.template != "" {
			c += " " + t.template
		}
		if t.res == resActors && t.state != "" {
			c += " " + strings.ToLower(t.state)
		}
		if t.res == resWorkers && t.pool != "" {
			c += " " + Clean(t.pool)
		}
		out = append(out, c)
	}
	return out
}

// noticeLine is the notice row, red for errors.
func (m appModel) noticeLine(width int) string {
	if m.floor.notice == "" {
		return ""
	}
	st := m.theme.yellow
	if m.floor.noticeErr {
		st = m.theme.red
	}
	return st.Render(Truncate(m.floor.notice, width))
}

// atespaceNames is the sorted atespace list of the latest view, or nil when
// atespaces could not be listed.
func (m appModel) atespaceNames() []string {
	v := m.view.Atespaces
	if !m.hasView || (v.Err != nil && len(v.Items) == 0) {
		return nil
	}
	names := make([]string, 0, len(v.Items))
	for _, a := range v.Items {
		names = append(names, a.Name)
	}
	sort.Strings(names)
	return names
}

// frameInfo is what the header shows.
func (m appModel) frameInfo() frameInfo {
	info := frameInfo{
		Context:   m.cfg.Context,
		Atespace:  m.cfg.Atespace,
		ReadOnly:  m.cfg.ReadOnly,
		Preview:   m.cfg.Preview,
		Version:   version.Version,
		Substrate: version.Substrate,
		Counts:    m.counts(),
		Status:    m.status(),
		Marked:    len(m.floor.Marked()),
		Forwards:  listening(m.view.Forwards),
		Atespaces: m.atespaceNames(),
	}
	if m.cfg.Client != nil {
		info.Identity = m.cfg.Client.Identity()
	}
	return info
}

// hints are the key hints for the current screen, each dimmed when its key
// does nothing now.
func (m appModel) hints() []hint {
	end := []hint{{"?", "Help", true}, {"q", "Quit", true}}
	if v := m.viewer; v != nil {
		var hs []hint
		if v.mode == viewLogs {
			live := !v.noLogs && v.hasActor
			hs = []hint{{"s", "Autoscroll", live}, {"w", "Wrap", live}, {"t", "Timestamps", live},
				{"f", "FullScreen", live}, {"↑↓ pgup/pgdn", "Scroll", live}, {"←→", "Sideways", live && !v.logWrap},
				{"0/1", "Tail/Head", live}, {"2-6", "1m 5m 15m 30m 1h", live},
				{"m", "Mark", live}, {"c", "Copy", live}, {"shift+c", "Clear", live}, {"ctrl+s", "Save", live},
				{"shift+s", "Source", live}, {"shift+n", "Container", live && v.logFilter.Source != substrate.LogLifecycle}}
		} else {
			hs = []hint{{"↑↓ pgup/pgdn", "Scroll", v.loaded && v.err == nil && !v.missing}}
			switch v.kind {
			case substrate.KindEgressPolicy, substrate.KindAccessPolicy:
				ok := v.loaded && v.err == nil
				global := v.kind == substrate.KindAccessPolicy && v.ref.Name == ""
				hs = append(hs, hint{"e", "Edit", !m.cfg.ReadOnly && ok && !v.missing},
					hint{"n", "New", !m.cfg.ReadOnly && ok && v.missing},
					hint{"ctrl+d", "Delete", !m.cfg.ReadOnly && ok && !v.missing && !global})
			case substrate.KindActor:
				hs = append(hs, hint{"e", "Edit", !m.cfg.ReadOnly})
			case substrate.KindPool:
				hs = append(hs, hint{"e", "Resources", !m.cfg.ReadOnly})
			}
		}
		return append(append(hs, hint{"esc", "Back", true}), end...)
	}
	tail := []hint{{"a", "Actors", true}, {"w", "Workers", true}, {"t", "Templates", true}, {"s", "Atespaces", true}, {"o", "Pools", true}, {"g", "Tags", true}, {"/", "Filter", true}, {":", "Command", true}}
	switch {
	case m.screen == screenPulse:
		// Navigation first, so a narrow hint line keeps it; the actor keys
		// are dimmed: the Pulse has no actor to act on.
		_, ok := m.pulse.Target()
		hs := []hint{{"enter", "Open", ok}, {"tab", "Panel", true}}
		hs = append(hs, tail...)
		// x and shift+f are left out: they too need an actor, and the
		// header keeps its logo.
		acts := actionHints(substrate.Actor{}, false, nil, m.cfg.ReadOnly)
		hs = append(hs, slices.DeleteFunc(acts, func(h hint) bool { return h.Key == "x" || h.Key == "shift+f" })...)
		return append(hs, end...)
	case m.screen == screenFloor:
		sel, ok := m.floor.Selected()
		marked := m.floor.VisibleMarked()
		open := ok
		if _, count := m.floor.SelectedGroup(); count {
			// No single actor is selected: only enter (list them) does anything.
			sel, ok, marked, open = substrate.Actor{}, false, nil, true
		}
		hs := append(actionHints(sel, ok, marked, m.cfg.ReadOnly), hint{"enter", "Open", open})
		hs = append(append(hs, tail...), hint{"p", "Pulse", true})
		return append(hs, end...)
	case m.table.res == resActors:
		sel, ok := m.table.SelectedActor()
		hs := append(actionHints(sel, ok, m.visibleMarked(), m.cfg.ReadOnly), hint{"n", "New", !m.cfg.ReadOnly}, hint{"enter", "Open", false}, hint{"esc", "Back", true})
		// Global navigation last: a crowded header drops it first, and ?
		// lists it.
		hs = append(hs, tail...)
		return append(append(hs, hint{"p", "Pulse", true}), end...)
	}
	_, ok := m.table.selectedRow()
	var hs []hint
	switch m.table.res {
	case resWorkers:
		hs = []hint{{"enter", "Actors", ok}, {"y", "YAML", ok}, {"ctrl+d", "Delete", ok && !m.cfg.ReadOnly}}
	case resTemplates:
		hs = []hint{{"enter", "Actors", ok}, {"y", "YAML", ok}, {"n", "New", !m.cfg.ReadOnly}, {"ctrl+d", "Delete", ok && !m.cfg.ReadOnly}}
	case resPools:
		hs = []hint{{"enter", "Workers", ok}, {"y", "YAML", ok}, {"+/-", "Scale", ok && !m.cfg.ReadOnly}, {"e", "Resources", ok && !m.cfg.ReadOnly}}
	case resForwards:
		hs = []hint{{"ctrl+d", "Stop", ok}}
	case resTags:
		t, _ := m.selectedTag()
		label := "Publish"
		if t.Published {
			label = "Unpublish"
		}
		hs = []hint{{"y", "YAML", ok}, {"n", "New", !m.cfg.ReadOnly}, {"e", label, ok && t.Ready && !m.cfg.ReadOnly}, {"ctrl+d", "Delete", ok && !m.cfg.ReadOnly}}
	default:
		hs = []hint{{"enter", "Scope", ok}, {"y", "YAML", ok}, {"x", "Access", ok}, {"n", "New", !m.cfg.ReadOnly}, {"ctrl+d", "Delete", ok && !m.cfg.ReadOnly}, {"0", "All", m.cfg.Atespace != ""}}
	}
	hs = append(append(hs, hint{"esc", "Back", true}), tail...)
	return append(append(hs, hint{"p", "Pulse", true}), end...)
}

// header is the single-line header the frame collapses to on small
// terminals: breadcrumb, filter and lock on the left, refresh state and counts
// on the right.
func (m appModel) header(width int) string {
	scope := Clean(m.cfg.Atespace)
	if scope == "" {
		scope = "all"
	}
	identity := ""
	if m.cfg.Client != nil {
		identity = Clean(m.cfg.Client.Identity())
	}
	crumbs := "kates ▸ " + Clean(m.cfg.Context) + " ▸ " + scope + " ▸ as " + identity
	tags := ""
	if m.filter != "" {
		tags = "  /" + Clean(m.filter)
	}
	if n := len(m.floor.Marked()); n > 0 {
		tags += fmt.Sprintf("  %d marked", n)
	}
	if m.cfg.ReadOnly {
		tags += "  🔒 readonly"
	}
	if m.cfg.Preview {
		tags += "  preview"
	}
	if n := listening(m.view.Forwards); n > 0 {
		tags += fmt.Sprintf("  %s %d", forwardMark, n)
	}
	right := m.status() + "   " + m.counts()
	if m.screen == screenPulse && m.viewer == nil {
		right += fmt.Sprintf(" · %d workers · %d tags", len(m.view.Workers.Items), len(m.view.Tags.Items))
	}

	// When space is short the breadcrumb gives way first, so the filter, lock and
	// status stay visible.
	if room := width - lipgloss.Width(tags) - lipgloss.Width(right) - 1; lipgloss.Width(crumbs) > room {
		crumbs = Truncate(crumbs, max(room, 0))
	}
	left := crumbs + tags
	gap := max(width-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return fit(left+strings.Repeat(" ", gap)+right, width)
}

// status is the refresh indicator, replaced by the worst connection problem.
func (m appModel) status() string {
	v := m.view
	// The Substrate parts; a 401 from the metrics API is not the session's token.
	substrateErrs := []error{v.Atespaces.Err, v.Actors.Err, v.Workers.Err}
	for _, err := range substrateErrs {
		if err != nil && substrate.KindOf(err) == substrate.ErrUnauthenticated {
			return m.theme.red.Render("token expired or rejected")
		}
	}
	for _, err := range append(substrateErrs, v.Usage.Err) {
		if err != nil && substrate.KindOf(err) == substrate.ErrMismatch {
			return m.theme.red.Render("version mismatch (built for " + version.Substrate + ")")
		}
	}
	if v.Down {
		return m.theme.red.Render("disconnected")
	}
	denied := true
	for _, err := range substrateErrs {
		denied = denied && err != nil && substrate.KindOf(err) == substrate.ErrPermission
	}
	if denied {
		return m.theme.red.Render("access denied")
	}
	var oldest time.Time
	stale := false
	for _, p := range []struct {
		stale bool
		at    time.Time
	}{
		{v.Atespaces.Stale(), v.Atespaces.At},
		{v.Actors.Stale(), v.Actors.At},
		{v.Workers.Stale(), v.Workers.At},
		{v.Usage.Stale() && !metricsAbsent(v.Usage.Err), v.Usage.At},
	} {
		if !p.stale {
			continue
		}
		stale = true
		if !p.at.IsZero() && (oldest.IsZero() || p.at.Before(oldest)) {
			oldest = p.at
		}
	}
	// A view older than three refresh intervals is stale as a whole: the
	// poll after it has not returned.
	now := m.now()
	old := !v.Taken.IsZero() && now.Sub(v.Taken) > 3*m.cfg.Refresh
	if stale || old {
		s := "stale"
		since, at := oldest, v.Taken
		if old {
			at = now
			if since.IsZero() {
				since = v.Taken
			}
		}
		if !since.IsZero() && !at.IsZero() {
			s += " " + formatAge(at.Sub(since))
		}
		return m.theme.yellow.Render(s)
	}
	return "⟳ " + m.cfg.Refresh.String()
}

// errNoPools is why pools cannot be read without a pool source.
var errNoPools = &substrate.Error{Kind: substrate.ErrNotFound, Msg: "no Kubernetes client"}

// metricsAbsent reports whether err says the metrics API is not installed or
// may not be read. That is a lasting condition, not a stale view: usage shows —.
func metricsAbsent(err error) bool {
	k := substrate.KindOf(err)
	return k == substrate.ErrNotFound || k == substrate.ErrPermission
}

func (m appModel) counts() string {
	var run, susp, crash int
	for _, a := range m.view.Actors.Items {
		switch a.State {
		case substrate.StateRunning:
			run++
		case substrate.StateSuspended:
			susp++
		case substrate.StateCrashed:
			crash++
		}
	}
	return fmt.Sprintf("%d run · %d susp · %d crash", run, susp, crash)
}
