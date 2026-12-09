package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// newFindingServer seeds a fresh database with one open finding, reported by
// enough consecutive runs to have earned a ticket.
func newFindingServer(t *testing.T) *httptest.Server {
	t.Helper()
	db := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("BITWING_DB", db)

	ctx := context.Background()
	seed, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open seed store: %v", err)
	}
	for range work.SustainRuns {
		if _, err := seed.RecordFindings(ctx, "security-review", []work.FindingInput{
			{Fingerprint: "fp-1", Severity: work.SeverityHigh, Title: "hardcoded secret", Detail: "token in source"},
		}); err != nil {
			t.Fatalf("seed finding: %v", err)
		}
	}
	if err := seed.Close(); err != nil {
		t.Fatalf("close seed store: %v", err)
	}

	srv, err := NewServer(ctx, config.Config{HTTPAddr: ":0", DatabasePath: db})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv.buildRouter())
	t.Cleanup(ts.Close)
	return ts
}

func postJSON(t *testing.T, url string, payload, out any) int {
	t.Helper()
	var buf bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&buf).Encode(payload); err != nil {
			t.Fatalf("encode payload: %v", err)
		}
	}
	resp, err := http.Post(url, "application/json", &buf)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("decode %s: %v", url, err)
		}
	}
	return resp.StatusCode
}

func TestFindingListAPI(t *testing.T) {
	ts := newFindingServer(t)

	var findings []work.Finding
	if code := getJSON(t, ts.URL+"/api/work/findings", &findings); code != http.StatusOK {
		t.Fatalf("list findings status = %d", code)
	}
	if len(findings) != 1 || findings[0].Title != "hardcoded secret" || findings[0].Status != work.FindingOpen {
		t.Fatalf("findings = %+v", findings)
	}

	if code := getJSON(t, ts.URL+"/api/work/findings?status=promoted", &findings); code != http.StatusOK {
		t.Fatalf("filtered list status = %d", code)
	}
	if len(findings) != 0 {
		t.Errorf("status=promoted returned %d findings, want 0", len(findings))
	}
	if code := getJSON(t, ts.URL+"/api/work/findings?q=hardcoded&limit=1", &findings); code != http.StatusOK || len(findings) != 1 {
		t.Fatalf("searched bounded list status = %d, findings = %+v", code, findings)
	}
	if code := getJSON(t, ts.URL+"/api/work/findings?all=1&limit=1&offset=1", &findings); code != http.StatusOK || len(findings) != 0 {
		t.Fatalf("offset list status = %d, findings = %+v", code, findings)
	}
	if code := getJSON(t, ts.URL+"/api/work/findings?all=1&offset=1", &findings); code != http.StatusOK || len(findings) != 0 {
		t.Fatalf("unbounded offset list status = %d, findings = %+v", code, findings)
	}
	var body map[string]string
	for _, query := range []string{"limit=0", "limit=1001", "offset=-1", "ticket=garbage", "ticket=-", "after_id=1", "after_severity=high", "after_severity=nope&after_id=1", "unknown=1"} {
		if code := getJSON(t, ts.URL+"/api/work/findings?"+query, &body); code != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400", query, code)
		}
	}
	var facets map[string][]work.FindingFacetCount
	if code := getJSON(t, ts.URL+"/api/work/findings/facets", &facets); code != http.StatusOK {
		t.Fatalf("finding facets status = %d", code)
	}
	if len(facets["kind"]) != 1 || facets["kind"][0].Value != "check" || facets["kind"][0].Count != 1 {
		t.Fatalf("finding facets = %+v", facets)
	}
}

func TestFindingGetAPI(t *testing.T) {
	ts := newFindingServer(t)

	var fnd work.Finding
	if code := getJSON(t, ts.URL+"/api/work/findings/1", &fnd); code != http.StatusOK {
		t.Fatalf("get finding status = %d", code)
	}
	if fnd.Source != "security-review" || fnd.Detail != "token in source" {
		t.Errorf("finding = %+v", fnd)
	}

	var missing map[string]string
	if code := getJSON(t, ts.URL+"/api/work/findings/999", &missing); code != http.StatusNotFound {
		t.Errorf("missing finding status = %d, want 404", code)
	}
}

