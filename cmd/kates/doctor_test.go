package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

var doctorNames = []string{
	"kube context", "ate-api reachable", "identity",
	"list atespaces", "list actors", "list workers", "worker metrics", "worker pools",
}

func demoChecks(t *testing.T, deny ...string) []check {
	t.Helper()
	c := demo.New(demo.Options{Seed: 1, Deny: deny})
	return runDoctor(context.Background(), c, c, c, "demo", "")
}

func checkNamed(t *testing.T, checks []check, name string) check {
	t.Helper()
	for _, c := range checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check %q in %+v", name, checks)
	return check{}
}

func TestDoctorAllGood(t *testing.T) {
	checks := demoChecks(t)
	if len(checks) != len(doctorNames) {
		t.Fatalf("got %d checks, want %d: %+v", len(checks), len(doctorNames), checks)
	}
	for i, c := range checks {
		if c.Name != doctorNames[i] {
			t.Errorf("check %d is %q, want %q", i, c.Name, doctorNames[i])
		}
		if !c.OK {
			t.Errorf("check %q failed: %s", c.Name, c.Detail)
		}
	}
	if got := checkNamed(t, checks, "identity").Detail; got != "demo" {
		t.Errorf("identity detail = %q, want demo", got)
	}
	if got := checkNamed(t, checks, "kube context").Detail; got != "demo" {
		t.Errorf("kube context detail = %q, want demo", got)
	}
	if doctorExit(checks, "") != 0 {
		t.Error("doctorExit != 0")
	}
}

func TestDoctorDeniedWorkers(t *testing.T) {
	checks := demoChecks(t, "can_list_workers")
	w := checkNamed(t, checks, "list workers")
	if w.OK || w.Detail != "missing can_list_workers" {
		t.Errorf("list workers = %+v, want not OK with missing can_list_workers", w)
	}
	if m := checkNamed(t, checks, "worker metrics"); m.OK {
		t.Errorf("worker metrics = %+v, want not OK when workers cannot be listed", m)
	}
	if !checkNamed(t, checks, "ate-api reachable").OK {
		t.Error("ate-api reachable failed on a permission error")
	}
	if doctorExit(checks, "") != 0 {
		t.Error("doctorExit != 0")
	}
}

func TestDoctorNothingVisible(t *testing.T) {
	checks := demoChecks(t, "can_list_atespaces", "can_list_actors")
	for _, n := range []string{"list atespaces", "list actors"} {
		if c := checkNamed(t, checks, n); c.OK {
			t.Errorf("%s = %+v, want not OK", n, c)
		}
	}
	if doctorExit(checks, "") != 1 {
		t.Error("doctorExit != 1")
	}
	// One of the two visible is enough.
	if doctorExit(demoChecks(t, "can_list_atespaces"), "") != 0 {
		t.Error("doctorExit != 0 with actors visible")
	}
}

// stubClient answers every Substrate call with err.
type stubClient struct {
	substrate.Client
	err error
}

func (s stubClient) Identity() string { return "tester\x1b[31m" }
func (s stubClient) ListAtespaces(context.Context) ([]substrate.Atespace, error) {
	return nil, s.err
}
func (s stubClient) ListActors(context.Context, string) ([]substrate.Actor, error) {
	return nil, s.err
}
func (s stubClient) ListWorkers(context.Context) ([]substrate.Worker, error) { return nil, s.err }

type stubMetrics struct{ err error }

func (s stubMetrics) WorkerUsage(context.Context) (map[string]substrate.Usage, error) {
	return nil, s.err
}

func TestDoctorUnreachable(t *testing.T) {
	err := &substrate.Error{Kind: substrate.ErrUnavailable, Msg: "connection refused"}
	checks := runDoctor(context.Background(), stubClient{err: err}, stubMetrics{}, nil, "kind-demo", "")
	if c := checkNamed(t, checks, "ate-api reachable"); c.OK || !strings.Contains(c.Detail, "connection refused") {
		t.Errorf("ate-api reachable = %+v", c)
	}
	if doctorExit(checks, "") != 1 {
		t.Error("doctorExit != 1")
	}
}

func TestDoctorRejectedToken(t *testing.T) {
	err := &substrate.Error{Kind: substrate.ErrUnauthenticated, Msg: "bad token"}
	checks := runDoctor(context.Background(), stubClient{err: err}, stubMetrics{}, nil, "kind-demo", "")
	if c := checkNamed(t, checks, "identity"); c.OK || !strings.Contains(c.Detail, "token expired or rejected") {
		t.Errorf("identity = %+v", c)
	}
	if !checkNamed(t, checks, "ate-api reachable").OK {
		t.Error("a server that rejects the token is reachable")
	}
}

