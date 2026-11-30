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
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	authv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// TokenSource supplies the bearer token for an RPC. Implementations never
// include the token in an error.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// FileToken re-reads path on every call, so a rotated token file is picked
// up without reconnecting. Surrounding whitespace is trimmed.
func FileToken(path string) TokenSource { return fileToken(path) }

type fileToken string

func (p fileToken) Token(context.Context) (string, error) {
	b, err := os.ReadFile(string(p))
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			err = pe.Err // the path is already in our message
		}
		return "", fmt.Errorf("read bearer token file %q: %w", string(p), err)
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return "", fmt.Errorf("bearer token file %q is empty", string(p))
	}
	return tok, nil
}

// StaticToken reads r once and returns its trimmed contents on every call.
func StaticToken(r io.Reader) (TokenSource, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return nil, errors.New("bearer token is empty")
	}
	return staticToken(tok), nil
}

type staticToken string

func (t staticToken) Token(context.Context) (string, error) { return string(t), nil }

// Minter obtains a fresh token and the time it expires.
type Minter func(ctx context.Context) (token string, expires time.Time, err error)

// renewFraction is the share of a token's lifetime left when it is re-minted.
const renewFraction = 5 // re-mint when less than 1/5 (20%) remains

// renewRetryInterval is the least time between renewal attempts after one
// has failed while the cached token is still valid.
const renewRetryInterval = 10 * time.Second

// MintedToken caches the token m returns and mints a new one once less than
// 20% of its lifetime remains. If that renewal fails, the cached token is used
// for as long as it is valid, and renewal is retried at most every 10 s; the
// error is returned only when no valid token is left. It is safe for
// concurrent use; concurrent callers share a single in-flight mint.
func MintedToken(m Minter, now func() time.Time) TokenSource {
	return &mintedToken{mint: m, now: now}
}

type mintedToken struct {
	mint Minter
	now  func() time.Time

	mu         sync.Mutex
	token      string
	expires    time.Time
	renewAt    time.Time
	retryAfter time.Time // no renewal attempt before this, after a failed one
	inflight   *mintCall
}

type mintCall struct {
	done  chan struct{}
	token string
	err   error
}

// valid reports whether the cached token can still be used at t. m.mu is held.
func (m *mintedToken) valid(t time.Time) bool {
	return m.token != "" && t.Before(m.expires)
}

func (m *mintedToken) Token(ctx context.Context) (string, error) {
	m.mu.Lock()
	now := m.now()
	if m.valid(now) && (now.Before(m.renewAt) || now.Before(m.retryAfter) || m.inflight != nil) {
		// Fresh, or renewal is in flight or backing off: use the cached token.
		tok := m.token
		m.mu.Unlock()
		return tok, nil
	}
	if c := m.inflight; c != nil {
		m.mu.Unlock()
		select {
		case <-c.done:
			return c.token, c.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	c := &mintCall{done: make(chan struct{})}
	m.inflight = c
	m.mu.Unlock()

	start := m.now()
	tok, expires, err := m.mint(ctx)
	end := m.now()
	if err == nil && tok == "" {
		err = errors.New("minted bearer token is empty")
	}
	if err == nil && !expires.After(end) {
		err = errors.New("minted token is already expired")
	}

	m.mu.Lock()
	m.inflight = nil
	switch {
	case err == nil:
		lifetime := expires.Sub(start)
		m.token = tok
		m.expires = expires
		m.renewAt = expires.Add(-lifetime / renewFraction)
		m.retryAfter = time.Time{}
		c.token = tok
	case m.valid(end):
		// Renewal failed but the cached token still works.
		m.retryAfter = end.Add(renewRetryInterval)
		c.token = m.token
	default:
		c.err = err
	}
	m.mu.Unlock()
	close(c.done)
	return c.token, c.err
}

// tokenLifetime is the lifetime requested for the default token, as upstream.
const tokenLifetime = 3600 * time.Second

// serviceAccountMinter requests a token for the client ServiceAccount with
// the ate-api Service DNS name as audience, exactly as kubectl ate does.
func serviceAccountMinter(kube kubernetes.Interface) Minter {
	return func(ctx context.Context) (string, time.Time, error) {
		expirationSeconds := int64(tokenLifetime / time.Second)
		req := &authv1.TokenRequest{
			Spec: authv1.TokenRequestSpec{
				Audiences:         []string{apiServerName()},
				ExpirationSeconds: &expirationSeconds,
			},
		}
		requested := time.Now()
		resp, err := kube.CoreV1().ServiceAccounts(systemNamespace()).CreateToken(ctx, clientServiceAccount(), req, metav1.CreateOptions{})
		if err != nil {
			return "", time.Time{}, fmt.Errorf("failed to request ateapi bearer token: %w", err)
		}
		if resp.Status.Token == "" {
			return "", time.Time{}, errors.New("failed to request ateapi bearer token: token response was empty")
		}
		expires := resp.Status.ExpirationTimestamp.Time
		if expires.IsZero() {
			expires = requested.Add(tokenLifetime)
		}
		return resp.Status.Token, expires, nil
	}
}

// tokenCreds attaches a bearer token from src to every RPC.
type tokenCreds struct{ src TokenSource }

func (c tokenCreds) GetRequestMetadata(ctx context.Context, _ ...string) (map[string]string, error) {
	tok, err := c.src.Token(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]string{"authorization": "Bearer " + tok}, nil
}

// RequireTransportSecurity is true: the token is only ever sent over TLS.
func (tokenCreds) RequireTransportSecurity() bool { return true }
