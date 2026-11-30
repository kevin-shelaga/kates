package substrate

import (
	"context"
	"testing"
	"time"
)

func TestCheckScale(t *testing.T) {
	cases := []struct {
		from, to int32
		want     string
	}{
		{3, 4, ""},
		{0, 10, ""},
		{3, 13, ""},
		{3, 14, ""},
		{0, 1000, ""},
		{3, 3, "ScalePool only raises a pool's replicas"},
		{3, 2, "ScalePool only raises a pool's replicas"},
		{3, -1, "ScalePool only raises a pool's replicas"},
		{-2, -1, "ScalePool only raises a pool's replicas"},
		{3, 1001, "a pool can have at most 1000 workers"},
	}
	for _, c := range cases {
		err := CheckScale(c.from, c.to)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("CheckScale(%d, %d) = %q, want %q", c.from, c.to, got, c.want)
		}
	}
}

func TestCheckScaleDown(t *testing.T) {
	cases := []struct {
		ns, pool string
		pods     []string
		from     int32
		want     string
	}{
		{"ns", "p", []string{"p-0"}, 1, ""},
		{"ns", "p", []string{"p-0", "p-1"}, 5, ""},
		{"ns", "p", []string{"p-0", "p-1"}, 2, ""},
		{"ns", "p", []string{"p-0", "p-1"}, 1, "pool ns/p has 1 desired worker; 2 cannot be removed"},
		{"ns", "p", []string{"p-0"}, 0, "pool ns/p has no worker to remove"},
		{"ns", "p", nil, 3, "no worker to remove was chosen"},
		{"ns", "p", []string{"p-0", "p-0"}, 3, "pod p-0 is listed twice"},
		{"", "p", []string{"p-0"}, 3, "a worker to remove needs a namespace, a pool and a pod"},
		{"ns", "", []string{"p-0"}, 3, "a worker to remove needs a namespace, a pool and a pod"},
		{"ns", "p", []string{"p-0", ""}, 3, "a worker to remove needs a namespace, a pool and a pod"},
	}
	for _, c := range cases {
		err := CheckScaleDown(c.ns, c.pool, c.pods, c.from)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("CheckScaleDown(%q, %q, %q, %d) = %q, want %q", c.ns, c.pool, c.pods, c.from, got, c.want)
		}
	}
}

func TestPoolKey(t *testing.T) {
	if got := (Pool{Namespace: "ns", Name: "p"}).Key(); got != "ns/p" {
		t.Errorf("Key() = %q", got)
	}
	if KindPool.String() != "pool" {
		t.Errorf("KindPool = %q", KindPool.String())
	}
}

type fakePools struct {
	calls int
	pools []Pool
	err   error
}

func (f *fakePools) ListPools(context.Context) ([]Pool, error) {
	f.calls++
	return f.pools, f.err
}
func (f *fakePools) ScalePool(context.Context, string, string, int32, int32) error { return nil }
func (f *fakePools) DescribePool(context.Context, string, string) (string, error)  { return "", nil }
func (f *fakePools) RemoveWorker(context.Context, string, string, string, int32) error {
	return nil
}
func (f *fakePools) ScaleDownPool(context.Context, string, string, int32, []string) error {
	return nil
}
func (f *fakePools) SetPoolResources(context.Context, string, string, Compute, Compute) error {
	return nil
}

func TestPollPoolsCadence(t *testing.T) {
	clk := newClock()
	fp := &fakePools{pools: []Pool{{Namespace: "ns", Name: "b"}, {Namespace: "ns", Name: "a", SandboxClasses: []string{"gvisor"}}}}
	p := NewPoller(&fakeClient{}, nil, PollerOptions{MetricsEvery: 10 * time.Second, Now: clk.now, Pools: fp})
	var calls []int
	for i := 1; i <= 7; i++ {
		v := p.Poll(context.Background())
		if len(v.Pools.Items) != 2 || v.Pools.Items[0].Name != "a" {
			t.Fatalf("poll %d: pools not carried or not sorted: %+v", i, v.Pools)
		}
		if fp.calls > len(calls) {
			calls = append(calls, i)
		}
		clk.t = clk.t.Add(2 * time.Second)
	}
	if len(calls) != 2 || calls[0] != 1 || calls[1] != 6 {
		t.Fatalf("ListPools called on polls %v, want [1 6]", calls)
	}
}