func TestAddFindingNamingAMissingTicketIsNotFound(t *testing.T) {
	ts := newFindingServer(t)

	var out map[string]string
	code := postJSON(t, ts.URL+"/api/work/findings", map[string]any{
		"kind": "friction", "message": "a note", "ticket": "BW-424242",
	}, &out)
	if code != http.StatusNotFound {
		t.Errorf("adding a finding against a missing ticket = %d, want 404", code)
	}
}

func TestFindingWriteRoutesAnswerAMissingFindingWithNotFound(t *testing.T) {
	ts := newFindingServer(t)

	var body map[string]string
	if code := postJSON(t, ts.URL+"/api/work/findings/4242/promote", map[string]any{}, &body); code != http.StatusNotFound {
		t.Errorf("promoting a missing finding = %d, want 404", code)
	}
	if code := postJSON(t, ts.URL+"/api/work/findings/4242/dismiss", map[string]string{"reason": "stale"}, &body); code != http.StatusNotFound {
		t.Errorf("dismissing a missing finding = %d, want 404", code)
	}
}

func TestFindingPromoteAPI(t *testing.T) {
	ts := newFindingServer(t)

	var promoted struct {
		Finding work.Finding `json:"finding"`
		Ticket  work.Ticket  `json:"ticket"`
	}
	if code := postJSON(t, ts.URL+"/api/work/findings/1/promote", map[string]string{}, &promoted); code != http.StatusOK {
		t.Fatalf("promote status = %d", code)
	}
	if promoted.Finding.Status != work.FindingPromoted {
		t.Errorf("finding status = %q, want promoted", promoted.Finding.Status)
	}
	if promoted.Ticket.Key == "" || promoted.Ticket.Priority != "P1" {
		t.Errorf("minted ticket = %+v, want a P1 from high severity", promoted.Ticket)
	}
	if promoted.Finding.TicketKey != promoted.Ticket.Key {
		t.Errorf("finding links %q but ticket is %q", promoted.Finding.TicketKey, promoted.Ticket.Key)
	}

	var errBody map[string]string
	if code := postJSON(t, ts.URL+"/api/work/findings/1/promote", map[string]string{}, &errBody); code != http.StatusBadRequest {
		t.Errorf("double promote status = %d, want 400", code)
	}
}

func TestPromoteAPIRefusesASampleUnlessForced(t *testing.T) {
	ts := newFindingServer(t)

	if _, err := seedRun(t, work.RunReport{Source: "ui-perf", Findings: []work.FindingInput{
		{Fingerprint: "lcp:/search", Severity: work.SeverityHigh, Title: "over budget"},
	}}); err != nil {
		t.Fatalf("seed sample: %v", err)
	}
	var errBody map[string]string
	code := postJSON(t, ts.URL+"/api/work/findings/2/promote", map[string]any{}, &errBody)
	if code != http.StatusBadRequest {
		t.Fatalf("promote status = %d, want 400 for an unsustained breach", code)
	}
	if !strings.Contains(errBody["error"], "sustain 1/3") {
		t.Errorf("error = %q, want it to name the distance to the threshold", errBody["error"])
	}

	var promoted struct {
		Ticket work.Ticket `json:"ticket"`
	}
	if code := postJSON(t, ts.URL+"/api/work/findings/2/promote",
		map[string]any{"force": true}, &promoted); code != http.StatusOK {
		t.Fatalf("forced promote status = %d", code)
	}
	if promoted.Ticket.Key == "" {
		t.Error("forced promote minted no ticket")
	}
}

func TestCheckSourcesAPIReportsACheckThatCannotRun(t *testing.T) {
	ts := newFindingServer(t)
	for range work.SustainRuns {
		if _, err := seedRun(t, work.RunReport{
			Source: "vault-sweep", Outcome: work.CheckCouldNotRun,
			Reason: "no such file: /old/path.sh",
		}); err != nil {
			t.Fatalf("seed blind run: %v", err)
		}
	}

	var sources []work.CheckSource
	if code := getJSON(t, ts.URL+"/api/work/checks", &sources); code != http.StatusOK {
		t.Fatalf("list checks status = %d", code)
	}
	var got work.CheckSource
	for _, c := range sources {
		if c.Source == "vault-sweep" {
			got = c
		}
	}
	if got.Outcome != work.CheckCouldNotRun || got.BlindRuns != work.SustainRuns {
		t.Fatalf("vault-sweep = %+v, want a blind streak", got)
	}
	if !strings.Contains(got.Reason, "/old/path.sh") {
		t.Errorf("reason = %q, want the cause carried to the page", got.Reason)
	}

	var findings []work.Finding
	if code := getJSON(t, ts.URL+"/api/work/findings", &findings); code != http.StatusOK {
		t.Fatalf("list findings status = %d", code)
	}
	if len(findings) != 2 {
		t.Errorf("findings = %+v, want the seeded breach plus the harness finding", findings)
	}
}

