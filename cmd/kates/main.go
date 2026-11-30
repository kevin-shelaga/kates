// Command kates is a terminal UI for Agent Substrate.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/grpc/grpclog"
	"k8s.io/client-go/dynamic"
	"k8s.io/klog/v2"
	metricsclient "k8s.io/metrics/pkg/client/clientset/versioned"

	"github.com/kevin-shelaga/kates/internal/conn"
	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/kube"
	"github.com/kevin-shelaga/kates/internal/substrate"
	"github.com/kevin-shelaga/kates/internal/substrate/grpcclient"
	"github.com/kevin-shelaga/kates/internal/ui"
	"github.com/kevin-shelaga/kates/internal/version"
)

const (
	minRefresh = 500 * time.Millisecond
	doctorHint = `run "kates doctor" for details`
)

type options struct {
	context    string
	kubeconfig string
	endpoint   string
	tokenFile  string
	atespace   string
	refresh    time.Duration
	readonly   bool
	demo       bool
	preview    bool
	debugLog   string
}

func (o options) conn() conn.Options {
	return conn.Options{Kubeconfig: o.kubeconfig, Context: o.context, Endpoint: o.endpoint, TokenFile: o.tokenFile, Preview: o.preview}
}

// exitCode is returned by a command that has already reported its outcome
// and only needs the process to exit with this status.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func newRootCmd() *cobra.Command {
	var o options
	root := &cobra.Command{
		Use:           "kates",
		Short:         "Terminal UI for Agent Substrate",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.refresh < minRefresh {
				return errors.New("--refresh must be at least 500ms")
			}
			ctx, stop := signalContext(cmd.Context())
			defer stop()
			if o.demo {
				c := demo.New(demo.Options{Seed: time.Now().UnixNano(), Live: true})
				return ui.Run(ctx, uiConfig(o, c, c, c, c, c.Forwarder(), "demo"))
			}
			return runCluster(ctx, cmd, o)
		},
	}
	// Connection flags are shared with "kates doctor".
	pf := root.PersistentFlags()
	pf.StringVar(&o.context, "context", "", "kubeconfig context to use")
	pf.StringVar(&o.kubeconfig, "kubeconfig", "", "path to the kubeconfig file")
	pf.StringVar(&o.endpoint, "endpoint", "", "Substrate API endpoint")
	pf.StringVar(&o.tokenFile, "token-file", "", "path to a bearer token file, or - to read one from stdin")
	pf.BoolVar(&o.demo, "demo", false, "run against built-in demo data")
	pf.BoolVar(&o.preview, "preview", false, "allow the use of preview features enabled on the server (sends Ate-Preview-Allowed: true, as kubectl ate --preview)")
	pf.StringVar(&o.debugLog, "debug-log", "", "write Kubernetes and gRPC client logs to this file")
	_ = pf.MarkHidden("debug-log")

	f := root.Flags()
	f.StringVarP(&o.atespace, "atespace", "a", "", "atespace to show (default: all)")
	f.DurationVar(&o.refresh, "refresh", 2*time.Second, "refresh interval")
	f.BoolVar(&o.readonly, "readonly", false, "disable every change: suspend, resume, revert, edit, scaling or resizing a pool, deleting a worker, creating or deleting actors, templates, atespaces and tags, publishing a tag, creating, updating or deleting egress and access policies, and port forwarding")

	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the kates version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintln(cmd.OutOrStdout(), version.String())
		},
	})
	root.AddCommand(newDoctorCmd(&o))
	return root
}

// uiConfig is the UI's configuration for o. Under --readonly the client, the
// pool source and the port forwarder themselves refuse every mutation, in
// demo and cluster mode alike.
func uiConfig(o options, c substrate.Client, m substrate.MetricsSource, l substrate.LogSource, p substrate.PoolSource, f substrate.PortForwarder, kubeContext string) ui.Config {
	if o.readonly {
		c, p, f = readOnly(c), readOnlyPools(p), readOnlyForwarder(f)
	}
	return ui.Config{
		Client:   c,
		Metrics:  m,
		Logs:     l,
		Pools:    p,
		Forwards: f,
		// Where kubectl ate proxy actor requests its certificate.
		SystemNamespace: conn.SystemNamespace(),
		Context:         kubeContext,
		Atespace:        o.atespace,
		Refresh:         o.refresh,
		ReadOnly:        o.readonly,
		Preview:         o.preview,
		NoColor:         os.Getenv("NO_COLOR") != "",
	}
}

