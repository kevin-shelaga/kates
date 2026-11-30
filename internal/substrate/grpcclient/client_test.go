package grpcclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kevin-shelaga/kates/internal/substrate"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeControl struct {
	ateapi.UnimplementedControlServer
	listActors    func(*ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error)
	listWorkers   func(*ateapi.ListWorkersRequest) (*ateapi.ListWorkersResponse, error)
	listAtespaces func(*ateapi.ListAtespacesRequest) (*ateapi.ListAtespacesResponse, error)
	getActor      func(*ateapi.GetActorRequest) (*ateapi.Actor, error)
	suspend       func(*ateapi.SuspendActorRequest) (*ateapi.SuspendActorResponse, error)
	resume        func(*ateapi.ResumeActorRequest) (*ateapi.ResumeActorResponse, error)
	revert        func(*ateapi.RevertActorRequest) (*ateapi.RevertActorResponse, error)
	listTemplates func(*ateapi.ListActorTemplatesRequest) (*ateapi.ListActorTemplatesResponse, error)
	getTemplate   func(*ateapi.GetActorTemplateRequest) (*ateapi.ActorTemplate, error)
	getWorker     func(*ateapi.GetWorkerRequest) (*ateapi.Worker, error)
	getAtespace   func(*ateapi.GetAtespaceRequest) (*ateapi.Atespace, error)
	updateActor   func(*ateapi.UpdateActorRequest) (*ateapi.Actor, error)
	listTags      func(*ateapi.ListTagsRequest) (*ateapi.ListTagsResponse, error)
	getTag        func(*ateapi.GetTagRequest) (*ateapi.Tag, error)

	// mutate answers the create, update and delete calls the tests of
	// mutate_test.go make, with the call's context, so they can check its
	// deadline.
	mutate func(ctx context.Context, req proto.Message) (proto.Message, error)
}

func (f *fakeControl) UpdateActor(_ context.Context, r *ateapi.UpdateActorRequest) (*ateapi.Actor, error) {
	return f.updateActor(r)
}

func (f *fakeControl) GetActorTemplate(_ context.Context, r *ateapi.GetActorTemplateRequest) (*ateapi.ActorTemplate, error) {
	return f.getTemplate(r)
}
func (f *fakeControl) GetWorker(_ context.Context, r *ateapi.GetWorkerRequest) (*ateapi.Worker, error) {
	return f.getWorker(r)
}
func (f *fakeControl) GetAtespace(_ context.Context, r *ateapi.GetAtespaceRequest) (*ateapi.Atespace, error) {
	return f.getAtespace(r)
}

func (f *fakeControl) ListActorTemplates(_ context.Context, r *ateapi.ListActorTemplatesRequest) (*ateapi.ListActorTemplatesResponse, error) {
	return f.listTemplates(r)
}

func (f *fakeControl) ListActors(_ context.Context, r *ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error) {
	return f.listActors(r)
}
func (f *fakeControl) ListWorkers(_ context.Context, r *ateapi.ListWorkersRequest) (*ateapi.ListWorkersResponse, error) {
	return f.listWorkers(r)
}
func (f *fakeControl) ListAtespaces(_ context.Context, r *ateapi.ListAtespacesRequest) (*ateapi.ListAtespacesResponse, error) {
	return f.listAtespaces(r)
}
func (f *fakeControl) GetActor(_ context.Context, r *ateapi.GetActorRequest) (*ateapi.Actor, error) {
	return f.getActor(r)
}
func (f *fakeControl) SuspendActor(_ context.Context, r *ateapi.SuspendActorRequest) (*ateapi.SuspendActorResponse, error) {
	return f.suspend(r)
}
func (f *fakeControl) ResumeActor(_ context.Context, r *ateapi.ResumeActorRequest) (*ateapi.ResumeActorResponse, error) {
	return f.resume(r)
}
func (f *fakeControl) RevertActor(_ context.Context, r *ateapi.RevertActorRequest) (*ateapi.RevertActorResponse, error) {
	return f.revert(r)
}