// seedRun applies one check run directly to the server's database.
func seedRun(t *testing.T, report work.RunReport) (work.RecordResult, error) {
	t.Helper()
	ctx := context.Background()
	s, err := work.Open(ctx, work.DBPath())
	if err != nil {
		return work.RecordResult{}, err
	}
	defer func() { _ = s.Close() }()
	return s.RecordRun(ctx, report)
}

func TestFindingDismissAPI(t *testing.T) {
	ts := newFindingServer(t)

	var fnd work.Finding
	if code := postJSON(t, ts.URL+"/api/work/findings/1/dismiss",
		map[string]string{"reason": "test fixture, not a real secret"}, &fnd); code != http.StatusOK {
		t.Fatalf("dismiss status = %d", code)
	}
	if fnd.Status != work.FindingWontFix || fnd.DismissReason == "" {
		t.Errorf("dismissed finding = %+v", fnd)
	}

	var errBody map[string]string
	if code := postJSON(t, ts.URL+"/api/work/findings/1/dismiss", map[string]string{}, &errBody); code != http.StatusBadRequest {
		t.Errorf("dismiss without reason status = %d, want 400", code)
	}
}

func TestFindingAddAPIAndFilters(t *testing.T) {
	ts := newFindingServer(t)

	var fnd work.Finding
	if code := postJSON(t, ts.URL+"/api/work/findings", map[string]any{
		"kind": "security", "message": "token echoed in log\nseen during BW review",
		"labels": []string{"auth", "logs"}, "repo": "bitwing", "source": "session-retry",
	}, &fnd); code != http.StatusOK {
		t.Fatalf("add finding status = %d", code)
	}
	if fnd.Kind != "security" || fnd.Title != "token echoed in log" || len(fnd.Labels) != 2 {
		t.Fatalf("added finding = %+v", fnd)
	}

	var findings []work.Finding
	if code := getJSON(t, ts.URL+"/api/work/findings?kind=security&label=auth&repo=bitwing&source=session-retry", &findings); code != http.StatusOK {
		t.Fatalf("filtered list status = %d", code)
	}
	if len(findings) != 1 || findings[0].ID != fnd.ID {
		t.Errorf("kind/label/repo/source filter = %+v, want the added finding", findings)
	}
	if code := getJSON(t, ts.URL+"/api/work/findings?kind=security&label=payments", &findings); code != http.StatusOK {
		t.Fatalf("filtered list status = %d", code)
	}
	if len(findings) != 0 {
		t.Errorf("label=payments returned %d findings, want 0", len(findings))
	}

	var errBody map[string]string
	if code := postJSON(t, ts.URL+"/api/work/findings", map[string]any{"message": "x"}, &errBody); code != http.StatusBadRequest {
		t.Errorf("add without kind status = %d, want 400", code)
	}
}

func TestFindingFacetsReturnEmptyArraysOnEmptyLedger(t *testing.T) {
	ctx := context.Background()
	srv, err := NewServer(ctx, config.Config{
		HTTPAddr:     "127.0.0.1:43201",
		DatabasePath: filepath.Join(t.TempDir(), "ledger.db"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown(ctx)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost:43201/api/work/findings/facets", nil))
	var facets map[string][]work.FindingFacetCount
	if err := json.Unmarshal(rec.Body.Bytes(), &facets); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("status %d, response %s", rec.Code, rec.Body)
	}
	for _, key := range []string{"kind", "severity", "status", "repo", "source", "label"} {
		if facets[key] == nil || len(facets[key]) != 0 {
			t.Errorf("facet %s = %#v, want an empty array", key, facets[key])
		}
	}
}
