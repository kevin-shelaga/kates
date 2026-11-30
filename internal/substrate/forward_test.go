package substrate

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"
)

// TestParsePortMappingsLikeKubectlAte has the cases of kubectl ate's own
// TestParsePortMappings.
func TestParsePortMappingsLikeKubectlAte(t *testing.T) {
	for _, tc := range []struct {
		specs []string
		want  []PortMapping
	}{
		{nil, []PortMapping{{8000, 80}}},
		{[]string{"9090"}, []PortMapping{{9090, 9090}}},
		{[]string{"8080:80"}, []PortMapping{{8080, 80}}},
		{[]string{":80", "0:9090"}, []PortMapping{{0, 80}, {0, 9090}}},
		{[]string{"8000:80", "9090"}, []PortMapping{{8000, 80}, {9090, 9090}}},
	} {
		got, err := ParsePortMappings(tc.specs)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q = %v, %v; want %v", tc.specs, got, err, tc.want)
		}
	}
	for _, bad := range [][]string{{"0"}, {"http"}, {"8000:"}, {"8000:0"}, {"70000:80"}, {"8000:80", "8000:81"}, {"9090", "9090:1"}, {"-1:80"}} {
		if got, err := ParsePortMappings(bad); err == nil {
			t.Errorf("%q accepted: %v", bad, got)
		}
	}
}

// fakeTunnel is a Tunnel that opens no socket.
type fakeTunnel struct {
	addr   string
	done   chan struct{}
	once   sync.Once
	err    error
	closed *int
	mu     *sync.Mutex
}

func (t *fakeTunnel) Addr() string          { return t.addr }
func (t *fakeTunnel) Stats() ForwardStats   { return ForwardStats{Total: 2, BytesIn: 10} }
func (t *fakeTunnel) Done() <-chan struct{} { return t.done }
func (t *fakeTunnel) Err() error            { return t.err }
func (t *fakeTunnel) Close() error {
	t.once.Do(func() {
		t.mu.Lock()
		*t.closed++
		t.mu.Unlock()
		close(t.done)
	})
	return nil
}

// fakeForwarder opens fake tunnels and fails a mapping whose local port is
// failPort.
type fakeForwarder struct {
	mu       sync.Mutex
	closed   int
	failPort int
	tunnels  []*fakeTunnel
}

func (f *fakeForwarder) Forward(_ context.Context, a Ref, addr string, m PortMapping) (Tunnel, error) {
	if m.Local == f.failPort {
		return nil, errors.New("address already in use")
	}
	t := &fakeTunnel{addr: fmt.Sprintf("%s:%d", addr, m.Local), done: make(chan struct{}), closed: &f.closed, mu: &f.mu}
	f.tunnels = append(f.tunnels, t)
	return t, nil
}

func TestForwardsStartListStopCloseAll(t *testing.T) {
	pf := &fakeForwarder{failPort: -1}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	fs := NewForwards(pf, func() time.Time { return now })
	front := Ref{Atespace: "support", Name: "frontend-0"}
	got, err := fs.Start(context.Background(), front, "127.0.0.1", []PortMapping{{8000, 80}, {9090, 9090}})
	if err != nil || len(got) != 2 || got[0].ID != 1 || got[1].Addr != "127.0.0.1:9090" || got[0].Target() != "support/frontend-0:80" || !got[0].Started.Equal(now) {
		t.Fatalf("start = %+v, %v", got, err)
	}
	if l := fs.List(); len(l) != 2 || l[0].Stats.Total != 2 || l[0].Ended {
		t.Fatalf("list = %+v", l)
	}
	pf.tunnels[1].err = errors.New("accept: too many open files")
	close(pf.tunnels[1].done)
	pf.tunnels[1].once.Do(func() {})
	if l := fs.List(); !l[1].Ended || l[1].Err != "accept: too many open files" {
		t.Errorf("ended tunnel listed as %+v", l[1])
	}
	if f, ok := fs.Stop(1); !ok || f.ID != 1 || pf.closed != 1 {
		t.Fatalf("stop: %+v %v closed %d", f, ok, pf.closed)
	}
	if _, ok := fs.Stop(1); ok {
		t.Error("stopped twice")
	}
	fs.CloseAll()
	if len(fs.List()) != 0 {
		t.Error("CloseAll left forwards")
	}
}

func TestForwardsStartIsAllOrNone(t *testing.T) {
	pf := &fakeForwarder{failPort: 9090}
	fs := NewForwards(pf, nil)
	if _, err := fs.Start(context.Background(), Ref{Atespace: "support", Name: "frontend-0"}, "127.0.0.1", []PortMapping{{8000, 80}, {9090, 9090}}); err == nil {
		t.Fatal("a failed mapping was not an error")
	}
	if pf.closed != 1 || len(fs.List()) != 0 {
		t.Errorf("after a failure: %d closed, %d listed", pf.closed, len(fs.List()))
	}
}

func TestForwardsAfterCloseAll(t *testing.T) {
	pf := &fakeForwarder{failPort: -1}
	fs := NewForwards(pf, nil)
	fs.CloseAll()
	if _, err := fs.Start(context.Background(), Ref{Atespace: "support", Name: "frontend-0"}, "127.0.0.1", []PortMapping{{8000, 80}}); err != ErrForwardsClosed {
		t.Fatalf("start after CloseAll: %v", err)
	}
	if pf.closed != 1 || len(fs.List()) != 0 {
		t.Errorf("a forward outlived CloseAll: %d closed, %d listed", pf.closed, len(fs.List()))
	}
}

func TestNilForwards(t *testing.T) {
	var fs *Forwards
	if fs.Available() || fs.List() != nil {
		t.Error("nil Forwards has forwards")
	}
	fs.CloseAll()
	if _, err := NewForwards(nil, nil).Start(context.Background(), Ref{}, "", nil); err != ErrNoForwarder {
		t.Errorf("no forwarder: %v", err)
	}
}
