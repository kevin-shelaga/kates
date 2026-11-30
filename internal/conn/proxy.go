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
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// This file is kubectl ate proxy actor (cmd/kubectl-ate/internal/cmd/proxy.go)
// and the router dialer it uses (internal/ateclient/router.go): each local
// connection is a CONNECT tunnel through atenet-router's CONNECT-TLS
// listener, reached over a port-forward of its own, which the router routes
// to the actor (resuming it if it is suspended).

const (
	// routerServiceName is atenet-router's Service (upstream
	// installdefaults.RouterServiceName); it cannot be overridden.
	routerServiceName = "atenet-router"
	// routerConnectTLSPort is atenet-router's CONNECT-TLS Service port.
	routerConnectTLSPort int32 = 8444
	// routerClientServiceAccount is the ServiceAccount the router client
	// certificate is requested for. The install must allow its SPIFFE ID.
	routerClientServiceAccount = "atenet-client"
	// targetActorHeader names the actor for ingress routing as
	// "<atespace>/<actor>" (upstream atenet.TargetActorHeader).
	targetActorHeader = "ate-target-actor"
	// tunnelCloseWait bounds how long closing a tunnel waits for its
	// connections to end, so quitting never hangs.
	tunnelCloseWait = 5 * time.Second
)

// routerServerName is the name checked on the router's servicedns serving
// certificate.
func routerServerName() string {
	return fmt.Sprintf("%s.%s.svc", routerServiceName, systemNamespace())
}

// dialFunc opens a connection to port on actor.
type dialFunc func(ctx context.Context, actor substrate.Ref, port int) (net.Conn, error)

// actorProxy is the PortForwarder of a session. The router dialer, with its
// client certificate, is made on the first forward, not when kates starts:
// a session that never forwards creates no PodCertificateRequest.
type actorProxy struct {
	newDialer func(ctx context.Context) (dialFunc, error)
	listen    func(network, address string) (net.Listener, error)

	mu   sync.Mutex
	dial dialFunc
}

// NewActorProxy returns the PortForwarder for s: kubectl ate proxy actor.
func NewActorProxy(s *Session) substrate.PortForwarder {
	return &actorProxy{
		newDialer: func(ctx context.Context) (dialFunc, error) {
			d, err := newRouterDialer(ctx, s.REST, s.Kube)
			if err != nil {
				return nil, err
			}
			return d.DialActor, nil
		},
		listen: net.Listen,
	}
}

// dialer is the router dialer, made at the first call. A failure is not
// kept: the next forward tries again.
func (p *actorProxy) dialer(ctx context.Context) (dialFunc, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dial != nil {
		return p.dial, nil
	}
	d, err := p.newDialer(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to atenet-router: %w", err)
	}
	p.dial = d
	return d, nil
}

// Forward listens on address:m.Local and forwards every connection to
// actor port m.Remote, until the tunnel is closed.
func (p *actorProxy) Forward(ctx context.Context, actor substrate.Ref, address string, m substrate.PortMapping) (substrate.Tunnel, error) {
	dial, err := p.dialer(ctx)
	if err != nil {
		return nil, err
	}
	lis, err := p.listen("tcp", net.JoinHostPort(address, strconv.Itoa(m.Local)))
	if err != nil {
		return nil, err
	}
	return serveTunnel(lis, actor, m.Remote, dial), nil
}

// actorTunnel serves one listener as serveActorProxy does, counting what it
// carries. It outlives the context it was opened under: only Close or a
// failing listener stops it.
type actorTunnel struct {
	lis    net.Listener
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	done   chan struct{}
	err    error // set before done is closed

	active, total     atomic.Int64
	bytesIn, bytesOut atomic.Int64
	lastErr           atomic.Pointer[string]
	closeOnce         sync.Once
}

func serveTunnel(lis net.Listener, actor substrate.Ref, remote int, dial dialFunc) *actorTunnel {
	ctx, cancel := context.WithCancel(context.Background())
	t := &actorTunnel{lis: lis, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	go t.accept(actor, remote, dial)
	return t
}

func (t *actorTunnel) accept(actor substrate.Ref, remote int, dial dialFunc) {
	defer close(t.done)
	for {
		c, err := t.lis.Accept()
		if err != nil {
			if t.ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				t.err = err
			}
			t.cancel()
			_ = t.lis.Close()
			return
		}
		t.total.Add(1)
		t.active.Add(1)
		t.wg.Add(1)
		go func() {
			defer t.wg.Done()
			defer t.active.Add(-1)
			t.handle(c, actor, remote, dial)
		}()
	}
}