func newTestClient(t *testing.T, f *fakeControl) substrate.Client {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	ateapi.RegisterControlServer(srv, f)
	go func() { _ = srv.Serve(lis) }()
	cc, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cc.Close(); srv.Stop() })
	return New(cc, "tester")
}

func pbActor(atespace, name string) *ateapi.Actor {
	return &ateapi.Actor{Metadata: &ateapi.ResourceMetadata{Atespace: atespace, Name: name, Uid: "uid-" + name}}
}

func TestIdentity(t *testing.T) {
	c := newTestClient(t, &fakeControl{})
	if c.Identity() != "tester" {
		t.Fatalf("identity = %q", c.Identity())
	}
}

func TestListActorsPaginatesAndDedupes(t *testing.T) {
	var mu sync.Mutex
	var reqs []*ateapi.ListActorsRequest
	f := &fakeControl{listActors: func(r *ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		reqs = append(reqs, r)
		if r.GetOptions().GetPageToken() == "" {
			return &ateapi.ListActorsResponse{Actors: []*ateapi.Actor{pbActor("s", "a"), pbActor("s", "b")}, NextPageToken: "t1"}, nil
		}
		return &ateapi.ListActorsResponse{Actors: []*ateapi.Actor{pbActor("s", "b"), pbActor("s", "c")}}, nil
	}}
	got, err := newTestClient(t, f).ListActors(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d actors: %+v", len(got), got)
	}
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if reqs[0].GetOptions().GetPageSize() != 500 {
		t.Errorf("page size = %d", reqs[0].GetOptions().GetPageSize())
	}
	if reqs[1].GetOptions().GetPageToken() != "t1" {
		t.Errorf("second token = %q", reqs[1].GetOptions().GetPageToken())
	}
}

func TestListActorsDedupeKeepsLast(t *testing.T) {
	f := &fakeControl{listActors: func(r *ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error) {
		if r.GetOptions().GetPageToken() == "" {
			a := pbActor("s", "b")
			a.Status = &ateapi.ActorStatus{State: ateapi.ActorState_ACTOR_STATE_RUNNING}
			return &ateapi.ListActorsResponse{Actors: []*ateapi.Actor{a}, NextPageToken: "t1"}, nil
		}
		a := pbActor("s", "b")
		a.Status = &ateapi.ActorStatus{State: ateapi.ActorState_ACTOR_STATE_SUSPENDED}
		return &ateapi.ListActorsResponse{Actors: []*ateapi.Actor{a}}, nil
	}}
	got, err := newTestClient(t, f).ListActors(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].State != substrate.StateSuspended {
		t.Fatalf("got %+v", got)
	}
}

func TestListActorsRepeatedTokenStops(t *testing.T) {
	calls := 0
	f := &fakeControl{listActors: func(*ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error) {
		calls++
		return &ateapi.ListActorsResponse{Actors: []*ateapi.Actor{pbActor("s", "a")}, NextPageToken: "same"}, nil
	}}
	_, err := newTestClient(t, f).ListActors(context.Background(), "")
	if err == nil {
		t.Fatal("expected error for repeated page token")
	}
	if calls > 3 {
		t.Fatalf("client kept paging: %d calls", calls)
	}
}

func TestListActorsAlternatingTokensStops(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	f := &fakeControl{listActors: func(r *ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		next := "A"
		if r.GetOptions().GetPageToken() == "A" {
			next = "B"
		}
		return &ateapi.ListActorsResponse{Actors: []*ateapi.Actor{pbActor("s", "a")}, NextPageToken: next}, nil
	}}
	_, err := newTestClient(t, f).ListActors(context.Background(), "")
	if err == nil {
		t.Fatal("expected an error for a page token sequence that repeats")
	}
	if !strings.Contains(err.Error(), "page token") {
		t.Errorf("err = %v", err)
	}
	if calls > 4 {
		t.Fatalf("client kept paging: %d calls", calls)
	}
}

