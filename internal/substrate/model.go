// Package substrate defines kates's domain model and the interfaces the UI
// uses to talk to an Agent Substrate cluster.
package substrate

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ActorState is the lifecycle state of an actor.
type ActorState int

const (
	StateUnspecified ActorState = iota
	StateResuming
	StateRunning
	StateSuspending
	StateSuspended
	StateCrashed
	StateDeleting
	StateReverting
)

var actorStateNames = map[ActorState]string{
	StateUnspecified: "UNSPECIFIED",
	StateResuming:    "RESUMING",
	StateRunning:     "RUNNING",
	StateSuspending:  "SUSPENDING",
	StateSuspended:   "SUSPENDED",
	StateCrashed:     "CRASHED",
	StateDeleting:    "DELETING",
	StateReverting:   "REVERTING",
}

func (s ActorState) String() string {
	if n, ok := actorStateNames[s]; ok {
		return n
	}
	return "UNSPECIFIED"
}

// Transitional reports whether the state is a transient one.
func (s ActorState) Transitional() bool {
	switch s {
	case StateResuming, StateSuspending, StateDeleting, StateReverting:
		return true
	}
	return false
}

// Ref identifies a named object within an atespace.
type Ref struct{ Atespace, Name string }

func (r Ref) String() string {
	if r.Atespace == "" {
		return r.Name
	}
	return r.Atespace + "/" + r.Name
}

// Assignment describes the worker an actor is placed on. Worker is the worker resource name.
type Assignment struct{ Worker, Namespace, Pool, Pod, Node string }

// Actor is a single actor.
type Actor struct {
	Ref
	UID          string
	State        ActorState
	Template     Ref
	Assignment   *Assignment // nil when the actor has no worker
	CrashMessage string
	CrashTime    time.Time
	Snapshots    int
	Created      time.Time
}

// WorkerState is the lifecycle state of a worker.
type WorkerState int

const (
	WorkerUnspecified WorkerState = iota
	WorkerActive
	WorkerDraining
	WorkerUnavailable // registered but not ready, or restarting; every worker starts here
)

func (s WorkerState) String() string {
	switch s {
	case WorkerActive:
		return "ACTIVE"
	case WorkerDraining:
		return "DRAINING"
	case WorkerUnavailable:
		return "UNAVAILABLE"
	}
	return "UNSPECIFIED"
}

// Resources is a quantity of worker resources.
type Resources struct {
	CPUMilli, MemBytes int64
	Actors             int32
}

// Worker is a worker pod that hosts actors.
type Worker struct {
	Name, Namespace, Pool, Pod, Node string
	State                            WorkerState
	Capacity, Allocated              Resources
}

// Atespace is a namespace-like grouping of actors.
type Atespace struct {
	Name    string
	Created time.Time
}

// Template is an actor template: what actors are created from.
type Template struct {
	Ref
	UID        string   // its golden actor and golden tag are named after it
	Version    int64    // the template's revision; it rises on every change
	Images     []string // each container's image, in order
	Containers []string // each container's name, in the same order
	Created    time.Time
}

// Tag is an atespace-owned, stable name for one external snapshot: a copy
// of the snapshot a suspended actor held when the tag was created.
type Tag struct {
	Ref
	UID       string
	Published bool   // TAG_SCOPE_PUBLISHED: actors in any atespace may start from it
	Ready     bool   // its snapshot copy is complete; until then it names nothing usable
	Source    Ref    // the actor whose snapshot it copied
	Snapshot  string // the snapshot's URI; "" until Ready
	Created   time.Time
}

// NewActor is an actor to create, as kubectl ate create actor takes it.
type NewActor struct {
	Ref           // its atespace and name
	Template Ref  // the template it runs
	Tag      *Ref // the tag whose snapshot it starts from; nil = the template's golden snapshot
}

// NewTag is a tag to create, as kubectl ate create tag takes it.
type NewTag struct {
	Ref              // its atespace, which is the actor's, and its name
	Actor     string // the suspended actor whose snapshot it copies
	Published bool   // --scope published; else atespace
}

