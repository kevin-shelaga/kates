// Copyright 2026 The Agent Substrate Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
// Modified for kates.

// Package kube reads the data kates takes from Kubernetes rather than from
// the Agent Substrate API: actor logs from worker pods, worker pod usage
// from the metrics API, and WorkerPools, which it can also scale up. It
// follows `kubectl ate logs actor` and `kubectl ate top worker`.
package kube

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

const (
	tailLines    = 200             // lines of history the first connection shows
	sinceLines   = 10000           // most lines of history a first connection with Since reads
	resolveEvery = 2 * time.Second // how often the actor is re-resolved while following
	openAttempts = 3               // consecutive failures to open a pod's log before giving up
	maxLineBytes = 1 << 20         // longest log line read, as upstream; longer lines are skipped
	maxTextBytes = 4096            // longest LogLine.Text, before the "…" that marks a cut
	lineBuffer   = 256             // lines buffered between the stream and its reader

	atespaceKey      = "ate.atespace"
	actorNameKey     = "ate.actor.name"
	containerNameKey = "ate.actor.container.name"
	reservedPrefix   = "ate."
)

// labelKeys are the spellings of the label group in a log record: the one
// Cloud Logging promotes on GCE, then the plain one.
var labelKeys = []string{"logging.googleapis.com/labels", "labels"}

// Resolver returns the actor's current state and assignment.
type Resolver func(ctx context.Context, ref substrate.Ref) (substrate.Actor, error)

// logSource streams actor logs from the worker pod each actor runs on.
type logSource struct {
	resolve   Resolver
	stream    func(ctx context.Context, namespace, pod string, opts *corev1.PodLogOptions) (io.ReadCloser, error)
	newTicker func() (<-chan time.Time, func()) // the re-resolve ticker and its stop
}

// NewLogs returns a LogSource that reads actor logs from worker pods with k,
// finding each actor's pod with resolve.
func NewLogs(k kubernetes.Interface, resolve Resolver) substrate.LogSource {
	return &logSource{
		resolve: resolve,
		stream: func(ctx context.Context, namespace, pod string, opts *corev1.PodLogOptions) (io.ReadCloser, error) {
			return k.CoreV1().Pods(namespace).GetLogs(pod, opts).Stream(ctx)
		},
		newTicker: func() (<-chan time.Time, func()) {
			t := time.NewTicker(resolveEvery)
			return t.C, t.Stop
		},
	}
}

// ActorLogs follows a's log from its last 200 lines, or from filter.Since
// ago (at most 10000 lines) as kubectl logs --since does, keeping the lines
// filter selects, as kubectl ate logs actor --source and -c do. Each line
// carries its container's name. The actor is re-resolved
// every 2 s; when it moves pod the stream follows it, and when it is no longer
// RUNNING (or cannot be resolved) the stream sends a final line with Err and
// closes. It also closes when ctx is cancelled.
func (s *logSource) ActorLogs(ctx context.Context, a substrate.Actor, filter substrate.LogFilter) (<-chan substrate.LogLine, error) {
	if err := filter.Problem(); err != nil {
		return nil, &substrate.Error{Kind: substrate.ErrOther, Msg: err.Error()}
	}
	ch := make(chan substrate.LogLine, lineBuffer)
	tick, stop := s.newTicker()
	f := &follower{s: s, ref: a.Ref, filter: filter, ch: ch, tick: tick}
	go func() {
		defer close(ch)
		defer stop()
		err := f.safeRun(ctx)
		if err != nil && ctx.Err() == nil {
			select {
			case ch <- substrate.LogLine{Err: err}:
			case <-ctx.Done():
			}
		}
	}()
	return ch, nil
}

// follower is one ActorLogs stream.
type follower struct {
	s      *logSource
	ref    substrate.Ref
	filter substrate.LogFilter
	ch     chan<- substrate.LogLine
	tick   <-chan time.Time

	namespace, pod string    // the pod last read
	lastSeen       time.Time // kubelet timestamp of the last line read from pod: the resume cursor
}

// errOpen marks a failure to open a pod's log, which is retried.
type errOpen struct{ err error }

func (e errOpen) Error() string { return e.err.Error() }
func (e errOpen) Unwrap() error { return e.err }

