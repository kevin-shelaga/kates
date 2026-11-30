package demo

import (
	"context"
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func TestDemoForwarder(t *testing.T) {
	c, _ := newTest()
	f := c.Forwarder()
	ctx := context.Background()
	front := substrate.Ref{Atespace: "support", Name: "frontend-0"}
	t1, err := f.Forward(ctx, front, "127.0.0.1", substrate.PortMapping{Local: 8000, Remote: 80})
	if err != nil || t1.Addr() != "127.0.0.1:8000" {
		t.Fatalf("forward: %v %v", t1, err)
	}
	if _, err := f.Forward(ctx, front, "127.0.0.1", substrate.PortMapping{Local: 8000, Remote: 81}); err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Fatalf("second 8000: %v", err)
	}
	auto, err := f.Forward(ctx, front, "127.0.0.1", substrate.PortMapping{Remote: 80})
	if err != nil || auto.Addr() != "127.0.0.1:40000" {
		t.Fatalf("free port: %v %v", auto, err)
	}
	if _, err := f.Forward(ctx, substrate.Ref{Atespace: "support", Name: "nobody"}, "127.0.0.1", substrate.PortMapping{Local: 9000, Remote: 80}); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Fatalf("missing actor: %v", err)
	}
	_ = t1.Close()
	select {
	case <-t1.Done():
	default:
		t.Fatal("not done after Close")
	}
	if t2, err := f.Forward(ctx, front, "127.0.0.1", substrate.PortMapping{Local: 8000, Remote: 80}); err != nil {
		t.Fatalf("8000 after close: %v", err)
	} else {
		_ = t2.Close()
	}
}