// SuspendMode is when a suspend returns relative to the actor's snapshot
// reaching durable storage: kubectl ate suspend actor --mode. The zero value
// is async, the flag's default.
type SuspendMode int

const (
	// SuspendAsync returns once the snapshot is on the worker's node; the
	// upload to object storage continues in the background.
	SuspendAsync SuspendMode = iota
	// SuspendSync returns once the snapshot is in object storage.
	SuspendSync
)

func (m SuspendMode) String() string {
	if m == SuspendSync {
		return "sync"
	}
	return "async"
}

// Usage is measured resource usage.
type Usage struct{ CPUMilli, MemBytes int64 }

// LogLine is one line of an actor's log stream.
type LogLine struct {
	Time      time.Time
	Container string // the container that wrote it; "" for a lifecycle event or when unknown
	Text      string
	Err       error
}

// Kind is a kind of object Describe can show.
type Kind int

const (
	KindActor Kind = iota
	KindTemplate
	KindWorker
	KindAtespace
	KindPool // a WorkerPool; its Ref's Atespace is the pool's namespace
	KindTag
	KindEgressPolicy // an actor's egress policy; its Ref is the actor's
	KindAccessPolicy // an access policy; its Ref has only the atespace's Name, "" for the global one
)

func (k Kind) String() string {
	switch k {
	case KindTemplate:
		return "template"
	case KindWorker:
		return "worker"
	case KindAtespace:
		return "atespace"
	case KindPool:
		return "pool"
	case KindTag:
		return "tag"
	case KindEgressPolicy:
		return "egress policy"
	case KindAccessPolicy:
		return "access policy"
	}
	return "actor"
}

