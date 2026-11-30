package grpcclient

import (
	"context"
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func (f *fakeControl) GetActorEgressPolicy(ctx context.Context, r *ateapi.GetActorEgressPolicyRequest) (*ateapi.EgressPolicy, error) {
	return answer[*ateapi.EgressPolicy](f, ctx, r)
}
func (f *fakeControl) CreateActorEgressPolicy(ctx context.Context, r *ateapi.CreateActorEgressPolicyRequest) (*ateapi.EgressPolicy, error) {
	return answer[*ateapi.EgressPolicy](f, ctx, r)
}
func (f *fakeControl) UpdateActorEgressPolicy(ctx context.Context, r *ateapi.UpdateActorEgressPolicyRequest) (*ateapi.EgressPolicy, error) {
	return answer[*ateapi.EgressPolicy](f, ctx, r)
}
func (f *fakeControl) DeleteActorEgressPolicy(ctx context.Context, r *ateapi.DeleteActorEgressPolicyRequest) (*ateapi.EgressPolicy, error) {
	return answer[*ateapi.EgressPolicy](f, ctx, r)
}
func (f *fakeControl) GetGlobalAccessPolicy(ctx context.Context, r *ateapi.GetGlobalAccessPolicyRequest) (*ateapi.AccessPolicy, error) {
	return answer[*ateapi.AccessPolicy](f, ctx, r)
}
func (f *fakeControl) CreateGlobalAccessPolicy(ctx context.Context, r *ateapi.CreateGlobalAccessPolicyRequest) (*ateapi.AccessPolicy, error) {
	return answer[*ateapi.AccessPolicy](f, ctx, r)
}
func (f *fakeControl) UpdateGlobalAccessPolicy(ctx context.Context, r *ateapi.UpdateGlobalAccessPolicyRequest) (*ateapi.AccessPolicy, error) {
	return answer[*ateapi.AccessPolicy](f, ctx, r)
}
func (f *fakeControl) GetAtespaceAccessPolicy(ctx context.Context, r *ateapi.GetAtespaceAccessPolicyRequest) (*ateapi.AccessPolicy, error) {
	return answer[*ateapi.AccessPolicy](f, ctx, r)
}
func (f *fakeControl) CreateAtespaceAccessPolicy(ctx context.Context, r *ateapi.CreateAtespaceAccessPolicyRequest) (*ateapi.AccessPolicy, error) {
	return answer[*ateapi.AccessPolicy](f, ctx, r)
}
func (f *fakeControl) UpdateAtespaceAccessPolicy(ctx context.Context, r *ateapi.UpdateAtespaceAccessPolicyRequest) (*ateapi.AccessPolicy, error) {
	return answer[*ateapi.AccessPolicy](f, ctx, r)
}
func (f *fakeControl) DeleteAtespaceAccessPolicy(ctx context.Context, r *ateapi.DeleteAtespaceAccessPolicyRequest) (*ateapi.AccessPolicy, error) {
	return answer[*ateapi.AccessPolicy](f, ctx, r)
}

var (
	frontend = substrate.Ref{Atespace: "support", Name: "frontend-0"}
	pbFront  = &ateapi.ObjectRef{Atespace: "support", Name: "frontend-0"}
)

// notFoundThen answers the first call NotFound, as the server does for a
// missing policy, and records it; reads of the actor or atespace answer
// found unless gone.
func notFoundThen(gone bool) (*recorder, *fakeControl) {
	r := &recorder{reply: func(proto.Message) (proto.Message, error) {
		return nil, status.Error(codes.NotFound, "EgressPolicy for actor support/frontend-0 not found")
	}}
	f := r.control()
	missing := func() error {
		if gone {
			return status.Error(codes.NotFound, "not found")
		}
		return nil
	}
	f.getActor = func(*ateapi.GetActorRequest) (*ateapi.Actor, error) { return &ateapi.Actor{}, missing() }
	f.getAtespace = func(*ateapi.GetAtespaceRequest) (*ateapi.Atespace, error) { return &ateapi.Atespace{}, missing() }
	return r, f
}

func TestGetEgressPolicy(t *testing.T) {
	r := &recorder{reply: func(proto.Message) (proto.Message, error) {
		return &ateapi.EgressPolicy{
			Metadata: &ateapi.ResourceMetadata{Atespace: "support", Name: "default", Uid: "u1", Version: 3},
			Rules:    []*ateapi.EgressRule{{TlsPassthrough: &ateapi.TlsPassthroughRule{Hostnames: []string{"registry.example"}}}},
		}, nil
	}}
	text, ok, err := newTestClient(t, r.control()).GetEgressPolicy(context.Background(), frontend)
	if err != nil || !ok {
		t.Fatalf("ok %v err %v", ok, err)
	}
	got, wait := r.only(t)
	sameProto(t, got, &ateapi.GetActorEgressPolicyRequest{Actor: pbFront, Name: "default"})
	waitsLikeCall(t, wait)
	for _, w := range []string{"tls_passthrough:", "registry.example", "uid: u1", `version: "3"`} {
		if !strings.Contains(text, w) {
			t.Errorf("YAML lacks %q:\n%s", w, text)
		}
	}
}

func TestGetEgressPolicyNone(t *testing.T) {
	_, f := notFoundThen(false)
	text, ok, err := newTestClient(t, f).GetEgressPolicy(context.Background(), frontend)
	if err != nil || ok || text != "" {
		t.Fatalf("no policy: %q ok %v err %v, want none and no error", text, ok, err)
	}
	_, f = notFoundThen(true)
	_, _, err = newTestClient(t, f).GetEgressPolicy(context.Background(), frontend)
	if substrate.KindOf(err) != substrate.ErrNotFound || err.Error() != `actor "frontend-0" in atespace "support" not found` {
		t.Fatalf("missing actor: %v", err)
	}
}

func TestCreateEgressPolicyFillsMetadata(t *testing.T) {
	r := &recorder{}
	err := newTestClient(t, r.control()).CreateEgressPolicy(context.Background(), frontend, "# a comment\nrules:\n- http: {hostnames: [\"*\"], ports: {all: {}}}\n- https: {hostnames: [\"*\"]}\n")
	if err != nil {
		t.Fatal(err)
	}
	got, wait := r.only(t)
	sameProto(t, got, &ateapi.CreateActorEgressPolicyRequest{Actor: pbFront, EgressPolicy: &ateapi.EgressPolicy{
		Metadata: &ateapi.ResourceMetadata{Atespace: "support", Name: "default"},
		Rules: []*ateapi.EgressRule{
			{Http: &ateapi.HttpRule{Hostnames: []string{"*"}, Ports: &ateapi.Ports{All: &ateapi.AllPorts{}}}},
			{Https: &ateapi.HttpsRule{Hostnames: []string{"*"}}},
		},
	}})
	waitsLikeCall(t, wait)
}

func TestEgressManifestsRefusedBeforeAnyCall(t *testing.T) {
	for manifest, want := range map[string]string{
		"":                            "manifest is empty",
		"# only a comment\n":          "manifest is empty",
		"rules: []\n---\nrules: []\n": "more than one document",
		"rules: []\n---\n":            "more than one document",
		"rulez: []\n":                 "invalid EgressPolicy",
		"metadata: {atespace: research}\nrules: []": `does not match the actor's atespace "support"`,
		"metadata: {name: other}\nrules: []":        `must be "default"`,
		"rules: [\n":                                "invalid YAML",
	} {
		r := &recorder{}
		c := newTestClient(t, r.control())
		for name, err := range map[string]error{
			"create": c.CreateEgressPolicy(context.Background(), frontend, manifest),
			"update": c.UpdateEgressPolicy(context.Background(), frontend, manifest),
		} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s %q: err %v, want %q", name, manifest, err, want)
			}
		}
		if len(r.reqs) != 0 {
			t.Errorf("%q reached the server: %v", manifest, r.reqs)
		}
	}
}

