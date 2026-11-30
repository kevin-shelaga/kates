package substrate

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

const (
	defaultRefresh      = 2 * time.Second
	defaultFastRefresh  = 500 * time.Millisecond
	defaultMetricsEvery = 10 * time.Second
	defaultPollTimeout  = 30 * time.Second
	downAfter           = 3
)

// PollerOptions configures a Poller. Zero durations select the defaults.
type PollerOptions struct {
	Refresh, FastRefresh, MetricsEvery time.Duration
	Timeout                            time.Duration // deadline for one whole Poll
	Atespace                           string
	Now                                func() time.Time
	Pools                              PoolSource // nil: pools are unavailable
}

// Poller turns a Client into immutable Views.
type Poller struct {
	c   Client
	m   MetricsSource
	opt PollerOptions

	mu          sync.Mutex
	atespace    string
	atespaces   Part[Atespace]
	actors      Part[Actor]
	workers     Part[Worker]
	usage       Part[map[string]Usage]
	lastMetrics time.Time
	metricsRan  bool
	templates   Part[Template]
	lastTpl     time.Time
	tplRan      bool // templates were listed for the current scope
	tags        Part[Tag]
	lastTags    time.Time
	tagsRan     bool // tags were listed for the current scope
	pools       Part[Pool]
	lastPools   time.Time
	poolsRan    bool // pools were listed since the last RefreshPools
	failures    int
}

// NewPoller returns a Poller. m may be nil, in which case usage is never polled.
func NewPoller(c Client, m MetricsSource, o PollerOptions) *Poller {
	if o.Refresh == 0 {
		o.Refresh = defaultRefresh
	}
	if o.FastRefresh == 0 {
		o.FastRefresh = defaultFastRefresh
	}
	if o.MetricsEvery == 0 {
		o.MetricsEvery = defaultMetricsEvery
	}
	if o.Timeout == 0 {
		o.Timeout = defaultPollTimeout
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Poller{c: c, m: m, opt: o, atespace: o.Atespace}
}

// SetAtespace changes the actor scope and discards the previous actors.
func (p *Poller) SetAtespace(a string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.atespace = a
	p.actors = Part[Actor]{}
	p.templates, p.tplRan = Part[Template]{}, false
	p.tags, p.tagsRan = Part[Tag]{}, false
}

// RefreshTemplates makes the next Poll list templates, whatever the
// cadence: after a create or delete the change shows at once.
func (p *Poller) RefreshTemplates() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tplRan = false
}

// RefreshTags makes the next Poll list tags, whatever the cadence.
func (p *Poller) RefreshTags() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tagsRan = false
}

// RefreshPools makes the next Poll list pools, whatever the cadence: after
// a scale, the new desired count shows at once.
func (p *Poller) RefreshPools() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.poolsRan = false
}

// Interval returns how long to wait before the next poll.
func (p *Poller) Interval(v View) time.Duration {
	for _, a := range v.Actors.Items {
		if a.State.Transitional() {
			return p.opt.FastRefresh
		}
	}
	return p.opt.Refresh
}

// recoverInto, deferred in a fetch goroutine, turns a panic into that
// part's error, so a bug in one source fails the part instead of the process
// (which would leave the terminal in raw mode).
func recoverInto(err *error) {
	if r := recover(); r != nil {
		*err = &Error{Kind: ErrOther, Msg: fmt.Sprintf("internal error: %v", r)}
	}
}

// unreachable reports whether a call failed because the server could not be reached.
func unreachable(err error) bool { return err != nil && KindOf(err) == ErrUnavailable }

// outcome is what one fetch returned.
type outcome[T any] struct {
	v   T
	err error
}