func TestPaginateStopsAfterMaxPages(t *testing.T) {
	calls := 0
	err := paginate(context.Background(), func(context.Context, string) (string, error) {
		calls++
		return fmt.Sprintf("t%d", calls), nil // a fresh token every page, forever
	})
	if err == nil || !strings.Contains(err.Error(), "1000 pages") {
		t.Fatalf("err = %v, want a page cap error", err)
	}
	if calls != maxPages {
		t.Errorf("calls = %d, want %d", calls, maxPages)
	}
}

func TestListActorsScopePassedThrough(t *testing.T) {
	var got string
	f := &fakeControl{listActors: func(r *ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error) {
		got = r.GetAtespace()
		return &ateapi.ListActorsResponse{}, nil
	}}
	if _, err := newTestClient(t, f).ListActors(context.Background(), "support"); err != nil {
		t.Fatal(err)
	}
	if got != "support" {
		t.Fatalf("atespace = %q", got)
	}
}

func TestActorMapping(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	crashed := created.Add(time.Hour)
	f := &fakeControl{listActors: func(*ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error) {
		run := &ateapi.Actor{
			Metadata:      &ateapi.ResourceMetadata{Atespace: "s", Name: "run", Uid: "u1", CreateTime: timestamppb.New(created)},
			ActorTemplate: &ateapi.ObjectRef{Atespace: "s", Name: "tmpl"},
			Status: &ateapi.ActorStatus{
				State: ateapi.ActorState_ACTOR_STATE_RUNNING,
				WorkerAssignment: &ateapi.WorkerAssignment{
					Worker:          &ateapi.ObjectRef{Name: "w1"},
					WorkerNamespace: "ns", WorkerPool: "pool", WorkerPod: "pod", NodeName: "node",
				},
				Snapshots: []*ateapi.Snapshot{{}, {}},
			},
		}
		crash := &ateapi.Actor{
			Metadata: &ateapi.ResourceMetadata{Atespace: "s", Name: "crash"},
			Status: &ateapi.ActorStatus{
				State: ateapi.ActorState_ACTOR_STATE_CRASHED,
				Crash: &ateapi.ActorCrash{Message: "boom", CrashTime: timestamppb.New(crashed)},
			},
		}
		return &ateapi.ListActorsResponse{Actors: []*ateapi.Actor{run, crash}}, nil
	}}
	got, err := newTestClient(t, f).ListActors(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	r, c := got[0], got[1]
	if r.Ref != (substrate.Ref{Atespace: "s", Name: "run"}) || r.UID != "u1" || r.State != substrate.StateRunning || r.Snapshots != 2 ||
		r.Template != (substrate.Ref{Atespace: "s", Name: "tmpl"}) || !r.Created.Equal(created) {
		t.Errorf("running actor = %+v", r)
	}
	want := substrate.Assignment{Worker: "w1", Namespace: "ns", Pool: "pool", Pod: "pod", Node: "node"}
	if r.Assignment == nil || *r.Assignment != want {
		t.Errorf("assignment = %+v", r.Assignment)
	}
	if c.State != substrate.StateCrashed || c.Assignment != nil || c.CrashMessage != "boom" || !c.CrashTime.Equal(crashed) {
		t.Errorf("crashed actor = %+v", c)
	}
}

func TestUnknownStateIsUnspecified(t *testing.T) {
	f := &fakeControl{listActors: func(*ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error) {
		a := pbActor("s", "a")
		a.Status = &ateapi.ActorStatus{State: ateapi.ActorState(99)}
		return &ateapi.ListActorsResponse{Actors: []*ateapi.Actor{a}}, nil
	}}
	got, err := newTestClient(t, f).ListActors(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got[0].State != substrate.StateUnspecified {
		t.Fatalf("state = %v", got[0].State)
	}
}

func TestNilNestedMessagesDoNotPanic(t *testing.T) {
	f := &fakeControl{
		listActors: func(*ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error) {
			return &ateapi.ListActorsResponse{Actors: []*ateapi.Actor{{}}}, nil
		},
		listWorkers: func(*ateapi.ListWorkersRequest) (*ateapi.ListWorkersResponse, error) {
			return &ateapi.ListWorkersResponse{Workers: []*ateapi.Worker{{}}}, nil
		},
	}
	c := newTestClient(t, f)
	as, err := c.ListActors(context.Background(), "")
	if err != nil || len(as) != 1 || as[0].Assignment != nil || as[0].State != substrate.StateUnspecified {
		t.Fatalf("actors = %+v, err = %v", as, err)
	}
	ws, err := c.ListWorkers(context.Background())
	if err != nil || len(ws) != 1 || ws[0].State != substrate.WorkerUnspecified || ws[0].Capacity != (substrate.Resources{}) {
		t.Fatalf("workers = %+v, err = %v", ws, err)
	}
}

func TestWorkerMapping(t *testing.T) {
	f := &fakeControl{listWorkers: func(*ateapi.ListWorkersRequest) (*ateapi.ListWorkersResponse, error) {
		return &ateapi.ListWorkersResponse{Workers: []*ateapi.Worker{{
			Metadata:        &ateapi.ResourceMetadata{Name: "w1"},
			WorkerNamespace: "ns", WorkerPool: "pool", WorkerPod: "pod", NodeName: "node",
			Status: &ateapi.WorkerStatus{
				State:     ateapi.WorkerState_WORKER_STATE_DRAINING,
				Capacity:  &ateapi.WorkerResources{CpuMillicores: 4000, MemoryBytes: 8 << 30, Actors: 10},
				Allocated: &ateapi.WorkerResources{CpuMillicores: 1000, MemoryBytes: 1 << 30, Actors: 3},
			},
		}}}, nil
	}}
	got, err := newTestClient(t, f).ListWorkers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := substrate.Worker{
		Name: "w1", Namespace: "ns", Pool: "pool", Pod: "pod", Node: "node", State: substrate.WorkerDraining,
		Capacity:  substrate.Resources{CPUMilli: 4000, MemBytes: 8 << 30, Actors: 10},
		Allocated: substrate.Resources{CPUMilli: 1000, MemBytes: 1 << 30, Actors: 3},
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v", got)
	}
}

func TestListAtespacesAndWorkersPaginate(t *testing.T) {
	f := &fakeControl{
		listAtespaces: func(r *ateapi.ListAtespacesRequest) (*ateapi.ListAtespacesResponse, error) {
			if r.GetOptions().GetPageToken() == "" {
				return &ateapi.ListAtespacesResponse{Atespaces: []*ateapi.Atespace{{Metadata: &ateapi.ResourceMetadata{Name: "x"}}}, NextPageToken: "n"}, nil
			}
			return &ateapi.ListAtespacesResponse{Atespaces: []*ateapi.Atespace{{Metadata: &ateapi.ResourceMetadata{Name: "y"}}}}, nil
		},
		listWorkers: func(r *ateapi.ListWorkersRequest) (*ateapi.ListWorkersResponse, error) {
			if r.GetOptions().GetPageToken() == "" {
				return &ateapi.ListWorkersResponse{Workers: []*ateapi.Worker{{Metadata: &ateapi.ResourceMetadata{Name: "w1"}}}, NextPageToken: "n"}, nil
			}
			return &ateapi.ListWorkersResponse{Workers: []*ateapi.Worker{{Metadata: &ateapi.ResourceMetadata{Name: "w2"}}}}, nil
		},
	}
	c := newTestClient(t, f)
	as, err := c.ListAtespaces(context.Background())
	if err != nil || len(as) != 2 || as[1].Name != "y" {
		t.Fatalf("atespaces = %+v, err = %v", as, err)
	}
	ws, err := c.ListWorkers(context.Background())
	if err != nil || len(ws) != 2 || ws[1].Name != "w2" {
		t.Fatalf("workers = %+v, err = %v", ws, err)
	}
}

func TestSuspendSendsRef(t *testing.T) {
	var got *ateapi.ObjectRef
	f := &fakeControl{suspend: func(r *ateapi.SuspendActorRequest) (*ateapi.SuspendActorResponse, error) {
		got = r.GetActor()
		return &ateapi.SuspendActorResponse{}, nil
	}}
	if err := newTestClient(t, f).SuspendActor(context.Background(), substrate.Ref{Atespace: "support", Name: "a"}, substrate.SuspendAsync); err != nil {
		t.Fatal(err)
	}
	if got.GetAtespace() != "support" || got.GetName() != "a" {
		t.Fatalf("ref = %v", got)
	}
}

func TestResumeAndRevertSendRef(t *testing.T) {
	var resumed, reverted *ateapi.ObjectRef
	f := &fakeControl{
		resume: func(r *ateapi.ResumeActorRequest) (*ateapi.ResumeActorResponse, error) {
			resumed = r.GetActor()
			return &ateapi.ResumeActorResponse{}, nil
		},
		revert: func(r *ateapi.RevertActorRequest) (*ateapi.RevertActorResponse, error) {
			reverted = r.GetActor()
			return &ateapi.RevertActorResponse{}, nil
		},
	}
	c := newTestClient(t, f)
	if err := c.ResumeActor(context.Background(), substrate.Ref{Atespace: "s", Name: "r"}); err != nil {
		t.Fatal(err)
	}
	if err := c.RevertActor(context.Background(), substrate.Ref{Atespace: "s", Name: "v"}); err != nil {
		t.Fatal(err)
	}
	if resumed.GetName() != "r" || resumed.GetAtespace() != "s" || reverted.GetName() != "v" || reverted.GetAtespace() != "s" {
		t.Fatalf("resumed = %v, reverted = %v", resumed, reverted)
	}
}

func TestErrorMapping(t *testing.T) {
	denied := `actor "x" lacks "can_list_workers" on "global:root"`
	cases := []struct {
		name    string
		err     error
		kind    substrate.ErrKind
		perm    string
		contain string
	}{
		{"permission", status.Error(codes.PermissionDenied, denied), substrate.ErrPermission, "can_list_workers", denied},
		{"permission no match", status.Error(codes.PermissionDenied, "nope"), substrate.ErrPermission, "", "nope"},
		{"unauthenticated", status.Error(codes.Unauthenticated, "who"), substrate.ErrUnauthenticated, "", "who"},
		{"aborted", status.Error(codes.Aborted, "changed"), substrate.ErrAborted, "", "changed"},
		{"failed precondition", status.Error(codes.FailedPrecondition, "actor has no local snapshot"), substrate.ErrOther, "", "actor has no local snapshot"},
		{"unavailable", status.Error(codes.Unavailable, "down"), substrate.ErrUnavailable, "", "down"},
		{"deadline", status.Error(codes.DeadlineExceeded, "slow"), substrate.ErrUnavailable, "", "slow"},
		{"unimplemented", status.Error(codes.Unimplemented, "x"), substrate.ErrMismatch, "", "kates was built for Substrate v1.0.0"},
		{"not found", status.Error(codes.NotFound, "gone"), substrate.ErrNotFound, "", "gone"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeControl{listWorkers: func(*ateapi.ListWorkersRequest) (*ateapi.ListWorkersResponse, error) {
				return nil, tc.err
			}}
			_, err := newTestClient(t, f).ListWorkers(context.Background())
			if err == nil {
				t.Fatal("expected error")
			}
			if substrate.KindOf(err) != tc.kind {
				t.Fatalf("kind = %v, want %v (%v)", substrate.KindOf(err), tc.kind, err)
			}
			var e *substrate.Error
			if !asError(err, &e) || e.Permission != tc.perm {
				t.Errorf("permission = %+v, want %q", e, tc.perm)
			}
			if !strings.Contains(err.Error(), tc.contain) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.contain)
			}
		})
	}
}