func TestUpdateEgressPolicy(t *testing.T) {
	r := &recorder{}
	c := newTestClient(t, r.control())
	if err := c.UpdateEgressPolicy(context.Background(), frontend, "rules: []"); err == nil || !strings.Contains(err.Error(), "lacks the metadata.uid and metadata.version preconditions") || len(r.reqs) != 0 {
		t.Fatalf("without preconditions: %v, %d calls", err, len(r.reqs))
	}
	manifest := "metadata:\n  atespace: support\n  name: default\n  uid: u1\n  version: \"3\"\n  create_time: \"2026-11-20T12:00:00Z\"\nrules:\n- http:\n    hostnames: [status.example.com]\n"
	if err := c.UpdateEgressPolicy(context.Background(), frontend, manifest); err != nil {
		t.Fatal(err)
	}
	got, wait := r.only(t)
	req := got.(*ateapi.UpdateActorEgressPolicyRequest)
	if !proto.Equal(req.GetActor(), pbFront) || req.GetEgressPolicy().GetMetadata().GetUid() != "u1" || req.GetEgressPolicy().GetMetadata().GetVersion() != 3 ||
		req.GetEgressPolicy().GetRules()[0].GetHttp().GetHostnames()[0] != "status.example.com" {
		t.Errorf("request %v", req)
	}
	waitsLikeCall(t, wait)

	r.reply = func(proto.Message) (proto.Message, error) {
		return nil, status.Error(codes.Aborted, "EgressPolicy version conflict")
	}
	if err := c.UpdateEgressPolicy(context.Background(), frontend, manifest); substrate.KindOf(err) != substrate.ErrAborted {
		t.Errorf("conflict: %v", err)
	}
	_, f := notFoundThen(false)
	if err := newTestClient(t, f).UpdateEgressPolicy(context.Background(), frontend, manifest); err == nil || err.Error() != `actor "frontend-0" in atespace "support" has no egress policy to update` {
		t.Errorf("no policy: %v", err)
	}
}

