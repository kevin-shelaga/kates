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
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (f *fakeControl) ListTags(_ context.Context, r *ateapi.ListTagsRequest) (*ateapi.ListTagsResponse, error) {
	return f.listTags(r)
}

func (f *fakeControl) GetTag(_ context.Context, r *ateapi.GetTagRequest) (*ateapi.Tag, error) {
	return f.getTag(r)
}

func pbTag(atespace, name string, scope ateapi.TagScope, uri string) *ateapi.Tag {
	t := &ateapi.Tag{
		Metadata:    &ateapi.ResourceMetadata{Atespace: atespace, Name: name, Uid: "uid-" + name, Version: 3, CreateTime: timestamppb.New(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))},
		Scope:       scope,
		SourceActor: &ateapi.ObjectRef{Atespace: atespace, Name: "src-" + name},
		Status:      &ateapi.TagStatus{ActorTemplateUid: "tpl-uid"},
	}
	if uri != "" {
		t.Status.Snapshot = &ateapi.Snapshot{DurableSnapshot: &ateapi.SnapshotStorage{
			State:  ateapi.SnapshotStorageState_SNAPSHOT_STORAGE_STATE_COMPLETED,
			Object: &ateapi.ObjectSnapshot{SnapshotUri: uri},
		}}
	}
	return t
}

func TestListTagsPaginatesAndMaps(t *testing.T) {
	var mu sync.Mutex
	var reqs []*ateapi.ListTagsRequest
	f := &fakeControl{listTags: func(r *ateapi.ListTagsRequest) (*ateapi.ListTagsResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		reqs = append(reqs, r)
		if r.GetOptions().GetPageToken() == "" {
			return &ateapi.ListTagsResponse{Tags: []*ateapi.Tag{
				pbTag("s", "a", ateapi.TagScope_TAG_SCOPE_PUBLISHED, "gs://b/atespaces/s/tags/a"),
				pbTag("s", "b", ateapi.TagScope_TAG_SCOPE_ATESPACE, ""),
			}, NextPageToken: "t1"}, nil
		}
		// b again, now ready: the later entry replaces the earlier one in place.
		return &ateapi.ListTagsResponse{Tags: []*ateapi.Tag{pbTag("s", "b", ateapi.TagScope_TAG_SCOPE_ATESPACE, "gs://b/atespaces/s/tags/b")}}, nil
	}}
	got, err := newTestClient(t, f).ListTags(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 || reqs[0].GetAtespace() != "" || reqs[0].GetOptions().GetPageSize() != 500 || reqs[1].GetOptions().GetPageToken() != "t1" {
		t.Fatalf("requests = %v", reqs)
	}
	if len(got) != 2 {
		t.Fatalf("got %d tags: %+v", len(got), got)
	}
	a, b := got[0], got[1]
	if a.Ref != (substrate.Ref{Atespace: "s", Name: "a"}) || !a.Published || !a.Ready || a.Snapshot != "gs://b/atespaces/s/tags/a" ||
		a.Source != (substrate.Ref{Atespace: "s", Name: "src-a"}) || a.UID != "uid-a" || a.Created.IsZero() {
		t.Errorf("tag a = %+v", a)
	}
	if b.Published || !b.Ready || b.Snapshot == "" {
		t.Errorf("tag b = %+v", b)
	}
}

func TestListTagsPendingIsNotReady(t *testing.T) {
	pending := pbTag("s", "p", ateapi.TagScope_TAG_SCOPE_ATESPACE, "gs://b/x")
	pending.Status.Snapshot.DurableSnapshot.State = ateapi.SnapshotStorageState_SNAPSHOT_STORAGE_STATE_PENDING
	f := &fakeControl{listTags: func(r *ateapi.ListTagsRequest) (*ateapi.ListTagsResponse, error) {
		return &ateapi.ListTagsResponse{Tags: []*ateapi.Tag{pending, {}}}, nil
	}}
	got, err := newTestClient(t, f).ListTags(context.Background(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Ready || got[0].Snapshot != "" || got[1].Ready {
		t.Errorf("tags = %+v", got)
	}
}

func TestListTagsScopeAndErrors(t *testing.T) {
	f := &fakeControl{listTags: func(r *ateapi.ListTagsRequest) (*ateapi.ListTagsResponse, error) {
		if r.GetAtespace() != "one" {
			return nil, status.Error(codes.InvalidArgument, "wrong scope")
		}
		return nil, status.Error(codes.PermissionDenied, `identity lacks "can_list_tags"`)
	}}
	_, err := newTestClient(t, f).ListTags(context.Background(), "one")
	var e *substrate.Error
	if !asError(err, &e) || e.Kind != substrate.ErrPermission || e.Permission != "can_list_tags" {
		t.Fatalf("err = %v", err)
	}
}

func TestListTagsRepeatedTokenStops(t *testing.T) {
	f := &fakeControl{listTags: func(r *ateapi.ListTagsRequest) (*ateapi.ListTagsResponse, error) {
		return &ateapi.ListTagsResponse{NextPageToken: "same"}, nil
	}}
	if _, err := newTestClient(t, f).ListTags(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "repeated a page token") {
		t.Fatalf("err = %v", err)
	}
}

func TestDescribeTag(t *testing.T) {
	var got *ateapi.GetTagRequest
	f := &fakeControl{getTag: func(r *ateapi.GetTagRequest) (*ateapi.Tag, error) {
		got = r
		return pbTag(r.GetTag().GetAtespace(), r.GetTag().GetName(), ateapi.TagScope_TAG_SCOPE_PUBLISHED, "gs://b/t"), nil
	}}
	out, err := newTestClient(t, f).Describe(context.Background(), substrate.KindTag, substrate.Ref{Atespace: "s", Name: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.GetTag().GetAtespace() != "s" || got.GetTag().GetName() != "v1" {
		t.Errorf("request = %v", got)
	}
	for _, w := range []string{"name: v1", "scope: TAG_SCOPE_PUBLISHED", "snapshot_uri: gs://b/t", "source_actor:"} {
		if !strings.Contains(out, w) {
			t.Errorf("yaml lacks %q:\n%s", w, out)
		}
	}
}

func TestTemplateUIDMapped(t *testing.T) {
	tp := pbTemplate("s", "a", "img")
	tp.Metadata.Uid = "0b5c-uid"
	if got := mapTemplate(tp); got.UID != "0b5c-uid" {
		t.Errorf("UID = %q", got.UID)
	}
}
