package conn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	authv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestFileTokenRereads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := FileToken(path)
	got, err := src.Token(context.Background())
	if err != nil || got != "a" {
		t.Fatalf("Token = %q, %v; want \"a\"", got, err)
	}
	if err := os.WriteFile(path, []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = src.Token(context.Background())
	if err != nil || got != "b" {
		t.Fatalf("Token after rewrite = %q, %v; want \"b\"", got, err)
	}
}

func TestFileTokenMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-token")
	_, err := FileToken(path).Token(context.Background())
	if err == nil {
		t.Fatal("expected error for missing token file")
	}
	if !strings.Contains(err.Error(), path) {
		t.Fatalf("error %q does not mention path %q", err, path)
	}
}

func TestFileTokenEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := FileToken(path).Token(context.Background())
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("empty file: err = %v; want error mentioning path", err)
	}
}

func TestStaticTokenReadsOnce(t *testing.T) {
	r := &countingReader{r: strings.NewReader("tok\n")}
	src, err := StaticToken(r)
	if err != nil {
		t.Fatal(err)
	}
	reads := r.n
	for i := 0; i < 3; i++ {
		got, err := src.Token(context.Background())
		if err != nil || got != "tok" {
			t.Fatalf("call %d: Token = %q, %v; want \"tok\"", i, got, err)
		}
	}
	if r.n != reads {
		t.Fatalf("reader read %d more times after StaticToken returned", r.n-reads)
	}
	if _, err := StaticToken(strings.NewReader("")); err == nil {
		t.Fatal("expected error for empty reader")
	}
	if _, err := StaticToken(strings.NewReader(" \n\t")); err == nil {
		t.Fatal("expected error for whitespace-only reader")
	}
}

type countingReader struct {
	r interface{ Read([]byte) (int, error) }
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.n++
	return c.r.Read(p)
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) set(d time.Duration, base time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = base.Add(d)
}

func TestMintedTokenRenewsAt80Percent(t *testing.T) {
	base := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	clock := &fakeClock{t: base}
	mints := 0
	m := func(context.Context) (string, time.Time, error) {
		mints++
		return "tok-" + string(rune('0'+mints)), clock.now().Add(time.Hour), nil
	}
	src := MintedToken(m, clock.now)
	for _, at := range []time.Duration{0, 30 * time.Minute, 47 * time.Minute} {
		clock.set(at, base)
		got, err := src.Token(context.Background())
		if err != nil || got != "tok-1" {
			t.Fatalf("at %v: Token = %q, %v; want tok-1", at, got, err)
		}
	}
	if mints != 1 {
		t.Fatalf("mints after 0m/30m/47m = %d; want 1", mints)
	}
	clock.set(49*time.Minute, base)
	got, err := src.Token(context.Background())
	if err != nil || got != "tok-2" {
		t.Fatalf("at 49m: Token = %q, %v; want tok-2", got, err)
	}
	if mints != 2 {
		t.Fatalf("mints after 49m = %d; want 2", mints)
	}
}

func TestMintedTokenMintError(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	calls := 0
	m := func(context.Context) (string, time.Time, error) {
		calls++
		if calls == 1 {
			return "", time.Time{}, errors.New("apiserver unavailable")
		}
		return "tok", now.Add(time.Hour), nil
	}
	src := MintedToken(m, func() time.Time { return now })
	if _, err := src.Token(context.Background()); err == nil || !strings.Contains(err.Error(), "apiserver unavailable") {
		t.Fatalf("first Token err = %v; want minter error", err)
	}
	got, err := src.Token(context.Background())
	if err != nil || got != "tok" {
		t.Fatalf("retry Token = %q, %v; want tok", got, err)
	}
	if calls != 2 {
		t.Fatalf("minter calls = %d; want 2 (error not cached)", calls)
	}
}

