package grpcclient

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kevin-shelaga/kates/internal/substrate"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"sigs.k8s.io/yaml"
)

const (
	callTimeout = 10 * time.Second
	// workflowTimeout bounds the calls the server runs as workflows: suspend,
	// resume, revert, deleting an actor, and the others named where they are
	// made. The server runs the whole workflow inside the call and stops when
	// the caller gives up, which leaves the object mid-way (RESUMING,
	// SUSPENDING, DELETING), so these calls wait far longer than a listing does.
	workflowTimeout = 5 * time.Minute
	listPageSize    = 500
	maxPages        = 1000 // most pages one listing reads
)

var (
	lacksRE   = regexp.MustCompile(`lacks "([a-z_]+)"`)
	jsonPosRE = regexp.MustCompile(`\(line \d+:\d+\): `)
)

type grpcClient struct {
	api      ateapi.ControlClient
	identity string
}

// New returns a substrate.Client backed by the Substrate v1 control API.
func New(cc grpc.ClientConnInterface, identity string) substrate.Client {
	return &grpcClient{api: ateapi.NewControlClient(cc), identity: identity}
}

func (c *grpcClient) Identity() string { return c.identity }

// mapErr converts a gRPC error into a classified *substrate.Error. Server text is kept verbatim.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return &substrate.Error{Kind: substrate.ErrOther, Msg: err.Error()}
	}
	e := &substrate.Error{Msg: st.Message()}
	switch st.Code() {
	case codes.PermissionDenied:
		e.Kind = substrate.ErrPermission
		if m := lacksRE.FindStringSubmatch(st.Message()); m != nil {
			e.Permission = m[1]
		}
	case codes.Unauthenticated:
		e.Kind = substrate.ErrUnauthenticated
	case codes.Aborted:
		e.Kind = substrate.ErrAborted
	case codes.Unavailable, codes.DeadlineExceeded:
		e.Kind = substrate.ErrUnavailable
	case codes.Unimplemented:
		e.Kind = substrate.ErrMismatch
		e.Msg = "server does not support this call; kates was built for Substrate v1.0.1"
	case codes.NotFound:
		e.Kind = substrate.ErrNotFound
	default:
		e.Kind = substrate.ErrOther
		if e.Msg == "" {
			e.Msg = st.Code().String()
		}
	}
	return e
}

// paginate calls fetch with successive page tokens until the token is empty.
// It fails if the server returns a token it returned before (a loop, such as
// A, B, A), or after maxPages pages, so a misbehaving server cannot keep a
// poll running forever.
func paginate(ctx context.Context, fetch func(ctx context.Context, token string) (next string, err error)) error {
	token := ""
	seen := map[string]bool{}
	for page := 1; ; page++ {
		cctx, cancel := context.WithTimeout(ctx, callTimeout)
		next, err := fetch(cctx, token)
		cancel()
		if err != nil {
			return mapErr(err)
		}
		if next == "" {
			return nil
		}
		if seen[next] {
			return &substrate.Error{Kind: substrate.ErrOther, Msg: "server repeated a page token; stopping pagination"}
		}
		if page >= maxPages {
			return &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("listing has more than %d pages; stopping pagination", maxPages)}
		}
		seen[next] = true
		token = next
	}
}

func opts(token string) *ateapi.ListOptions {
	return &ateapi.ListOptions{PageSize: listPageSize, PageToken: token}
}

func (c *grpcClient) ListAtespaces(ctx context.Context) ([]substrate.Atespace, error) {
	var out []substrate.Atespace
	err := paginate(ctx, func(ctx context.Context, token string) (string, error) {
		resp, err := c.api.ListAtespaces(ctx, &ateapi.ListAtespacesRequest{Options: opts(token)})
		if err != nil {
			return "", err
		}
		for _, a := range resp.GetAtespaces() {
			out = append(out, substrate.Atespace{Name: a.GetMetadata().GetName(), Created: ts(a.GetMetadata().GetCreateTime())})
		}
		return resp.GetNextPageToken(), nil
	})
	return out, err
}

