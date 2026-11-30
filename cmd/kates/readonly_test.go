package main

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// recordingClient records every method called on it.
type recordingClient struct{ calls *[]string }

func (c recordingClient) rec(name string) { *c.calls = append(*c.calls, name) }

func (c recordingClient) Identity() string { c.rec("Identity"); return "rec" }
func (c recordingClient) ListAtespaces(context.Context) ([]substrate.Atespace, error) {
	c.rec("ListAtespaces")
	return []substrate.Atespace{{Name: "a"}}, nil
}
func (c recordingClient) ListActors(context.Context, string) ([]substrate.Actor, error) {
	c.rec("ListActors")
	return []substrate.Actor{{Ref: substrate.Ref{Atespace: "a", Name: "x"}}}, nil
}
func (c recordingClient) ListWorkers(context.Context) ([]substrate.Worker, error) {
	c.rec("ListWorkers")
	return []substrate.Worker{{Name: "w"}}, nil
}
func (c recordingClient) ListTemplates(context.Context, string) ([]substrate.Template, error) {
	c.rec("ListTemplates")
	return []substrate.Template{{Ref: substrate.Ref{Atespace: "a", Name: "t"}}}, nil
}
func (c recordingClient) ListTags(context.Context, string) ([]substrate.Tag, error) {
	c.rec("ListTags")
	return []substrate.Tag{{Ref: substrate.Ref{Atespace: "a", Name: "g"}}}, nil
}
func (c recordingClient) Describe(context.Context, substrate.Kind, substrate.Ref) (string, error) {
	c.rec("Describe")
	return "yaml", nil
}
func (c recordingClient) SuspendActor(context.Context, substrate.Ref, substrate.SuspendMode) error {
	c.rec("SuspendActor")
	return nil
}
func (c recordingClient) ResumeActor(context.Context, substrate.Ref) error {
	c.rec("ResumeActor")
	return nil
}
func (c recordingClient) RevertActor(context.Context, substrate.Ref) error {
	c.rec("RevertActor")
	return nil
}
func (c recordingClient) UpdateActor(context.Context, substrate.Ref, string) error {
	c.rec("UpdateActor")
	return nil
}
func (c recordingClient) CreateActor(context.Context, substrate.NewActor) error {
	c.rec("CreateActor")
	return nil
}
func (c recordingClient) DeleteActor(context.Context, substrate.Ref) error {
	c.rec("DeleteActor")
	return nil
}
func (c recordingClient) CreateTemplate(context.Context, string) (substrate.Ref, error) {
	c.rec("CreateTemplate")
	return substrate.Ref{}, nil
}
func (c recordingClient) DeleteTemplate(context.Context, substrate.Ref) error {
	c.rec("DeleteTemplate")
	return nil
}
func (c recordingClient) CreateAtespace(context.Context, string) error {
	c.rec("CreateAtespace")
	return nil
}
func (c recordingClient) DeleteAtespace(context.Context, string) error {
	c.rec("DeleteAtespace")
	return nil
}
func (c recordingClient) CreateTag(context.Context, substrate.NewTag) error {
	c.rec("CreateTag")
	return nil
}
func (c recordingClient) SetTagPublished(context.Context, substrate.Ref, bool) error {
	c.rec("SetTagPublished")
	return nil
}
func (c recordingClient) DeleteTag(context.Context, substrate.Ref) error {
	c.rec("DeleteTag")
	return nil
}

func (c recordingClient) GetEgressPolicy(context.Context, substrate.Ref) (string, bool, error) {
	c.rec("GetEgressPolicy")
	return "rules: []", true, nil
}
func (c recordingClient) CreateEgressPolicy(context.Context, substrate.Ref, string) error {
	c.rec("CreateEgressPolicy")
	return nil
}
func (c recordingClient) UpdateEgressPolicy(context.Context, substrate.Ref, string) error {
	c.rec("UpdateEgressPolicy")
	return nil
}
func (c recordingClient) DeleteEgressPolicy(context.Context, substrate.Ref) error {
	c.rec("DeleteEgressPolicy")
	return nil
}
func (c recordingClient) GetAccessPolicy(context.Context, string) (string, bool, error) {
	c.rec("GetAccessPolicy")
	return "bindings: []", true, nil
}
func (c recordingClient) CreateAccessPolicy(context.Context, string, string) error {
	c.rec("CreateAccessPolicy")
	return nil
}
func (c recordingClient) UpdateAccessPolicy(context.Context, string, string) error {
	c.rec("UpdateAccessPolicy")
	return nil
}
func (c recordingClient) DeleteAccessPolicy(context.Context, string) error {
	c.rec("DeleteAccessPolicy")
	return nil
}

