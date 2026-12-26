package main

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/app"
	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func rawBrowserRequest(t *testing.T, handler http.Handler, method, host, headers, body string) int {
	t.Helper()
	return rawBrowserRequestTo(t, handler, "/api/work/tickets", method, host, headers, body)
}

func rawBrowserRequestTo(t *testing.T, handler http.Handler, path, method, host, headers, body string) int {
	t.Helper()
	raw := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: %s\r\nContent-Type: text/plain\r\nContent-Length: %d\r\n%s\r\n%s", method, path, host, len(body), headers, body)
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = req.Body.Close() }()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response.Code
}

func TestBrowserRequestsAtAPIAndProxy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BITWING_LEDGER_TOKEN", "test-secret")
	const dashboardPort = "43210"
	for _, proxy := range []bool{false, true} {
		t.Run(fmt.Sprintf("proxy=%t", proxy), func(t *testing.T) {
			cfg := config.Config{HTTPAddr: "127.0.0.1:3201", DashboardPort: dashboardPort, DatabasePath: filepath.Join(t.TempDir(), "ledger.db")}
			if proxy {
				cfg.HTTPAddr, cfg.APIToken = ":0", "test-secret"
				cfg.DashboardPort = "3200"
			}
			server, err := app.NewServer(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
			handler := server.Handler()
			if proxy {
				upstream := httptest.NewServer(handler)
				t.Cleanup(upstream.Close)
				p, err := newProxyServer(&serveOptions{addr: "127.0.0.1:3201", uiPort: dashboardPort, proxy: upstream.URL})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
				handler = p.(*proxyServer).srv.Handler
			}
			for _, tc := range []struct {
				name, method, host, headers string
				want                        int
			}{
				{"CLI", "POST", "127.0.0.1:3201", "", 201},
				{"dashboard", "POST", "localhost:3201", "Origin: http://localhost:" + dashboardPort + "\r\nSec-Fetch-Site: same-origin\r\n", 201},
				{"custom dashboard port", "POST", "127.0.0.1:3201", "Origin: http://127.0.0.1:" + dashboardPort + "\r\n", 201},
				{"IPv6 dashboard", "POST", "[::1]:3201", "Origin: http://[::1]:" + dashboardPort + "\r\n", 201},
				{"same origin", "POST", "localhost:3201", "Origin: http://localhost:3201\r\n", 201},
				{"unconfigured dashboard port", "POST", "localhost:3201", "Origin: http://localhost:3200\r\nSec-Fetch-Site: same-site\r\n", 403},
				{"other local page", "POST", "127.0.0.1:3201", "Origin: http://127.0.0.1:3500\r\n", 403},
				{"multiple origins", "POST", "localhost:3201", "Origin: http://localhost:3201\r\nOrigin: http://localhost:3500\r\n", 403},
				{"foreign origin", "POST", "127.0.0.1:3201", "Origin: https://evil.example\r\n", 403},
				{"opaque origin", "POST", "127.0.0.1:3201", "Origin: null\r\n", 403},
				{"malformed origin", "POST", "127.0.0.1:3201", "Origin: http://localhost:3200@evil.example\r\n", 403},
				{"origin path", "POST", "127.0.0.1:3201", "Origin: http://localhost:3200/path\r\n", 403},
				{"origin scheme", "POST", "127.0.0.1:3201", "Origin: ftp://localhost:3200\r\n", 403},
				{"fetch metadata", "POST", "127.0.0.1:3201", "Sec-Fetch-Site: cross-site\r\n", 403},
				{"fetch metadata overrides loopback origin", "POST", "127.0.0.1:3201", "Origin: http://localhost:" + dashboardPort + "\r\nSec-Fetch-Site: cross-site\r\n", 403},
				{"origin overrides fetch metadata", "POST", "127.0.0.1:3201", "Origin: https://evil.example\r\nSec-Fetch-Site: same-origin\r\n", 403},
				{"cross-site PATCH", "PATCH", "127.0.0.1:3201", "Sec-Fetch-Site: cross-site\r\n", 403},
				{"cross-site DELETE", "DELETE", "127.0.0.1:3201", "Origin: https://evil.example\r\n", 403},
				{"rebinding read", "GET", "evil.example:3201", "", 403},
				{"rebinding write", "POST", "evil.example:3201", "Origin: http://evil.example:3201\r\n", 403},
				{"forwarded host spoof", "GET", "evil.example:3201", "X-Forwarded-Host: localhost:3201\r\n", 403},
				{"wrong port", "GET", "localhost:9999", "", 403},
				{"missing port", "GET", "localhost", "", 403},
				{"loopback suffix", "GET", "localhost.evil.example:3201", "", 403},
				{"external address", "GET", "192.0.2.10:3201", "", 403},
				{"local read", "GET", "localhost:3201", "Origin: https://evil.example\r\n", 200},
			} {
				t.Run(tc.name, func(t *testing.T) {
					if got := rawBrowserRequest(t, handler, tc.method, tc.host, tc.headers, `{"title":"browser guard test"}`); got != tc.want {
						t.Errorf("status = %d, want %d", got, tc.want)
					}
				})
			}
			for _, headers := range []string{"", "Origin: https://evil.example\r\n", "Sec-Fetch-Site: cross-site\r\n"} {
				want := http.StatusForbidden
				if headers == "" {
					want = http.StatusOK
				}
				if got := rawBrowserRequestTo(t, handler, "/api/operations/CreateTicket", "POST", "localhost:3201", headers, `{"draft":{"title":"ledger client"}}`); got != want {
					t.Errorf("ledger headers %q: status = %d, want %d", headers, got, want)
				}
			}
			if got := rawBrowserRequest(t, handler, "POST", "localhost:3201", "", `{"title":"`+strings.Repeat("x", 1<<20)+`"}`); got != http.StatusRequestEntityTooLarge {
				t.Errorf("oversized body: status = %d, want 413", got)
			}
			store, err := work.OpenReadOnly(context.Background(), cfg.DatabasePath)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			tickets, err := store.ListTickets(context.Background(), work.TicketFilter{})
			if err != nil || len(tickets) != 6 {
				t.Errorf("persisted %d tickets, want only the six allowed writes (err %v)", len(tickets), err)
			}
		})
	}
}

