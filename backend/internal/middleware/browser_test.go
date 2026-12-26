package middleware

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrowserGuardWithoutDashboard(t *testing.T) {
	handler := BrowserGuard("127.0.0.1:3201", "", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		origin string
		status int
	}{
		{"", http.StatusNoContent},
		{"http://localhost:3201", http.StatusNoContent},
		{"http://localhost:3200", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://localhost:3201/api/work/tickets", nil)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("Origin %q: status = %d, want %d", tc.origin, rec.Code, tc.status)
		}
	}
}

func TestBrowserGuardCapsChunkedBodies(t *testing.T) {
	for _, size := range []int{1 << 20, 1<<20 + 1} {
		raw := fmt.Sprintf("POST / HTTP/1.1\r\nHost: localhost:3201\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n0\r\n\r\n", size, strings.Repeat("x", size))
		req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw)))
		if err != nil {
			t.Fatal(err)
		}
		var read int
		var readErr error
		handler := BrowserGuard("127.0.0.1:3201", "", http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			read, readErr = len(body), err
		}))
		handler.ServeHTTP(httptest.NewRecorder(), req)
		_ = req.Body.Close()
		if size == 1<<20 && (read != size || readErr != nil) {
			t.Errorf("limit-sized chunked body: read %d, err %v", read, readErr)
		}
		var limitErr *http.MaxBytesError
		if size > 1<<20 && (read != 1<<20 || !errors.As(readErr, &limitErr)) {
			t.Errorf("oversized chunked body: read %d, err %v", read, readErr)
		}
	}
}

func TestBrowserGuardUsesActualPortForEphemeralListeners(t *testing.T) {
	srv := httptest.NewServer(BrowserGuard("127.0.0.1:0", "", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	defer srv.Close()
	for _, host := range []string{srv.Listener.Addr().String(), "localhost:0", "localhost:3201"} {
		req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		want := http.StatusForbidden
		if host == srv.Listener.Addr().String() {
			want = http.StatusNoContent
		}
		if resp.StatusCode != want {
			t.Errorf("Host %s: status = %d, want %d", host, resp.StatusCode, want)
		}
	}
}
