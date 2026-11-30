// Command shots renders kates's README screenshots from the demo cluster.
//
// Run it from the repository root (make screenshots). It drives the real UI
// with ui.Snapshot against a demo cluster with a fixed seed and clock, writes
// each frame to docs/images/<name>.svg, and converts each SVG to a PNG at 2x
// when rsvg-convert is on PATH. The same code always writes the same bytes.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
	"github.com/kevin-shelaga/kates/internal/ui"
)

const (
	outDir   = "docs/images"
	demoSeed = 1
	// logBacklog is how many lines the logs pane has already received.
	logBacklog = 60
	// logEvery is the demo's interval between log lines.
	logEvery = 700 * time.Millisecond
	// historyPolls polls, historyEvery apart, give the Pulse five minutes of
	// graphs and changes from the live demo cluster.
	historyPolls = 150
	historyEvery = 2 * time.Second
)

// shot is one screenshot: the keys pressed on a fresh demo UI of the given
// size. A shot with history polls a live demo cluster for five minutes first.
type shot struct {
	name, title   string
	width, height int
	keys          []string
	readOnly      bool
	history       bool
}

func shots() []shot {
	typed := func(prefix string, s string, suffix ...string) []string {
		keys := []string{prefix}
		for _, r := range s {
			k := string(r)
			if r == ' ' {
				k = "space"
			}
			keys = append(keys, k)
		}
		return append(keys, suffix...)
	}
	// floor opens the Floor, then presses keys.
	floor := func(keys ...string) []string { return append(typed(":", "floor", "enter"), keys...) }
	return []shot{
		{name: "pulse", title: "kates — pulse", width: 140, height: 40, history: true},
		{name: "command", title: "kates — command bar", width: 140, height: 40, history: true, keys: typed(":", "actors su")},
		{name: "pulse-compact", title: "kates — 80×24", width: 80, height: 24, history: true},
		{name: "floor", title: "kates — floor", width: 140, height: 40, keys: floor()},
		{name: "suspend-confirm", title: "kates — suspend", width: 140, height: 40, keys: floor("ctrl+s")},
		{name: "actors", title: "kates — actors", width: 140, height: 40, keys: floor("enter")},
		{name: "yaml", title: "kates — yaml", width: 140, height: 40, keys: floor("y")},
		// frontend-0, whose template runs two containers.
		{name: "logs", title: "kates — logs", width: 140, height: 40, keys: append(typed(":", "actors support", "enter"), "down", "l")},
		{name: "logs-wrap", title: "kates — logs, wrapped with timestamps", width: 140, height: 40, keys: append(typed(":", "actors support", "enter"), "down", "l", "w", "t")},
		{name: "workers", title: "kates — workers", width: 140, height: 40, keys: []string{"w"}},
		{name: "templates", title: "kates — templates", width: 140, height: 40, keys: []string{"t"}},
		{name: "atespaces", title: "kates — atespaces", width: 140, height: 40, keys: []string{"s"}},
		{name: "pools", title: "kates — pools", width: 140, height: 40, keys: []string{"o"}},
		// Two workers are added first: every demo worker holds actors, and
		// only empty workers can be removed.
		{name: "scale-pool", title: "kates — scale a pool", width: 140, height: 40, keys: append([]string{"o", "=", "5", "enter", "-", "down", "enter"}, typed("p", "ool-")...)},
		{name: "pool-resources", title: "kates — pool resources", width: 140, height: 40, keys: append([]string{"o", "e", "tab", "ctrl+u"}, typed("1", "2")...)},
		// A worker is added first: every demo worker holds actors, and an
		// occupied worker cannot be deleted.
		{name: "delete-worker", title: "kates — delete worker", width: 140, height: 40, keys: append([]string{"o", "+", "enter", "w", "down", "down", "down"}, typed("ctrl+d", "pool-a-3")...)},
		{name: "tags", title: "kates — tags", width: 140, height: 40, keys: []string{"g"}},
		{name: "new-actor", title: "kates — new actor", width: 140, height: 40, keys: append(append(append(typed(":", "actors support", "enter", "n"), typed("s", "ummarizer-2", "tab", "tab")...), typed("s", "ummarizer", "tab")...), typed("s", "umm")...)},
		{name: "delete-actor", title: "kates — delete actor", width: 140, height: 40, keys: append(typed(":", "actors support", "enter", "down"), typed("ctrl+d", "frontend")...)},
		{name: "filter", title: "kates — filter", width: 140, height: 40, keys: floor(typed("/", "builder", "enter")...)},
		{name: "help", title: "kates — help", width: 140, height: 40, keys: []string{"?"}},
		{name: "readonly", title: "kates --readonly", width: 140, height: 40, keys: floor("ctrl+s"), readOnly: true},
		{name: "floor-compact", title: "kates — 80×23", width: 80, height: 23, keys: floor()},
		{name: "egress-policy", title: "kates — egress policy", width: 140, height: 40, keys: append(typed(":", "actors support", "enter"), "down", "x")},
		{name: "access-policy", title: "kates — access policy", width: 140, height: 40, keys: []string{"s", "down", "x"}},
		{name: "port-forward", title: "kates — port forward", width: 140, height: 40, keys: append(append(typed(":", "actors support", "enter"), "F", "ctrl+u"), typed("8", "000:80 9090")...)},
		{name: "port-forwards", title: "kates — port forwards", width: 140, height: 40, keys: append(append(append(typed(":", "actors support", "enter"), "F", "enter", "down", "F", "ctrl+u"), typed("8", "001:8080", "enter")...), typed(":", "pf", "enter")...)},
	}
}

