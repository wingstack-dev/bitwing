package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func extReq(t *testing.T, ts *httptest.Server, method, path, body string) (int, string) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, ts.URL+path, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, string(out)
}

func seedExt(t *testing.T, ticketID int64, ns, payload string) {
	t.Helper()
	ctx := context.Background()
	s, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = s.Close() }()
	if _, err := s.SetExt(ctx, ticketID, ns, []byte(payload)); err != nil {
		t.Fatalf("seed ext: %v", err)
	}
}

// Writing and clearing a namespace is CLI-only; the HTTP API keeps only the
// reads the dashboard makes, so these tests seed through the store.
func TestExtHandlers_ReadsStoredNamespaces(t *testing.T) {
	ts := newTestServer(t)
	seedExt(t, 1, "runner", `{"run_url":"http://localhost:4780/runs/91","lane":"builder"}`)

	code, body := extReq(t, ts, http.MethodGet, "/api/work/tickets/BW-1/ext", "")
	if code != http.StatusOK {
		t.Fatalf("list = %d, want 200: %s", code, body)
	}
	var fields []struct {
		Namespace string          `json:"namespace"`
		Data      json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(fields) != 1 || fields[0].Namespace != "runner" || !strings.Contains(string(fields[0].Data), `"lane":"builder"`) {
		t.Fatalf("list = %+v, want the stored runner payload", fields)
	}

	// perf: inlined so the dashboard needs one call, not one per consumer.
	_, body = extReq(t, ts, http.MethodGet, "/api/work/tickets/BW-1", "")
	var shown struct {
		Ext map[string]json.RawMessage `json:"ext"`
	}
	if err := json.Unmarshal([]byte(body), &shown); err != nil {
		t.Fatalf("decode ticket: %v", err)
	}
	if _, ok := shown.Ext["runner"]; !ok {
		t.Fatalf("ticket response carried no runner ext: %s", body)
	}
}

// No ext key at all, so the dashboard can tell "nobody wrote here" from
// "someone wrote something empty".
func TestExtHandlers_AbsentWhenUnset(t *testing.T) {
	ts := newTestServer(t)
	_, body := extReq(t, ts, http.MethodGet, "/api/work/tickets/BW-1", "")
	if strings.Contains(body, `"ext"`) {
		t.Fatalf("bare ticket served an ext key: %s", body)
	}
}

func TestExtHandlers_ListRejectsMissingTicket(t *testing.T) {
	ts := newTestServer(t)
	code, body := extReq(t, ts, http.MethodGet, "/api/work/tickets/BW-999/ext", "")
	if code != http.StatusNotFound {
		t.Fatalf("list on missing ticket = %d, want 404: %s", code, body)
	}
}
