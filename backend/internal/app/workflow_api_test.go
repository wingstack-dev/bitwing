package app

import (
	"context"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// publishWorkflow seeds a workflow through the store: the workflow HTTP routes
// are gone, and publishing is CLI-only and reads SQLite directly. The tests
// here pin the kept ticket routes' projection of a workflow's terminal
// metadata.
func publishWorkflow(t *testing.T, def work.WorkflowDefinition) work.WorkflowDefinition {
	t.Helper()
	ctx := context.Background()
	s, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = s.Close() }()
	published, err := s.PutWorkflow(ctx, def)
	if err != nil {
		t.Fatalf("publish workflow: %v", err)
	}
	return published
}

func TestWorkflowDefaultListUsesPinnedTerminalMetadata(t *testing.T) {
	ts := newTestServer(t)
	custom := work.WorkflowDefinition{
		Key: "api-name-collisions", InitialState: work.StatusDone,
		States: []work.WorkflowState{
			{Name: work.StatusDone, Label: "Needs packaging", Order: 10, Queue: "next", Turn: work.TurnAgent},
			{Name: work.StatusCancelled, Label: "Needs retry", Order: 20, Queue: "next", Turn: work.TurnAgent},
			{Name: "released", Label: "Released", Order: 30, Terminal: true},
		},
	}
	publishWorkflow(t, custom)
	for _, state := range []string{work.StatusDone, work.StatusCancelled, "released"} {
		var ticket work.Ticket
		if code := postJSON(t, ts.URL+"/api/work/tickets", map[string]any{
			"title": "custom " + state, "workflow_key": custom.Key, "workflow_state": state,
		}, &ticket); code != 201 {
			t.Fatalf("create %s ticket status = %d", state, code)
		}
	}
	var page work.TicketPage
	if code := getJSON(t, ts.URL+"/api/work/tickets", &page); code != 200 {
		t.Fatalf("default ticket list status = %d", code)
	}
	seen := map[string]bool{}
	for _, ticket := range page.Tickets {
		seen[ticket.Title] = true
	}
	if !seen["custom "+work.StatusDone] || !seen["custom "+work.StatusCancelled] || seen["custom released"] {
		t.Fatalf("default API list = %+v", page.Tickets)
	}
}

func TestWorkflowSummaryUsesPinnedTerminalMetadata(t *testing.T) {
	ts := newTestServer(t)
	custom := work.WorkflowDefinition{
		Key: "api-summary-collisions", InitialState: work.StatusDone,
		States: []work.WorkflowState{
			{Name: work.StatusDone, Label: "Active done", Order: 10, Queue: "next", Turn: work.TurnAgent},
			{Name: work.StatusCancelled, Label: "Active cancelled", Order: 20, Queue: "next", Turn: work.TurnAgent},
			{Name: "released", Label: "Released", Order: 30, Terminal: true},
		},
	}
	publishWorkflow(t, custom)
	for _, state := range []string{work.StatusDone, work.StatusCancelled, "released"} {
		var ticket work.Ticket
		if code := postJSON(t, ts.URL+"/api/work/tickets", map[string]any{
			"title": "summary " + state, "priority": "P0", "workflow_key": custom.Key, "workflow_state": state,
		}, &ticket); code != 201 {
			t.Fatalf("create %s ticket status = %d", state, code)
		}
	}
	var summary struct {
		Counts     map[string]int `json:"counts"`
		Open       int            `json:"open"`
		DoneLast7d int            `json:"done_last_7d"`
		Urgent     []work.Ticket  `json:"urgent"`
		RecentDone []work.Ticket  `json:"recent_done"`
	}
	if code := getJSON(t, ts.URL+"/api/work/summary", &summary); code != 200 {
		t.Fatalf("summary status = %d", code)
	}
	if summary.Open != 3 || summary.DoneLast7d != 0 || len(summary.RecentDone) != 0 {
		t.Fatalf("summary terminal projection = %+v", summary)
	}
	urgent := map[string]bool{}
	for _, ticket := range summary.Urgent {
		urgent[ticket.Title] = true
	}
	if !urgent["summary "+work.StatusDone] || !urgent["summary "+work.StatusCancelled] || urgent["summary released"] {
		t.Fatalf("summary urgent = %+v", summary.Urgent)
	}
}
