package demo

import (
	"context"
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

func TestEgressPolicyLifecycle(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	front := substrate.Ref{Atespace: "support", Name: "frontend-0"}
	router := substrate.Ref{Atespace: "support", Name: "router-0"}
	y, ok, err := c.GetEgressPolicy(ctx, front)
	if err != nil || !ok || !strings.Contains(y, "api.example.com") || !strings.Contains(y, "name: default") {
		t.Fatalf("seeded policy: ok %v err %v\n%s", ok, err, y)
	}
	if _, ok, err := c.GetEgressPolicy(ctx, router); ok || err != nil {
		t.Fatalf("router-0 has a policy: ok %v err %v", ok, err)
	}
	if _, _, err := c.GetEgressPolicy(ctx, substrate.Ref{Atespace: "support", Name: "nobody"}); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Fatalf("missing actor: %v", err)
	}
	if err := c.CreateEgressPolicy(ctx, router, "rules:\n- http: {hostnames: [example.com]}\n"); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateEgressPolicy(ctx, router, "rules: []"); err == nil {
		t.Fatal("second create accepted")
	}
	y, _, _ = c.GetEgressPolicy(ctx, router)
	if err := c.UpdateEgressPolicy(ctx, router, "rules: []"); err == nil || !strings.Contains(err.Error(), "preconditions") {
		t.Fatalf("update without preconditions: %v", err)
	}
	edited := strings.Replace(y, "example.com", "example.org", 1)
	if err := c.UpdateEgressPolicy(ctx, router, edited); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateEgressPolicy(ctx, router, edited); substrate.KindOf(err) != substrate.ErrAborted {
		t.Fatalf("stale update: %v", err)
	}
	if y, _, _ := c.GetEgressPolicy(ctx, router); !strings.Contains(y, "example.org") || !strings.Contains(y, `version: "2"`) {
		t.Fatalf("after update:\n%s", y)
	}
	if err := c.DeleteEgressPolicy(ctx, router); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteEgressPolicy(ctx, router); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Fatalf("second delete: %v", err)
	}
	if err := c.CreateEgressPolicy(ctx, router, "metadata: {atespace: research}\nrules: []"); err == nil {
		t.Fatal("another atespace's metadata accepted")
	}
}

func TestAccessPolicyLifecycle(t *testing.T) {
	c, _ := newTest()
	ctx := context.Background()
	if y, ok, err := c.GetAccessPolicy(ctx, ""); err != nil || !ok || !strings.Contains(y, "role: viewer") {
		t.Fatalf("global: ok %v err %v\n%s", ok, err, y)
	}
	if _, ok, err := c.GetAccessPolicy(ctx, "research"); ok || err != nil {
		t.Fatalf("research: ok %v err %v", ok, err)
	}
	if _, _, err := c.GetAccessPolicy(ctx, "nowhere"); substrate.KindOf(err) != substrate.ErrNotFound {
		t.Fatalf("missing atespace: %v", err)
	}
	if err := c.CreateAccessPolicy(ctx, "research", "metadata: {atespace: research}\nbindings: []"); err == nil {
		t.Fatal("metadata.atespace accepted")
	}
	if err := c.CreateAccessPolicy(ctx, "research", "bindings:\n- role: viewer\n  members: [\"user:x\"]\n"); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteAccessPolicy(ctx, ""); err != substrate.ErrGlobalAccessPolicy {
		t.Fatalf("global delete: %v", err)
	}
	if err := c.DeleteAccessPolicy(ctx, "research"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := c.GetAccessPolicy(ctx, "research"); ok {
		t.Fatal("deleted policy still there")
	}
}
