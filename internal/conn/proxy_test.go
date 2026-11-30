package conn

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	certsv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

var front = substrate.Ref{Atespace: "support", Name: "frontend-0"}

// listenLocal listens on a free loopback port; every test here stays on
// 127.0.0.1.
func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lis.Close() })
	return lis
}

// echoDial is a dialFunc that reaches an echo server on loopback, recording
// the actor and port it was asked for.
func echoDial(t *testing.T) (dialFunc, *[]string) {
	t.Helper()
	srv := listenLocal(t)
	go func() {
		for {
			c, err := srv.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	var mu sync.Mutex
	asked := &[]string{}
	return func(ctx context.Context, a substrate.Ref, port int) (net.Conn, error) {
		mu.Lock()
		*asked = append(*asked, a.String()+":"+itoa(port))
		mu.Unlock()
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srv.Addr().String())
	}, asked
}

func itoa(n int) string { return strconv.Itoa(n) }

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTunnelForwardsAndCounts(t *testing.T) {
	dial, asked := echoDial(t)
	tn := serveTunnel(listenLocal(t), front, 80, dial)
	defer tn.Close()
	c, err := net.Dial("tcp", tn.Addr())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "hello" {
		t.Fatalf("echo %q %v", buf, err)
	}
	waitFor(t, "counts", func() bool {
		s := tn.Stats()
		return s.Total == 1 && s.Active == 1 && s.BytesOut == 5 && s.BytesIn == 5
	})
	_ = c.Close()
	waitFor(t, "the connection to end", func() bool { return tn.Stats().Active == 0 })
	if len(*asked) != 1 || (*asked)[0] != "support/frontend-0:80" {
		t.Errorf("dialled %v", *asked)
	}
}

func TestTunnelRecordsDialFailures(t *testing.T) {
	tn := serveTunnel(listenLocal(t), front, 80, func(context.Context, substrate.Ref, int) (net.Conn, error) {
		return nil, errors.New("router rejected CONNECT")
	})
	defer tn.Close()
	c, err := net.Dial("tcp", tn.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Fatal("client connection stayed open")
	}
	waitFor(t, "the failure", func() bool {
		return tn.Stats().LastErr == "failed to connect to support/frontend-0:80: router rejected CONNECT"
	})
}

func TestTunnelCloseEndsEverything(t *testing.T) {
	dial, _ := echoDial(t)
	tn := serveTunnel(listenLocal(t), front, 80, dial)
	c, err := net.Dial("tcp", tn.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	waitFor(t, "the connection", func() bool { return tn.Stats().Active == 1 })
	if err := tn.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tn.Done():
	default:
		t.Fatal("not done after Close")
	}
	if tn.Err() != nil || tn.Stats().Active != 0 {
		t.Errorf("after Close: err %v active %d", tn.Err(), tn.Stats().Active)
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Fatal("client connection survived Close")
	}
	if _, err := net.DialTimeout("tcp", tn.Addr(), time.Second); err == nil {
		t.Fatal("still listening after Close")
	}
	_ = tn.Close() // twice is fine
}

// connectServer is a TLS listener on loopback answering one CONNECT with
// status, then echoing.
func connectServer(t *testing.T, status int, body string) (addr string, pool *x509.CertPool, reqs chan *http.Request) {
	t.Helper()
	pki := newTestPKI(t, routerServerName())
	lis := tls.NewListener(listenLocal(t), &tls.Config{Certificates: []tls.Certificate{pki.leaf}})
	reqs = make(chan *http.Request, 1)
	go func() {
		c, err := lis.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		br := bufio.NewReader(c)
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		reqs <- req
		if status != http.StatusOK {
			_, _ = io.WriteString(c, "HTTP/1.1 "+itoa(status)+" Forbidden\r\nContent-Length: "+itoa(len(body))+"\r\n\r\n"+body)
			return
		}
		// "early" arrives with the response header: it must not be lost.
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\nearly")
		_, _ = io.Copy(c, br)
	}()
	return lis.Addr().String(), pki.pool, reqs
}

func TestConnectActor(t *testing.T) {
	addr, pool, reqs := connectServer(t, http.StatusOK, "")
	var stops atomic.Int32
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: routerServerName()}
	c, err := connectActor(context.Background(), addr, cfg, front, 80, func() { stops.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	req := <-reqs
	if req.Method != http.MethodConnect || req.Host != "frontend-0:80" || req.Header.Get(targetActorHeader) != "support/frontend-0" {
		t.Errorf("CONNECT %s %s %v", req.Method, req.Host, req.Header)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "early" {
		t.Fatalf("first bytes %q %v", buf, err)
	}
	_ = c.Close()
	_ = c.Close()
	if stops.Load() != 1 {
		t.Errorf("port-forward stopped %d times, want once", stops.Load())
	}
}

func TestConnectActorRejected(t *testing.T) {
	addr, pool, _ := connectServer(t, http.StatusForbidden, "client not allowed")
	var stops atomic.Int32
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: routerServerName()}
	_, err := connectActor(context.Background(), addr, cfg, front, 80, func() { stops.Add(1) })
	if err == nil || !strings.Contains(err.Error(), "router rejected CONNECT to frontend-0:80 with 403 Forbidden: client not allowed") {
		t.Fatalf("err = %v", err)
	}
	if stops.Load() != 1 {
		t.Errorf("port-forward stopped %d times", stops.Load())
	}
}

func TestConnectActorVerifiesTheRouter(t *testing.T) {
	addr, _, _ := connectServer(t, http.StatusOK, "")
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: x509.NewCertPool(), ServerName: routerServerName()}
	if _, err := connectActor(context.Background(), addr, cfg, front, 80, nil); err == nil || !strings.Contains(err.Error(), "TLS handshake") {
		t.Fatalf("an unverified router was accepted: %v", err)
	}
}

func TestActorProxyMakesTheDialerOnceAndRetries(t *testing.T) {
	dial, _ := echoDial(t)
	calls := 0
	p := &actorProxy{
		newDialer: func(context.Context) (dialFunc, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("forbidden: cannot create podcertificaterequests")
			}
			return dial, nil
		},
		listen: net.Listen,
	}
	if _, err := p.Forward(context.Background(), front, "127.0.0.1", substrate.PortMapping{Local: 0, Remote: 80}); err == nil || !strings.Contains(err.Error(), "failed to connect to atenet-router: forbidden") {
		t.Fatalf("first forward: %v", err)
	}
	for range 2 {
		tn, err := p.Forward(context.Background(), front, "127.0.0.1", substrate.PortMapping{Local: 0, Remote: 80})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(tn.Addr(), "127.0.0.1:") {
			t.Errorf("listening on %s", tn.Addr())
		}
		_ = tn.Close()
	}
	if calls != 2 {
		t.Errorf("dialer made %d times, want 2 (one failure, then kept)", calls)
	}
}