// signalContext is ctx cancelled on SIGINT or SIGTERM.
func signalContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
}

// connectTarget names what runCluster connects to: the kube context, cleaned.
func connectTarget(o options) string {
	if name := strings.TrimSpace(ui.Clean(conn.ContextName(o.conn()))); name != "" {
		return name
	}
	return "the current kube context"
}

// openSession opens the cluster connection; tests replace it.
var openSession = conn.Open

// runCluster connects to the cluster and runs the UI until it quits.
func runCluster(ctx context.Context, cmd *cobra.Command, o options) error {
	closeLog, err := quietLogs(o.debugLog)
	if err != nil {
		return err
	}
	defer closeLog()
	// Said before connecting, and before stderr is redirected, so a slow API
	// server does not look like a hang. Nothing is printed once the UI runs.
	fmt.Fprintf(cmd.ErrOrStderr(), "connecting to %s…\n", connectTarget(o))
	s, err := openSession(ctx, o.conn(), cmd.InOrStdin())
	if err != nil {
		return fmt.Errorf("%s\n%s", ui.Clean(err.Error()), doctorHint)
	}
	src, err := clusterSources(s)
	if err != nil {
		_ = s.Close()
		return fmt.Errorf("%s\n%s", ui.Clean(err.Error()), doctorHint)
	}
	// From here until return, nothing may reach the terminal through stderr:
	// credential plugins re-run by client-go during the session write there.
	restore, terminal, err := redirectStderr(o.debugLog)
	if err != nil {
		_ = s.Close()
		return err
	}
	var runErr error
	// After the session closes, also on panic. When the UI recovered a panic,
	// the trace it printed went to the redirected stderr: replay it.
	defer func() { restore(ui.IsPanic(runErr)) }()
	defer func() { _ = s.Close() }() // closes while stderr is still redirected
	cfg := uiConfig(o, src.client, src.metrics, src.logs, src.pools, conn.NewActorProxy(s), s.KubeContext)
	cfg.Stderr = terminal // the editor's stderr: the terminal, not the redirect
	runErr = ui.Run(ctx, cfg)
	return runErr
}

// sources are the data sources the UI and doctor read a cluster through.
type sources struct {
	client  *namespaceRecorder
	metrics substrate.MetricsSource
	logs    substrate.LogSource
	pools   substrate.PoolSource
}

func clusterSources(s *conn.Session) (sources, error) {
	rec := newNamespaceRecorder(grpcclient.New(s.Conn, s.Identity))
	mc, err := metricsclient.NewForConfig(s.REST)
	if err != nil {
		return sources{}, fmt.Errorf("metrics client: %w", err)
	}
	return sources{
		client:  rec,
		metrics: kube.NewMetrics(mc, rec.Namespaces),
		logs:    kube.NewLogs(s.Kube, actorResolver(rec)),
		pools:   clusterPools(s, rec),
	}, nil
}

// clusterPools reads WorkerPools with the kubeconfig identity, falling back
// to the system namespace and the worker namespaces when it may not list
// them cluster-wide. Without a dynamic client, pools are unavailable and say
// why; nothing else is affected.
func clusterPools(s *conn.Session, rec *namespaceRecorder) substrate.PoolSource {
	dc, err := dynamic.NewForConfig(s.REST)
	if err != nil {
		return noPools{err: &substrate.Error{Kind: substrate.ErrNotFound, Msg: "no Kubernetes client: " + err.Error()}}
	}
	return kube.NewPools(dc, func() []string { return append([]string{conn.SystemNamespace()}, rec.Namespaces()...) })
}

// noPools is a PoolSource with no cluster behind it: every call fails with err.
type noPools struct{ err error }

