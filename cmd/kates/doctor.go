package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/kevin-shelaga/kates/internal/conn"
	"github.com/kevin-shelaga/kates/internal/demo"
	"github.com/kevin-shelaga/kates/internal/substrate"
	"github.com/kevin-shelaga/kates/internal/ui"
)

// doctorTimeout bounds every call doctor makes.
const doctorTimeout = 30 * time.Second

// check is one line of the doctor's checklist.
type check struct {
	Name   string
	OK     bool
	Note   bool // informational: printed with • rather than ✖ when not OK, and never fails doctor
	Detail string
}

func newDoctorCmd(o *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check connection, identity and read access, then exit",
		Long: "Check the kube context, that ate-api answers, the identity in use, and whether\n" +
			"it can list atespaces, actors and workers, read worker metrics and list\n" +
			"WorkerPools.\n\n" +
			"Makes no changes through ate-api. Connecting may mint a ServiceAccount token and\n" +
			"open a port-forward, exactly as kates and kubectl ate do.\n\n" +
			"Exits 1 when neither atespaces nor actors can be listed, or, with --atespace,\n" +
			"when actors cannot be listed in that atespace.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signalContext(cmd.Context())
			defer stop()
			ctx, cancel := context.WithTimeout(ctx, doctorTimeout)
			defer cancel()
			out := cmd.OutOrStdout()
			var checks []check
			if o.demo {
				c := demo.New(demo.Options{Seed: time.Now().UnixNano()})
				checks = runDoctor(ctx, c, c, c, "demo", o.atespace)
			} else {
				closeLog, err := quietLogs(o.debugLog)
				if err != nil {
					return err
				}
				defer closeLog()
				s, err := conn.Open(ctx, o.conn(), cmd.InOrStdin())
				if err != nil {
					printChecks(out, []check{openFailure(err)})
					return exitCode(1)
				}
				defer func() { _ = s.Close() }()
				src, err := clusterSources(s)
				if err != nil {
					printChecks(out, []check{{Name: "worker metrics", Detail: err.Error()}})
					return exitCode(1)
				}
				checks = runDoctor(ctx, src.client, src.metrics, src.pools, s.KubeContext, o.atespace)
			}
			if o.preview {
				checks = append(checks, previewCheck())
			}
			printChecks(out, checks)
			if code := doctorExit(checks, o.atespace); code != 0 {
				return exitCode(code)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&o.atespace, "atespace", "a", "", "list actors in this atespace only (default: all)")
	return cmd
}

// runDoctor runs the checks against c, m and p; actors are listed in
// atespace ("" = all). Every call it makes is a read. ListWorkers is called
// before WorkerUsage and ListPools, so sources fed by the worker namespaces
// see them.
func runDoctor(ctx context.Context, c substrate.Client, m substrate.MetricsSource, p substrate.PoolSource, kubeContext, atespace string) []check {
	ates, errA := c.ListAtespaces(ctx)
	actors, errAc := c.ListActors(ctx, atespace)
	workers, errW := c.ListWorkers(ctx)
	errs := []error{errA, errAc, errW}

	reach := check{Name: "ate-api reachable", OK: true, Detail: "responding"}
	if all(errs, func(err error) bool { return substrate.KindOf(err) == substrate.ErrUnavailable }) {
		reach = check{Name: "ate-api reachable", Detail: errA.Error()}
	}
	ident := check{Name: "identity", OK: true, Detail: c.Identity()}
	for _, err := range errs {
		if substrate.KindOf(err) == substrate.ErrUnauthenticated {
			ident = check{Name: "identity", Detail: c.Identity() + ": token expired or rejected"}
			break
		}
	}
	checks := []check{
		{Name: "kube context", OK: true, Detail: kubeContext},
		reach,
		ident,
		listCheck("list atespaces", len(ates), "atespace", errA),
		actorsCheck(len(actors), atespace, errAc),
		listCheck("list workers", len(workers), "worker", errW),
		metricsCheck(ctx, m, workers, errW),
		poolsCheck(ctx, p),
	}
	return checks
}

func all(errs []error, pred func(error) bool) bool {
	for _, err := range errs {
		if !pred(err) {
			return false
		}
	}
	return true
}

// listCheck reports the outcome of a list call: how many it found, or why it failed.
func listCheck(name string, n int, noun string, err error) check {
	if err != nil {
		return check{Name: name, Detail: reason(err)}
	}
	return check{Name: name, OK: true, Detail: plural(n, noun)}
}

