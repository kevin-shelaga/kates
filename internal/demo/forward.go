package demo

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// demoPortBase is where the demo starts when it picks a free local port.
const demoPortBase = 40000

// Forwarder returns the demo's PortForwarder. Its tunnels open no socket:
// they only name the address a real forward would listen on, refuse a local
// address already in use and carry nothing.
func (c *Cluster) Forwarder() substrate.PortForwarder {
	return &forwarder{c: c, used: map[string]bool{}}
}

type forwarder struct {
	c    *Cluster
	mu   sync.Mutex
	used map[string]bool // addresses of the open tunnels
	next int
}

// Forward implements substrate.PortForwarder.
func (f *forwarder) Forward(ctx context.Context, actor substrate.Ref, address string, m substrate.PortMapping) (substrate.Tunnel, error) {
	f.c.mu.Lock()
	err := f.c.denied("can_create_podcertificaterequests")
	found := f.c.find(actor) != nil
	f.c.mu.Unlock()
	switch {
	case err != nil:
		return nil, err
	case !found:
		return nil, &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("actor %s not found", actor)}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	port := m.Local
	if port == 0 {
		for port = demoPortBase + f.next; f.used[net.JoinHostPort(address, strconv.Itoa(port))]; port++ {
		}
		f.next = port - demoPortBase + 1
	}
	addr := net.JoinHostPort(address, strconv.Itoa(port))
	if f.used[addr] {
		return nil, fmt.Errorf("listen tcp %s: bind: address already in use", addr)
	}
	f.used[addr] = true
	return &fakeTunnel{f: f, addr: addr, done: make(chan struct{})}, nil
}

// fakeTunnel is a demo forward.
type fakeTunnel struct {
	f    *forwarder
	addr string
	done chan struct{}
	once sync.Once
}

func (t *fakeTunnel) Addr() string                  { return t.addr }
func (t *fakeTunnel) Stats() substrate.ForwardStats { return substrate.ForwardStats{} }
func (t *fakeTunnel) Done() <-chan struct{}         { return t.done }
func (t *fakeTunnel) Err() error                    { return nil }

func (t *fakeTunnel) Close() error {
	t.once.Do(func() {
		t.f.mu.Lock()
		delete(t.f.used, t.addr)
		t.f.mu.Unlock()
		close(t.done)
	})
	return nil
}
