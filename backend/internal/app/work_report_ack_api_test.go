package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

const apiTestReport = "## Summary\nshipped the endpoint\n## Done\nbuilt and tested it\n## Not done\nnone\n" +
	"## Follow-ups\nnone\n## Decisions and tradeoffs\nnone\n## Outbound Communications\nnone"

// Seeds three tickets: one done with a closing report, one done without one,
// and one still open.
func newReportAckServer(t *testing.T) *httptest.Server {
	t.Helper()
	db := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("BITWING_DB", db)

	ctx := context.Background()
	seed, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open seed store: %v", err)
	}
	done := "done"
	reported, _ := seed.CreateTicket(ctx, work.Ticket{Title: "done with report"})
	bare, _ := seed.CreateTicket(ctx, work.Ticket{Title: "done without report"})
	if _, err := seed.CreateTicket(ctx, work.Ticket{Title: "still open"}); err != nil {
		t.Fatalf("seed open ticket: %v", err)
	}
	for _, id := range []int64{reported.ID, bare.ID} {
		if _, err := seed.UpdateTicket(ctx, id, work.TicketUpdate{Status: &done}, "seed"); err != nil {
			t.Fatalf("move to done: %v", err)
		}
	}
	if _, err := seed.AddComment(ctx, reported.ID, "agent-birch", apiTestReport); err != nil {
		t.Fatalf("seed report comment: %v", err)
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

func TestTicketReportAPI(t *testing.T) {
	ts := newReportAckServer(t)

	var r work.TicketReport
	if code := getJSON(t, ts.URL+"/api/work/tickets/BW-1/report", &r); code != http.StatusOK {
		t.Fatalf("report status = %d, want 200", code)
	}
	if r.Ticket != "BW-1" || r.Author != "agent-birch" {
		t.Errorf("report = %+v, want BW-1 by agent-birch", r)
	}
	if r.CreatedAt.IsZero() {
		t.Error("report CreatedAt is zero")
	}
	if r.Sections[work.SecSummary] != "shipped the endpoint" || r.Sections[work.SecDone] != "built and tested it" {
		t.Errorf("report sections = %+v", r.Sections)
	}

	var errBody map[string]string
	if code := getJSON(t, ts.URL+"/api/work/tickets/BW-2/report", &errBody); code != http.StatusNotFound {
		t.Errorf("reportless ticket status = %d, want 404 (%v)", code, errBody)
	}
	if code := getJSON(t, ts.URL+"/api/work/tickets/BW-99/report", &errBody); code != http.StatusNotFound {
		t.Errorf("unknown ticket status = %d, want 404 (%v)", code, errBody)
	}
}

func TestAcknowledgeTicketsAPI(t *testing.T) {
	ts := newReportAckServer(t)

	var got map[string]int
	if code := postJSON(t, ts.URL+"/api/work/acks", map[string]any{"keys": []string{"BW-1", "BW-3"}}, &got); code != http.StatusOK {
		t.Fatalf("acks keys status = %d", code)
	}
	if got["acknowledged"] != 1 {
		t.Fatalf("keys acknowledged = %d, want 1 (BW-3 is not done)", got["acknowledged"])
	}

	if code := postJSON(t, ts.URL+"/api/work/acks", map[string]any{"all": true}, &got); code != http.StatusOK {
		t.Fatalf("acks all status = %d", code)
	}
	if got["acknowledged"] != 1 {
		t.Fatalf("all acknowledged = %d, want 1 (only BW-2 was left)", got["acknowledged"])
	}

	if code := postJSON(t, ts.URL+"/api/work/acks", map[string]any{"all": true}, &got); code != http.StatusOK || got["acknowledged"] != 0 {
		t.Errorf("repeat sweep = (%d, %d), want (200, 0)", code, got["acknowledged"])
	}

	var errBody map[string]string
	if code := postJSON(t, ts.URL+"/api/work/acks", map[string]any{}, &errBody); code != http.StatusBadRequest {
		t.Errorf("neither field: status = %d, want 400 (%v)", code, errBody)
	}
	if code := postJSON(t, ts.URL+"/api/work/acks", nil, &errBody); code != http.StatusBadRequest {
		t.Errorf("empty body: status = %d, want 400 (%v)", code, errBody)
	}
	if code := postJSON(t, ts.URL+"/api/work/acks", map[string]any{"all": true, "keys": []string{"BW-1"}}, &errBody); code != http.StatusBadRequest {
		t.Errorf("both fields: status = %d, want 400 (%v)", code, errBody)
	}
	if code := postJSON(t, ts.URL+"/api/work/acks", map[string]any{"keys": []string{"nonsense"}}, &errBody); code != http.StatusBadRequest {
		t.Errorf("bad key: status = %d, want 400 (%v)", code, errBody)
	}
}