func TestDescribeActorYAML(t *testing.T) {
	f := &fakeControl{getActor: func(r *ateapi.GetActorRequest) (*ateapi.Actor, error) {
		if r.GetActor().GetName() != "a" || r.GetActor().GetAtespace() != "s" {
			return nil, status.Error(codes.NotFound, "no")
		}
		return pbActor("s", "a"), nil
	}}
	out, err := newTestClient(t, f).Describe(context.Background(), substrate.KindActor, substrate.Ref{Atespace: "s", Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "name: a") || !strings.Contains(out, "uid:") {
		t.Fatalf("yaml = %q", out)
	}
}

func asError(err error, target **substrate.Error) bool { return errors.As(err, target) }

func TestWorkerStateMapping(t *testing.T) {
	want := map[ateapi.WorkerState]substrate.WorkerState{
		ateapi.WorkerState_WORKER_STATE_UNSPECIFIED: substrate.WorkerUnspecified,
		ateapi.WorkerState_WORKER_STATE_ACTIVE:      substrate.WorkerActive,
		ateapi.WorkerState_WORKER_STATE_DRAINING:    substrate.WorkerDraining,
		ateapi.WorkerState_WORKER_STATE_UNAVAILABLE: substrate.WorkerUnavailable,
		ateapi.WorkerState(99):                      substrate.WorkerUnspecified,
	}
	// Every value the v1 enum defines is mapped.
	for v := range ateapi.WorkerState_name {
		if _, ok := want[ateapi.WorkerState(v)]; !ok {
			t.Errorf("enum value %v is not covered by this test", ateapi.WorkerState(v))
		}
	}
	for in, out := range want {
		if got := mapWorkerState(in); got != out {
			t.Errorf("mapWorkerState(%v) = %v, want %v", in, got, out)
		}
	}
}

func pbTemplate(atespace, name string, images ...string) *ateapi.ActorTemplate {
	t := &ateapi.ActorTemplate{Metadata: &ateapi.ResourceMetadata{Atespace: atespace, Name: name, CreateTime: timestamppb.New(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))}}
	for i, im := range images {
		t.Containers = append(t.Containers, &ateapi.Container{Name: fmt.Sprintf("c%d", i), Image: im})
	}
	return t
}

