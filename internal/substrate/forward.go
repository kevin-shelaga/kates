package substrate

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Defaults of kubectl ate proxy actor: with no ports, local port 8000 is
// forwarded to actor port 80, listening on 127.0.0.1 (--address).
const (
	DefaultProxyLocalPort = 8000
	DefaultActorPort      = 80
	DefaultProxyAddress   = "127.0.0.1"
)

// PortMapping is one [local-port:]remote-port of kubectl ate proxy actor.
// Local 0 lets the system pick a free port.
type PortMapping struct{ Local, Remote int }

func (p PortMapping) String() string { return strconv.Itoa(p.Local) + ":" + strconv.Itoa(p.Remote) }

// ParsePortMappings parses port specs as kubectl ate proxy actor does: none
// is 8000:80; "p" forwards local port p to actor port p; "l:r" and ":r"
// (a free local port) name both. A local port may appear only once.
func ParsePortMappings(specs []string) ([]PortMapping, error) {
	if len(specs) == 0 {
		return []PortMapping{{Local: DefaultProxyLocalPort, Remote: DefaultActorPort}}, nil
	}
	out := make([]PortMapping, 0, len(specs))
	seen := map[int]bool{}
	for _, spec := range specs {
		localStr, remoteStr, hasColon := strings.Cut(spec, ":")
		if !hasColon {
			port, ok := portNumber(spec, 1)
			if !ok {
				return nil, fmt.Errorf("invalid port %q: must be 1-65535 or [local-port:]remote-port", spec)
			}
			if seen[port] {
				return nil, fmt.Errorf("duplicate local port %d", port)
			}
			seen[port] = true
			out = append(out, PortMapping{Local: port, Remote: port})
			continue
		}
		remote, ok := portNumber(remoteStr, 1)
		if !ok {
			return nil, fmt.Errorf("invalid remote port in %q: must be 1-65535", spec)
		}
		local := 0
		if localStr != "" {
			if local, ok = portNumber(localStr, 0); !ok {
				return nil, fmt.Errorf("invalid local port in %q: must be 0-65535", spec)
			}
		}
		if local != 0 {
			if seen[local] {
				return nil, fmt.Errorf("duplicate local port %d", local)
			}
			seen[local] = true
		}
		out = append(out, PortMapping{Local: local, Remote: remote})
	}
	return out, nil
}

func portNumber(s string, lo int) (int, bool) {
	p, err := strconv.Atoi(s)
	return p, err == nil && p >= lo && p <= 65535
}

// ForwardStats counts what one forward carried.
type ForwardStats struct {
	Active, Total     int    // connections open now, and accepted in all
	BytesIn, BytesOut int64  // bytes from the actor to local clients, and back
	LastErr           string // why the last connection could not reach the actor; "" if none failed
}

// Tunnel is one local listener whose connections are forwarded to a port
// of an actor.
type Tunnel interface {
	Addr() string // the address it listens on, e.g. "127.0.0.1:8000"
	Stats() ForwardStats
	Done() <-chan struct{} // closed once it stopped listening
	Err() error            // after Done: why it stopped by itself; nil when closed
	Close() error          // stops listening and closes its connections
}

// PortForwarder opens tunnels to actors as kubectl ate proxy actor does:
// through Substrate's router, which resumes a suspended actor.
type PortForwarder interface {
	Forward(ctx context.Context, actor Ref, address string, m PortMapping) (Tunnel, error)
}

// Forward is one tunnel kates opened, as Forwards lists it.
type Forward struct {
	ID      int
	Actor   Ref
	Addr    string // the local address
	Remote  int    // the actor port
	Started time.Time
	Stats   ForwardStats
	Ended   bool   // it stopped by itself
	Err     string // why, when Ended
}

// Target is the actor port a forward reaches: "support/frontend-0:80".
func (f Forward) Target() string { return f.Actor.String() + ":" + strconv.Itoa(f.Remote) }

