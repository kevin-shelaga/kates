package ui

import (
	"context"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// backlog is a LogSource whose streams hold n lines already waiting.
type backlog struct{ n int }

func (b backlog) ActorLogs(ctx context.Context, a substrate.Actor, _ substrate.LogFilter) (<-chan substrate.LogLine, error) {
	ch := make(chan substrate.LogLine, b.n)
	for i := range b.n {
		ch <- substrate.LogLine{Time: SnapshotTime(), Text: a.Name + " line " + string(rune('a'+i%26))}
	}
	return ch, nil
}

func snapshotConfig(noColor bool) Config {
	c := demo.New(demo.Options{Seed: 1, Now: SnapshotTime})
	return Config{Client: c, Metrics: c, Logs: backlog{n: 5}, Context: "demo", NoColor: noColor}
}

func TestSnapshotDeterministic(t *testing.T) {
	for _, keys := range [][]string{nil, {"ctrl+s"}, {"l"}, {"enter"}} {
		a, err := Snapshot(snapshotConfig(false), 140, 40, keys)
		if err != nil {
			t.Fatal(err)
		}
		b, err := Snapshot(snapshotConfig(false), 140, 40, keys)
		if err != nil {
			t.Fatal(err)
		}
		if a != b {
			t.Errorf("keys %v: two snapshots differ:\n%s\n---\n%s", keys, a, b)
		}
	}
}

// floorKeys opens the Floor with :floor, then presses keys.
func floorKeys(keys ...string) []string {
	return append([]string{":", "f", "l", "o", "o", "r", "enter"}, keys...)
}

func TestSnapshotAppliesKeys(t *testing.T) {
	out, err := Snapshot(snapshotConfig(true), 140, 40, floorKeys("ctrl+s"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Suspend") {
		t.Errorf("s did not open the suspend dialog:\n%s", out)
	}
	out, err = Snapshot(snapshotConfig(true), 140, 40, []string{":", "w", "o", "r", "k", "e", "r", "s", "enter"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "workers[") {
		t.Errorf(":workers did not open the worker table:\n%s", out)
	}
	// The describe and the log stream complete without real waits.
	out, err = Snapshot(snapshotConfig(true), 140, 40, floorKeys("y"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "uid: ") {
		t.Errorf("YAML view not filled:\n%s", out)
	}
	out, err = Snapshot(snapshotConfig(true), 140, 40, floorKeys("l"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "builder-0 line e") || !strings.Contains(out, "Autoscroll:On") {
		t.Errorf("logs view not filled:\n%s", out)
	}
	if _, err := Snapshot(snapshotConfig(true), 140, 40, []string{"nonsense"}); err == nil {
		t.Error("unknown key name accepted")
	}
}

func TestSnapshotSize(t *testing.T) {
	for _, keys := range [][]string{nil, {"?"}, {"ctrl+s"}, {"l"}} {
		out, err := Snapshot(snapshotConfig(false), 140, 40, keys)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(out, "\n")
		if len(lines) != 40 {
			t.Errorf("keys %v: %d lines, want 40", keys, len(lines))
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w > 140 {
				t.Errorf("keys %v: line %d is %d cells wide", keys, i, w)
			}
		}
	}
}

func TestSnapshotHasColour(t *testing.T) {
	out, err := Snapshot(snapshotConfig(false), 140, 40, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "\x1b[") {
		t.Error("colour frame has no escape sequences")
	}
	out, err = Snapshot(snapshotConfig(true), 140, 40, nil)
	if err != nil {
		t.Fatal(err)
	}
	// NO_COLOR keeps only the selection's reverse video.
	if strings.Contains(strings.ReplaceAll(strings.ReplaceAll(out, "\x1b[7m", ""), "\x1b[m", ""), "\x1b[") {
		t.Errorf("NO_COLOR frame has colour:\n%q", out)
	}
}
