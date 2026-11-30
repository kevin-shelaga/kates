// Copyright 2026 The Agent Substrate Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
// Modified for kates.

package conn

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	grpcbackoff "google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials"
	certsv1 "k8s.io/api/certificates/v1"
	certsv1beta1 "k8s.io/api/certificates/v1beta1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Session is an open connection to the control API.
type Session struct {
	Conn        *grpc.ClientConn
	Kube        kubernetes.Interface
	REST        *rest.Config
	KubeContext string // resolved context name
	Identity    string // "token-file <path>", "stdin token", or "system:serviceaccount:<ns>:<name> (shared)"

	stopForward func()
}

// Close closes the gRPC connection and stops the port-forward, if any.
func (s *Session) Close() error {
	err := s.Conn.Close()
	if s.stopForward != nil {
		s.stopForward()
	}
	return err
}

// roundRobinServiceConfig spreads RPCs over every address the resolver
// returns. Upstream applies it to --endpoint dials only.
const roundRobinServiceConfig = `{"loadBalancingConfig": [{"round_robin":{}}]}`

// connectParams caps gRPC's reconnect backoff at 30 s (its default is 120 s),
// so the session comes back promptly after an outage in either mode.
var connectParams = grpc.ConnectParams{
	Backoff: grpcbackoff.Config{
		BaseDelay:  1 * time.Second,
		Multiplier: 1.6,
		Jitter:     0.2,
		MaxDelay:   30 * time.Second,
	},
	MinConnectTimeout: 5 * time.Second,
}

const (
	// serviceDNSSignerName and liveBundleSelector mirror the
	// clusterTrustBundle projected-volume sources that in-cluster clients
	// mount to verify ate-api's serving certificate.
	serviceDNSSignerName = "servicedns.podcert.ate.dev/identity"
	liveBundleSelector   = "podcert.ate.dev/canarying=live"
)

// opener holds the steps of Open that touch the cluster, so tests can
// replace them.
type opener struct {
	loadKube     func(kubeconfig, kubeContext string) (*rest.Config, string, kubernetes.Interface, error)
	trustRoots   func(ctx context.Context, kube kubernetes.Interface) (*x509.CertPool, error)
	startForward func(ctx context.Context, config *rest.Config, kube kubernetes.Interface, namespace, service string, servicePort int32, onReforward func()) (localPort int, stop func(), err error)
	newMinter    func(kube kubernetes.Interface) Minter
	now          func() time.Time
}

func defaultOpener() *opener {
	return &opener{
		loadKube:     loadKube,
		trustRoots:   clusterTrustRoots,
		startForward: startServiceForward,
		newMinter:    serviceAccountMinter,
		now:          time.Now,
	}
}

// Open connects to the control API. With o.Endpoint empty it port-forwards to
// the ate-api Service; otherwise it dials o.Endpoint. Either way the server is
// verified against the cluster's live servicedns ClusterTrustBundle for the
// Service's DNS name, and a bearer token is attached to every RPC. stdin is
// read when o.TokenFile is "-".
func Open(ctx context.Context, o Options, stdin io.Reader) (*Session, error) {
	return defaultOpener().open(ctx, o, stdin)
}

func (op *opener) open(ctx context.Context, o Options, stdin io.Reader) (*Session, error) {
	config, kubeContext, kube, err := op.loadKube(o.Kubeconfig, o.Context)
	if err != nil {
		return nil, fmt.Errorf("failed to load kubeconfig: %w", err)
	}

	// The token comes first: a mistyped --token-file fails here, naming the
	// path, before any port-forward or dial is started.
	src, err := op.tokenSource(ctx, o.TokenFile, stdin, kube)
	if err != nil {
		return nil, err
	}

	target := o.Endpoint
	stopForward := func() {}
	opts := []grpc.DialOption{grpc.WithConnectParams(connectParams)}
	// conn is set once the channel exists. A successful re-forward resets its
	// connect backoff so it reconnects as soon as the tunnel is back.
	var conn atomic.Pointer[grpc.ClientConn]
	if o.Endpoint != "" {
		opts = append(opts, grpc.WithDefaultServiceConfig(roundRobinServiceConfig))
	} else {
		reforwarded := func() {
			if c := conn.Load(); c != nil {
				c.ResetConnectBackoff()
			}
		}
		port, stop, err := op.startForward(ctx, config, kube, systemNamespace(), apiServiceName(), apiServicePort, reforwarded)
		if err != nil {
			return nil, err
		}
		stopForward = stop
		target = fmt.Sprintf("127.0.0.1:%d", port)
	}
	fail := func(err error) (*Session, error) {
		stopForward()
		return nil, err
	}

	// Verify the server before attaching the bearer token: the token must
	// never be sent over an unauthenticated channel.
	roots, err := op.trustRoots(ctx, kube)
	if err != nil {
		return fail(err)
	}
	opts = append(opts, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig(roots))))
	opts = append(opts, grpc.WithPerRPCCredentials(tokenCreds{src: src}))
	if o.Preview {
		opts = append(opts, previewDialOptions()...)
	}

	cc, err := grpc.NewClient(target, opts...)
	if err != nil {
		if o.Endpoint != "" {
			return fail(fmt.Errorf("failed to dial manual endpoint: %w", err))
		}
		return fail(fmt.Errorf("failed to dial gRPC over tunnel: %w", err))
	}
	conn.Store(cc)
	return &Session{
		Conn:        cc,
		Kube:        kube,
		REST:        config,
		KubeContext: kubeContext,
		Identity:    identity(o.TokenFile),
		stopForward: stopForward,
	}, nil
}

