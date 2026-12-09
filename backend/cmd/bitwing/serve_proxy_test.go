package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
)

// A forwarded change feed never ends on its own; shutting the proxy down must
// end it, or a restart waits out its deadline and starts nothing.
func TestProxyShutdownEndsAForwardedStream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer upstream.Close()

	handler, cancel := withLifetime(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, upstream.URL, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return
		}
		defer func() { _ = resp.Body.Close() }()
		w.WriteHeader(resp.StatusCode)
		w.(http.Flusher).Flush()
		_, _ = bufio.NewReader(resp.Body).ReadByte()
	}))
	proxy := httptest.NewServer(handler)
	defer proxy.Close()

	resp, err := http.Get(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	ended := make(chan struct{})
	go func() {
		_, _ = bufio.NewReader(resp.Body).ReadByte()
		close(ended)
	}()
	select {
	case <-ended:
		t.Fatal("the stream ended before shutdown")
	case <-time.After(300 * time.Millisecond):
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("the forwarded stream outlived the proxy's shutdown")
	}
}

func TestProxyDashboardSettingsUseLocalActor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"owner_actor": "upstream-actor"})
	}))
	defer upstream.Close()

	cfg := bitwingconfig.Config{Profile: "remote", OwnerActor: "local-actor"}
	cfg.UpsertHTTPProfile("remote", upstream.URL, "")
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}
	server, err := newProxyServer(&serveOptions{addr: "127.0.0.1:43201", proxy: upstream.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Shutdown(context.Background())

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://localhost:43201/api/dashboard/settings", nil)
	server.(*proxyServer).srv.Handler.ServeHTTP(rec, req)
	var settings map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &settings); rec.Code != http.StatusOK || err != nil || settings["owner_actor"] != "local-actor" {
		t.Fatalf("status %d, body %s, want local-actor", rec.Code, rec.Body)
	}
}
