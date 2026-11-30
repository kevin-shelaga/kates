package grpcclient

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kevin-shelaga/kates/internal/substrate"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func (f *fakeControl) CreateActor(ctx context.Context, r *ateapi.CreateActorRequest) (*ateapi.Actor, error) {
	return answer[*ateapi.Actor](f, ctx, r)
}

func (f *fakeControl) DeleteActor(ctx context.Context, r *ateapi.DeleteActorRequest) (*ateapi.Actor, error) {
	return answer[*ateapi.Actor](f, ctx, r)
}

func (f *fakeControl) CreateActorTemplate(ctx context.Context, r *ateapi.CreateActorTemplateRequest) (*ateapi.ActorTemplate, error) {
	return answer[*ateapi.ActorTemplate](f, ctx, r)
}

func (f *fakeControl) DeleteActorTemplate(ctx context.Context, r *ateapi.DeleteActorTemplateRequest) (*ateapi.ActorTemplate, error) {
	return answer[*ateapi.ActorTemplate](f, ctx, r)
}

func (f *fakeControl) CreateAtespace(ctx context.Context, r *ateapi.CreateAtespaceRequest) (*ateapi.Atespace, error) {
	return answer[*ateapi.Atespace](f, ctx, r)
}

func (f *fakeControl) DeleteAtespace(ctx context.Context, r *ateapi.DeleteAtespaceRequest) (*ateapi.Atespace, error) {
	return answer[*ateapi.Atespace](f, ctx, r)
}

func (f *fakeControl) CreateTag(ctx context.Context, r *ateapi.CreateTagRequest) (*ateapi.Tag, error) {
	return answer[*ateapi.Tag](f, ctx, r)
}

func (f *fakeControl) UpdateTag(ctx context.Context, r *ateapi.UpdateTagRequest) (*ateapi.Tag, error) {
	return answer[*ateapi.Tag](f, ctx, r)
}

func (f *fakeControl) DeleteTag(ctx context.Context, r *ateapi.DeleteTagRequest) (*ateapi.Tag, error) {
	return answer[*ateapi.Tag](f, ctx, r)
}

// answer passes a mutating call to f.mutate and returns its reply as T, or
// an empty T when it gave none.
func answer[T proto.Message](f *fakeControl, ctx context.Context, req proto.Message) (T, error) {
	var zero T
	out, err := f.mutate(ctx, req)
	if err != nil {
		return zero, err
	}
	if out == nil {
		return zero.ProtoReflect().New().Interface().(T), nil
	}
	return out.(T), nil
}

// recorder records every mutating request and how long its caller would
// wait, answering with reply and err.
type recorder struct {
	mu    sync.Mutex
	reqs  []proto.Message
	waits []time.Duration
	reply func(proto.Message) (proto.Message, error)
}

func (r *recorder) control() *fakeControl {
	return &fakeControl{mutate: func(ctx context.Context, req proto.Message) (proto.Message, error) {
		r.mu.Lock()
		r.reqs = append(r.reqs, proto.Clone(req))
		d, _ := ctx.Deadline()
		r.waits = append(r.waits, time.Until(d))
		reply := r.reply
		r.mu.Unlock()
		if reply != nil {
			return reply(req)
		}
		return nil, nil
	}}
}

// only returns the one request recorded, failing unless there was exactly one.
func (r *recorder) only(t *testing.T) (proto.Message, time.Duration) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) != 1 {
		t.Fatalf("%d requests: %v", len(r.reqs), r.reqs)
	}
	return r.reqs[0], r.waits[0]
}

func sameProto(t *testing.T, got, want proto.Message) {
	t.Helper()
	if !proto.Equal(got, want) {
		t.Errorf("request\n got %v\nwant %v", got, want)
	}
}

// waitsLikeCall checks d is a plain call's timeout, not a workflow's.
func waitsLikeCall(t *testing.T, d time.Duration) {
	t.Helper()
	if d <= 0 || d > callTimeout {
		t.Errorf("caller waits %v, want at most %v", d, callTimeout)
	}
}