// handle forwards one client connection, as handleActorConn does: dial the
// actor, copy both ways, half-closing each side when the other is done.
func (t *actorTunnel) handle(client net.Conn, actor substrate.Ref, remote int, dial dialFunc) {
	defer client.Close()
	defer func() {
		if r := recover(); r != nil { // a bug ends this connection, not the process
			msg := fmt.Sprintf("internal error: %v", r)
			t.lastErr.Store(&msg)
		}
	}()
	up, err := dial(t.ctx, actor, remote)
	if err != nil {
		if t.ctx.Err() == nil {
			msg := fmt.Sprintf("failed to connect to %s:%d: %v", actor, remote, err)
			t.lastErr.Store(&msg)
		}
		return
	}
	defer up.Close()
	stop := context.AfterFunc(t.ctx, func() {
		_ = client.Close()
		_ = up.Close()
	})
	defer stop()
	var wg sync.WaitGroup
	wg.Add(2)
	half := func(dst, src net.Conn, n *atomic.Int64) {
		defer wg.Done()
		_, _ = io.Copy(countingWriter{dst, n}, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}
	go half(up, client, &t.bytesOut)
	go half(client, up, &t.bytesIn)
	wg.Wait()
}

// countingWriter adds what it writes to n.
type countingWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (c countingWriter) Write(p []byte) (int, error) {
	k, err := c.w.Write(p)
	c.n.Add(int64(k))
	return k, err
}

func (t *actorTunnel) Addr() string          { return t.lis.Addr().String() }
func (t *actorTunnel) Done() <-chan struct{} { return t.done }

func (t *actorTunnel) Err() error {
	select {
	case <-t.done:
		return t.err
	default:
		return nil
	}
}

func (t *actorTunnel) Stats() substrate.ForwardStats {
	s := substrate.ForwardStats{
		Active: int(t.active.Load()), Total: int(t.total.Load()),
		BytesIn: t.bytesIn.Load(), BytesOut: t.bytesOut.Load(),
	}
	if e := t.lastErr.Load(); e != nil {
		s.LastErr = *e
	}
	return s
}

// Close stops listening, closes every connection and waits, at most
// tunnelCloseWait, for them to end.
func (t *actorTunnel) Close() error {
	t.closeOnce.Do(func() {
		t.cancel()
		_ = t.lis.Close()
		<-t.done
		ended := make(chan struct{})
		go func() {
			t.wg.Wait()
			close(ended)
		}()
		timer := time.NewTimer(tunnelCloseWait)
		defer timer.Stop()
		select {
		case <-ended:
		case <-timer.C:
		}
	})
	return nil
}

// routerDialer opens CONNECT tunnels to actors through atenet-router, as
// upstream's RouterDialer: it verifies the router's servicedns serving
// certificate and presents a podidentity certificate for atenet-client.
type routerDialer struct {
	tls     *tls.Config
	forward forwardFunc // a fresh port-forward to the router's CONNECT-TLS port
}

// newRouterDialer requests the client certificate before it returns, so a
// caller without permission to create PodCertificateRequests fails here, as
// upstream's NewRouterDialer does.
func newRouterDialer(ctx context.Context, config *rest.Config, kube kubernetes.Interface) (*routerDialer, error) {
	roots, err := clusterTrustRoots(ctx, kube)
	if err != nil {
		return nil, err
	}
	certs := &routerClientCerts{request: func(ctx context.Context, timeout time.Duration) (tls.Certificate, error) {
		return requestCertificate(ctx, kube, certRequester, systemNamespace(), routerClientServiceAccount, timeout)
	}, now: time.Now}
	if _, err := certs.get(ctx); err != nil {
		return nil, err
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		RootCAs:    roots,
		ServerName: routerServerName(),
		GetClientCertificate: func(info *tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return certs.get(info.Context())
		},
	}
	return &routerDialer{
		tls:     cfg,
		forward: serviceForward(kube, systemNamespace(), routerServiceName, routerConnectTLSPort, podPortForward(config, kube)),
	}, nil
}

// DialActor opens a CONNECT tunnel through atenet-router to port on actor.
// client-go tears down a whole port-forward when any one of its streams
// errors, so, as upstream, each tunnel gets its own port-forward, which
// closing the connection stops.
func (d *routerDialer) DialActor(ctx context.Context, actor substrate.Ref, port int) (net.Conn, error) {
	t, err := d.forward(ctx, 0)
	if err != nil {
		return nil, err
	}
	return connectActor(ctx, fmt.Sprintf("127.0.0.1:%d", t.port), d.tls, actor, port, t.stop)
}

// connectActor dials addr over TLS, sends CONNECT for actor.Name:port with
// the target actor header, and returns the tunnel, as upstream's
// ConnectActorWithHeaders. stop, if set, is called once when the tunnel
// closes or when it cannot be opened.
func connectActor(ctx context.Context, addr string, tlsCfg *tls.Config, actor substrate.Ref, port int, stop func()) (net.Conn, error) {
	fail := func(err error) (net.Conn, error) {
		if stop != nil {
			stop()
		}
		return nil, err
	}
	var dialer net.Dialer
	raw, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fail(fmt.Errorf("connecting to router's CONNECT listener: %w", err))
	}
	tlsConn := tls.Client(raw, tlsCfg.Clone())
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return fail(fmt.Errorf("TLS handshake with router's CONNECT listener: %w", err))
	}
	stopOnCancel := context.AfterFunc(ctx, func() { _ = tlsConn.Close() })
	defer stopOnCancel()

	destination := net.JoinHostPort(actor.Name, strconv.Itoa(port))
	req := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Host: destination},
		Host:   destination,
		Header: http.Header{targetActorHeader: []string{actor.Atespace + "/" + actor.Name}},
	}
	if err := req.Write(tlsConn); err != nil {
		_ = tlsConn.Close()
		return fail(fmt.Errorf("writing CONNECT request: %w", err))
	}
	reader := bufio.NewReader(tlsConn)
	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		_ = tlsConn.Close()
		return fail(fmt.Errorf("reading CONNECT response: %w", err))
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		_ = tlsConn.Close()
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return fail(fmt.Errorf("router rejected CONNECT to %s with %s: %s", destination, resp.Status, msg))
	}
	if !stopOnCancel() {
		_ = tlsConn.Close()
		return fail(ctx.Err())
	}
	return &forwardedConn{Conn: tlsConn, reader: reader, stop: stop}, nil
}

// forwardedConn returns the bytes http.ReadResponse buffered past the
// response header first, and stops its port-forward when closed.
type forwardedConn struct {
	net.Conn
	reader   *bufio.Reader
	stop     func()
	stopOnce sync.Once
}

func (c *forwardedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

func (c *forwardedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

func (c *forwardedConn) Close() error {
	err := c.Conn.Close()
	if c.stop != nil {
		c.stopOnce.Do(c.stop)
	}
	return err
}