func (c *grpcClient) ListActors(ctx context.Context, atespace string) ([]substrate.Actor, error) {
	var all []substrate.Actor
	err := paginate(ctx, func(ctx context.Context, token string) (string, error) {
		resp, err := c.api.ListActors(ctx, &ateapi.ListActorsRequest{Atespace: atespace, Options: opts(token)})
		if err != nil {
			return "", err
		}
		for _, a := range resp.GetActors() {
			all = append(all, mapActor(a))
		}
		return resp.GetNextPageToken(), nil
	})
	if err != nil {
		return nil, err
	}
	// De-duplicate by atespace+name, keeping the last occurrence at its first position.
	idx := make(map[substrate.Ref]int, len(all))
	var out []substrate.Actor
	for _, a := range all {
		if i, ok := idx[a.Ref]; ok {
			out[i] = a
			continue
		}
		idx[a.Ref] = len(out)
		out = append(out, a)
	}
	return out, nil
}

func (c *grpcClient) ListWorkers(ctx context.Context) ([]substrate.Worker, error) {
	var out []substrate.Worker
	err := paginate(ctx, func(ctx context.Context, token string) (string, error) {
		resp, err := c.api.ListWorkers(ctx, &ateapi.ListWorkersRequest{Options: opts(token)})
		if err != nil {
			return "", err
		}
		for _, w := range resp.GetWorkers() {
			out = append(out, mapWorker(w))
		}
		return resp.GetNextPageToken(), nil
	})
	return out, err
}