func TestListTemplatesPaginatesAndMaps(t *testing.T) {
	var mu sync.Mutex
	var reqs []*ateapi.ListActorTemplatesRequest
	f := &fakeControl{listTemplates: func(r *ateapi.ListActorTemplatesRequest) (*ateapi.ListActorTemplatesResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		reqs = append(reqs, r)
		if r.GetOptions().GetPageToken() == "" {
			return &ateapi.ListActorTemplatesResponse{ActorTemplates: []*ateapi.ActorTemplate{pbTemplate("s", "a", "img-a@sha256:1"), pbTemplate("s", "b", "old")}, NextPageToken: "t1"}, nil
		}
		return &ateapi.ListActorTemplatesResponse{ActorTemplates: []*ateapi.ActorTemplate{pbTemplate("s", "b", "img-b@sha256:2", "side@sha256:3")}}, nil
	}}
	got, err := newTestClient(t, f).ListTemplates(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 || reqs[0].GetAtespace() != "" || reqs[0].GetOptions().GetPageSize() != 500 || reqs[1].GetOptions().GetPageToken() != "t1" {
		t.Fatalf("requests = %v", reqs)
	}
	if len(got) != 2 {
		t.Fatalf("got %d templates (a template listed twice is kept once): %+v", len(got), got)
	}
	b := got[1]
	if b.Ref != (substrate.Ref{Atespace: "s", Name: "b"}) || len(b.Images) != 2 || b.Images[0] != "img-b@sha256:2" || b.Created.IsZero() ||
		strings.Join(b.Containers, ",") != "c0,c1" {
		t.Errorf("template b = %+v", b)
	}
}

func TestListTemplatesScopeAndErrors(t *testing.T) {
	f := &fakeControl{listTemplates: func(r *ateapi.ListActorTemplatesRequest) (*ateapi.ListActorTemplatesResponse, error) {
		if r.GetAtespace() != "one" {
			return nil, status.Error(codes.InvalidArgument, "wrong scope")
		}
		return nil, status.Error(codes.PermissionDenied, `identity lacks "can_list_actor_templates"`)
	}}
	_, err := newTestClient(t, f).ListTemplates(context.Background(), "one")
	var e *substrate.Error
	if !asError(err, &e) || e.Kind != substrate.ErrPermission || e.Permission != "can_list_actor_templates" {
		t.Fatalf("err = %v", err)
	}
}

func TestDescribeEachKind(t *testing.T) {
	f := &fakeControl{
		getTemplate: func(r *ateapi.GetActorTemplateRequest) (*ateapi.ActorTemplate, error) {
			return pbTemplate(r.GetActorTemplate().GetAtespace(), r.GetActorTemplate().GetName(), "img@sha256:1"), nil
		},
		getWorker: func(r *ateapi.GetWorkerRequest) (*ateapi.Worker, error) {
			if r.GetWorker().GetAtespace() != "" {
				return nil, status.Error(codes.InvalidArgument, "workers have no atespace")
			}
			return &ateapi.Worker{Metadata: &ateapi.ResourceMetadata{Name: r.GetWorker().GetName()}, WorkerPool: "pool-x"}, nil
		},
		getAtespace: func(r *ateapi.GetAtespaceRequest) (*ateapi.Atespace, error) {
			return &ateapi.Atespace{Metadata: &ateapi.ResourceMetadata{Name: r.GetAtespace().GetName()}}, nil
		},
	}
	c := newTestClient(t, f)
	ctx := context.Background()
	for _, tc := range []struct {
		kind substrate.Kind
		ref  substrate.Ref
		want []string
	}{
		{substrate.KindTemplate, substrate.Ref{Atespace: "s", Name: "tpl"}, []string{"name: tpl", "image: img@sha256:1"}},
		{substrate.KindWorker, substrate.Ref{Name: "w1"}, []string{"name: w1", "worker_pool: pool-x"}},
		{substrate.KindAtespace, substrate.Ref{Name: "space"}, []string{"name: space"}},
	} {
		out, err := c.Describe(ctx, tc.kind, tc.ref)
		if err != nil {
			t.Fatalf("%v: %v", tc.kind, err)
		}
		for _, w := range tc.want {
			if !strings.Contains(out, w) {
				t.Errorf("%v yaml lacks %q:\n%s", tc.kind, w, out)
			}
		}
	}
	f.getWorker = func(*ateapi.GetWorkerRequest) (*ateapi.Worker, error) {
		return nil, status.Error(codes.PermissionDenied, `lacks "can_get"`)
	}
	if _, err := c.Describe(ctx, substrate.KindWorker, substrate.Ref{Name: "w1"}); substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied worker: %v", err)
	}
}