// testSigner issues PodCertificateRequests in a fake clientset, as the
// podidentity signer does, and records what it was asked.
type testSigner struct {
	t       *testing.T
	caKey   *ecdsa.PrivateKey
	ca      *x509.Certificate
	mu      sync.Mutex
	created []*certsv1.PodCertificateRequest
	deleted []string
}

func newTestSigner(t *testing.T) *testSigner {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "podidentity"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(48 * time.Hour), IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	ca, _ := x509.ParseCertificate(der)
	return &testSigner{t: t, caKey: key, ca: ca}
}

func (s *testSigner) clientset() *fake.Clientset {
	kube := fake.NewClientset()
	kube.Resources = []*metav1.APIResourceList{{GroupVersion: "certificates.k8s.io/v1", APIResources: []metav1.APIResource{{Name: "podcertificaterequests"}}}}
	kube.PrependReactor("create", "podcertificaterequests", func(a k8stesting.Action) (bool, runtime.Object, error) {
		pcr := a.(k8stesting.CreateAction).GetObject().(*certsv1.PodCertificateRequest).DeepCopy()
		pcr.Name = pcr.GenerateName + "abcde"
		csr, err := x509.ParseCertificateRequest(pcr.Spec.StubPKCS10Request)
		if err != nil {
			s.t.Errorf("stub CSR: %v", err)
			return true, nil, err
		}
		leafTmpl := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		der, _ := x509.CreateCertificate(rand.Reader, leafTmpl, s.ca, csr.PublicKey, s.caKey)
		pcr.Status.Conditions = []metav1.Condition{{Type: certsv1.PodCertificateRequestConditionTypeIssued, Status: metav1.ConditionTrue}}
		pcr.Status.CertificateChain = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		s.mu.Lock()
		s.created = append(s.created, pcr)
		s.mu.Unlock()
		return true, pcr, kube.Tracker().Add(pcr)
	})
	kube.PrependReactor("delete", "podcertificaterequests", func(a k8stesting.Action) (bool, runtime.Object, error) {
		s.mu.Lock()
		s.deleted = append(s.deleted, a.(k8stesting.DeleteAction).GetName())
		s.mu.Unlock()
		return false, nil, nil
	})
	return kube
}