// ListTemplates lists actor templates in atespace ("" = all atespaces, as
// ListActorTemplatesRequest defines), one entry per atespace+name: a template
// listed again on a later page replaces the earlier entry in place.
func (c *grpcClient) ListTemplates(ctx context.Context, atespace string) ([]substrate.Template, error) {
	var out []substrate.Template
	idx := map[substrate.Ref]int{}
	err := paginate(ctx, func(ctx context.Context, token string) (string, error) {
		resp, err := c.api.ListActorTemplates(ctx, &ateapi.ListActorTemplatesRequest{Atespace: atespace, Options: opts(token)})
		if err != nil {
			return "", err
		}
		for _, t := range resp.GetActorTemplates() {
			m := mapTemplate(t)
			if i, ok := idx[m.Ref]; ok {
				out[i] = m
				continue
			}
			idx[m.Ref] = len(out)
			out = append(out, m)
		}
		return resp.GetNextPageToken(), nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func mapTemplate(t *ateapi.ActorTemplate) substrate.Template {
	md := t.GetMetadata()
	out := substrate.Template{Ref: substrate.Ref{Atespace: md.GetAtespace(), Name: md.GetName()}, UID: md.GetUid(), Version: md.GetVersion(), Created: ts(md.GetCreateTime())}
	for _, c := range t.GetContainers() {
		out.Images = append(out.Images, c.GetImage())
		out.Containers = append(out.Containers, c.GetName())
	}
	return out
}

// ListTags lists tags in atespace ("" = all atespaces, as ListTagsRequest
// defines), one entry per atespace+name, as ListTemplates does.
func (c *grpcClient) ListTags(ctx context.Context, atespace string) ([]substrate.Tag, error) {
	var out []substrate.Tag
	idx := map[substrate.Ref]int{}
	err := paginate(ctx, func(ctx context.Context, token string) (string, error) {
		resp, err := c.api.ListTags(ctx, &ateapi.ListTagsRequest{Atespace: atespace, Options: opts(token)})
		if err != nil {
			return "", err
		}
		for _, t := range resp.GetTags() {
			m := mapTag(t)
			if i, ok := idx[m.Ref]; ok {
				out[i] = m
				continue
			}
			idx[m.Ref] = len(out)
			out = append(out, m)
		}
		return resp.GetNextPageToken(), nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// mapTag maps a Tag. It is ready, as kubectl ate's STATE column says, once
// its own copy of the snapshot is COMPLETED and has a URI.
func mapTag(t *ateapi.Tag) substrate.Tag {
	md := t.GetMetadata()
	out := substrate.Tag{
		Ref:       substrate.Ref{Atespace: md.GetAtespace(), Name: md.GetName()},
		UID:       md.GetUid(),
		Published: t.GetScope() == ateapi.TagScope_TAG_SCOPE_PUBLISHED,
		Source:    substrate.Ref{Atespace: t.GetSourceActor().GetAtespace(), Name: t.GetSourceActor().GetName()},
		Created:   ts(md.GetCreateTime()),
	}
	st := t.GetStatus().GetSnapshot().GetDurableSnapshot()
	if st.GetState() == ateapi.SnapshotStorageState_SNAPSHOT_STORAGE_STATE_COMPLETED && st.GetObject().GetSnapshotUri() != "" {
		out.Ready, out.Snapshot = true, st.GetObject().GetSnapshotUri()
	}
	return out
}

// Describe gets one object and renders it as YAML: its protojson form with
// proto field names, which UpdateActor parses back.
func (c *grpcClient) Describe(ctx context.Context, kind substrate.Kind, ref substrate.Ref) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var (
		msg proto.Message
		err error
	)
	switch kind {
	case substrate.KindActor:
		msg, err = c.api.GetActor(ctx, &ateapi.GetActorRequest{Actor: objRef(ref)})
	case substrate.KindTemplate:
		msg, err = c.api.GetActorTemplate(ctx, &ateapi.GetActorTemplateRequest{ActorTemplate: objRef(ref)})
	case substrate.KindWorker:
		msg, err = c.api.GetWorker(ctx, &ateapi.GetWorkerRequest{Worker: &ateapi.ObjectRef{Name: ref.Name}})
	case substrate.KindAtespace:
		msg, err = c.api.GetAtespace(ctx, &ateapi.GetAtespaceRequest{Atespace: &ateapi.ObjectRef{Name: ref.Name}})
	case substrate.KindTag:
		msg, err = c.api.GetTag(ctx, &ateapi.GetTagRequest{Tag: objRef(ref)})
	default:
		return "", &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("cannot describe a %v", kind)}
	}
	if err != nil {
		return "", mapErr(err)
	}
	return toYAML(kind, msg)
}

var yamlOptions = protojson.MarshalOptions{UseProtoNames: true}

// toYAML renders msg as YAML.
func toYAML(kind substrate.Kind, msg proto.Message) (string, error) {
	js, err := yamlOptions.Marshal(msg)
	if err != nil {
		return "", &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("render %v: %v", kind, err)}
	}
	y, err := yaml.JSONToYAML(js)
	if err != nil {
		return "", &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("render %v: %v", kind, err)}
	}
	return string(y), nil
}

// SuspendActor sends the request kubectl ate suspend actor builds: the
// actor and its --mode as a durability mode, always set, as the plugin sets
// it (async by default).
func (c *grpcClient) SuspendActor(ctx context.Context, ref substrate.Ref, mode substrate.SuspendMode) error {
	ctx, cancel := context.WithTimeout(ctx, workflowTimeout)
	defer cancel()
	_, err := c.api.SuspendActor(ctx, &ateapi.SuspendActorRequest{Actor: objRef(ref), Options: &ateapi.SuspendOptions{Mode: durability(mode)}})
	return mapErr(err)
}

// durability maps a suspend mode as kubectl ate's parseSuspendMode does.
func durability(m substrate.SuspendMode) ateapi.DurabilityMode {
	if m == substrate.SuspendSync {
		return ateapi.DurabilityMode_DURABILITY_MODE_SYNCHRONOUS
	}
	return ateapi.DurabilityMode_DURABILITY_MODE_ASYNCHRONOUS
}

func (c *grpcClient) ResumeActor(ctx context.Context, ref substrate.Ref) error {
	ctx, cancel := context.WithTimeout(ctx, workflowTimeout)
	defer cancel()
	_, err := c.api.ResumeActor(ctx, &ateapi.ResumeActorRequest{Actor: objRef(ref)})
	return mapErr(err)
}

func (c *grpcClient) RevertActor(ctx context.Context, ref substrate.Ref) error {
	ctx, cancel := context.WithTimeout(ctx, workflowTimeout)
	defer cancel()
	_, err := c.api.RevertActor(ctx, &ateapi.RevertActorRequest{Actor: objRef(ref)})
	return mapErr(err)
}

// UpdateActor parses yaml, the inverse of Describe, and sends it as the
// actor's new state. metadata.version and metadata.uid are the server's
// preconditions, so a change since the YAML was read fails as ErrAborted. An
// actor whose YAML names another atespace or name is refused here.
func (c *grpcClient) UpdateActor(ctx context.Context, ref substrate.Ref, text string) error {
	a, err := parseActor(text)
	if err != nil {
		return err
	}
	if md := a.GetMetadata(); md.GetAtespace() != ref.Atespace || md.GetName() != ref.Name {
		return &substrate.Error{Kind: substrate.ErrOther, Msg: "cannot rename or move an actor"}
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err = c.api.UpdateActor(ctx, &ateapi.UpdateActorRequest{Actor: a})
	return mapErr(err)
}

// parseActor reads an Actor from its YAML form, rejecting unknown fields.
func parseActor(text string) (*ateapi.Actor, error) {
	js, err := yaml.YAMLToJSON([]byte(text))
	if err != nil {
		// The parser names the line: "yaml: line 3: …".
		return nil, &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("invalid YAML: %v", err)}
	}
	a := &ateapi.Actor{}
	if err := protojson.Unmarshal(js, a); err != nil {
		// Its positions are in the JSON the YAML became, not in the YAML.
		msg := jsonPosRE.ReplaceAllString(strings.TrimPrefix(err.Error(), "proto: "), "")
		return nil, &substrate.Error{Kind: substrate.ErrOther, Msg: "invalid actor: " + msg}
	}
	return a, nil
}

// CreateActor sends the request kubectl ate create actor builds: the
// actor's atespace and name, its template and, when given, its source tag.
// The server records the actor SUSPENDED and returns.
func (c *grpcClient) CreateActor(ctx context.Context, a substrate.NewActor) error {
	actor := &ateapi.Actor{
		Metadata:      &ateapi.ResourceMetadata{Atespace: a.Atespace, Name: a.Name},
		ActorTemplate: objRef(a.Template),
	}
	if a.Tag != nil {
		actor.SourceTag = objRef(*a.Tag)
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err := c.api.CreateActor(ctx, &ateapi.CreateActorRequest{Actor: actor})
	return mapErr(err)
}

// DeleteActor deletes an actor as kubectl ate delete actor does, with no
// uid or version precondition. The server runs the whole delete workflow
// inside the call, so it waits as long as suspend does.
func (c *grpcClient) DeleteActor(ctx context.Context, ref substrate.Ref) error {
	ctx, cancel := context.WithTimeout(ctx, workflowTimeout)
	defer cancel()
	_, err := c.api.DeleteActor(ctx, &ateapi.DeleteActorRequest{Actor: objRef(ref)})
	return mapErr(err)
}

// CreateTemplate parses manifest strictly, as kubectl ate create
// actor-template does (unknown fields are an error), refuses one that names
// no atespace, and sends it. The server builds the golden snapshot later,
// so the call returns at once.
func (c *grpcClient) CreateTemplate(ctx context.Context, manifest string) (substrate.Ref, error) {
	js, err := yaml.YAMLToJSON([]byte(manifest))
	if err != nil {
		return substrate.Ref{}, &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("invalid YAML: %v", err)}
	}
	if string(js) == "null" {
		return substrate.Ref{}, &substrate.Error{Kind: substrate.ErrOther, Msg: "manifest is empty"}
	}
	t := &ateapi.ActorTemplate{}
	if err := protojson.Unmarshal(js, t); err != nil {
		msg := jsonPosRE.ReplaceAllString(strings.TrimPrefix(err.Error(), "proto: "), "")
		return substrate.Ref{}, &substrate.Error{Kind: substrate.ErrOther, Msg: "invalid actor template: " + msg}
	}
	ref := substrate.Ref{Atespace: t.GetMetadata().GetAtespace(), Name: t.GetMetadata().GetName()}
	if ref.Atespace == "" {
		return ref, &substrate.Error{Kind: substrate.ErrOther, Msg: "the manifest names no atespace (metadata.atespace)"}
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err = c.api.CreateActorTemplate(ctx, &ateapi.CreateActorTemplateRequest{ActorTemplate: t})
	return ref, mapErr(err)
}

// DeleteTemplate deletes a template as kubectl ate delete actor-template
// does. The server's workflow deletes its golden actor (an actor delete)
// and golden tag first, so it waits as long as an actor delete.
func (c *grpcClient) DeleteTemplate(ctx context.Context, ref substrate.Ref) error {
	ctx, cancel := context.WithTimeout(ctx, workflowTimeout)
	defer cancel()
	_, err := c.api.DeleteActorTemplate(ctx, &ateapi.DeleteActorTemplateRequest{ActorTemplate: objRef(ref)})
	return mapErr(err)
}

// CreateAtespace sends the request kubectl ate create atespace builds.
func (c *grpcClient) CreateAtespace(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err := c.api.CreateAtespace(ctx, &ateapi.CreateAtespaceRequest{Atespace: &ateapi.Atespace{Metadata: &ateapi.ResourceMetadata{Name: name}}})
	return mapErr(err)
}

// DeleteAtespace sends the request kubectl ate delete atespace builds, with
// no preconditions. The server answers FailedPrecondition, "Atespace <name>
// is not empty", while actors, templates or tags remain.
func (c *grpcClient) DeleteAtespace(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err := c.api.DeleteAtespace(ctx, &ateapi.DeleteAtespaceRequest{Atespace: &ateapi.ObjectRef{Name: name}})
	return mapErr(err)
}

// CreateTag sends the request kubectl ate create tag builds: the tag in the
// actor's atespace, its scope, and the actor. When the actor's latest
// snapshot is not uploaded yet the server uploads it first, so the call
// waits as a workflow does.
func (c *grpcClient) CreateTag(ctx context.Context, t substrate.NewTag) error {
	scope := ateapi.TagScope_TAG_SCOPE_ATESPACE
	if t.Published {
		scope = ateapi.TagScope_TAG_SCOPE_PUBLISHED
	}
	ctx, cancel := context.WithTimeout(ctx, workflowTimeout)
	defer cancel()
	_, err := c.api.CreateTag(ctx, &ateapi.CreateTagRequest{Tag: &ateapi.Tag{
		Metadata:    &ateapi.ResourceMetadata{Atespace: t.Atespace, Name: t.Name},
		Scope:       scope,
		SourceActor: &ateapi.ObjectRef{Atespace: t.Atespace, Name: t.Actor},
	}})
	return mapErr(err)
}

// SetTagPublished does what kubectl ate update tag --scope does: it reads
// the tag, sets its scope and writes the whole tag back, so its uid and
// version are the update's preconditions.
func (c *grpcClient) SetTagPublished(ctx context.Context, ref substrate.Ref, published bool) error {
	gctx, cancel := context.WithTimeout(ctx, callTimeout)
	tag, err := c.api.GetTag(gctx, &ateapi.GetTagRequest{Tag: objRef(ref)})
	cancel()
	if err != nil {
		return mapErr(err)
	}
	tag.Scope = ateapi.TagScope_TAG_SCOPE_ATESPACE
	if published {
		tag.Scope = ateapi.TagScope_TAG_SCOPE_PUBLISHED
	}
	uctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err = c.api.UpdateTag(uctx, &ateapi.UpdateTagRequest{Tag: tag})
	return mapErr(err)
}

// DeleteTag sends the request kubectl ate delete tag builds. The server's
// workflow collects the tag's snapshot copy, so it waits as a workflow does.
func (c *grpcClient) DeleteTag(ctx context.Context, ref substrate.Ref) error {
	ctx, cancel := context.WithTimeout(ctx, workflowTimeout)
	defer cancel()
	_, err := c.api.DeleteTag(ctx, &ateapi.DeleteTagRequest{Tag: objRef(ref)})
	return mapErr(err)
}

func objRef(r substrate.Ref) *ateapi.ObjectRef {
	return &ateapi.ObjectRef{Atespace: r.Atespace, Name: r.Name}
}

func ts(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

func mapActorState(s ateapi.ActorState) substrate.ActorState {
	switch s {
	case ateapi.ActorState_ACTOR_STATE_RESUMING:
		return substrate.StateResuming
	case ateapi.ActorState_ACTOR_STATE_RUNNING:
		return substrate.StateRunning
	case ateapi.ActorState_ACTOR_STATE_SUSPENDING:
		return substrate.StateSuspending
	case ateapi.ActorState_ACTOR_STATE_SUSPENDED:
		return substrate.StateSuspended
	case ateapi.ActorState_ACTOR_STATE_CRASHED:
		return substrate.StateCrashed
	case ateapi.ActorState_ACTOR_STATE_DELETING:
		return substrate.StateDeleting
	case ateapi.ActorState_ACTOR_STATE_REVERTING:
		return substrate.StateReverting
	}
	return substrate.StateUnspecified
}

func mapWorkerState(s ateapi.WorkerState) substrate.WorkerState {
	switch s {
	case ateapi.WorkerState_WORKER_STATE_ACTIVE:
		return substrate.WorkerActive
	case ateapi.WorkerState_WORKER_STATE_DRAINING:
		return substrate.WorkerDraining
	case ateapi.WorkerState_WORKER_STATE_UNAVAILABLE:
		return substrate.WorkerUnavailable
	}
	return substrate.WorkerUnspecified
}

// mapActor relies on the generated nil-safe getters, so absent nested messages are safe.
func mapActor(a *ateapi.Actor) substrate.Actor {
	md, st := a.GetMetadata(), a.GetStatus()
	out := substrate.Actor{
		Ref:          substrate.Ref{Atespace: md.GetAtespace(), Name: md.GetName()},
		UID:          md.GetUid(),
		State:        mapActorState(st.GetState()),
		Template:     substrate.Ref{Atespace: a.GetActorTemplate().GetAtespace(), Name: a.GetActorTemplate().GetName()},
		CrashMessage: st.GetCrash().GetMessage(),
		CrashTime:    ts(st.GetCrash().GetCrashTime()),
		Snapshots:    len(st.GetSnapshots()),
		Created:      ts(md.GetCreateTime()),
	}
	if wa := st.GetWorkerAssignment(); wa != nil {
		out.Assignment = &substrate.Assignment{
			Worker:    wa.GetWorker().GetName(),
			Namespace: wa.GetWorkerNamespace(),
			Pool:      wa.GetWorkerPool(),
			Pod:       wa.GetWorkerPod(),
			Node:      wa.GetNodeName(),
		}
	}
	return out
}

func mapResources(r *ateapi.WorkerResources) substrate.Resources {
	return substrate.Resources{CPUMilli: r.GetCpuMillicores(), MemBytes: r.GetMemoryBytes(), Actors: r.GetActors()}
}

func mapWorker(w *ateapi.Worker) substrate.Worker {
	st := w.GetStatus()
	return substrate.Worker{
		Name:      w.GetMetadata().GetName(),
		Namespace: w.GetWorkerNamespace(),
		Pool:      w.GetWorkerPool(),
		Pod:       w.GetWorkerPod(),
		Node:      w.GetNodeName(),
		State:     mapWorkerState(st.GetState()),
		Capacity:  mapResources(st.GetCapacity()),
		Allocated: mapResources(st.GetAllocated()),
	}
}
