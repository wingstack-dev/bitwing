package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/docs"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// newChoreServer seeds a fresh database with one enabled chore (never run, so
// due) and one disabled chore.
func newChoreServer(t *testing.T) *httptest.Server {
	t.Helper()
	db := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("BITWING_DB", db)

	ctx := context.Background()
	seed, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open seed store: %v", err)
	}
	for _, c := range []work.Chore{
		{Name: "deps-freshness", Executor: "agent-birch", Cadence: "7d", Prompt: "check for stale deps", Enabled: true},
		{Name: "off-chore", Executor: "agent-cedar", Cadence: "1d", Prompt: "a paused chore", Enabled: false},
	} {
		if _, err := seed.AddChore(ctx, c); err != nil {
			t.Fatalf("seed chore %s: %v", c.Name, err)
		}
	}
	if _, err := seed.AddChore(ctx, work.Chore{
		Name: "event-only", Executor: "codex", Prompt: "inspect an incoming event", Enabled: true,
		Contract: work.ChoreContract{
			Version:  work.ChoreContractVersion,
			Schedule: work.ChoreSchedule{Kind: work.ChoreScheduleEvent, Expression: "sentry.issue"},
			Executor: work.ChoreExecutorPolicy{Eligible: []string{"codex"}, Preferred: "codex"},
		},
	}); err != nil {
		t.Fatalf("seed event chore: %v", err)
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

func TestChoreDefinitionDueAPI(t *testing.T) {
	ts := newChoreServer(t)

	var chores []work.Chore
	if code := getJSON(t, ts.URL+"/api/work/chore-definitions?due=1", &chores); code != http.StatusOK {
		t.Fatalf("due list status = %d", code)
	}
	if len(chores) != 1 || chores[0].Name != "deps-freshness" {
		t.Errorf("due chores = %+v, want only deps-freshness", chores)
	}
}

func TestChoreToggleAPI(t *testing.T) {
	ts := newChoreServer(t)

	var c work.Chore
	if code := postJSON(t, ts.URL+"/api/work/chore-definitions/off-chore/toggle",
		map[string]bool{"enabled": true}, &c); code != http.StatusOK {
		t.Fatalf("toggle chore status = %d", code)
	}
	if !c.Enabled {
		t.Errorf("toggled chore still disabled: %+v", c)
	}

	var due []work.Chore
	if code := getJSON(t, ts.URL+"/api/work/chore-definitions?due=1&executor=agent-cedar", &due); code != http.StatusOK {
		t.Fatalf("due list status = %d", code)
	}
	if len(due) != 1 || due[0].Name != "off-chore" {
		t.Errorf("due after enable = %+v, want off-chore", due)
	}

	if code := postJSON(t, ts.URL+"/api/work/chore-definitions/event-only/toggle",
		map[string]bool{"enabled": false}, &c); code != http.StatusOK {
		t.Fatalf("toggle event chore status = %d", code)
	}
	if c.Enabled || c.Cadence != "" {
		t.Errorf("toggled event chore = %+v, want disabled with no interval cadence", c)
	}

	var missing map[string]string
	if code := postJSON(t, ts.URL+"/api/work/chore-definitions/nope/toggle",
		map[string]bool{"enabled": true}, &missing); code != http.StatusNotFound {
		t.Errorf("toggle missing chore status = %d, want 404", code)
	}
}

func TestChoreRoutesAnswerAMissingChoreOrRunWithNotFound(t *testing.T) {
	ts := newChoreServer(t)

	var body map[string]string
	if code := postJSON(t, ts.URL+"/api/work/chore-definitions/nope/claim",
		map[string]string{"holder": "agent"}, &body); code != http.StatusNotFound {
		t.Errorf("claiming a missing chore = %d, want 404", code)
	}
	if code := getJSON(t, ts.URL+"/api/work/chore-runs/4242/outcome", &body); code != http.StatusNotFound {
		t.Errorf("describing a missing run = %d, want 404", code)
	}
	if code := postJSON(t, ts.URL+"/api/work/chore-runs/4242/deliver",
		map[string]any{"version": work.ChoreOutcomeEnvelopeVersion, "run_id": 4242}, &body); code != http.StatusNotFound {
		t.Errorf("delivering to a missing run = %d, want 404", code)
	}
}

// failOneScheduledChore drives one chore through its whole retry policy without
// a real executor, leaving it exhausted and escalation-due.
func failOneScheduledChore(t *testing.T, name, reason string) {
	t.Helper()
	ctx := context.Background()
	s, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = s.Close() }()
	at := time.Now().UTC()
	for {
		result, err := s.ClaimNextScheduledChore(ctx, "test-adapter", "test", work.DefaultChoreSchedulerStaleAfter, at)
		if err != nil {
			t.Fatalf("scheduler tick: %v", err)
		}
		if result.Claim == nil || result.Claim.Run.Chore != name {
			t.Fatalf("scheduler did not claim %s: %+v", name, result)
		}
		if result.Claim.Attempt < result.Claim.MaxAttempts {
			if _, err := s.FailScheduledChore(ctx, result.Claim.Run.ID, "test-adapter", reason, at); err != nil {
				t.Fatalf("release failed attempt: %v", err)
			}
			at = at.Add(time.Hour)
			continue
		}
		discovery, err := s.DescribeChoreOutcome(ctx, result.Claim.Run.ID)
		if err != nil {
			t.Fatalf("describe outcome: %v", err)
		}
		envelope := discovery.Envelope
		envelope.IdempotencyKey = name + "/terminal"
		envelope.Outcome = work.ChoreRunCouldNotRun
		envelope.Reason = reason
		if _, err := s.DeliverChoreOutcome(ctx, envelope); err != nil {
			t.Fatalf("deliver terminal failure: %v", err)
		}
		return
	}
}