func TestReadOnlyClient(t *testing.T) {
	var calls []string
	c := readOnly(recordingClient{&calls})
	ctx, ref := context.Background(), substrate.Ref{Atespace: "a", Name: "x"}
	for name, call := range map[string]func() error{
		"SuspendActor": func() error { return c.SuspendActor(ctx, ref, substrate.SuspendAsync) },
		"ResumeActor":  func() error { return c.ResumeActor(ctx, ref) },
		"RevertActor":  func() error { return c.RevertActor(ctx, ref) },
		"UpdateActor":  func() error { return c.UpdateActor(ctx, ref, "metadata: {}") },
		"CreateActor":  func() error { return c.CreateActor(ctx, substrate.NewActor{Ref: ref, Template: ref}) },
		"DeleteActor":  func() error { return c.DeleteActor(ctx, ref) },
		"CreateTemplate": func() error {
			_, err := c.CreateTemplate(ctx, "metadata: {atespace: a, name: t}")
			return err
		},
		"DeleteTemplate":     func() error { return c.DeleteTemplate(ctx, ref) },
		"CreateAtespace":     func() error { return c.CreateAtespace(ctx, "a") },
		"DeleteAtespace":     func() error { return c.DeleteAtespace(ctx, "a") },
		"CreateTag":          func() error { return c.CreateTag(ctx, substrate.NewTag{Ref: ref, Actor: "x"}) },
		"SetTagPublished":    func() error { return c.SetTagPublished(ctx, ref, true) },
		"DeleteTag":          func() error { return c.DeleteTag(ctx, ref) },
		"CreateEgressPolicy": func() error { return c.CreateEgressPolicy(ctx, ref, "rules: []") },
		"UpdateEgressPolicy": func() error { return c.UpdateEgressPolicy(ctx, ref, "rules: []") },
		"DeleteEgressPolicy": func() error { return c.DeleteEgressPolicy(ctx, ref) },
		"CreateAccessPolicy": func() error { return c.CreateAccessPolicy(ctx, "a", "bindings: []") },
		"UpdateAccessPolicy": func() error { return c.UpdateAccessPolicy(ctx, "", "bindings: []") },
		"DeleteAccessPolicy": func() error { return c.DeleteAccessPolicy(ctx, "a") },
	} {
		err := call()
		var e *substrate.Error
		if !asSubstrateError(err, &e) || e.Kind != substrate.ErrOther || e.Msg != "read-only mode" {
			t.Errorf("%s: err = %v, want read-only mode", name, err)
		}
	}
	if len(calls) != 0 {
		t.Fatalf("mutating calls reached the inner client: %v", calls)
	}
	if _, ok, err := c.GetEgressPolicy(ctx, ref); err != nil || !ok {
		t.Error("GetEgressPolicy not delegated")
	}
	if _, ok, err := c.GetAccessPolicy(ctx, ""); err != nil || !ok {
		t.Error("GetAccessPolicy not delegated")
	}
	if c.Identity() != "rec" {
		t.Error("Identity not delegated")
	}
	if as, err := c.ListAtespaces(ctx); err != nil || len(as) != 1 {
		t.Error("ListAtespaces not delegated")
	}
	if as, err := c.ListActors(ctx, ""); err != nil || len(as) != 1 {
		t.Error("ListActors not delegated")
	}
	if ws, err := c.ListWorkers(ctx); err != nil || len(ws) != 1 {
		t.Error("ListWorkers not delegated")
	}
	if ts, err := c.ListTemplates(ctx, ""); err != nil || len(ts) != 1 {
		t.Error("ListTemplates not delegated")
	}
	if tg, err := c.ListTags(ctx, ""); err != nil || len(tg) != 1 {
		t.Error("ListTags not delegated")
	}
	if y, err := c.Describe(ctx, substrate.KindActor, ref); err != nil || y != "yaml" {
		t.Error("Describe not delegated")
	}
	want := []string{"GetEgressPolicy", "GetAccessPolicy", "Identity", "ListAtespaces", "ListActors", "ListWorkers", "ListTemplates", "ListTags", "Describe"}
	if !slices.Equal(calls, want) {
		t.Errorf("delegated calls = %v, want %v", calls, want)
	}
}

