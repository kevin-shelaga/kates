package conn

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	certsv1 "k8s.io/api/certificates/v1"
	certsv1beta1 "k8s.io/api/certificates/v1beta1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

const secretToken = "s3cr3t-t0ken-value-do-not-leak"

// testPKI is a CA and a serving certificate for the given DNS name.
type testPKI struct {
	caPEM []byte
	pool  *x509.CertPool
	leaf  tls.Certificate
}

func newTestPKI(t *testing.T, dnsName string) testPKI {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: dnsName},
		DNSNames:     []string{dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return testPKI{
		caPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		pool:  pool,
		leaf:  tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey},
	}
}

// authServer is a TLS gRPC health server that records the authorization
// header and accepts only the token "good".
type authServer struct {
	addr    string
	mu      sync.Mutex
	auth    []string
	preview []string // every Ate-Preview-Allowed value received
}

func startAuthServer(t *testing.T, pki testPKI) *authServer {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	as := &authServer{addr: lis.Addr().String()}
	srv := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{pki.leaf}})),
		grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
			md, _ := metadata.FromIncomingContext(ctx)
			as.mu.Lock()
			as.auth = append(as.auth, md.Get("authorization")...)
			as.preview = append(as.preview, md.Get(PreviewHeader)...)
			as.mu.Unlock()
			if v := md.Get("authorization"); len(v) != 1 || v[0] != "Bearer good" {
				return nil, status.Error(codes.Unauthenticated, "invalid bearer token")
			}
			return h(ctx, req)
		}),
	)
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return as
}

func (a *authServer) headers() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.auth...)
}

// testOpener returns an opener whose cluster access is entirely fake: no
// kubeconfig is read, no trust bundle is listed, and the forward and mint
// steps fail the test unless the test replaces them.
func testOpener(t *testing.T, pool *x509.CertPool) (*opener, *fake.Clientset) {
	t.Helper()
	kube := fake.NewClientset()
	return &opener{
		loadKube: func(kubeconfig, kubeContext string) (*rest.Config, string, kubernetes.Interface, error) {
			return &rest.Config{Host: "https://kube.invalid"}, "test-ctx", kube, nil
		},
		trustRoots: func(context.Context, kubernetes.Interface) (*x509.CertPool, error) { return pool, nil },
		startForward: func(context.Context, *rest.Config, kubernetes.Interface, string, string, int32, func()) (int, func(), error) {
			t.Fatal("port-forward attempted")
			return 0, nil, nil
		},
		newMinter: func(kubernetes.Interface) Minter {
			return func(context.Context) (string, time.Time, error) {
				t.Fatal("token minted")
				return "", time.Time{}, nil
			}
		},
		now: time.Now,
	}, kube
}

func checkHealth(t *testing.T, s *Session) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := healthpb.NewHealthClient(s.Conn).Check(ctx, &healthpb.HealthCheckRequest{})
	return err
}

