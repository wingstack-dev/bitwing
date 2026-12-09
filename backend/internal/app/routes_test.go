package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
)

func TestRouterDoesNotTrustForwardedHeadersAsRemoteAddr(t *testing.T) {
	db := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("BITWING_DB", db)

	srv, err := NewServer(context.Background(), config.Config{HTTPAddr: ":0", DatabasePath: db})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	var seen string
	handler := srv.withMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r.RemoteAddr }))

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.RemoteAddr = "10.0.0.1:54321"
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	req.Header.Set("X-Real-IP", "203.0.113.8")
	req.Header.Set("True-Client-IP", "203.0.113.9")
	handler.ServeHTTP(httptest.NewRecorder(), req)

	if seen != "10.0.0.1:54321" {
		t.Errorf("RemoteAddr = %q behind spoofed forwarding headers, want the transport peer %q", seen, "10.0.0.1:54321")
	}
}