func TestUIConfigReadOnlyWrapsClient(t *testing.T) {
	for _, ro := range []bool{false, true} {
		c := demo.New(demo.Options{Seed: 1, Now: func() time.Time { return time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) }})
		cfg := uiConfig(options{readonly: ro, refresh: 2 * time.Second}, c, c, c, c, c.Forwarder(), "demo")
		ref := substrate.Ref{Atespace: "support", Name: "frontend-0"}
		err := cfg.Client.SuspendActor(context.Background(), ref, substrate.SuspendSync)
		actors, _ := c.ListActors(context.Background(), "support")
		var state substrate.ActorState
		for _, a := range actors {
			if a.Ref == ref {
				state = a.State
			}
		}
		switch {
		case ro && (err == nil || state != substrate.StateRunning):
			t.Errorf("readonly: err %v, state %v; want refused and RUNNING", err, state)
		case !ro && (err != nil || state != substrate.StateSuspending):
			t.Errorf("read-write: err %v, state %v; want SUSPENDING", err, state)
		}
		scaleErr := cfg.Pools.ScalePool(context.Background(), "ate-system", "pool-a", 3, 4)
		pools, _ := c.ListPools(context.Background())
		switch {
		case ro && (scaleErr == nil || scaleErr.Error() != "read-only mode" || pools[0].Desired != 3):
			t.Errorf("readonly: scale err %v, desired %d; want refused and 3", scaleErr, pools[0].Desired)
		case !ro && (scaleErr != nil || pools[0].Desired != 4):
			t.Errorf("read-write: scale err %v, desired %d; want 4", scaleErr, pools[0].Desired)
		}
		tn, fwdErr := cfg.Forwards.Forward(context.Background(), ref, "127.0.0.1", substrate.PortMapping{Local: 8000, Remote: 80})
		switch {
		case ro && (fwdErr == nil || fwdErr.Error() != "read-only mode"):
			t.Errorf("readonly: forward err %v; want refused", fwdErr)
		case !ro && fwdErr != nil:
			t.Errorf("read-write: forward err %v", fwdErr)
		case !ro:
			_ = tn.Close()
		}
		if cfg.ReadOnly != ro {
			t.Errorf("Config.ReadOnly = %v, want %v", cfg.ReadOnly, ro)
		}
	}
}

// recordingPools records every method called on it.
type recordingPools struct{ calls *[]string }

func (p recordingPools) ListPools(context.Context) ([]substrate.Pool, error) {
	*p.calls = append(*p.calls, "ListPools")
	return []substrate.Pool{{Namespace: "ns", Name: "p"}}, nil
}
func (p recordingPools) ScalePool(context.Context, string, string, int32, int32) error {
	*p.calls = append(*p.calls, "ScalePool")
	return nil
}
func (p recordingPools) DescribePool(context.Context, string, string) (string, error) {
	*p.calls = append(*p.calls, "DescribePool")
	return "yaml", nil
}
func (p recordingPools) RemoveWorker(context.Context, string, string, string, int32) error {
	*p.calls = append(*p.calls, "RemoveWorker")
	return nil
}
func (p recordingPools) ScaleDownPool(context.Context, string, string, int32, []string) error {
	*p.calls = append(*p.calls, "ScaleDownPool")
	return nil
}
func (p recordingPools) SetPoolResources(context.Context, string, string, substrate.Compute, substrate.Compute) error {
	*p.calls = append(*p.calls, "SetPoolResources")
	return nil
}

func TestReadOnlyPools(t *testing.T) {
	var calls []string
	p := readOnlyPools(recordingPools{&calls})
	ctx := context.Background()
	err := p.ScalePool(ctx, "ns", "p", 1, 2)
	var e *substrate.Error
	if !asSubstrateError(err, &e) || e.Kind != substrate.ErrOther || e.Msg != "read-only mode" {
		t.Errorf("ScalePool: err = %v, want read-only mode", err)
	}
	if len(calls) != 0 {
		t.Fatalf("ScalePool reached the inner source: %v", calls)
	}
	err = p.RemoveWorker(ctx, "ns", "p", "p-0", 2)
	if !asSubstrateError(err, &e) || e.Kind != substrate.ErrOther || e.Msg != "read-only mode" {
		t.Errorf("RemoveWorker: err = %v, want read-only mode", err)
	}
	if len(calls) != 0 {
		t.Fatalf("RemoveWorker reached the inner source: %v", calls)
	}
	err = p.ScaleDownPool(ctx, "ns", "p", 2, []string{"p-0"})
	if !asSubstrateError(err, &e) || e.Kind != substrate.ErrOther || e.Msg != "read-only mode" {
		t.Errorf("ScaleDownPool: err = %v, want read-only mode", err)
	}
	if len(calls) != 0 {
		t.Fatalf("ScaleDownPool reached the inner source: %v", calls)
	}
	err = p.SetPoolResources(ctx, "ns", "p", substrate.Compute{}, substrate.Compute{CPURequest: "1"})
	if !asSubstrateError(err, &e) || e.Kind != substrate.ErrOther || e.Msg != "read-only mode" {
		t.Errorf("SetPoolResources: err = %v, want read-only mode", err)
	}
	if len(calls) != 0 {
		t.Fatalf("SetPoolResources reached the inner source: %v", calls)
	}
	if ps, err := p.ListPools(ctx); err != nil || len(ps) != 1 {
		t.Error("ListPools not delegated")
	}
	if y, err := p.DescribePool(ctx, "ns", "p"); err != nil || y != "yaml" {
		t.Error("DescribePool not delegated")
	}
	if want := []string{"ListPools", "DescribePool"}; !slices.Equal(calls, want) {
		t.Errorf("delegated calls = %v, want %v", calls, want)
	}
	if readOnlyPools(nil) != nil {
		t.Error("readOnlyPools(nil) is not nil")
	}
}

func asSubstrateError(err error, target **substrate.Error) bool { return errors.As(err, target) }
