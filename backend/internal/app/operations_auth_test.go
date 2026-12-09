package app

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
)

// The operations surface must sit behind the same token as the rest of the
// API: a host bound to its tailnet address would otherwise take ledger writes
// from anyone who can reach it.
func TestLedgerOperationsRequireTheAPIToken(t *testing.T) {
	s, err := NewServer(context.Background(), config.Config{HTTPAddr: "127.0.0.1:0", DatabasePath: filepath.Join(t.TempDir(), "w.db"), APIToken: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	post := func(auth string) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/operations/ResolveTicket", bytes.NewReader([]byte(`{"key":"BW-1"}`)))
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := post(""); got != http.StatusUnauthorized {
		t.Fatalf("anonymous operation answered %d, want 401", got)
	}
	if got := post("Bearer wrong"); got != http.StatusUnauthorized {
		t.Fatalf("wrong token answered %d, want 401", got)
	}
	if got := post("Bearer secret"); got == http.StatusUnauthorized {
		t.Fatalf("the right token was refused")
	}
}