func TestDeleteEgressPolicyRequest(t *testing.T) {
	r := &recorder{}
	if err := newTestClient(t, r.control()).DeleteEgressPolicy(context.Background(), frontend); err != nil {
		t.Fatal(err)
	}
	got, wait := r.only(t)
	// kubectl ate delete egress-policy without --uid or --version: no options.
	sameProto(t, got, &ateapi.DeleteActorEgressPolicyRequest{Actor: pbFront, Name: "default"})
	waitsLikeCall(t, wait)
	_, f := notFoundThen(false)
	if err := newTestClient(t, f).DeleteEgressPolicy(context.Background(), frontend); substrate.KindOf(err) != substrate.ErrNotFound || !strings.Contains(err.Error(), "has no egress policy") {
		t.Errorf("no policy: %v", err)
	}
}

func TestAccessPolicyRequests(t *testing.T) {
	policy := &ateapi.AccessPolicy{Metadata: &ateapi.ResourceMetadata{Name: "default"}, Bindings: []*ateapi.Binding{{Role: "viewer", Members: []string{"user:a"}}}}
	manifest := "bindings:\n- role: viewer\n  members: [\"user:a\"]\n"
	for _, tc := range []struct {
		scope            string
		get, create, del proto.Message
	}{
		{"", &ateapi.GetGlobalAccessPolicyRequest{Name: "default"}, &ateapi.CreateGlobalAccessPolicyRequest{AccessPolicy: policy}, nil},
		{"support", &ateapi.GetAtespaceAccessPolicyRequest{Atespace: &ateapi.ObjectRef{Name: "support"}, Name: "default"},
			&ateapi.CreateAtespaceAccessPolicyRequest{Atespace: &ateapi.ObjectRef{Name: "support"}, AccessPolicy: policy},
			&ateapi.DeleteAtespaceAccessPolicyRequest{Atespace: &ateapi.ObjectRef{Name: "support"}, Name: "default"}},
	} {
		r := &recorder{reply: func(proto.Message) (proto.Message, error) { return policy, nil }}
		c := newTestClient(t, r.control())
		if _, ok, err := c.GetAccessPolicy(context.Background(), tc.scope); err != nil || !ok {
			t.Fatalf("%q get: ok %v err %v", tc.scope, ok, err)
		}
		if err := c.CreateAccessPolicy(context.Background(), tc.scope, manifest); err != nil {
			t.Fatal(err)
		}
		err := c.DeleteAccessPolicy(context.Background(), tc.scope)
		if tc.scope == "" && err != substrate.ErrGlobalAccessPolicy {
			t.Errorf("global delete: %v", err)
		}
		want := []proto.Message{tc.get, tc.create}
		if tc.del != nil {
			want = append(want, tc.del)
		}
		if len(r.reqs) != len(want) {
			t.Fatalf("%q: requests %v", tc.scope, r.reqs)
		}
		for i := range want {
			sameProto(t, r.reqs[i], want[i])
			waitsLikeCall(t, r.waits[i])
		}
	}
}

