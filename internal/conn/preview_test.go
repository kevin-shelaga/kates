package conn

import (
	"context"
	"slices"
	"testing"
)

func (a *authServer) previews() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.preview...)
}

func TestOpenSendsPreviewHeaderOnlyWhenAsked(t *testing.T) {
	for _, on := range []bool{false, true} {
		pki := newTestPKI(t, "api.ate-system.svc")
		srv := startAuthServer(t, pki)
		op, _ := testOpener(t, pki.pool)
		s, err := op.open(context.Background(), Options{Endpoint: srv.addr, TokenFile: writeToken(t, "good"), Preview: on}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkHealth(t, s); err != nil {
			t.Fatal(err)
		}
		_ = s.Close()
		var want []string
		if on {
			want = []string{"true"}
		}
		if got := srv.previews(); !slices.Equal(got, want) {
			t.Errorf("preview %v: server saw %s %v, want %v", on, PreviewHeader, got, want)
		}
	}
}