func TestBrowserGuardPreservesRemoteClients(t *testing.T) {
	server, err := app.NewServer(context.Background(), config.Config{HTTPAddr: "192.0.2.10:3201", DatabasePath: filepath.Join(t.TempDir(), "ledger.db"), APIToken: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
	for _, host := range []string{"192.0.2.10:3201", "desktop:3201", "desktop.example:3201"} {
		if got := rawBrowserRequest(t, server.Handler(), "POST", host, "Authorization: Bearer test-secret\r\n", `{"title":"remote CLI"}`); got != 201 {
			t.Errorf("remote host %s: status = %d, want 201", host, got)
		}
		if got := rawBrowserRequest(t, server.Handler(), "POST", host, "Authorization: Bearer test-secret\r\nOrigin: http://"+host+"\r\n", `{"title":"same origin"}`); got != 201 {
			t.Errorf("same origin %s: status = %d, want 201", host, got)
		}
	}
	if got := rawBrowserRequest(t, server.Handler(), "POST", "192.0.2.10:3201", "", `{"title":"no token"}`); got != 401 {
		t.Errorf("anonymous remote write: status = %d, want 401", got)
	}
	if got := rawBrowserRequest(t, server.Handler(), "POST", "192.0.2.10:3201", "Authorization: Bearer test-secret\r\nOrigin: https://evil.example\r\n", `{"title":"foreign origin"}`); got != 403 {
		t.Errorf("authenticated cross-site write: status = %d, want 403", got)
	}
}