// richActor has every kind of field the YAML must carry back unchanged.
func richActor() *ateapi.Actor {
	return &ateapi.Actor{
		Metadata: &ateapi.ResourceMetadata{
			Atespace: "s", Name: "a", Uid: "0b5c-uid", Version: 9007199254740993,
			CreateTime: timestamppb.New(time.Date(2026, 11, 1, 2, 3, 4, 500, time.UTC)),
		},
		ActorTemplate:  &ateapi.ObjectRef{Atespace: "s", Name: "tpl"},
		WorkerSelector: &ateapi.Selector{MatchLabels: map[string]string{"zone": "a", "class": "gvisor"}},
		Status: &ateapi.ActorStatus{
			State: ateapi.ActorState_ACTOR_STATE_RUNNING,
			WorkerAssignment: &ateapi.WorkerAssignment{
				Worker: &ateapi.ObjectRef{Name: "w1"}, WorkerNamespace: "ns", WorkerPool: "p", WorkerPod: "pod-1", NodeName: "node",
			},
			Crash:                  &ateapi.ActorCrash{Message: "old: \"quoted\"\nline"},
			LastAssignedGeneration: 3,
		},
	}
}

func TestUpdateActorRoundTrip(t *testing.T) {
	var got []*ateapi.UpdateActorRequest
	f := &fakeControl{
		getActor: func(*ateapi.GetActorRequest) (*ateapi.Actor, error) { return richActor(), nil },
		updateActor: func(r *ateapi.UpdateActorRequest) (*ateapi.Actor, error) {
			got = append(got, r)
			return r.GetActor(), nil
		},
	}
	c := newTestClient(t, f)
	ref := substrate.Ref{Atespace: "s", Name: "a"}
	y, err := c.Describe(context.Background(), substrate.KindActor, ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateActor(context.Background(), ref, y); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !proto.Equal(got[0].GetActor(), richActor()) {
		t.Fatalf("update sent %v, want the described actor unchanged", got)
	}
	// An edit reaches the server.
	edited := strings.Replace(y, "name: tpl", "name: tpl-2", 1)
	if err := c.UpdateActor(context.Background(), ref, edited); err != nil {
		t.Fatal(err)
	}
	if n := got[1].GetActor().GetActorTemplate().GetName(); n != "tpl-2" {
		t.Errorf("template sent = %q, want tpl-2", n)
	}
	if v := got[1].GetActor().GetMetadata().GetVersion(); v != 9007199254740993 {
		t.Errorf("version precondition = %d, want the one read", v)
	}
}

func TestUpdateActorRefusals(t *testing.T) {
	calls := 0
	f := &fakeControl{updateActor: func(r *ateapi.UpdateActorRequest) (*ateapi.Actor, error) {
		calls++
		return r.GetActor(), nil
	}}
	c := newTestClient(t, f)
	ref := substrate.Ref{Atespace: "s", Name: "a"}
	for name, tc := range map[string]struct{ yaml, want string }{
		"rename":      {"metadata:\n  atespace: s\n  name: b\n", "cannot rename or move an actor"},
		"move":        {"metadata:\n  atespace: t\n  name: a\n", "cannot rename or move an actor"},
		"no metadata": {"actor_template:\n  name: x\n", "cannot rename or move an actor"},
		"bad yaml":    {"metadata:\n  name: a\n   atespace: [\n", "line 3"},
		"unknown key": {"metadata:\n  atespace: s\n  name: a\nbogus: 1\n", "bogus"},
		"wrong type":  {"metadata:\n  atespace: s\n  name: a\n  version: many\n", "version"},
	} {
		err := c.UpdateActor(context.Background(), ref, tc.yaml)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "line 1:") {
			t.Errorf("%s: err %v gives a position in the JSON, not the YAML", name, err)
		}
	}
	if calls != 0 {
		t.Errorf("%d refused updates reached the server", calls)
	}
}