func writeToken(t *testing.T, tok string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(tok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenEndpointDialsWithoutForward(t *testing.T) {
	pki := newTestPKI(t, "api.ate-system.svc")
	srv := startAuthServer(t, pki)
	op, _ := testOpener(t, pki.pool)
	s, err := op.open(context.Background(), Options{Endpoint: srv.addr, TokenFile: writeToken(t, "good")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := checkHealth(t, s); err != nil {
		t.Fatalf("health check over TLS with token: %v", err)
	}
	if h := srv.headers(); len(h) != 1 || h[0] != "Bearer good" {
		t.Fatalf("server saw authorization %v", h)
	}
	if s.KubeContext != "test-ctx" || s.Kube == nil || s.REST == nil {
		t.Fatalf("session = %+v", s)
	}
}

func TestOpenVerifiesServerName(t *testing.T) {
	// A certificate for another name must be rejected: the server name is the
	// in-cluster Service DNS name, not the dialled address.
	pki := newTestPKI(t, "impostor.example")
	srv := startAuthServer(t, pki)
	op, _ := testOpener(t, pki.pool)
	s, err := op.open(context.Background(), Options{Endpoint: srv.addr, TokenFile: writeToken(t, "good")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := checkHealth(t, s); status.Code(err) != codes.Unavailable {
		t.Fatalf("err = %v; want Unavailable (certificate name mismatch)", err)
	}
	if h := srv.headers(); len(h) != 0 {
		t.Fatalf("token sent to an unverified server: %v", h)
	}
}

func TestOpenServerNameFollowsEnv(t *testing.T) {
	t.Setenv(NamespaceEnv, "sub")
	t.Setenv(APIServiceEnv, "ctl")
	pki := newTestPKI(t, "ctl.sub.svc")
	srv := startAuthServer(t, pki)
	op, _ := testOpener(t, pki.pool)
	s, err := op.open(context.Background(), Options{Endpoint: srv.addr, TokenFile: writeToken(t, "good")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := checkHealth(t, s); err != nil {
		t.Fatal(err)
	}
}

func TestRejectedTokenErrorDoesNotLeakToken(t *testing.T) {
	pki := newTestPKI(t, "api.ate-system.svc")
	srv := startAuthServer(t, pki)
	op, _ := testOpener(t, pki.pool)
	s, err := op.open(context.Background(), Options{Endpoint: srv.addr, TokenFile: writeToken(t, secretToken)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = checkHealth(t, s)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("err = %v; want Unauthenticated", err)
	}
	if strings.Contains(err.Error(), secretToken) {
		t.Fatalf("error leaks token: %v", err)
	}
	if strings.Contains(s.Identity, secretToken) {
		t.Fatalf("identity leaks token: %q", s.Identity)
	}
}

func TestFailedDialErrorDoesNotLeakToken(t *testing.T) {
	pki := newTestPKI(t, "api.ate-system.svc")
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := lis.Addr().String()
	lis.Close() // nothing listens here
	op, _ := testOpener(t, pki.pool)
	s, err := op.open(context.Background(), Options{Endpoint: addr, TokenFile: "-"}, strings.NewReader(secretToken))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = checkHealth(t, s)
	if err == nil {
		t.Fatal("expected dial failure")
	}
	if strings.Contains(err.Error(), secretToken) {
		t.Fatalf("error leaks token: %v", err)
	}
}

func TestOpenErrorsDoNotLeakToken(t *testing.T) {
	op, _ := testOpener(t, nil)
	op.trustRoots = func(context.Context, kubernetes.Interface) (*x509.CertPool, error) {
		return nil, errors.New("no live ClusterTrustBundle")
	}
	_, err := op.open(context.Background(), Options{Endpoint: "127.0.0.1:1", TokenFile: "-"}, strings.NewReader(secretToken))
	if err == nil || strings.Contains(err.Error(), secretToken) {
		t.Fatalf("err = %v", err)
	}
	op, _ = testOpener(t, x509.NewCertPool())
	op.newMinter = func(kubernetes.Interface) Minter {
		return func(context.Context) (string, time.Time, error) {
			return "", time.Time{}, errors.New("forbidden")
		}
	}
	_, err = op.open(context.Background(), Options{Endpoint: "127.0.0.1:1"}, nil)
	if err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("mint error = %v", err)
	}
}

func TestIdentityStrings(t *testing.T) {
	pool := x509.NewCertPool()
	tokPath := writeToken(t, secretToken)

	op, _ := testOpener(t, pool)
	s, err := op.open(context.Background(), Options{Endpoint: "127.0.0.1:1", TokenFile: tokPath}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s.Identity != "token-file "+tokPath {
		t.Fatalf("file identity = %q", s.Identity)
	}

	op, _ = testOpener(t, pool)
	s, err = op.open(context.Background(), Options{Endpoint: "127.0.0.1:1", TokenFile: "-"}, strings.NewReader(secretToken))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s.Identity != "stdin token" {
		t.Fatalf("stdin identity = %q", s.Identity)
	}

	for _, tc := range []struct {
		ns, sa, want string
	}{
		{"", "", "system:serviceaccount:ate-system:ate-client (shared)"},
		{"sub", "reader", "system:serviceaccount:sub:reader (shared)"},
	} {
		t.Setenv(NamespaceEnv, tc.ns)
		t.Setenv(ClientServiceAccountEnv, tc.sa)
		op, _ = testOpener(t, pool)
		mints := 0
		op.newMinter = func(kubernetes.Interface) Minter {
			return func(context.Context) (string, time.Time, error) {
				mints++
				return secretToken, time.Now().Add(time.Hour), nil
			}
		}
		s, err = op.open(context.Background(), Options{Endpoint: "127.0.0.1:1"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
		if s.Identity != tc.want {
			t.Fatalf("minted identity = %q; want %q", s.Identity, tc.want)
		}
		if mints != 1 {
			t.Fatalf("Open minted %d tokens; want 1 (fail fast like upstream)", mints)
		}
	}
}

func TestOpenPortForward(t *testing.T) {
	pki := newTestPKI(t, "api.ate-system.svc")
	srv := startAuthServer(t, pki)
	_, port, _ := net.SplitHostPort(srv.addr)
	op, _ := testOpener(t, pki.pool)
	var gotNS, gotSvc string
	var gotPort int32
	stopped := 0
	var onReforward func()
	op.startForward = func(_ context.Context, _ *rest.Config, _ kubernetes.Interface, ns, svc string, p int32, reforwarded func()) (int, func(), error) {
		gotNS, gotSvc, gotPort = ns, svc, p
		onReforward = reforwarded
		reforwarded() // a re-forward before the gRPC connection exists must be harmless
		var n int
		for _, c := range port {
			n = n*10 + int(c-'0')
		}
		return n, func() { stopped++ }, nil
	}
	s, err := op.open(context.Background(), Options{TokenFile: writeToken(t, "good")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotNS != "ate-system" || gotSvc != "api" || gotPort != 443 {
		t.Fatalf("forward to %s/%s:%d; want ate-system/api:443", gotNS, gotSvc, gotPort)
	}
	if err := checkHealth(t, s); err != nil {
		t.Fatalf("RPC over forwarded port: %v", err)
	}
	// A re-forward resets the channel's connect backoff; it keeps working.
	onReforward()
	if err := checkHealth(t, s); err != nil {
		t.Fatalf("RPC after re-forward notification: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if stopped != 1 {
		t.Fatalf("forward stopped %d times; want 1", stopped)
	}
}

func TestOpenPortForwardStoppedOnLaterError(t *testing.T) {
	op, _ := testOpener(t, nil)
	stopped := 0
	op.startForward = func(context.Context, *rest.Config, kubernetes.Interface, string, string, int32, func()) (int, func(), error) {
		return 1234, func() { stopped++ }, nil
	}
	op.trustRoots = func(context.Context, kubernetes.Interface) (*x509.CertPool, error) {
		return nil, errors.New("no bundle")
	}
	if _, err := op.open(context.Background(), Options{TokenFile: writeToken(t, "good")}, nil); err == nil {
		t.Fatal("expected error")
	}
	if stopped != 1 {
		t.Fatalf("forward stopped %d times; want 1", stopped)
	}
}

func TestOpenBadTokenFileFailsFirst(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "no-such-token")
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, []byte("  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"", "127.0.0.1:1"} {
		for _, path := range []string{missing, empty} {
			// testOpener fails the test on any port-forward or mint; a
			// trust-root lookup would mean Open went on past the token.
			op, _ := testOpener(t, x509.NewCertPool())
			op.trustRoots = func(context.Context, kubernetes.Interface) (*x509.CertPool, error) {
				t.Fatal("trust roots fetched before the token file was read")
				return nil, nil
			}
			s, err := op.open(context.Background(), Options{Endpoint: endpoint, TokenFile: path}, nil)
			if err == nil {
				s.Close()
				t.Fatalf("endpoint %q, %s: open succeeded", endpoint, path)
			}
			if !strings.Contains(err.Error(), path) {
				t.Errorf("endpoint %q: err = %v, want it to name %s", endpoint, err, path)
			}
		}
	}
}

func TestOpenTokenFileErrorDoesNotLeakToken(t *testing.T) {
	// A token file that exists is read once at open and never quoted.
	op, _ := testOpener(t, x509.NewCertPool())
	op.trustRoots = func(context.Context, kubernetes.Interface) (*x509.CertPool, error) {
		return nil, errors.New("no live ClusterTrustBundle")
	}
	_, err := op.open(context.Background(), Options{Endpoint: "127.0.0.1:1", TokenFile: writeToken(t, secretToken)}, nil)
	if err == nil || strings.Contains(err.Error(), secretToken) {
		t.Fatalf("err = %v", err)
	}
}

func TestTLSConfig(t *testing.T) {
	cfg := tlsConfig(x509.NewCertPool())
	if cfg.MinVersion != tls.VersionTLS13 {
		t.Fatalf("MinVersion = %x; want TLS 1.3", cfg.MinVersion)
	}
	if cfg.ServerName != "api.ate-system.svc" {
		t.Fatalf("ServerName = %q", cfg.ServerName)
	}
	if cfg.InsecureSkipVerify || cfg.RootCAs == nil {
		t.Fatal("verification must be on with explicit roots")
	}
}

func ctbResources(version string) []*metav1.APIResourceList {
	return []*metav1.APIResourceList{{
		GroupVersion: "certificates.k8s.io/" + version,
		APIResources: []metav1.APIResource{{Name: "clustertrustbundles"}},
	}}
}

func TestTrustRootsV1(t *testing.T) {
	pki := newTestPKI(t, "api.ate-system.svc")
	other := newTestPKI(t, "x")
	live := map[string]string{"podcert.ate.dev/canarying": "live"}
	kube := fake.NewClientset(
		&certsv1.ClusterTrustBundle{
			ObjectMeta: metav1.ObjectMeta{Name: "live", Labels: live},
			Spec:       certsv1.ClusterTrustBundleSpec{SignerName: "servicedns.podcert.ate.dev/identity", TrustBundle: string(pki.caPEM)},
		},
		&certsv1.ClusterTrustBundle{
			ObjectMeta: metav1.ObjectMeta{Name: "other-signer", Labels: live},
			Spec:       certsv1.ClusterTrustBundleSpec{SignerName: "example.com/other", TrustBundle: string(other.caPEM)},
		},
		&certsv1.ClusterTrustBundle{
			ObjectMeta: metav1.ObjectMeta{Name: "not-live"},
			Spec:       certsv1.ClusterTrustBundleSpec{SignerName: "servicedns.podcert.ate.dev/identity", TrustBundle: string(other.caPEM)},
		},
	)
	kube.Resources = ctbResources("v1")
	pool, err := clusterTrustRoots(context.Background(), kube)
	if err != nil {
		t.Fatal(err)
	}
	if !pool.Equal(pki.pool) {
		t.Fatal("pool should contain only the live servicedns bundle")
	}
}

func TestTrustRootsBetaFallback(t *testing.T) {
	pki := newTestPKI(t, "api.ate-system.svc")
	kube := fake.NewClientset(&certsv1beta1.ClusterTrustBundle{
		ObjectMeta: metav1.ObjectMeta{Name: "live", Labels: map[string]string{"podcert.ate.dev/canarying": "live"}},
		Spec:       certsv1beta1.ClusterTrustBundleSpec{SignerName: "servicedns.podcert.ate.dev/identity", TrustBundle: string(pki.caPEM)},
	})
	kube.Resources = ctbResources("v1beta1")
	pool, err := clusterTrustRoots(context.Background(), kube)
	if err != nil {
		t.Fatal(err)
	}
	if !pool.Equal(pki.pool) {
		t.Fatal("beta bundle not used")
	}
}

func TestTrustRootsErrors(t *testing.T) {
	kube := fake.NewClientset()
	if _, err := clusterTrustRoots(context.Background(), kube); err == nil || !strings.Contains(err.Error(), "ClusterTrustBundle") {
		t.Fatalf("no API served: err = %v", err)
	}
	kube = fake.NewClientset()
	kube.Resources = ctbResources("v1")
	_, err := clusterTrustRoots(context.Background(), kube)
	if err == nil || !strings.Contains(err.Error(), `no live ClusterTrustBundle found for signer "servicedns.podcert.ate.dev/identity"`) {
		t.Fatalf("no bundle: err = %v", err)
	}
	kube = fake.NewClientset(&certsv1.ClusterTrustBundle{
		ObjectMeta: metav1.ObjectMeta{Name: "bad", Labels: map[string]string{"podcert.ate.dev/canarying": "live"}},
		Spec:       certsv1.ClusterTrustBundleSpec{SignerName: "servicedns.podcert.ate.dev/identity", TrustBundle: "garbage"},
	})
	kube.Resources = ctbResources("v1")
	_, err = clusterTrustRoots(context.Background(), kube)
	if err == nil || !strings.Contains(err.Error(), `ClusterTrustBundle "bad" contains no valid certificates`) {
		t.Fatalf("bad bundle: err = %v", err)
	}
}

func TestLoadKubeConfigFromFile(t *testing.T) {
	kubeAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("kubeconfig loading contacted the API server: %s %s", r.Method, r.URL)
	}))
	defer kubeAPI.Close()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("KUBECONFIG", filepath.Join(dir, "does-not-exist"))
	path := filepath.Join(dir, "kubeconfig")
	cfg := `apiVersion: v1
kind: Config
clusters:
- name: one
  cluster: {server: "` + kubeAPI.URL + `"}
- name: two
  cluster: {server: "` + kubeAPI.URL + `/two"}
users:
- name: u
  user: {token: kube-user-token}
contexts:
- name: first
  context: {cluster: one, user: u}
- name: second
  context: {cluster: two, user: u}
current-context: first
`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, name, kube, err := loadKube(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if name != "first" || rc.Host != kubeAPI.URL || kube == nil {
		t.Fatalf("default context: name=%q host=%q", name, rc.Host)
	}
	if rc.WarningHandlerWithContext == nil {
		t.Fatal("warnings from the beta ClusterTrustBundle API should be suppressed")
	}
	rc, name, _, err = loadKube(path, "second")
	if err != nil {
		t.Fatal(err)
	}
	if name != "second" || rc.Host != kubeAPI.URL+"/two" {
		t.Fatalf("explicit context: name=%q host=%q", name, rc.Host)
	}
	if _, _, _, err := loadKube(path, "missing"); err == nil {
		t.Fatal("expected error for unknown context")
	}
}

func TestLoadKubeExecPluginCannotReadStdin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kubeconfig")
	const cfg = `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster:
    server: https://127.0.0.1:1
users:
- name: u
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1
      command: /nonexistent/credential-plugin
      interactiveMode: IfAvailable
contexts:
- name: ctx
  context: {cluster: c, user: u}
current-context: ctx
`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	config, name, _, err := loadKube(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if name != "ctx" {
		t.Errorf("context = %q, want ctx", name)
	}
	if config.ExecProvider == nil {
		t.Fatal("no exec provider")
	}
	if !config.ExecProvider.StdinUnavailable {
		t.Error("StdinUnavailable not set")
	}
	if got, want := config.ExecProvider.StdinUnavailableMessage, "kates is using the terminal; authenticate first, for example by running kubectl once"; got != want {
		t.Errorf("StdinUnavailableMessage = %q, want %q", got, want)
	}
}
