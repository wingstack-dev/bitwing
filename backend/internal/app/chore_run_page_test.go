package app

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func seedChorePageAPI(t *testing.T) *httptest.Server {
	t.Helper()
	ts := newTestServer(t)
	s, err := work.Open(t.Context(), work.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := s.AddChore(t.Context(), work.Chore{Name: "history", Prompt: "standing prompt", Executor: "codex", Cadence: "1d", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddChore(t.Context(), work.Chore{Name: "empty", Prompt: "empty history", Executor: "codex", Cadence: "1d", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", work.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	_, err = db.Exec(`WITH RECURSIVE n(x) AS(SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<125)
 INSERT INTO chore_runs(chore_name,status,holder,executor,cadence,prompt,contract_json,report,reason,started_at,completed_at)
 SELECT name,CASE WHEN x%2=0 THEN 'failed' ELSE 'could_not_run' END,'fixture',executor,cadence,'historical prompt',contract_json,'historical report','historical reason','2026-09-01T00:00:00Z','2026-09-01T00:00:01Z' FROM chores,n WHERE name='history'`)
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.ClaimChore(t.Context(), "history", "outcome-fixture")
	if err != nil {
		t.Fatal(err)
	}
	discovery, err := s.DescribeChoreOutcome(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	envelope := discovery.Envelope
	envelope.IdempotencyKey = "browser-fixture"
	envelope.Outcome = work.ChoreRunFailed
	envelope.Attempt = run.Contract.Retry.MaxAttempts
	envelope.Reason = "delivered failure reason"
	envelope.Report = "delivered failure report"
	if _, err := s.DeliverChoreOutcome(t.Context(), envelope); err != nil {
		t.Fatal(err)
	}
	return ts
}

func TestChoreRunPageHTTPAndOnDemandDetails(t *testing.T) {
	ts := seedChorePageAPI(t)
	var page work.ChoreRunPage
	if code := getJSON(t, ts.URL+"/api/work/chore-runs?chore=history", &page); code != 200 {
		t.Fatal(code)
	}
	if page.Total != 126 || len(page.Runs) != 50 || page.Pages != 3 {
		t.Fatalf("page=%+v", page)
	}
	var detail work.ChoreOutcomeDiscovery
	if code := getJSON(t, ts.URL+"/api/work/chore-runs/126/outcome", &detail); code != 200 {
		t.Fatal(code)
	}
	if detail.Run.Report != "delivered failure report" || detail.Run.Reason != "delivered failure reason" {
		t.Fatalf("detail=%+v", detail.Run)
	}
	var outcomes []work.ChoreOutcomeDelivery
	if code := getJSON(t, ts.URL+"/api/work/chore-outcomes?run=126", &outcomes); code != 200 {
		t.Fatal(code)
	}
	if len(outcomes) != 1 || outcomes[0].Envelope.Report != "delivered failure report" {
		t.Fatal("accepted envelope missing")
	}
	if code := getJSON(t, ts.URL+"/api/work/chore-runs/125/outcome", &detail); code != 200 {
		t.Fatal(code)
	}
	if detail.Run.Status != work.ChoreRunCouldNotRun || detail.Run.Report != "historical report" || detail.Run.Reason != "historical reason" {
		t.Fatal("historical failure detail missing")
	}
	for _, query := range []string{"limit=0", "limit=201", "page=bad", "page=-1", "snapshot=-1", "snapshot=nope", "unknown=1"} {
		var body map[string]any
		if code := getJSON(t, ts.URL+"/api/work/chore-runs?"+query, &body); code != http.StatusBadRequest {
			t.Fatalf("%s=%d", query, code)
		}
	}
	for _, name := range []string{"missing", "empty", "history"} {
		var empty work.ChoreRunPage
		query := "?chore=" + name
		if name == "history" {
			query += "&page=999"
		}
		if code := getJSON(t, ts.URL+"/api/work/chore-runs"+query, &empty); code != 200 {
			t.Fatal(code)
		}
		if name != "history" && empty.Total != 0 {
			t.Fatal("unknown chore not empty")
		}
		if name == "history" && empty.Page != 3 {
			t.Fatal("page did not clamp")
		}
	}
}