// actorsCheck is listCheck for actors, naming the atespace when scoped.
func actorsCheck(n int, atespace string, err error) check {
	c := listCheck("list actors", n, "actor", err)
	if c.OK && atespace != "" {
		c.Detail += " in " + atespace
	}
	return c
}

func metricsCheck(ctx context.Context, m substrate.MetricsSource, workers []substrate.Worker, errW error) check {
	const name = "worker metrics"
	switch {
	case m == nil:
		return check{Name: name, Detail: "no metrics source"}
	case errW != nil:
		return check{Name: name, Detail: "not checked: workers cannot be listed"}
	case len(workers) == 0:
		return check{Name: name, OK: true, Detail: "no workers to measure"}
	}
	usage, err := m.WorkerUsage(ctx)
	if err != nil {
		return check{Name: name, Detail: reason(err)}
	}
	measured := 0
	for _, w := range workers {
		if _, ok := usage[w.Namespace+"/"+w.Pod]; ok {
			measured++
		}
	}
	return check{Name: name, OK: true, Detail: fmt.Sprintf("%d of %s measured", measured, plural(len(workers), "worker pod"))}
}

// poolsCheck is a note on whether WorkerPools can be listed, which scaling
// and resizing a pool need. Whether they can be scaled or patched is not
// checked: that would take trying it.
func poolsCheck(ctx context.Context, p substrate.PoolSource) check {
	const name = "worker pools"
	if p == nil {
		return check{Name: name, Note: true, Detail: "no Kubernetes client"}
	}
	pools, err := p.ListPools(ctx)
	if err != nil {
		return check{Name: name, Note: true, Detail: reason(err) + "; pools cannot be scaled or resized"}
	}
	return check{Name: name, OK: true, Note: true, Detail: plural(len(pools), "pool")}
}

// previewCheck is the note doctor prints under --preview: every call it and
// kates make carries the header kubectl ate --preview sends.
func previewCheck() check {
	return check{Name: "preview", OK: true, Note: true, Detail: "on: every call sends " + conn.PreviewHeader + ": true"}
}

// reason is a one-line explanation of a failed call.
func reason(err error) string {
	var e *substrate.Error
	if errors.As(err, &e) && e.Kind == substrate.ErrPermission && e.Permission != "" {
		return "missing " + e.Permission
	}
	if errors.As(err, &e) && e.Kind == substrate.ErrUnauthenticated {
		if msg := strings.TrimSpace(ui.Clean(e.Msg)); msg != "" {
			return "token expired or rejected: " + msg // the server's reason
		}
		return "token expired or rejected"
	}
	return err.Error()
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// openFailure is the check a failed conn.Open fails: the kubeconfig, the
// bearer token, or else reaching ate-api (port-forward, trust bundle, dial).
func openFailure(err error) check {
	msg := err.Error()
	name := "ate-api reachable"
	switch {
	case strings.Contains(msg, "kubeconfig"), strings.Contains(msg, "k8s client"):
		name = "kube context"
	case strings.Contains(msg, "token"):
		name = "identity"
	}
	return check{Name: name, Detail: strings.TrimSpace(ui.Clean(msg))}
}

// doctorExit is 1 when the UI would have nothing to show: neither atespaces
// nor actors can be listed or, scoped to an atespace, actors cannot be listed
// there (an identity scoped to one atespace often cannot list atespaces).
func doctorExit(checks []check, atespace string) int {
	visible := false
	for _, c := range checks {
		switch {
		case c.Name == "list actors" && c.OK:
			visible = true
		case c.Name == "list atespaces" && c.OK && atespace == "":
			visible = true
		}
	}
	if visible {
		return 0
	}
	return 1
}

// printChecks writes one line per check, then the notes on what doctor cannot
// check. Every detail is cleaned: much of it comes from the server.
func printChecks(w io.Writer, checks []check) {
	for _, c := range checks {
		mark := "✔"
		switch {
		case !c.OK && c.Note:
			mark = "•"
		case !c.OK:
			mark = "✖"
		}
		fmt.Fprintf(w, "%s %-18s %s\n", mark, c.Name, strings.TrimSpace(ui.Clean(c.Detail)))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "log access is verified when you open an actor's logs.")
	fmt.Fprintln(w, "suspend, resume, revert, pool scaling and resizing, create, update, delete, publish and port-forward permissions cannot be checked without trying them.")
}