// tokenSource picks the bearer token for tokenFile. A token file is read once
// here, so a missing or empty file fails Open with an error naming its path
// (never its contents), and is re-read on every call afterwards. The default
// token is minted once here, so a missing permission fails Open as it does
// upstream, and is renewed before it expires.
func (op *opener) tokenSource(ctx context.Context, tokenFile string, stdin io.Reader, kube kubernetes.Interface) (TokenSource, error) {
	switch tokenFile {
	case "-":
		src, err := StaticToken(stdin)
		if err != nil {
			return nil, fmt.Errorf("read bearer token from stdin: %w", err)
		}
		return src, nil
	case "":
		src := MintedToken(op.newMinter(kube), op.now)
		if _, err := src.Token(ctx); err != nil {
			return nil, err
		}
		return src, nil
	default:
		src := FileToken(tokenFile)
		if _, err := src.Token(ctx); err != nil {
			return nil, err
		}
		return src, nil
	}
}

// execStdinMessage is what a kubeconfig credential plugin is told when it
// wants to prompt.
const execStdinMessage = "kates is using the terminal; authenticate first, for example by running kubectl once"

// ContextName is the kube context Open will use for o: o.Context, or the
// kubeconfig's current context. It only reads the kubeconfig, and returns ""
// when that cannot be read.
func ContextName(o Options) string {
	if o.Context != "" {
		return o.Context
	}
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = o.Kubeconfig
	raw, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).RawConfig()
	if err != nil {
		return ""
	}
	return raw.CurrentContext
}

// loadKube loads the kubeconfig with kubectl's loading rules, returning the
// client config, the resolved context name and a clientset.
func loadKube(kubeconfig, kubeContext string) (*rest.Config, string, kubernetes.Interface, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = kubeconfig
	overrides := &clientcmd.ConfigOverrides{CurrentContext: kubeContext}
	cc := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides)
	config, err := cc.ClientConfig()
	if err != nil {
		return nil, "", nil, err
	}
	if config.ExecProvider != nil {
		// A credential plugin must never read the terminal: kates's UI owns
		// it, and a login prompt there would fight it for keys.
		config.ExecProvider.StdinUnavailable = true
		config.ExecProvider.StdinUnavailableMessage = execStdinMessage
	}
	name := kubeContext
	if name == "" {
		if raw, err := cc.RawConfig(); err == nil {
			name = raw.CurrentContext
		}
	}
	// Older clusters use the deprecated beta ClusterTrustBundle API.
	// Suppress its warnings when falling back from v1.
	config.WarningHandlerWithContext = &rest.NoWarnings{}
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to create k8s client: %w", err)
	}
	return config, name, kube, nil
}

// tlsConfig verifies ate-api's servicedns serving certificate for the
// Service's in-cluster DNS name.
func tlsConfig(roots *x509.CertPool) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		RootCAs:    roots,
		ServerName: apiServerName(),
	}
}

// errCTBNotServed reports that the cluster serves no ClusterTrustBundle API.
var errCTBNotServed = errors.New("neither v1 nor v1beta1 ClusterTrustBundle is served")

// clusterTrustRoots collects the live servicedns ClusterTrustBundles, using
// the v1 API if served and falling back to v1beta1.
func clusterTrustRoots(ctx context.Context, kube kubernetes.Interface) (*x509.CertPool, error) {
	v1, err := discoverCTB(kube)
	if err != nil {
		return nil, fmt.Errorf("failed to discover ClusterTrustBundle API: %w", err)
	}
	type bundle struct{ name, signer, pem string }
	var bundles []bundle
	opts := metav1.ListOptions{LabelSelector: liveBundleSelector}
	if v1 {
		list, err := kube.CertificatesV1().ClusterTrustBundles().List(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("failed to list ClusterTrustBundles: %w", err)
		}
		for _, b := range list.Items {
			bundles = append(bundles, bundle{b.Name, b.Spec.SignerName, b.Spec.TrustBundle})
		}
	} else {
		list, err := kube.CertificatesV1beta1().ClusterTrustBundles().List(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("failed to list ClusterTrustBundles: %w", err)
		}
		for _, b := range list.Items {
			bundles = append(bundles, bundle{b.Name, b.Spec.SignerName, b.Spec.TrustBundle})
		}
	}

	pool := x509.NewCertPool()
	found := false
	for _, b := range bundles {
		if b.signer != serviceDNSSignerName {
			continue
		}
		if !pool.AppendCertsFromPEM([]byte(b.pem)) {
			return nil, fmt.Errorf("ClusterTrustBundle %q contains no valid certificates", b.name)
		}
		found = true
	}
	if !found {
		return nil, fmt.Errorf("no live ClusterTrustBundle found for signer %q", serviceDNSSignerName)
	}
	return pool, nil
}

// discoverCTB reports whether v1 ClusterTrustBundles are served (true) or
// only v1beta1 (false). It falls back only when discovery reports v1 absent.
func discoverCTB(kube kubernetes.Interface) (bool, error) {
	for _, gv := range []string{certsv1.SchemeGroupVersion.String(), certsv1beta1.SchemeGroupVersion.String()} {
		resources, err := kube.Discovery().ServerResourcesForGroupVersion(gv)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("discover ClusterTrustBundle %s: %w", gv, err)
		}
		for _, r := range resources.APIResources {
			if r.Name == "clustertrustbundles" {
				return gv == certsv1.SchemeGroupVersion.String(), nil
			}
		}
	}
	return false, errCTBNotServed
}