// internalError is the error a recovered panic becomes.
func internalError(r any) error { return fmt.Errorf("internal error: %v", r) }

// safeRun is run with a panic turned into the stream's final error, so a bug
// ends this stream instead of the process (which would leave the terminal in
// raw mode).
func (f *follower) safeRun(ctx context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = internalError(r)
		}
	}()
	return f.run(ctx)
}

// run follows the actor until it stops running, an error ends the stream, or
// ctx is cancelled.
func (f *follower) run(ctx context.Context) error {
	failures := 0
	for {
		a, err := f.s.resolve(ctx, f.ref)
		if err != nil {
			return fmt.Errorf("cannot resolve actor %s: %w", f.ref, err)
		}
		if a.State != substrate.StateRunning {
			return fmt.Errorf("actor %s is %s", f.ref, a.State)
		}
		if a.Assignment == nil || a.Assignment.Pod == "" || a.Assignment.Namespace == "" {
			return fmt.Errorf("actor %s is not on a worker pod", f.ref)
		}
		moved, err := f.readPod(ctx, a.Assignment.Namespace, a.Assignment.Pod)
		var open errOpen
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.As(err, &open):
			if failures++; failures >= openAttempts {
				return fmt.Errorf("cannot read logs of pod %s/%s: %w", a.Assignment.Namespace, a.Assignment.Pod, open.err)
			}
		case err != nil:
			return err
		default:
			failures = 0
		}
		if moved {
			continue // the monitor saw the actor leave the pod: resolve again at once
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.tick:
		}
	}
}

// readPod streams one pod's log until it ends, the actor leaves the pod
// (moved), or ctx is cancelled.
func (f *follower) readPod(ctx context.Context, namespace, pod string) (moved bool, err error) {
	switched := namespace != f.namespace || pod != f.pod
	f.namespace, f.pod = namespace, pod

	// The kubelet's timestamp on each line is the resume cursor, as upstream:
	// it is what SinceTime is compared against.
	opts := &corev1.PodLogOptions{Follow: true, Timestamps: true}
	switch {
	case f.lastSeen.IsZero() && f.filter.Since > 0:
		secs := int64((f.filter.Since + time.Second - 1) / time.Second)
		n := int64(sinceLines)
		opts.SinceSeconds, opts.TailLines = &secs, &n
	case f.lastSeen.IsZero():
		n := int64(tailLines)
		opts.TailLines = &n
	default:
		opts.SinceTime = &metav1.Time{Time: f.lastSeen}
	}

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rc, err := f.s.stream(sctx, namespace, pod, opts)
	if err != nil {
		return false, errOpen{err}
	}

	var wg sync.WaitGroup
	var monErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer func() { _ = recover() }() // a failing Close leaves nothing to report
		<-sctx.Done()
		rc.Close() // unblocks the scanner whatever the reader does with ctx
	}()
	go func() {
		defer wg.Done()
		defer func() {
			if r := recover(); r != nil {
				cancel()
				moved, monErr = false, internalError(r)
			}
		}()
		moved, monErr = f.monitor(sctx, cancel, namespace, pod)
	}()

	br := bufio.NewReaderSize(rc, maxLineBytes)
scan:
	for {
		line, err := readLine(br)
		if err != nil {
			break
		}
		if line == nil {
			continue // longer than maxLineBytes: skipped
		}
		stamp, rest, stamped := splitKubeletTimestamp(line)
		if stamped && !switched && !stamp.After(f.lastSeen) {
			// SinceTime has second precision, so a reconnect to the same pod
			// re-reads the cursor's second. Another pod's lines are all new.
			continue
		}
		if l, ok := parseLine(rest, f.ref, f.filter); ok {
			if l.Time.IsZero() {
				l.Time = stamp
			}
			select {
			case f.ch <- l:
			case <-sctx.Done():
				break scan // not sent: the cursor stays before it
			}
		}
		if stamped {
			f.lastSeen = stamp
		}
	}
	cancel()
	wg.Wait()
	if monErr != nil {
		return false, monErr
	}
	return moved, nil
}