func (n noPools) ListPools(context.Context) ([]substrate.Pool, error)           { return nil, n.err }
func (n noPools) ScalePool(context.Context, string, string, int32, int32) error { return n.err }
func (n noPools) DescribePool(context.Context, string, string) (string, error) {
	return "", n.err
}
func (n noPools) RemoveWorker(context.Context, string, string, string, int32) error { return n.err }
func (n noPools) ScaleDownPool(context.Context, string, string, int32, []string) error {
	return n.err
}
func (n noPools) SetPoolResources(context.Context, string, string, substrate.Compute, substrate.Compute) error {
	return n.err
}

// namespaceRecorder is a Client that remembers the distinct worker
// namespaces of its most recent successful ListWorkers, which is where pod
// metrics are read. Every other method is the wrapped client's.
type namespaceRecorder struct {
	substrate.Client
	mu sync.Mutex
	ns []string
}

func newNamespaceRecorder(c substrate.Client) *namespaceRecorder {
	return &namespaceRecorder{Client: c}
}

func (r *namespaceRecorder) ListWorkers(ctx context.Context) ([]substrate.Worker, error) {
	ws, err := r.Client.ListWorkers(ctx)
	if err != nil {
		return ws, err
	}
	seen := map[string]bool{}
	var ns []string
	for _, w := range ws {
		if w.Namespace != "" && !seen[w.Namespace] {
			seen[w.Namespace] = true
			ns = append(ns, w.Namespace)
		}
	}
	sort.Strings(ns)
	r.mu.Lock()
	r.ns = ns
	r.mu.Unlock()
	return ws, nil
}

// Namespaces returns a copy of the recorded worker namespaces, sorted.
func (r *namespaceRecorder) Namespaces() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.ns)
}

// actorResolver finds an actor by listing its atespace.
func actorResolver(c substrate.Client) kube.Resolver {
	return func(ctx context.Context, ref substrate.Ref) (substrate.Actor, error) {
		actors, err := c.ListActors(ctx, ref.Atespace)
		if err != nil {
			return substrate.Actor{}, err
		}
		for _, a := range actors {
			if a.Atespace == ref.Atespace && a.Name == ref.Name {
				return a, nil
			}
		}
		return substrate.Actor{}, &substrate.Error{Kind: substrate.ErrNotFound, Msg: "actor " + ref.String() + " not found"}
	}
}

// quietLogs stops the Kubernetes and gRPC client libraries writing to the
// terminal: client-go reports port-forward trouble through klog, which would
// otherwise draw over the UI. Their output is discarded, or appended to path
// (created with mode 0600) when it is set. kates itself writes nothing there.
// The returned func closes the file.
func quietLogs(path string) (func(), error) {
	var w io.Writer = io.Discard
	var file *os.File
	if path != "" {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			return nil, fmt.Errorf("--debug-log: %w", err)
		}
		if err := f.Chmod(0o600); err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("--debug-log: %w", err)
		}
		w, file = f, f
	}
	fs := flag.NewFlagSet("klog", flag.ContinueOnError)
	klog.InitFlags(fs)
	for name, value := range map[string]string{
		"logtostderr":     "false",
		"alsologtostderr": "false",
		"stderrthreshold": "4", // above FATAL: no severity is copied to stderr
		"one_output":      "true",
	} {
		if err := fs.Set(name, value); err != nil {
			if file != nil {
				_ = file.Close()
			}
			return nil, fmt.Errorf("configure klog: %w", err)
		}
	}
	klog.LogToStderr(false)
	klog.SetOutput(w)
	grpclog.SetLoggerV2(grpclog.NewLoggerV2(io.Discard, w, w))
	return func() {
		if file == nil {
			return
		}
		klog.Flush()
		klog.SetOutput(io.Discard)
		grpclog.SetLoggerV2(grpclog.NewLoggerV2(io.Discard, io.Discard, io.Discard))
		_ = file.Close()
	}, nil
}

func main() {
	if err := newRootCmd().Execute(); err != nil {
		var code exitCode
		if errors.As(err, &code) {
			os.Exit(int(code))
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
