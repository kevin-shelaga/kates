package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// snapshotSteps bounds the messages one Snapshot processes, so a command
// that keeps producing work cannot hang it.
const snapshotSteps = 10000

// SnapshotTime is the fixed clock Snapshot polls with. A data source used
// for a snapshot should run on the same clock, so ages and times in the frame
// do not depend on when the snapshot is taken.
func SnapshotTime() time.Time { return time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) }

// snapshotKeys are the named keys Snapshot accepts; any other key is a
// single character or "ctrl+<char>".
var snapshotKeys = map[string]rune{
	"enter":     tea.KeyEnter,
	"esc":       tea.KeyEscape,
	"tab":       tea.KeyTab,
	"backspace": tea.KeyBackspace,
	"space":     tea.KeySpace,
	"left":      tea.KeyLeft,
	"right":     tea.KeyRight,
	"up":        tea.KeyUp,
	"down":      tea.KeyDown,
	"pgup":      tea.KeyPgUp,
	"pgdown":    tea.KeyPgDown,
}

// snapshotKey builds the key press whose String() is s.
func snapshotKey(s string) (tea.KeyPressMsg, error) {
	var k tea.Key
	r := []rune(s)
	switch {
	case snapshotKeys[s] != 0:
		k.Code = snapshotKeys[s]
	case strings.HasPrefix(s, "ctrl+") && len(r) == len("ctrl+")+1:
		k.Code, k.Mod = r[len(r)-1], tea.ModCtrl
	case len(r) == 1:
		k.Code, k.Text = r[0], s
	default:
		return tea.KeyPressMsg{}, fmt.Errorf("snapshot: unknown key %q", s)
	}
	msg := tea.KeyPressMsg(k)
	if msg.String() != s {
		return tea.KeyPressMsg{}, fmt.Errorf("snapshot: key %q reads as %q", s, msg.String())
	}
	return msg, nil
}

// Snapshot drives the UI synchronously with no terminal: it applies the size, runs the first
// poll and every command that results, feeds each key in order (running the commands each
// produces), and returns the final frame including ANSI colour sequences.
//
// Polls use SnapshotTime as the clock. Timers never fire (scheduled
// refreshes, notice expiry, the one-second clock tick), so the frame shows
// exactly one poll plus whatever the keys trigger. The header ages the view by SnapshotTime.
// A log stream delivers only the lines already waiting on its channel; the
// stream stays open, and is cancelled before Snapshot returns.
func Snapshot(cfg Config, width, height int, keys []string) (string, error) {
	return SnapshotWithHistory(cfg, width, height, keys, SnapshotHistory{})
}

// SnapshotHistory makes a snapshot poll more than once before its keys, so
// the Pulse has graphs and changes to show.
type SnapshotHistory struct {
	Polls int           // polls in all; the last is at SnapshotTime
	Every time.Duration // the time between polls
	// SetClock, when set, is called with each poll's time before it, to move
	// the data source's clock along.
	SetClock func(time.Time)
}

// SnapshotWithHistory is Snapshot after h.Polls polls h.Every apart, the
// last at SnapshotTime. The data source should read its time from
// h.SetClock.
func SnapshotWithHistory(cfg Config, width, height int, keys []string, h SnapshotHistory) (string, error) {
	presses := make([]tea.KeyPressMsg, len(keys))
	for i, k := range keys {
		p, err := snapshotKey(k)
		if err != nil {
			return "", err
		}
		presses[i] = p
	}
	polls := max(h.Polls, 1)
	now := SnapshotTime().Add(-time.Duration(polls-1) * h.Every)
	clock := func() time.Time { return now }
	setClock := func(t time.Time) {
		now = t
		if h.SetClock != nil {
			h.SetClock(t)
		}
	}
	setClock(now)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newAppModel(ctx, cfg)
	m.poller = substrate.NewPoller(m.cfg.Client, m.cfg.Metrics, substrate.PollerOptions{
		Refresh:  m.cfg.Refresh,
		Atespace: m.cfg.Atespace,
		Now:      clock,
		Pools:    m.cfg.Pools,
	})
	m.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
	m.readLogs = readWaitingLogs
	m.now = clock

	steps := 0
	var err error
	m, err = settleSnapshot(m, tea.WindowSizeMsg{Width: width, Height: height}, &steps)
	if err != nil {
		return "", err
	}
	if m, err = runSnapshot(m, m.Init(), &steps); err != nil {
		return "", err
	}
	for range polls - 1 {
		setClock(now.Add(h.Every))
		if m, err = settleSnapshot(m, viewMsg{view: m.poller.Poll(ctx)}, &steps); err != nil {
			return "", err
		}
	}
	for _, p := range presses {
		if m, err = settleSnapshot(m, p, &steps); err != nil {
			return "", err
		}
	}
	m.stopLogs()
	return m.render(), nil
}

// settleSnapshot delivers msg, then runs every command that results.
func settleSnapshot(m appModel, msg tea.Msg, steps *int) (appModel, error) {
	next, cmd := m.Update(msg)
	return runSnapshot(next.(appModel), cmd, steps)
}

// runSnapshot runs cmd and every command its messages produce, in order,
// until none is left.
func runSnapshot(m appModel, cmd tea.Cmd, steps *int) (appModel, error) {
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		if *steps++; *steps > snapshotSteps {
			return m, fmt.Errorf("snapshot: more than %d messages", snapshotSteps)
		}
		switch msg := c().(type) {
		case nil, tea.QuitMsg:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		default:
			next, cmd := m.Update(msg)
			m = next.(appModel)
			queue = append(queue, cmd)
		}
	}
	return m, nil
}

// readWaitingLogs is readLogs without the wait: it delivers the lines already
// on ch, or no message when there are none, leaving the stream open.
func readWaitingLogs(_ context.Context, ch <-chan substrate.LogLine, seq int) tea.Cmd {
	return func() tea.Msg {
		var lines []substrate.LogLine
		for len(lines) < logBatch {
			select {
			case l, ok := <-ch:
				if !ok {
					return logBatchMsg{seq: seq, lines: lines, closed: true}
				}
				lines = append(lines, l)
			default:
				if len(lines) == 0 {
					return nil
				}
				return logBatchMsg{seq: seq, lines: lines}
			}
		}
		return logBatchMsg{seq: seq, lines: lines}
	}
}
