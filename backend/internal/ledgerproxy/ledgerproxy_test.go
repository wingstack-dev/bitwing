package ledgerproxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type seen struct {
	Path, Auth, Host string
}

func upstream(t *testing.T) (*httptest.Server, *seen) {
	t.Helper()
	got := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Path, got.Auth, got.Host = r.URL.Path, r.Header.Get("Authorization"), r.Host
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"from":"remote"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func proxyFor(t *testing.T, remote string) *httptest.Server {
	t.Helper()
	u, err := url.Parse(remote)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(Options{Remote: u, Token: "secret", Self: func() any { return map[string]int{"pid": 4242} }}))
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, rawURL string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func TestForwardedRequestsCarryTheTokenAndTheRemoteHost(t *testing.T) {
	remote, got := upstream(t)
	proxy := proxyFor(t, remote.URL)
	status, body := get(t, proxy.URL+"/api/work/tickets?limit=1")
	if status != http.StatusOK || body["from"] != "remote" {
		t.Fatalf("status %d body %v", status, body)
	}
	if got.Path != "/api/work/tickets" || got.Auth != "Bearer secret" {
		t.Fatalf("upstream saw path %q auth %q", got.Path, got.Auth)
	}
	if got.Host == "" || got.Host == proxy.Listener.Addr().String() {
		t.Fatalf("upstream saw host %q, want the remote's", got.Host)
	}
}

func TestVersionAndHealthDescribeTheProxyNotTheRemote(t *testing.T) {
	remote, got := upstream(t)
	proxy := proxyFor(t, remote.URL)
	if status, body := get(t, proxy.URL+"/version"); status != http.StatusOK || body["pid"] != float64(4242) {
		t.Fatalf("version: status %d body %v", status, body)
	}
	if status, body := get(t, proxy.URL+"/healthz"); status != http.StatusOK || body["status"] != "ok" {
		t.Fatalf("healthz: status %d body %v", status, body)
	}
	if got.Path != "" {
		t.Fatalf("supervisor probes reached the remote at %q", got.Path)
	}
}

func TestAnUnreachableRemoteIsReportedAsSuch(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	addr := dead.URL
	dead.Close()
	proxy := proxyFor(t, addr)
	status, body := get(t, proxy.URL+"/api/ledger")
	if status != http.StatusBadGateway || body["kind"] != "unreachable" {
		t.Fatalf("status %d body %v", status, body)
	}
}

func TestACallersAuthorizationNeverReachesTheRemote(t *testing.T) {
	remote, got := upstream(t)
	u, err := url.Parse(remote.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "secret"} {
		proxy := httptest.NewServer(Handler(Options{Remote: u, Token: token, Self: func() any { return nil }}))
		req, _ := http.NewRequest(http.MethodGet, proxy.URL+"/api/ledger", nil)
		req.Header.Set("Authorization", "Bearer attacker")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		proxy.Close()
		want := ""
		if token != "" {
			want = "Bearer " + token
		}
		if got.Auth != want {
			t.Fatalf("token %q: upstream saw %q, want %q", token, got.Auth, want)
		}
	}
}

func TestStreamedBodyOverLimitReturns413(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	defer remote.Close()
	target, err := url.Parse(remote.URL)
	if err != nil {
		t.Fatal(err)
	}
	handler := Handler(Options{Remote: target})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		handler.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	req, err := http.NewRequest(http.MethodPost, proxy.URL+"/api/work/tickets", io.NopCloser(strings.NewReader(strings.Repeat("x", (1<<20)+1))))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413", resp.StatusCode)
	}
}
