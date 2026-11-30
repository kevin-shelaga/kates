package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"k8s.io/klog/v2"

	"github.com/kevin-shelaga/kates/internal/conn"
	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// execute runs the root command with args and returns what it printed.
func execute(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

func TestRefreshFloor(t *testing.T) {
	_, err := execute(t, "--demo", "--refresh", "100ms")
	if err == nil || !strings.Contains(err.Error(), "at least 500ms") {
		t.Fatalf("err = %v, want one containing \"at least 500ms\"", err)
	}
}

func TestVersionCommand(t *testing.T) {
	out, err := execute(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out); !strings.HasSuffix(got, "(substrate v1.0.0)") {
		t.Errorf("version output %q does not end with (substrate v1.0.0)", got)
	}
}

func TestDebugLogIsHiddenButAccepted(t *testing.T) {
	cmd := newRootCmd()
	f := cmd.PersistentFlags().Lookup("debug-log")
	if f == nil {
		t.Fatal("no --debug-log flag")
	}
	if !f.Hidden {
		t.Error("--debug-log is shown in help")
	}
}

// captureStderr runs fn with os.Stderr redirected and returns what was written.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = io.Copy(&buf, r); close(done) }()
	fn()
	os.Stderr = old
	_ = w.Close()
	<-done
	return buf.String()
}

func TestKlogSilentWithoutDebugLog(t *testing.T) {
	var closeLog func()
	got := captureStderr(t, func() {
		var err error
		closeLog, err = quietLogs("")
		if err != nil {
			t.Fatal(err)
		}
		klog.Error("port-forward failed")
		klog.Warning("port-forward warning")
		klog.Info("port-forward info")
		klog.Flush()
	})
	closeLog()
	if got != "" {
		t.Errorf("klog wrote to stderr: %q", got)
	}
}

func TestDebugLogFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kates.log")
	var closeLog func()
	got := captureStderr(t, func() {
		var err error
		closeLog, err = quietLogs(path)
		if err != nil {
			t.Fatal(err)
		}
		klog.Error("port-forward failed")
		klog.Flush()
	})
	closeLog()
	if got != "" {
		t.Errorf("klog wrote to stderr: %q", got)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := st.Mode().Perm(); mode != 0o600 {
		t.Errorf("debug log mode = %o, want 600", mode)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "port-forward failed"); n != 1 {
		t.Errorf("debug log has the message %d times, want once:\n%s", n, b)
	}
	// After close, klog writes nowhere.
	captured := captureStderr(t, func() { klog.Error("after close"); klog.Flush() })
	if captured != "" {
		t.Errorf("klog wrote to stderr after close: %q", captured)
	}
}

func TestDebugLogTightensExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kates.log")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	closeLog, err := quietLogs(path)
	if err != nil {
		t.Fatal(err)
	}
	closeLog()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := st.Mode().Perm(); mode != 0o600 {
		t.Errorf("debug log mode = %o, want 600", mode)
	}
}

// workersClient returns fixed workers, or err.
type workersClient struct {
	substrate.Client
	mu      sync.Mutex
	workers []substrate.Worker
	err     error
	calls   int
}

func (c *workersClient) ListWorkers(context.Context) ([]substrate.Worker, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	return c.workers, c.err
}

func TestNamespaceRecorder(t *testing.T) {
	inner := &workersClient{workers: []substrate.Worker{
		{Name: "a", Namespace: "pool-b"},
		{Name: "b", Namespace: "pool-a"},
		{Name: "c", Namespace: "pool-b"},
		{Name: "d", Namespace: ""},
	}}
	r := newNamespaceRecorder(inner)
	if got := r.Namespaces(); len(got) != 0 {
		t.Errorf("before any list: %v", got)
	}
	ws, err := r.ListWorkers(context.Background())
	if err != nil || len(ws) != 4 {
		t.Fatalf("ListWorkers = %v, %v", ws, err)
	}
	if got, want := r.Namespaces(), []string{"pool-a", "pool-b"}; !slices.Equal(got, want) {
		t.Errorf("Namespaces = %v, want %v", got, want)
	}

	// A failed list keeps the last good namespaces.
	inner.err = errors.New("unavailable")
	if _, err := r.ListWorkers(context.Background()); err == nil {
		t.Error("error not passed through")
	}
	if got, want := r.Namespaces(), []string{"pool-a", "pool-b"}; !slices.Equal(got, want) {
		t.Errorf("after failure Namespaces = %v, want %v", got, want)
	}

	// The returned slice is a copy.
	got := r.Namespaces()
	got[0] = "changed"
	if r.Namespaces()[0] != "pool-a" {
		t.Error("Namespaces shares its slice")
	}

	// The most recent success replaces the set.
	inner.err, inner.workers = nil, []substrate.Worker{{Name: "e", Namespace: "pool-c"}}
	if _, err := r.ListWorkers(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, want := r.Namespaces(), []string{"pool-c"}; !slices.Equal(got, want) {
		t.Errorf("Namespaces = %v, want %v", got, want)
	}
}

func TestNamespaceRecorderDelegates(t *testing.T) {
	c := demo.New(demo.Options{Seed: 1})
	r := newNamespaceRecorder(c)
	if r.Identity() != "demo" {
		t.Errorf("Identity = %q", r.Identity())
	}
	as, err := r.ListActors(context.Background(), "research")
	if err != nil || len(as) == 0 {
		t.Fatalf("ListActors = %v, %v", as, err)
	}
	if _, err := r.Describe(context.Background(), substrate.KindActor, as[0].Ref); err != nil {
		t.Errorf("Describe: %v", err)
	}
}

func TestNamespaceRecorderConcurrent(t *testing.T) {
	r := newNamespaceRecorder(&workersClient{workers: []substrate.Worker{{Namespace: "ns"}}})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = r.ListWorkers(context.Background()) }()
		go func() { defer wg.Done(); _ = r.Namespaces() }()
	}
	wg.Wait()
}