// Client reads and mutates cluster state.
type Client interface {
	Identity() string
	ListAtespaces(ctx context.Context) ([]Atespace, error)
	ListActors(ctx context.Context, atespace string) ([]Actor, error) // "" = all atespaces
	ListWorkers(ctx context.Context) ([]Worker, error)
	ListTemplates(ctx context.Context, atespace string) ([]Template, error) // "" = all atespaces
	ListTags(ctx context.Context, atespace string) ([]Tag, error)           // "" = all atespaces
	// Describe returns an object as YAML. Workers and atespaces are not in
	// an atespace: their ref has only a Name.
	Describe(ctx context.Context, kind Kind, ref Ref) (string, error)
	// SuspendActor suspends a running actor, returning when mode says.
	SuspendActor(ctx context.Context, ref Ref, mode SuspendMode) error
	ResumeActor(ctx context.Context, ref Ref) error
	RevertActor(ctx context.Context, ref Ref) error
	// UpdateActor replaces the actor with the one yaml describes: the
	// YAML Describe returned for it, edited. Its metadata names the actor and
	// carries the version and uid it was read at.
	UpdateActor(ctx context.Context, ref Ref, yaml string) error
	// CreateActor creates an actor, SUSPENDED until it is resumed.
	CreateActor(ctx context.Context, a NewActor) error
	// DeleteActor deletes an actor: a running one's workload is terminated,
	// its volumes detached and deleted, its worker released, and the
	// snapshots it wrote collected. It is a workflow the server runs within
	// the call; calling it again for a DELETING actor drives it again.
	DeleteActor(ctx context.Context, ref Ref) error
	// CreateTemplate creates the actor template a manifest describes: one
	// protojson-shaped ActorTemplate in YAML or JSON, as kubectl ate create
	// actor-template -f reads it. Its atespace and name come from the
	// manifest's metadata; the ref it returns names them.
	CreateTemplate(ctx context.Context, manifest string) (Ref, error)
	// DeleteTemplate deletes an actor template with its golden actor and
	// golden tag. The server does not check whether actors still use it.
	DeleteTemplate(ctx context.Context, ref Ref) error
	// CreateAtespace creates an atespace.
	CreateAtespace(ctx context.Context, name string) error
	// DeleteAtespace deletes an empty atespace with its access policy; the
	// server refuses while actors, templates or tags remain in it.
	DeleteAtespace(ctx context.Context, name string) error
	// CreateTag tags the external snapshot a suspended actor holds: the tag
	// gets its own copy. It is a workflow that may first upload the
	// snapshot.
	CreateTag(ctx context.Context, t NewTag) error
	// SetTagPublished publishes a tag (actors in any atespace may start from
	// it) or unpublishes it (its own atespace only), against the uid and
	// version just read.
	SetTagPublished(ctx context.Context, ref Ref, published bool) error
	// DeleteTag deletes a tag and the snapshot copy it owns.
	DeleteTag(ctx context.Context, ref Ref) error

	// GetEgressPolicy returns an actor's egress policy as YAML. ok is false
	// when the actor has none, in which case the egress gateway denies all
	// of its outbound traffic; a missing actor is an ErrNotFound error.
	GetEgressPolicy(ctx context.Context, actor Ref) (yaml string, ok bool, err error)
	// CreateEgressPolicy creates an actor's egress policy from a manifest:
	// one protojson-shaped EgressPolicy, its metadata optional, as kubectl
	// ate create egress-policy -f reads it.
	CreateEgressPolicy(ctx context.Context, actor Ref, manifest string) error
	// UpdateEgressPolicy replaces an actor's egress policy with the one a
	// manifest describes; its metadata.uid and metadata.version, as
	// GetEgressPolicy shows them, are the server's preconditions.
	UpdateEgressPolicy(ctx context.Context, actor Ref, manifest string) error
	// DeleteEgressPolicy deletes an actor's egress policy.
	DeleteEgressPolicy(ctx context.Context, actor Ref) error

	// GetAccessPolicy returns an atespace's access policy, or the global
	// one for "", as YAML. ok is false when there is none: it grants nothing.
	GetAccessPolicy(ctx context.Context, atespace string) (yaml string, ok bool, err error)
	// CreateAccessPolicy creates an atespace's access policy, or the global
	// one for "", from a manifest: one protojson-shaped AccessPolicy.
	CreateAccessPolicy(ctx context.Context, atespace, manifest string) error
	// UpdateAccessPolicy replaces a scope's access policy, against the
	// manifest's metadata.uid and metadata.version.
	UpdateAccessPolicy(ctx context.Context, atespace, manifest string) error
	// DeleteAccessPolicy deletes an atespace's access policy. The global
	// one cannot be deleted: "" fails with ErrGlobalAccessPolicy.
	DeleteAccessPolicy(ctx context.Context, atespace string) error
}

// ErrGlobalAccessPolicy is why the global access policy is never deleted:
// kubectl ate delete access-policy takes only an atespace.
var ErrGlobalAccessPolicy = &Error{Kind: ErrOther, Msg: "the global access policy cannot be deleted; update it with no bindings instead"}

// MetricsSource reports worker usage keyed by "namespace/pod".
type MetricsSource interface {
	WorkerUsage(ctx context.Context) (map[string]Usage, error)
}

// LogSource streams actor logs: the lines f selects. The channel closes when
// ctx is cancelled or the stream ends.
type LogSource interface {
	ActorLogs(ctx context.Context, a Actor, f LogFilter) (<-chan LogLine, error)
}

// ErrKind classifies an Error.
type ErrKind int

const (
	ErrOther ErrKind = iota
	ErrPermission
	ErrUnauthenticated
	ErrAborted
	ErrUnavailable
	ErrMismatch
	ErrNotFound
)

// Error is a classified error from a Client.
type Error struct {
	Kind       ErrKind
	Permission string
	Msg        string
}

func (e *Error) Error() string {
	switch {
	case e.Kind == ErrPermission && e.Permission != "":
		if e.Msg != "" {
			return fmt.Sprintf("permission denied (%s): %s", e.Permission, e.Msg)
		}
		return fmt.Sprintf("permission denied (%s)", e.Permission)
	case e.Msg != "":
		return e.Msg
	}
	return "substrate error"
}

// KindOf returns the ErrKind of err, or ErrOther for nil or foreign errors.
func KindOf(err error) ErrKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ErrOther
}