func TestPollPoolsRefreshAfterScale(t *testing.T) {
	clk := newClock()
	fp := &fakePools{pools: []Pool{{Namespace: "ns", Name: "a", Desired: 3}}}
	p := NewPoller(&fakeClient{}, nil, PollerOptions{Now: clk.now, Pools: fp})
	p.Poll(context.Background())
	clk.t = clk.t.Add(2 * time.Second)
	fp.pools = []Pool{{Namespace: "ns", Name: "a", Desired: 4}}
	if v := p.Poll(context.Background()); v.Pools.Items[0].Desired != 3 || fp.calls != 1 {
		t.Fatalf("pools listed again before the cadence: calls %d", fp.calls)
	}
	p.RefreshPools()
	v := p.Poll(context.Background())
	if fp.calls != 2 || v.Pools.Items[0].Desired != 4 {
		t.Fatalf("after RefreshPools: calls %d, pools %+v", fp.calls, v.Pools.Items)
	}
	clk.t = clk.t.Add(2 * time.Second)
	p.Poll(context.Background())
	if fp.calls != 2 {
		t.Errorf("the refresh did not restart the cadence: calls %d", fp.calls)
	}
}

func TestPollPoolsErrorIsSeparate(t *testing.T) {
	clk := newClock()
	fp := &fakePools{err: &Error{Kind: ErrPermission, Msg: "listing workerpools.ate.dev is forbidden"}}
	fc := &fakeClient{actors: twoActors()}
	p := NewPoller(fc, nil, PollerOptions{Now: clk.now, Pools: fp})
	v := p.Poll(context.Background())
	if KindOf(v.Pools.Err) != ErrPermission {
		t.Errorf("Pools.Err = %v, want permission denied", v.Pools.Err)
	}
	if v.Actors.Err != nil || v.Workers.Err != nil || v.Atespaces.Err != nil || v.Templates.Err != nil || len(v.Actors.Items) != 2 {
		t.Errorf("other parts affected: %+v", v)
	}
	boom := &Error{Kind: ErrUnavailable}
	fc.errA, fc.errAc, fc.errW, fp.err = boom, boom, boom, nil
	for i := 0; i < 3; i++ {
		v = p.Poll(context.Background())
	}
	if !v.Down {
		t.Error("a pool listing that works must not keep the view from going Down")
	}
}

func TestPollNilPools(t *testing.T) {
	p := NewPoller(&fakeClient{}, nil, PollerOptions{})
	v := p.Poll(context.Background())
	if v.Pools.Err == nil || v.Pools.Err.Error() != "no Kubernetes client" {
		t.Errorf("Pools.Err = %v, want no Kubernetes client", v.Pools.Err)
	}
	if v.Pools.Stale() == false || len(v.Pools.Items) != 0 {
		t.Errorf("Pools = %+v", v.Pools)
	}
}

func TestPollPoolsAreIsolated(t *testing.T) {
	fp := &fakePools{pools: []Pool{{Namespace: "ns", Name: "a", SandboxClasses: []string{"gvisor"}}}}
	p := NewPoller(&fakeClient{}, nil, PollerOptions{Pools: fp})
	v := p.Poll(context.Background())
	v.Pools.Items[0].SandboxClasses[0] = "changed"
	v2 := p.Poll(context.Background())
	if v2.Pools.Items[0].SandboxClasses[0] != "gvisor" {
		t.Error("a view shares the poller's pool sandbox classes")
	}
}

func TestCheckRemove(t *testing.T) {
	cases := []struct {
		ns, pool, pod string
		from          int32
		want          string
	}{
		{"ns", "p", "p-0", 1, ""},
		{"ns", "p", "p-0", 5, ""},
		{"ns", "p", "p-0", 0, "pool ns/p has no worker to remove"},
		{"ns", "p", "p-0", -1, "pool ns/p has no worker to remove"},
		{"", "p", "p-0", 3, "a worker to remove needs a namespace, a pool and a pod"},
		{"ns", "", "p-0", 3, "a worker to remove needs a namespace, a pool and a pod"},
		{"ns", "p", "", 3, "a worker to remove needs a namespace, a pool and a pod"},
	}
	for _, c := range cases {
		err := CheckRemove(c.ns, c.pool, c.pod, c.from)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("CheckRemove(%q, %q, %q, %d) = %q, want %q", c.ns, c.pool, c.pod, c.from, got, c.want)
		}
	}
}