// Forwards keeps the tunnels kates opened, for the life of the process or
// until one is stopped. It is safe for concurrent use; a nil *Forwards has
// none and opens none.
type Forwards struct {
	pf  PortForwarder
	now func() time.Time

	mu     sync.Mutex
	next   int
	items  []*forwardEntry
	closed bool // CloseAll ran: kates is quitting, and opens no more
}

type forwardEntry struct {
	Forward
	t Tunnel
}

// NewForwards returns the forwards opened with pf; pf nil opens none.
func NewForwards(pf PortForwarder, now func() time.Time) *Forwards {
	if now == nil {
		now = time.Now
	}
	return &Forwards{pf: pf, now: now}
}

// ErrForwardsClosed is why a forward opened after CloseAll is closed again.
var ErrForwardsClosed = &Error{Kind: ErrOther, Msg: "kates is quitting"}

// ErrNoForwarder is why a forward cannot be opened without a forwarder.
var ErrNoForwarder = &Error{Kind: ErrOther, Msg: "port forwarding is not available"}

// Available reports whether forwards can be opened.
func (f *Forwards) Available() bool { return f != nil && f.pf != nil }

// Start opens one tunnel per mapping to actor, listening on address. As
// kubectl ate proxy actor, it opens all or none: when one fails, those
// already opened are closed.
func (f *Forwards) Start(ctx context.Context, actor Ref, address string, mappings []PortMapping) ([]Forward, error) {
	if !f.Available() {
		return nil, ErrNoForwarder
	}
	var opened []Tunnel
	for _, m := range mappings {
		t, err := f.pf.Forward(ctx, actor, address, m)
		if err != nil {
			for _, o := range opened {
				_ = o.Close()
			}
			return nil, err
		}
		opened = append(opened, t)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		// Started while kates quit: nothing may outlive CloseAll.
		for _, o := range opened {
			_ = o.Close()
		}
		return nil, ErrForwardsClosed
	}
	out := make([]Forward, 0, len(opened))
	for i, t := range opened {
		f.next++
		e := &forwardEntry{Forward: Forward{ID: f.next, Actor: actor, Addr: t.Addr(), Remote: mappings[i].Remote, Started: f.now()}, t: t}
		f.items = append(f.items, e)
		out = append(out, e.snapshot())
	}
	return out, nil
}

// snapshot is e as of now.
func (e *forwardEntry) snapshot() Forward {
	out := e.Forward
	out.Stats = e.t.Stats()
	select {
	case <-e.t.Done():
		out.Ended = true
		if err := e.t.Err(); err != nil {
			out.Err = err.Error()
		}
	default:
	}
	return out
}

// List returns every forward, oldest first, with its counts as of now.
func (f *Forwards) List() []Forward {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Forward, 0, len(f.items))
	for _, e := range f.items {
		out = append(out, e.snapshot())
	}
	return out
}

// Stop closes the forward with id and forgets it, reporting whether there
// was one.
func (f *Forwards) Stop(id int) (Forward, bool) {
	if f == nil {
		return Forward{}, false
	}
	f.mu.Lock()
	i := slices.IndexFunc(f.items, func(e *forwardEntry) bool { return e.ID == id })
	if i < 0 {
		f.mu.Unlock()
		return Forward{}, false
	}
	e := f.items[i]
	f.items = slices.Delete(f.items, i, i+1)
	f.mu.Unlock()
	out := e.snapshot()
	_ = e.t.Close()
	return out, true
}

// CloseAll closes every forward; kates calls it when it quits.
func (f *Forwards) CloseAll() {
	if f == nil {
		return
	}
	f.mu.Lock()
	items := f.items
	f.items, f.closed = nil, true
	f.mu.Unlock()
	var wg sync.WaitGroup
	for _, e := range items {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = e.t.Close()
		}()
	}
	wg.Wait()
}