func TestRequestCertificate(t *testing.T) {
	s := newTestSigner(t)
	kube := s.clientset()
	cert, err := requestCertificate(context.Background(), kube, certRequester, "ate-system", routerClientServiceAccount, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if cert.Leaf == nil || len(cert.Certificate) != 1 || cert.PrivateKey == nil {
		t.Fatalf("certificate %+v", cert)
	}
	if len(s.created) != 1 {
		t.Fatalf("%d requests", len(s.created))
	}
	spec := s.created[0].Spec
	if s.created[0].Namespace != "ate-system" || spec.SignerName != "podidentity.podcert.ate.dev/identity" || spec.ServiceAccountName != "atenet-client" ||
		spec.PodName != "kates" || string(spec.NodeName) != "kates" || *spec.MaxExpirationSeconds != 86400 {
		t.Errorf("request %+v in %s", spec, s.created[0].Namespace)
	}
	if len(s.deleted) != 1 || s.deleted[0] != "kates-abcde" {
		t.Errorf("deleted %v, want the request removed", s.deleted)
	}
}

func TestRequestCertificateDenied(t *testing.T) {
	kube := fake.NewClientset()
	kube.Resources = []*metav1.APIResourceList{{GroupVersion: "certificates.k8s.io/v1", APIResources: []metav1.APIResource{{Name: "podcertificaterequests"}}}}
	kube.PrependReactor("create", "podcertificaterequests", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New(`podcertificaterequests is forbidden: User "u" cannot create resource "podcertificaterequests"`)
	})
	if _, err := requestCertificate(context.Background(), kube, certRequester, "ate-system", routerClientServiceAccount, time.Second); err == nil || !strings.Contains(err.Error(), "cannot create resource") {
		t.Fatalf("err = %v", err)
	}
	if _, err := requestCertificate(context.Background(), fake.NewClientset(), certRequester, "ate-system", routerClientServiceAccount, time.Second); err == nil || !strings.Contains(err.Error(), "serves neither") {
		t.Fatalf("no PodCertificateRequest API: %v", err)
	}
}

func TestRouterClientCertsCacheAndRefresh(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	leaf := &x509.Certificate{NotBefore: now, NotAfter: now.Add(24 * time.Hour)}
	var calls int
	var fail bool
	c := &routerClientCerts{now: func() time.Time { return now }, request: func(context.Context, time.Duration) (tls.Certificate, error) {
		calls++
		if fail {
			return tls.Certificate{}, errors.New("signer down")
		}
		return tls.Certificate{Leaf: leaf}, nil
	}}
	for range 3 {
		if _, err := c.get(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("%d requests before half its lifetime, want 1", calls)
	}
	now = now.Add(13 * time.Hour)
	fail = true
	if got, err := c.get(context.Background()); err != nil || got.Leaf != leaf {
		t.Fatalf("a failed refresh dropped the valid certificate: %v", err)
	}
	if _, err := c.get(context.Background()); err != nil || calls != 2 {
		t.Fatalf("retried within the minute: %d calls", calls)
	}
	now = now.Add(12 * time.Hour) // expired
	if _, err := c.get(context.Background()); err == nil || !strings.Contains(err.Error(), "requesting a router client certificate for ate-system/atenet-client") {
		t.Fatalf("expired and unrenewed: %v", err)
	}
}