// fetch runs f in its own goroutine and delivers its outcome on the returned
// channel, which has room for it, so a fetch finishing after Poll gave up on
// it does not block. A panic in f becomes its error.
func fetch[T any](ctx context.Context, f func(context.Context) (T, error)) <-chan outcome[T] {
	ch := make(chan outcome[T], 1)
	go func() {
		var o outcome[T]
		defer func() { ch <- o }()
		defer recoverInto(&o.err)
		o.v, o.err = f(ctx)
	}()
	return ch
}

// await returns the outcome on ch, or a timeout error once ctx is done and
// the outcome has not arrived. An outcome already waiting always wins.
func await[T any](ctx context.Context, ch <-chan outcome[T], timeout time.Duration) (T, error) {
	select {
	case o := <-ch:
		return o.v, o.err
	default:
	}
	select {
	case o := <-ch:
		return o.v, o.err
	case <-ctx.Done():
		var zero T
		return zero, &Error{Kind: ErrUnavailable, Msg: fmt.Sprintf("no answer within %s", timeout)}
	}
}

// apply merges the outcome of a fetch into part: on failure the previous
// items and time are kept and Err is set.
func apply[T any](part Part[T], items []T, err error, now time.Time) Part[T] {
	if err != nil {
		part.Err = err
		return part
	}
	return Part[T]{Items: items, At: now}
}

func clone[T any](in []T) []T {
	if in == nil {
		return nil
	}
	return append([]T(nil), in...)
}

func clonePart[T any](p Part[T]) Part[T] {
	p.Items = clone(p.Items)
	return p
}

// cloneTemplates copies p down to each template's image list.
func cloneTemplates(p Part[Template]) Part[Template] {
	p = clonePart(p)
	for i := range p.Items {
		p.Items[i].Images = clone(p.Items[i].Images)
	}
	return p
}

func cloneUsage(p Part[map[string]Usage]) Part[map[string]Usage] {
	if len(p.Items) == 0 {
		p.Items = nil
		return p
	}
	m := make(map[string]Usage, len(p.Items[0]))
	for k, v := range p.Items[0] {
		m[k] = v
	}
	p.Items = []map[string]Usage{m}
	return p
}