func TestValidQuantity(t *testing.T) {
	for s, want := range map[string]bool{
		"1": true, "500m": true, "0.5": true, "1.5": true, ".5": true, "2.": true, "8Gi": true, "512Mi": true,
		"1k": true, "1M": true, "1G": true, "1T": true, "1Ki": true, "1Ti": true, "0": true,
		"": false, "-1": false, "+1": false, "1 Gi": false, "Gi": false, "1gi": false, "1GB": false, "1e3": false,
		"1.2.3": false, "1Pi": false, ".": false, "1m ": false, "abc": false, "1x": false,
	} {
		if got := ValidQuantity(s); got != want {
			t.Errorf("ValidQuantity(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestQuantityValue(t *testing.T) {
	for s, want := range map[string]string{
		"500m": "1/2", "2": "2", "1.5": "3/2", "8Gi": "8589934592", "1k": "1000", "1.5Ki": "1536", "250m": "1/4",
	} {
		v, ok := QuantityValue(s)
		if !ok || v.RatString() != want {
			t.Errorf("QuantityValue(%q) = %v, %v; want %s", s, v, ok, want)
		}
	}
	if _, ok := QuantityValue("1x"); ok {
		t.Error("1x parsed")
	}
}

func TestCheckCompute(t *testing.T) {
	old := Compute{CPURequest: "1", CPULimit: "2", MemRequest: "4Gi", MemLimit: "8Gi"}
	for _, c := range []struct {
		name string
		new  Compute
		want string
	}{
		{"cpu up", Compute{CPURequest: "2", CPULimit: "4", MemRequest: "4Gi", MemLimit: "8Gi"}, ""},
		{"unset a limit", Compute{CPURequest: "1", MemRequest: "4Gi", MemLimit: "8Gi"}, ""},
		{"unset everything", Compute{}, ""},
		{"no change", old, "nothing to change"},
		{"bad syntax", Compute{CPURequest: "1 core", CPULimit: "2", MemRequest: "4Gi", MemLimit: "8Gi"}, `CPU request "1 core" is not a quantity (e.g. 500m, 2, 1.5)`},
		{"bad memory", Compute{CPURequest: "1", CPULimit: "2", MemRequest: "4GB", MemLimit: "8Gi"}, `memory request "4GB" is not a quantity (e.g. 512Mi, 8Gi)`},
		{"zero", Compute{CPURequest: "0", CPULimit: "2", MemRequest: "4Gi", MemLimit: "8Gi"}, "CPU request must be more than 0"},
		{"zero memory", Compute{CPURequest: "1", CPULimit: "2", MemRequest: "4Gi", MemLimit: "0Mi"}, "memory limit must be more than 0"},
		{"request over limit", Compute{CPURequest: "3", CPULimit: "2", MemRequest: "4Gi", MemLimit: "8Gi"}, "CPU request 3 is more than its limit 2"},
		{"request over an unchanged limit", Compute{CPURequest: "1", CPULimit: "2", MemRequest: "9Gi", MemLimit: "8Gi"}, "memory request 9Gi is more than its limit 8Gi"},
		{"units compared", Compute{CPURequest: "1500m", CPULimit: "2", MemRequest: "4096Mi", MemLimit: "8Gi"}, ""},
	} {
		err := CheckCompute(old, c.new)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s: CheckCompute = %q, want %q", c.name, got, c.want)
		}
	}
	// A value the cluster stores in a form kates does not parse is left as
	// it is when it is not changed.
	odd := Compute{CPURequest: "1e3", CPULimit: "2e3"}
	if err := CheckCompute(odd, Compute{CPURequest: "1e3", CPULimit: "2e3", MemRequest: "1Gi"}); err != nil {
		t.Errorf("unchanged odd values: %v", err)
	}
}