func TestChoreDefinitionListSeparatesLastAttemptFromLastDelivery(t *testing.T) {
	ts := newChoreServer(t)
	failOneScheduledChore(t, "deps-freshness", "command_failed")

	var chores []work.Chore
	if code := getJSON(t, ts.URL+"/api/work/chore-definitions?executor=agent-birch", &chores); code != http.StatusOK {
		t.Fatalf("list chore definitions status = %d", code)
	}
	if len(chores) != 1 {
		t.Fatalf("chore definitions = %+v, want 1", chores)
	}
	if chores[0].LastRun != nil {
		t.Errorf("a failed attempt advanced the delivery clock: %+v", chores[0])
	}
	if chores[0].LastAttempt == nil || chores[0].LastOutcome != work.ChoreRunCouldNotRun {
		t.Errorf("a failed attempt is not visible over the API: %+v", chores[0])
	}

	var due []work.Chore
	if code := getJSON(t, ts.URL+"/api/work/chore-definitions?executor=agent-birch&due=1", &due); code != http.StatusOK {
		t.Fatalf("due chore definitions status = %d", code)
	}
	if len(due) != 0 {
		t.Errorf("a failed chore was presented as due inside its retry backoff: %+v", due)
	}
}

func TestInboxAPICarriesExhaustedChoreEscalations(t *testing.T) {
	ts := newChoreServer(t)
	failOneScheduledChore(t, "deps-freshness", "provider_unavailable")

	var inbox work.NeedsHuman
	if code := getJSON(t, ts.URL+"/api/work/inbox", &inbox); code != http.StatusOK {
		t.Fatalf("inbox status = %d", code)
	}
	for _, item := range inbox.Items {
		if item.Chore != "deps-freshness" {
			continue
		}
		if item.Kind != work.AwaitDecision || !strings.Contains(item.Detail, "provider_unavailable") {
			t.Fatalf("chore inbox row = %+v", item)
		}
		return
	}
	t.Fatalf("inbox has no row for the exhausted chore: %+v", inbox.Items)
}

func TestChoreRunSummaryAPI(t *testing.T) {
	ts := newChoreServer(t)
	var empty struct {
		Total   int      `json:"total"`
		Running []string `json:"running"`
	}
	if code := getJSON(t, ts.URL+"/api/work/chore-runs/summary", &empty); code != http.StatusOK {
		t.Fatalf("summary status = %d", code)
	}
	if empty.Total != 0 || empty.Running == nil || len(empty.Running) != 0 {
		t.Fatalf("empty summary = %+v", empty)
	}
	ctx := context.Background()
	seed, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer seed.Close()
	if _, err := seed.ClaimChore(ctx, "deps-freshness", "summary-test"); err != nil {
		t.Fatal(err)
	}
	var summary struct {
		Total   int      `json:"total"`
		Running []string `json:"running"`
	}
	if code := getJSON(t, ts.URL+"/api/work/chore-runs/summary", &summary); code != http.StatusOK {
		t.Fatalf("summary status = %d", code)
	}
	if summary.Total != 1 || len(summary.Running) != 1 || summary.Running[0] != "deps-freshness" {
		t.Fatalf("summary = %+v", summary)
	}
}

func TestChoreRunSummaryDocs(t *testing.T) {
	page, ok := docs.Find("chores")
	if !ok || !strings.Contains(page.Body, "/api/work/chore-runs/summary") {
		t.Fatal("chore docs omit run summary API")
	}
}