// Poll fetches current state and returns a new View. It is safe to call from
// one goroutine at a time.
func (p *Poller) Poll(ctx context.Context) View {
	p.mu.Lock()
	scope := p.atespace
	p.mu.Unlock()

	now := p.opt.Now()

	p.mu.Lock()
	runMetrics := p.m != nil && (!p.metricsRan || now.Sub(p.lastMetrics) >= p.opt.MetricsEvery)
	// Templates change rarely: they are listed on the metrics cadence, and at
	// once for a new scope.
	runTpl := !p.tplRan || now.Sub(p.lastTpl) >= p.opt.MetricsEvery
	runTags := !p.tagsRan || now.Sub(p.lastTags) >= p.opt.MetricsEvery
	// Pools too, and at once after RefreshPools.
	runPools := p.opt.Pools != nil && (!p.poolsRan || now.Sub(p.lastPools) >= p.opt.MetricsEvery)
	p.mu.Unlock()

	// One deadline for the whole poll: a call that hangs fails its part
	// instead of holding back every other part's new data.
	ctx, cancel := context.WithTimeout(ctx, p.opt.Timeout)
	defer cancel()
	atesC := fetch(ctx, func(ctx context.Context) ([]Atespace, error) { return p.c.ListAtespaces(ctx) })
	actorsC := fetch(ctx, func(ctx context.Context) ([]Actor, error) { return p.c.ListActors(ctx, scope) })
	workersC := fetch(ctx, func(ctx context.Context) ([]Worker, error) { return p.c.ListWorkers(ctx) })
	var usageC <-chan outcome[map[string]Usage]
	if runMetrics {
		usageC = fetch(ctx, func(ctx context.Context) (map[string]Usage, error) { return p.m.WorkerUsage(ctx) })
	}
	var tplC <-chan outcome[[]Template]
	if runTpl {
		tplC = fetch(ctx, func(ctx context.Context) ([]Template, error) { return p.c.ListTemplates(ctx, scope) })
	}
	var tagsC <-chan outcome[[]Tag]
	if runTags {
		tagsC = fetch(ctx, func(ctx context.Context) ([]Tag, error) { return p.c.ListTags(ctx, scope) })
	}
	var poolsC <-chan outcome[[]Pool]
	if runPools {
		poolsC = fetch(ctx, func(ctx context.Context) ([]Pool, error) { return p.opt.Pools.ListPools(ctx) })
	}
	ates, errA := await(ctx, atesC, p.opt.Timeout)
	actors, errAc := await(ctx, actorsC, p.opt.Timeout)
	workers, errW := await(ctx, workersC, p.opt.Timeout)
	var (
		usage map[string]Usage
		errU  error
	)
	if runMetrics {
		usage, errU = await(ctx, usageC, p.opt.Timeout)
	}
	var (
		tpls []Template
		errT error
	)
	if runTpl {
		tpls, errT = await(ctx, tplC, p.opt.Timeout)
		tpls = clone(tpls)
		sort.SliceStable(tpls, func(i, j int) bool { return tpls[i].Ref.String() < tpls[j].Ref.String() })
	}

	var (
		tags  []Tag
		errTg error
	)
	if runTags {
		tags, errTg = await(ctx, tagsC, p.opt.Timeout)
		tags = clone(tags)
		sort.SliceStable(tags, func(i, j int) bool { return tags[i].Ref.String() < tags[j].Ref.String() })
	}

	var (
		pools []Pool
		errP  error
	)
	if runPools {
		pools, errP = await(ctx, poolsC, p.opt.Timeout)
		pools = clone(pools)
		sort.SliceStable(pools, func(i, j int) bool { return pools[i].Key() < pools[j].Key() })
	}

	actors = clone(actors)
	sort.SliceStable(actors, func(i, j int) bool { return actors[i].Ref.String() < actors[j].Ref.String() })
	workers = clone(workers)
	sort.SliceStable(workers, func(i, j int) bool { return workers[i].Name < workers[j].Name })

	p.mu.Lock()
	defer p.mu.Unlock()

	p.atespaces = apply(p.atespaces, clone(ates), errA, now)
	if p.atespace == scope { // scope unchanged while polling
		p.actors = apply(p.actors, actors, errAc, now)
		if runTpl {
			p.tplRan, p.lastTpl = true, now
			p.templates = apply(p.templates, tpls, errT, now)
		}
		if runTags {
			p.tagsRan, p.lastTags = true, now
			p.tags = apply(p.tags, tags, errTg, now)
		}
	}
	p.workers = apply(p.workers, workers, errW, now)
	switch {
	case p.opt.Pools == nil:
		p.pools = Part[Pool]{Err: errNoPools}
	case runPools:
		p.poolsRan, p.lastPools = true, now
		p.pools = apply(p.pools, pools, errP, now)
	}

	if runMetrics {
		p.metricsRan = true
		p.lastMetrics = now
		var items []map[string]Usage
		if errU == nil {
			items = []map[string]Usage{usage}
		}
		p.usage = apply(p.usage, items, errU, now)
	}

	// Only an unreachable server counts toward Down: a denied identity, a
	// rejected token or a version mismatch fails every call too, but the
	// connection itself works and the header names those problems instead.
	if unreachable(errA) && unreachable(errAc) && unreachable(errW) {
		p.failures++
	} else {
		p.failures = 0
	}

	return View{
		Atespace:  scope,
		Atespaces: clonePart(p.atespaces),
		Actors:    clonePart(p.actors),
		Workers:   clonePart(p.workers),
		Templates: cloneTemplates(p.templates),
		Tags:      clonePart(p.tags),
		Usage:     cloneUsage(p.usage),
		Pools:     clonePools(p.pools),
		Taken:     now,
		Down:      p.failures >= downAfter,
	}
}