func TestAccessPolicyManifests(t *testing.T) {
	r := &recorder{}
	c := newTestClient(t, r.control())
	for manifest, want := range map[string]string{
		"metadata: {atespace: support}\nbindings: []": "metadata.atespace must be empty",
		"metadata: {name: x}\nbindings: []":           `must be "default"`,
		"bindings: []\nrules: []":                     "invalid AccessPolicy",
	} {
		if err := c.CreateAccessPolicy(context.Background(), "support", manifest); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", manifest, err, want)
		}
	}
	if err := c.UpdateAccessPolicy(context.Background(), "", "bindings: []"); err == nil || !strings.Contains(err.Error(), "global access policy lacks the metadata.uid") {
		t.Errorf("update without preconditions: %v", err)
	}
	if len(r.reqs) != 0 {
		t.Fatalf("refused manifests reached the server: %v", r.reqs)
	}
	if err := c.UpdateAccessPolicy(context.Background(), "support", "metadata: {uid: u, version: \"2\"}\nbindings: []"); err != nil {
		t.Fatal(err)
	}
	got, _ := r.only(t)
	sameProto(t, got, &ateapi.UpdateAtespaceAccessPolicyRequest{Atespace: &ateapi.ObjectRef{Name: "support"}, AccessPolicy: &ateapi.AccessPolicy{Metadata: &ateapi.ResourceMetadata{Name: "default", Uid: "u", Version: 2}}})

	r.reply = func(proto.Message) (proto.Message, error) {
		return nil, status.Error(codes.AlreadyExists, "AccessPolicy already exists")
	}
	if err := c.CreateAccessPolicy(context.Background(), "support", "bindings: []"); err == nil || err.Error() != `atespace "support" already has an access policy` {
		t.Errorf("already exists: %v", err)
	}
}

func TestAccessPolicyNone(t *testing.T) {
	_, f := notFoundThen(false)
	if _, ok, err := newTestClient(t, f).GetAccessPolicy(context.Background(), "support"); ok || err != nil {
		t.Errorf("no policy: ok %v err %v", ok, err)
	}
	_, f = notFoundThen(true)
	if _, _, err := newTestClient(t, f).GetAccessPolicy(context.Background(), "support"); err == nil || err.Error() != `atespace "support" not found` {
		t.Errorf("missing atespace: %v", err)
	}
	_, f = notFoundThen(true) // the global scope always exists
	if _, ok, err := newTestClient(t, f).GetAccessPolicy(context.Background(), ""); ok || err != nil {
		t.Errorf("no global policy: ok %v err %v", ok, err)
	}
}