// demoLogs is the demo cluster's log stream with its history already
// delivered: logBacklog lines (or a time range's worth), the newest at the
// snapshot time, in the demo's own formats.
type demoLogs struct{ c *demo.Cluster }

func (d demoLogs) ActorLogs(_ context.Context, a substrate.Actor, f substrate.LogFilter) (<-chan substrate.LogLine, error) {
	n := logBacklog
	if f.Since > 0 {
		n = int(f.Since / logEvery)
	}
	lines := d.c.LogHistory(a, f, ui.SnapshotTime(), n)
	ch := make(chan substrate.LogLine, len(lines))
	for _, l := range lines {
		ch <- l
	}
	return ch, nil
}

// frame renders s from a fresh demo cluster.
func frame(s shot) (string, error) {
	if !s.history {
		c := demo.New(demo.Options{Seed: demoSeed, Now: ui.SnapshotTime})
		cfg := ui.Config{Client: c, Metrics: c, Logs: demoLogs{c}, Pools: c, Forwards: c.Forwarder(), Context: "demo", Refresh: historyEvery, ReadOnly: s.readOnly}
		return ui.Snapshot(cfg, s.width, s.height, s.keys)
	}
	// The live cluster runs on the snapshot's clock, from the first poll.
	now := ui.SnapshotTime().Add(-(historyPolls - 1) * historyEvery)
	c := demo.New(demo.Options{Seed: demoSeed, Now: func() time.Time { return now }, Live: true})
	cfg := ui.Config{Client: c, Metrics: c, Logs: demoLogs{c}, Pools: c, Context: "demo", Refresh: historyEvery, ReadOnly: s.readOnly}
	return ui.SnapshotWithHistory(cfg, s.width, s.height, s.keys, ui.SnapshotHistory{
		Polls: historyPolls, Every: historyEvery, SetClock: func(t time.Time) { now = t },
	})
}

// doctorFrame is a terminal showing the doctor command and its output.
func doctorFrame(output string) (string, int, int) {
	lines := append([]string{"\x1b[32m$\x1b[m kates doctor --demo"}, strings.Split(strings.TrimRight(output, "\n"), "\n")...)
	width := 0
	for _, l := range lines {
		width = max(width, len([]rune(l)))
	}
	return strings.Join(lines, "\n"), max(width+2, 60), len(lines) + 1
}

// writeShots writes every screenshot, and the doctor output, as SVG files
// into dir and returns their names.
func writeShots(dir, doctorOutput string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var names []string
	write := func(name, svg string) error {
		names = append(names, name+".svg")
		return os.WriteFile(filepath.Join(dir, name+".svg"), []byte(svg), 0o644)
	}
	for _, s := range shots() {
		f, err := frame(s)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.name, err)
		}
		if err := write(s.name, renderSVG(parseANSI(f, s.width, s.height), s.title)); err != nil {
			return nil, err
		}
	}
	f, w, h := doctorFrame(doctorOutput)
	if err := write("doctor", renderSVG(parseANSI(f, w, h), "kates doctor --demo")); err != nil {
		return nil, err
	}
	return names, nil
}

// runDoctor runs the real doctor command against the demo cluster.
func runDoctor() (string, error) {
	out, err := exec.Command("go", "run", "./cmd/kates", "doctor", "--demo").Output()
	if err != nil {
		return "", fmt.Errorf("kates doctor --demo: %w", err)
	}
	return string(out), nil
}

func run() error {
	if _, err := os.Stat("go.mod"); err != nil {
		return errors.New("run from the repository root (make screenshots)")
	}
	doctor, err := runDoctor()
	if err != nil {
		return err
	}
	names, err := writeShots(outDir, doctor)
	if err != nil {
		return err
	}
	for _, n := range names {
		fmt.Println("wrote", filepath.Join(outDir, n))
	}
	conv, err := exec.LookPath("rsvg-convert")
	if err != nil {
		fmt.Println("rsvg-convert not found on PATH: skipping PNG conversion; the SVGs are up to date")
		return nil
	}
	for _, n := range names {
		svg := filepath.Join(outDir, n)
		png := strings.TrimSuffix(svg, ".svg") + ".png"
		if out, err := exec.Command(conv, "-z", "2", "-o", png, svg).CombinedOutput(); err != nil {
			return fmt.Errorf("rsvg-convert %s: %v: %s", svg, err, out)
		}
		fmt.Println("wrote", png)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "shots:", err)
		os.Exit(1)
	}
}