// waitsLikeWorkflow checks d is the workflow timeout.
func waitsLikeWorkflow(t *testing.T, d time.Duration) {
	t.Helper()
	if d <= callTimeout || d > workflowTimeout {
		t.Errorf("caller waits %v, want the workflow's %v", d, workflowTimeout)
	}
}

func TestCreateActorRequest(t *testing.T) {
	r := &recorder{}
	c := newTestClient(t, r.control())
	err := c.CreateActor(context.Background(), substrate.NewActor{
		Ref:      substrate.Ref{Atespace: "support", Name: "foo"},
		Template: substrate.Ref{Atespace: "support", Name: "web"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, wait := r.only(t)
	sameProto(t, got, &ateapi.CreateActorRequest{Actor: &ateapi.Actor{
		Metadata:      &ateapi.ResourceMetadata{Atespace: "support", Name: "foo"},
		ActorTemplate: &ateapi.ObjectRef{Atespace: "support", Name: "web"},
	}})
	waitsLikeCall(t, wait)
}

func TestCreateActorWithTagRequest(t *testing.T) {
	r := &recorder{}
	c := newTestClient(t, r.control())
	err := c.CreateActor(context.Background(), substrate.NewActor{
		Ref:      substrate.Ref{Atespace: "support", Name: "foo"},
		Template: substrate.Ref{Atespace: "research", Name: "web"},
		Tag:      &substrate.Ref{Atespace: "research", Name: "v1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := r.only(t)
	sameProto(t, got, &ateapi.CreateActorRequest{Actor: &ateapi.Actor{
		Metadata:      &ateapi.ResourceMetadata{Atespace: "support", Name: "foo"},
		ActorTemplate: &ateapi.ObjectRef{Atespace: "research", Name: "web"},
		SourceTag:     &ateapi.ObjectRef{Atespace: "research", Name: "v1"},
	}})
}

func TestDeleteActorRequestWaitsForTheWorkflow(t *testing.T) {
	r := &recorder{}
	c := newTestClient(t, r.control())
	if err := c.DeleteActor(context.Background(), substrate.Ref{Atespace: "support", Name: "foo"}); err != nil {
		t.Fatal(err)
	}
	got, wait := r.only(t)
	// kubectl ate delete actor sends no uid or version preconditions.
	sameProto(t, got, &ateapi.DeleteActorRequest{Actor: &ateapi.ObjectRef{Atespace: "support", Name: "foo"}})
	waitsLikeWorkflow(t, wait)
}

// TestMutationErrorMapping checks how the server's refusals of a create or
// delete reach the UI: kinds it acts on, and the server's text, which says
// what is wrong.
func TestMutationErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		code codes.Code
		msg  string
		kind substrate.ErrKind
	}{
		{codes.AlreadyExists, "Actor support/foo already exists", substrate.ErrOther},
		{codes.NotFound, "Actor support/foo not found", substrate.ErrNotFound},
		{codes.FailedPrecondition, "Atespace support is not empty", substrate.ErrOther},
		{codes.Aborted, "concurrent update conflict, please retry", substrate.ErrAborted},
		{codes.InvalidArgument, "actor.metadata.name: Invalid value", substrate.ErrOther},
		{codes.PermissionDenied, `identity lacks "can_delete" on "actor:support/foo"`, substrate.ErrPermission},
	} {
		r := &recorder{reply: func(proto.Message) (proto.Message, error) { return nil, status.Error(tc.code, tc.msg) }}
		err := newTestClient(t, r.control()).DeleteActor(context.Background(), substrate.Ref{Atespace: "support", Name: "foo"})
		if substrate.KindOf(err) != tc.kind || err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%v: err %v (kind %v), want kind %v with the server's text", tc.code, err, substrate.KindOf(err), tc.kind)
		}
	}
	var e *substrate.Error
	r := &recorder{reply: func(proto.Message) (proto.Message, error) {
		return nil, status.Error(codes.PermissionDenied, `identity lacks "can_create_actor" on "atespace:support"`)
	}}
	err := newTestClient(t, r.control()).CreateActor(context.Background(), substrate.NewActor{Ref: substrate.Ref{Atespace: "support", Name: "x"}, Template: substrate.Ref{Atespace: "support", Name: "t"}})
	if !asError(err, &e) || e.Permission != "can_create_actor" {
		t.Errorf("err = %v", err)
	}
}

const templateManifest = `# a comment
metadata:
  atespace: support
  name: web
containers:
- name: main
  image: registry.example/web:1
resources:
  limits:
    cpu_millicores: 500
    memoryBytes: 536870912
`

func TestCreateTemplateRequest(t *testing.T) {
	r := &recorder{}
	ref, err := newTestClient(t, r.control()).CreateTemplate(context.Background(), templateManifest)
	if err != nil {
		t.Fatal(err)
	}
	if ref != (substrate.Ref{Atespace: "support", Name: "web"}) {
		t.Errorf("ref = %v", ref)
	}
	got, wait := r.only(t)
	sameProto(t, got, &ateapi.CreateActorTemplateRequest{ActorTemplate: &ateapi.ActorTemplate{
		Metadata:   &ateapi.ResourceMetadata{Atespace: "support", Name: "web"},
		Containers: []*ateapi.Container{{Name: "main", Image: "registry.example/web:1"}},
		Resources:  &ateapi.ResourceRequirements{Limits: &ateapi.Resources{CpuMillicores: 500, MemoryBytes: 536870912}},
	}})
	waitsLikeCall(t, wait)
}

func TestCreateTemplateRefusesBadManifests(t *testing.T) {
	for _, tc := range []struct{ manifest, want string }{
		{"", "manifest is empty"},
		{"# only a comment\n", "manifest is empty"},
		{"metadata: [", "invalid YAML"},
		{"metadata:\n  name: web\ncontainers: []\n", "names no atespace"},
		{"metadata:\n  atespace: s\n  name: web\nimage: x\n", "invalid actor template"},
	} {
		r := &recorder{}
		_, err := newTestClient(t, r.control()).CreateTemplate(context.Background(), tc.manifest)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: err %v, want %q", tc.manifest, err, tc.want)
		}
		if len(r.reqs) != 0 {
			t.Errorf("%q was sent", tc.manifest)
		}
	}
}

func TestCreateTemplateAlreadyExists(t *testing.T) {
	r := &recorder{reply: func(proto.Message) (proto.Message, error) {
		return nil, status.Error(codes.AlreadyExists, "ActorTemplate support/web already exists")
	}}
	_, err := newTestClient(t, r.control()).CreateTemplate(context.Background(), templateManifest)
	if err == nil || err.Error() != "ActorTemplate support/web already exists" {
		t.Errorf("err = %v", err)
	}
}

func TestDeleteTemplateRequestWaitsForTheWorkflow(t *testing.T) {
	r := &recorder{}
	if err := newTestClient(t, r.control()).DeleteTemplate(context.Background(), substrate.Ref{Atespace: "support", Name: "web"}); err != nil {
		t.Fatal(err)
	}
	got, wait := r.only(t)
	sameProto(t, got, &ateapi.DeleteActorTemplateRequest{ActorTemplate: &ateapi.ObjectRef{Atespace: "support", Name: "web"}})
	waitsLikeWorkflow(t, wait)
}

func TestAtespaceRequests(t *testing.T) {
	r := &recorder{}
	c := newTestClient(t, r.control())
	if err := c.CreateAtespace(context.Background(), "team"); err != nil {
		t.Fatal(err)
	}
	got, wait := r.only(t)
	sameProto(t, got, &ateapi.CreateAtespaceRequest{Atespace: &ateapi.Atespace{Metadata: &ateapi.ResourceMetadata{Name: "team"}}})
	waitsLikeCall(t, wait)

	r = &recorder{reply: func(proto.Message) (proto.Message, error) {
		return nil, status.Error(codes.FailedPrecondition, "Atespace team is not empty")
	}}
	err := newTestClient(t, r.control()).DeleteAtespace(context.Background(), "team")
	got, wait = r.only(t)
	sameProto(t, got, &ateapi.DeleteAtespaceRequest{Atespace: &ateapi.ObjectRef{Name: "team"}})
	waitsLikeCall(t, wait)
	if err == nil || err.Error() != "Atespace team is not empty" {
		t.Errorf("err = %v", err)
	}
}

func TestCreateTagRequestWaitsForTheWorkflow(t *testing.T) {
	for _, published := range []bool{false, true} {
		r := &recorder{}
		err := newTestClient(t, r.control()).CreateTag(context.Background(), substrate.NewTag{Ref: substrate.Ref{Atespace: "support", Name: "v1"}, Actor: "sum-1", Published: published})
		if err != nil {
			t.Fatal(err)
		}
		scope := ateapi.TagScope_TAG_SCOPE_ATESPACE
		if published {
			scope = ateapi.TagScope_TAG_SCOPE_PUBLISHED
		}
		got, wait := r.only(t)
		sameProto(t, got, &ateapi.CreateTagRequest{Tag: &ateapi.Tag{
			Metadata:    &ateapi.ResourceMetadata{Atespace: "support", Name: "v1"},
			Scope:       scope,
			SourceActor: &ateapi.ObjectRef{Atespace: "support", Name: "sum-1"},
		}})
		waitsLikeWorkflow(t, wait)
	}
}

func TestSetTagPublishedReadsThenWrites(t *testing.T) {
	stored := pbTag("support", "v1", ateapi.TagScope_TAG_SCOPE_ATESPACE, "gs://b/v1")
	var gets int
	r := &recorder{}
	f := r.control()
	f.getTag = func(req *ateapi.GetTagRequest) (*ateapi.Tag, error) {
		gets++
		if req.GetTag().GetAtespace() != "support" || req.GetTag().GetName() != "v1" {
			t.Errorf("get %v", req)
		}
		return proto.Clone(stored).(*ateapi.Tag), nil
	}
	if err := newTestClient(t, f).SetTagPublished(context.Background(), substrate.Ref{Atespace: "support", Name: "v1"}, true); err != nil {
		t.Fatal(err)
	}
	want := proto.Clone(stored).(*ateapi.Tag)
	want.Scope = ateapi.TagScope_TAG_SCOPE_PUBLISHED
	got, wait := r.only(t)
	// The whole tag as read, uid and version included: the server's preconditions.
	sameProto(t, got, &ateapi.UpdateTagRequest{Tag: want})
	waitsLikeCall(t, wait)
	if gets != 1 {
		t.Errorf("%d gets", gets)
	}
}

func TestSetTagPublishedErrors(t *testing.T) {
	r := &recorder{}
	f := r.control()
	f.getTag = func(*ateapi.GetTagRequest) (*ateapi.Tag, error) {
		return nil, status.Error(codes.NotFound, "Tag support/v1 not found")
	}
	err := newTestClient(t, f).SetTagPublished(context.Background(), substrate.Ref{Atespace: "support", Name: "v1"}, false)
	if substrate.KindOf(err) != substrate.ErrNotFound || len(r.reqs) != 0 {
		t.Errorf("err %v, updates %d", err, len(r.reqs))
	}
	r = &recorder{reply: func(proto.Message) (proto.Message, error) {
		return nil, status.Error(codes.FailedPrecondition, "Tag support/v1 is still being created")
	}}
	f = r.control()
	f.getTag = func(*ateapi.GetTagRequest) (*ateapi.Tag, error) {
		return pbTag("support", "v1", ateapi.TagScope_TAG_SCOPE_ATESPACE, ""), nil
	}
	err = newTestClient(t, f).SetTagPublished(context.Background(), substrate.Ref{Atespace: "support", Name: "v1"}, true)
	if err == nil || err.Error() != "Tag support/v1 is still being created" {
		t.Errorf("err %v", err)
	}
}

func TestDeleteTagRequestWaitsForTheWorkflow(t *testing.T) {
	r := &recorder{}
	if err := newTestClient(t, r.control()).DeleteTag(context.Background(), substrate.Ref{Atespace: "support", Name: "v1"}); err != nil {
		t.Fatal(err)
	}
	got, wait := r.only(t)
	sameProto(t, got, &ateapi.DeleteTagRequest{Tag: &ateapi.ObjectRef{Atespace: "support", Name: "v1"}})
	waitsLikeWorkflow(t, wait)
}