func TestMintedTokenConcurrentMintsOnce(t *testing.T) {
	base := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	clock := &fakeClock{t: base}
	var mints atomic.Int32
	var release chan struct{} // replaced before each round's goroutines start
	m := func(context.Context) (string, time.Time, error) {
		mints.Add(1)
		<-release // closed by the round, so a duplicate mint never hangs
		return "tok", clock.now().Add(time.Hour), nil
	}
	src := MintedToken(m, clock.now)

	run := func() {
		const n = 8
		release = make(chan struct{})
		var ready, wg sync.WaitGroup
		errs := make(chan error, n)
		for i := 0; i < n; i++ {
			ready.Add(1)
			wg.Add(1)
			go func() {
				defer wg.Done()
				ready.Done()
				tok, err := src.Token(context.Background())
				if err == nil && tok != "tok" {
					err = errors.New("wrong token " + tok)
				}
				errs <- err
			}()
		}
		ready.Wait()
		close(release)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	run()
	if got := mints.Load(); got != 1 {
		t.Fatalf("initial concurrent mints = %d; want 1", got)
	}
	// Cross the renewal boundary and hit it from several goroutines at once.
	clock.set(50*time.Minute, base)
	run()
	if got := mints.Load(); got != 2 {
		t.Fatalf("mints after renewal boundary = %d; want 2", got)
	}
}

func TestMintedTokenFailedRenewalKeepsValidToken(t *testing.T) {
	base := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	clock := &fakeClock{t: base}
	mints := 0
	fail := false
	m := func(context.Context) (string, time.Time, error) {
		mints++
		if fail {
			return "", time.Time{}, errors.New("apiserver unavailable")
		}
		return "tok-" + string(rune('0'+mints)), clock.now().Add(time.Hour), nil
	}
	src := MintedToken(m, clock.now)
	if _, err := src.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	fail = true
	clock.set(49*time.Minute, base)
	got, err := src.Token(context.Background())
	if err != nil || got != "tok-1" {
		t.Fatalf("mint fails at 49m: Token = %q, %v; want tok-1", got, err)
	}
	if mints != 2 {
		t.Fatalf("mints = %d; want 2 (renewal attempted)", mints)
	}
	// Within 10 s of the failed renewal the minter is not called again.
	for _, at := range []time.Duration{49*time.Minute + time.Second, 49*time.Minute + 9*time.Second} {
		clock.set(at, base)
		got, err := src.Token(context.Background())
		if err != nil || got != "tok-1" {
			t.Fatalf("at %v: Token = %q, %v; want tok-1", at, got, err)
		}
	}
	if mints != 2 {
		t.Fatalf("mints within 10 s of a failed renewal = %d; want 2", mints)
	}
	// 10 s later it tries again.
	clock.set(49*time.Minute+10*time.Second, base)
	if _, err := src.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if mints != 3 {
		t.Fatalf("mints 10 s after a failed renewal = %d; want 3", mints)
	}
	// Once renewal works again the new token is used.
	fail = false
	clock.set(49*time.Minute+20*time.Second, base)
	got, err = src.Token(context.Background())
	if err != nil || got != "tok-4" {
		t.Fatalf("recovered renewal: Token = %q, %v; want tok-4", got, err)
	}
}

func TestMintedTokenFailedRenewalExpiredTokenErrors(t *testing.T) {
	base := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	clock := &fakeClock{t: base}
	fail := false
	m := func(context.Context) (string, time.Time, error) {
		if fail {
			return "", time.Time{}, errors.New("apiserver unavailable")
		}
		return "tok", clock.now().Add(time.Hour), nil
	}
	src := MintedToken(m, clock.now)
	if _, err := src.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	fail = true
	clock.set(time.Hour, base) // the cached token has expired
	if tok, err := src.Token(context.Background()); err == nil || !strings.Contains(err.Error(), "apiserver unavailable") {
		t.Fatalf("Token = %q, %v; want minter error", tok, err)
	}
}

func TestMintedTokenRejectsNonPositiveLifetime(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	for _, exp := range []time.Time{{}, now, now.Add(-time.Minute)} {
		calls := 0
		m := func(context.Context) (string, time.Time, error) {
			calls++
			return "tok", exp, nil
		}
		src := MintedToken(m, func() time.Time { return now })
		for i := 0; i < 2; i++ {
			_, err := src.Token(context.Background())
			if err == nil || !strings.Contains(err.Error(), "minted token is already expired") {
				t.Fatalf("expiry %v: err = %v; want already-expired error", exp, err)
			}
		}
		if calls != 2 {
			t.Fatalf("expiry %v: minter calls = %d; want 2 (not cached)", exp, calls)
		}
	}
}

func TestMintedTokenWaiterHonoursContext(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	started := make(chan struct{})
	release := make(chan struct{})
	m := func(context.Context) (string, time.Time, error) {
		close(started)
		<-release
		return "tok", now.Add(time.Hour), nil
	}
	src := MintedToken(m, func() time.Time { return now })
	go func() { _, _ = src.Token(context.Background()) }()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := src.Token(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter err = %v; want context.Canceled", err)
	}
	close(release)
}

func TestServiceAccountMinter(t *testing.T) {
	t.Setenv(NamespaceEnv, "sub-ns")
	t.Setenv(ClientServiceAccountEnv, "my-client")
	t.Setenv(APIServiceEnv, "my-api")
	expires := time.Date(2026, 11, 26, 13, 0, 0, 0, time.UTC)
	kube := fake.NewClientset()
	var got *authv1.TokenRequest
	var gotNS, gotName string
	kube.PrependReactor("create", "serviceaccounts", func(a ktesting.Action) (bool, runtime.Object, error) {
		ca := a.(ktesting.CreateAction)
		if ca.GetSubresource() != "token" {
			return false, nil, nil
		}
		got = ca.GetObject().(*authv1.TokenRequest)
		gotNS = ca.GetNamespace()
		gotName = a.(ktesting.CreateActionImpl).Name
		return true, &authv1.TokenRequest{Status: authv1.TokenRequestStatus{
			Token: "minted", ExpirationTimestamp: metav1.NewTime(expires),
		}}, nil
	})
	tok, exp, err := serviceAccountMinter(kube)(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if tok != "minted" || !exp.Equal(expires) {
		t.Fatalf("mint = %q, %v", tok, exp)
	}
	if gotNS != "sub-ns" || gotName != "my-client" {
		t.Fatalf("token requested for %s/%s; want sub-ns/my-client", gotNS, gotName)
	}
	if len(got.Spec.Audiences) != 1 || got.Spec.Audiences[0] != "my-api.sub-ns.svc" {
		t.Fatalf("audiences = %v; want [my-api.sub-ns.svc]", got.Spec.Audiences)
	}
	if got.Spec.ExpirationSeconds == nil || *got.Spec.ExpirationSeconds != 3600 {
		t.Fatalf("expirationSeconds = %v; want 3600", got.Spec.ExpirationSeconds)
	}
}

func TestServiceAccountMinterEmptyToken(t *testing.T) {
	kube := fake.NewClientset()
	kube.PrependReactor("create", "serviceaccounts", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, &authv1.TokenRequest{}, nil
	})
	if _, _, err := serviceAccountMinter(kube)(context.Background()); err == nil {
		t.Fatal("expected error for empty token response")
	}
}

func TestTokenCreds(t *testing.T) {
	c := tokenCreds{src: staticToken("abc")}
	if !c.RequireTransportSecurity() {
		t.Fatal("RequireTransportSecurity = false; want true")
	}
	md, err := c.GetRequestMetadata(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if md["authorization"] != "Bearer abc" {
		t.Fatalf("authorization = %q", md["authorization"])
	}
}