func TestDoctorMetricsUnavailable(t *testing.T) {
	c := demo.New(demo.Options{Seed: 1})
	for _, kind := range []substrate.ErrKind{substrate.ErrNotFound, substrate.ErrPermission} {
		err := &substrate.Error{Kind: kind, Msg: "the metrics API is not installed"}
		checks := runDoctor(context.Background(), c, stubMetrics{err: err}, c, "demo", "")
		m := checkNamed(t, checks, "worker metrics")
		if m.OK || !strings.Contains(m.Detail, "not installed") {
			t.Errorf("kind %d: worker metrics = %+v", kind, m)
		}
		if doctorExit(checks, "") != 0 {
			t.Errorf("kind %d: doctorExit != 0", kind)
		}
	}
}

func TestPrintChecksCleansAndEndsWithNote(t *testing.T) {
	var buf bytes.Buffer
	printChecks(&buf, []check{
		{Name: "identity", OK: true, Detail: "tester\x1b[31m\nsecond"},
		{Name: "list actors", OK: false, Detail: "missing can_list_actors"},
	})
	out := buf.String()
	if strings.Contains(out, "\x1b") {
		t.Errorf("output keeps an escape sequence: %q", out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if !strings.HasPrefix(lines[0], "✔ identity") || !strings.HasSuffix(lines[0], "tester second") {
		t.Errorf("first line = %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "✖ list actors") || !strings.HasSuffix(lines[1], "missing can_list_actors") {
		t.Errorf("second line = %q", lines[1])
	}
	if last := lines[len(lines)-1]; last != "suspend, resume, revert, pool scaling and resizing, create, update, delete, publish and port-forward permissions cannot be checked without trying them." {
		t.Errorf("last line = %q", last)
	}
}

func TestDoctorDemoCommand(t *testing.T) {
	out, err := execute(t, "doctor", "--demo")
	if err != nil {
		t.Fatalf("doctor --demo: %v\n%s", err, out)
	}
	if n := strings.Count(out, "✔"); n != 8 {
		t.Errorf("got %d ✔ lines, want 8:\n%s", n, out)
	}
	if strings.Contains(out, "✖") {
		t.Errorf("a check failed:\n%s", out)
	}
}

func TestOpenFailureCheck(t *testing.T) {
	cases := []struct {
		err  string
		name string
	}{
		{"failed to load kubeconfig: context \"x\" does not exist", "kube context"},
		{"read bearer token file \"/tmp/t\": no such file", "identity"},
		{"failed to request ateapi bearer token: forbidden", "identity"},
		{"no ready api pods in ate-system", "ate-api reachable"},
		{"no live ClusterTrustBundle found for signer \"x\"", "ate-api reachable"},
	}
	for _, c := range cases {
		got := openFailure(errors.New(c.err + "\x1b[2J\nmore"))
		if got.Name != c.name || got.OK {
			t.Errorf("%q: check = %+v, want failed %q", c.err, got, c.name)
		}
		if strings.ContainsAny(got.Detail, "\x1b\n") {
			t.Errorf("%q: detail not cleaned: %q", c.err, got.Detail)
		}
	}
}

func TestDoctorHonoursConnectionFlags(t *testing.T) {
	cmd := newRootCmd()
	doc, _, err := cmd.Find([]string{"doctor"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"context", "kubeconfig", "endpoint", "token-file", "demo", "debug-log", "atespace"} {
		if doc.Flags().Lookup(f) == nil && doc.InheritedFlags().Lookup(f) == nil {
			t.Errorf("doctor has no --%s", f)
		}
	}
}

// scopedIdentity can list actors in support only, and nothing global.
type scopedIdentity struct{ *demo.Cluster }

func (s scopedIdentity) ListAtespaces(context.Context) ([]substrate.Atespace, error) {
	return nil, &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_list_atespaces"}
}

func (s scopedIdentity) ListActors(ctx context.Context, atespace string) ([]substrate.Actor, error) {
	if atespace != "support" {
		return nil, &substrate.Error{Kind: substrate.ErrPermission, Permission: "can_list_actors"}
	}
	return s.Cluster.ListActors(ctx, atespace)
}

func TestDoctorScopedToAtespace(t *testing.T) {
	c := scopedIdentity{demo.New(demo.Options{Seed: 1})}
	checks := runDoctor(context.Background(), c, c, c, "demo", "support")
	if a := checkNamed(t, checks, "list atespaces"); a.OK || a.Detail != "missing can_list_atespaces" {
		t.Errorf("list atespaces = %+v, want not OK with missing can_list_atespaces", a)
	}
	if a := checkNamed(t, checks, "list actors"); !a.OK || a.Detail != "8 actors in support" {
		t.Errorf("list actors = %+v, want OK with 8 actors in support", a)
	}
	if doctorExit(checks, "support") != 0 {
		t.Error("scoped: doctorExit != 0")
	}

	checks = runDoctor(context.Background(), c, c, c, "demo", "")
	if a := checkNamed(t, checks, "list actors"); a.OK || a.Detail != "missing can_list_actors" {
		t.Errorf("unscoped list actors = %+v, want missing can_list_actors", a)
	}
	if doctorExit(checks, "") != 1 {
		t.Error("unscoped: doctorExit != 1")
	}
}

func TestDoctorScopedExitNeedsActors(t *testing.T) {
	// With -a, atespaces alone are not enough: actors in the scope must list.
	checks := []check{{Name: "list atespaces", OK: true}, {Name: "list actors", OK: false}}
	if doctorExit(checks, "support") != 1 {
		t.Error("doctorExit != 1 when scoped actors cannot be listed")
	}
	if doctorExit(checks, "") != 0 {
		t.Error("doctorExit != 0 unscoped with atespaces visible")
	}
}

func TestDoctorDemoCommandScoped(t *testing.T) {
	out, err := execute(t, "doctor", "--demo", "-a", "support")
	if err != nil {
		t.Fatalf("doctor --demo -a support: %v\n%s", err, out)
	}
	if !strings.Contains(out, "8 actors in support") {
		t.Errorf("output lacks the scoped count:\n%s", out)
	}
}

func TestDoctorHelpWording(t *testing.T) {
	out, err := execute(t, "doctor", "--help")
	if err != nil {
		t.Fatal(err)
	}
	const want = "Makes no changes through ate-api. Connecting may mint a ServiceAccount token and open a port-forward, exactly as kates and kubectl ate do."
	if !strings.Contains(strings.Join(strings.Fields(out), " "), want) {
		t.Errorf("doctor help lacks %q:\n%s", want, out)
	}
	if strings.Contains(out, "Only read") {
		t.Errorf("doctor help still claims only read calls:\n%s", out)
	}
}

func TestDoctorPoolsIsANote(t *testing.T) {
	ok := checkNamed(t, demoChecks(t), "worker pools")
	if !ok.OK || !ok.Note || ok.Detail != "1 pool" {
		t.Errorf("worker pools = %+v, want a passing note with 1 pool", ok)
	}
	denied := demoChecks(t, demo.DenyListPools)
	p := checkNamed(t, denied, "worker pools")
	if p.OK || !p.Note || p.Detail != "missing list workerpools.ate.dev; pools cannot be scaled or resized" {
		t.Errorf("denied worker pools = %+v", p)
	}
	if doctorExit(denied, "") != 0 {
		t.Error("a pool listing that fails failed doctor")
	}
	var buf bytes.Buffer
	printChecks(&buf, denied)
	if strings.Contains(buf.String(), "✖") || !strings.Contains(buf.String(), "• worker pools") {
		t.Errorf("a failed note is printed as a failure:\n%s", buf.String())
	}
	none := runDoctor(context.Background(), demo.New(demo.Options{Seed: 1}), nil, nil, "demo", "")
	if n := checkNamed(t, none, "worker pools"); n.OK || n.Detail != "no Kubernetes client" {
		t.Errorf("no pool source: %+v", n)
	}
}

func TestReasonUnauthenticatedIncludesServerMessage(t *testing.T) {
	const secret = "s3cr3t-token-value"
	got := reason(&substrate.Error{Kind: substrate.ErrUnauthenticated, Msg: "invalid bearer\x1b[2J token: expired"})
	if got != "token expired or rejected: invalid bearer token: expired" {
		t.Errorf("reason = %q", got)
	}
	if strings.Contains(got, secret) {
		t.Errorf("reason leaks the token: %q", got)
	}
	if got := reason(&substrate.Error{Kind: substrate.ErrUnauthenticated}); got != "token expired or rejected" {
		t.Errorf("reason without a message = %q", got)
	}
}

func TestDoctorShowsPreview(t *testing.T) {
	out, err := execute(t, "doctor", "--demo")
	if err != nil || strings.Contains(out, "preview") {
		t.Fatalf("doctor without --preview mentions it (err %v):\n%s", err, out)
	}
	out, err = execute(t, "doctor", "--demo", "--preview")
	if err != nil {
		t.Fatalf("doctor --demo --preview: %v\n%s", err, out)
	}
	if !strings.Contains(out, "✔ preview            on: every call sends Ate-Preview-Allowed: true") {
		t.Errorf("doctor --preview lacks the preview line:\n%s", out)
	}
}