// readLine returns the next line of br without its newline, valid until the
// next read. A line longer than br's buffer is discarded up to its newline
// and returned as nil. Upstream ends the stream on such a line instead; kates
// skips it, because any actor on the pod, in any atespace, could otherwise
// end this actor's stream.
func readLine(br *bufio.Reader) ([]byte, error) {
	line, err := br.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		for errors.Is(err, bufio.ErrBufferFull) {
			_, err = br.ReadSlice('\n')
		}
		return nil, err
	}
	if err != nil && (len(line) == 0 || !errors.Is(err, io.EOF)) {
		return nil, err
	}
	return bytes.TrimSuffix(line, []byte("\n")), nil
}

// monitor re-resolves the actor on every tick and cancels the pod's stream
// when the actor is no longer RUNNING on it (moved) or cannot be resolved.
func (f *follower) monitor(ctx context.Context, cancel context.CancelFunc, namespace, pod string) (moved bool, err error) {
	for {
		select {
		case <-ctx.Done():
			return false, nil
		case <-f.tick:
		}
		if ctx.Err() != nil {
			return false, nil
		}
		a, err := f.s.resolve(ctx, f.ref)
		if ctx.Err() != nil {
			return false, nil
		}
		if err != nil {
			cancel()
			return false, fmt.Errorf("cannot resolve actor %s: %w", f.ref, err)
		}
		if a.State != substrate.StateRunning || a.Assignment == nil ||
			a.Assignment.Namespace != namespace || a.Assignment.Pod != pod {
			cancel()
			return true, nil
		}
	}
}

// splitKubeletTimestamp splits the RFC 3339 timestamp the kubelet prefixes to
// a line when PodLogOptions.Timestamps is set. ok is false for a line without
// one, which is returned whole.
func splitKubeletTimestamp(line []byte) (stamp time.Time, rest []byte, ok bool) {
	head, tail, found := bytes.Cut(line, []byte(" "))
	if !found {
		return time.Time{}, line, false
	}
	stamp, err := time.Parse(time.RFC3339Nano, string(head))
	if err != nil {
		return time.Time{}, line, false
	}
	return stamp, tail, true
}

// parseLine decodes one JSON log record and keeps it when its labels name
// ref's atespace and actor and filter selects its container. Text is the
// record's message, or the record re-encoded without its time and
// substrate's reserved labels when it has no string message; it is always
// sanitized. Lines that are not JSON objects, belong to another actor, or
// are not selected (by default, the _sandbox diagnostics container's) are
// dropped.
func parseLine(raw []byte, ref substrate.Ref, filter substrate.LogFilter) (substrate.LogLine, bool) {
	if ref.Atespace == "" || ref.Name == "" {
		return substrate.LogLine{}, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return substrate.LogLine{}, false
	}
	// Actor names are unique only within an atespace, and a worker pod can
	// host actors from several atespaces over time, so match on both.
	var emitter substrate.Ref
	var container string
	for _, k := range labelKeys {
		labels, _ := m[k].(map[string]any)
		if name, _ := labels[actorNameKey].(string); name != "" {
			emitter.Name = name
			emitter.Atespace, _ = labels[atespaceKey].(string)
			container, _ = labels[containerNameKey].(string)
			break
		}
	}
	if emitter != ref || !filter.Matches(container) {
		return substrate.LogLine{}, false
	}

	l := substrate.LogLine{Container: sanitize(container)}
	if s, ok := m["time"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			l.Time = t
		}
	}
	if msg, ok := m["message"].(string); ok {
		l.Text = capText(sanitize(msg))
		return l, true
	}
	for _, k := range labelKeys {
		if labels, ok := m[k].(map[string]any); ok {
			for lk := range labels {
				if strings.HasPrefix(lk, reservedPrefix) {
					delete(labels, lk)
				}
			}
			if len(labels) == 0 {
				delete(m, k)
			}
		}
	}
	delete(m, "time")
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return substrate.LogLine{}, false
	}
	l.Text = capText(sanitize(strings.TrimSpace(buf.String())))
	return l, true
}

// capText cuts s to at most maxTextBytes on a rune boundary, adding "…" when
// it cuts, so one chatty or hostile actor cannot fill memory.
func capText(s string) string {
	if len(s) <= maxTextBytes {
		return s
	}
	i := maxTextBytes
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "…"
}

// sanitize removes ANSI escape sequences and every control character but tab,
// so a log line cannot move the cursor, clear the screen or set the title.
func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(s))
}