func TestUpdateActorErrors(t *testing.T) {
	code := codes.Aborted
	f := &fakeControl{updateActor: func(*ateapi.UpdateActorRequest) (*ateapi.Actor, error) {
		return nil, status.Error(code, "version mismatch")
	}}
	c := newTestClient(t, f)
	ref := substrate.Ref{Atespace: "s", Name: "a"}
	y := "metadata:\n  atespace: s\n  name: a\n  version: \"3\"\n"
	if err := c.UpdateActor(context.Background(), ref, y); substrate.KindOf(err) != substrate.ErrAborted {
		t.Errorf("aborted: %v", err)
	}
	code = codes.PermissionDenied
	err := c.UpdateActor(context.Background(), ref, y)
	var e *substrate.Error
	if !asError(err, &e) || e.Kind != substrate.ErrPermission {
		t.Errorf("denied: %v", err)
	}
}

// TestSuspendSendsMode checks the request kubectl ate suspend actor builds:
// --mode is always set, async by default.
func TestSuspendSendsMode(t *testing.T) {
	for mode, want := range map[substrate.SuspendMode]ateapi.DurabilityMode{
		substrate.SuspendAsync: ateapi.DurabilityMode_DURABILITY_MODE_ASYNCHRONOUS,
		substrate.SuspendSync:  ateapi.DurabilityMode_DURABILITY_MODE_SYNCHRONOUS,
	} {
		var got *ateapi.SuspendActorRequest
		f := &fakeControl{suspend: func(r *ateapi.SuspendActorRequest) (*ateapi.SuspendActorResponse, error) {
			got = r
			return &ateapi.SuspendActorResponse{}, nil
		}}
		if err := newTestClient(t, f).SuspendActor(context.Background(), substrate.Ref{Atespace: "support", Name: "a"}, mode); err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(got, &ateapi.SuspendActorRequest{Actor: &ateapi.ObjectRef{Atespace: "support", Name: "a"}, Options: &ateapi.SuspendOptions{Mode: want}}) {
			t.Errorf("%v: request %v", mode, got)
		}
	}
}