func TestActorResolver(t *testing.T) {
	c := demo.New(demo.Options{Seed: 1})
	resolve := actorResolver(c)
	a, err := resolve(context.Background(), substrate.Ref{Atespace: "research", Name: "builder-1"})
	if err != nil || a.Name != "builder-1" || a.Atespace != "research" {
		t.Fatalf("resolve = %+v, %v", a, err)
	}
	_, err = resolve(context.Background(), substrate.Ref{Atespace: "research", Name: "nope"})
	if substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("missing actor err = %v, want ErrNotFound", err)
	}
	// An actor of the same name in another atespace is not a match.
	_, err = resolve(context.Background(), substrate.Ref{Atespace: "support", Name: "builder-1"})
	if substrate.KindOf(err) != substrate.ErrNotFound {
		t.Errorf("wrong atespace err = %v, want ErrNotFound", err)
	}
	denied := demo.New(demo.Options{Seed: 1, Deny: []string{"can_list_actors"}})
	_, err = actorResolver(denied)(context.Background(), substrate.Ref{Atespace: "research", Name: "builder-1"})
	if substrate.KindOf(err) != substrate.ErrPermission {
		t.Errorf("denied err = %v, want ErrPermission", err)
	}
}

func TestExitCodeIsNotPrinted(t *testing.T) {
	var err error = exitCode(1)
	var code exitCode
	if !errors.As(err, &code) || int(code) != 1 {
		t.Fatalf("exitCode not recognised: %v", err)
	}
}

func TestConnectingLineBeforeOpen(t *testing.T) {
	var out bytes.Buffer
	var atOpen string
	old := openSession
	t.Cleanup(func() { openSession = old })
	openSession = func(_ context.Context, o conn.Options, _ io.Reader) (*conn.Session, error) {
		atOpen = out.String()
		return nil, errors.New("no cluster in tests")
	}
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--context", "lab\x1b[2J-1"})
	err := cmd.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no cluster in tests") {
		t.Fatalf("err = %v", err)
	}
	if atOpen != "connecting to lab-1…\n" {
		t.Errorf("written before Open: %q, want the cleaned connecting line", atOpen)
	}
}

func TestConnectingLineNamesCurrentContext(t *testing.T) {
	kubeconfig := filepath.Join(t.TempDir(), "config")
	cfg := "apiVersion: v1\nkind: Config\ncurrent-context: demo-ctx\ncontexts:\n- name: demo-ctx\n  context: {cluster: c, user: u}\nclusters:\n- name: c\n  cluster: {server: \"https://127.0.0.1:1\"}\nusers:\n- name: u\n  user: {}\n"
	if err := os.WriteFile(kubeconfig, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	old := openSession
	t.Cleanup(func() { openSession = old })
	openSession = func(context.Context, conn.Options, io.Reader) (*conn.Session, error) {
		return nil, errors.New("stop")
	}
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--kubeconfig", kubeconfig})
	_ = cmd.ExecuteContext(context.Background())
	if !strings.HasPrefix(out.String(), "connecting to demo-ctx…\n") {
		t.Errorf("output %q", out.String())
	}
}

func TestPreviewFlagReachesTheConnection(t *testing.T) {
	for _, args := range [][]string{nil, {"--preview"}} {
		var got conn.Options
		old := openSession
		openSession = func(_ context.Context, o conn.Options, _ io.Reader) (*conn.Session, error) {
			got = o
			return nil, errors.New("no cluster in tests")
		}
		cmd := newRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--context", "lab"}, args...))
		_ = cmd.ExecuteContext(context.Background())
		openSession = old
		if want := len(args) > 0; got.Preview != want {
			t.Errorf("args %v: Options.Preview = %v, want %v", args, got.Preview, want)
		}
	}
}
