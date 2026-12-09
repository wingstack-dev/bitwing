package work

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func addChore(t *testing.T, s *Store, r Chore) Chore {
	t.Helper()
	out, err := s.AddChore(context.Background(), r)
	if err != nil {
		t.Fatalf("add chore %s: %v", r.Name, err)
	}
	return out
}

func TestChoreDefinitionUpdatesWithoutLosingItsContract(t *testing.T) {
	s := openTestStore(t)
	chore := addChore(t, s, Chore{
		Name: "architecture", Prompt: "review recent changes", Executor: "reviewer",
		Cadence: "1d", Enabled: true,
		PolicyRefs: []string{"repo:AGENTS.md", "private:sparkwing/security", "repo:AGENTS.md"},
		Contract: ChoreContract{
			Version:  ChoreContractVersion,
			Schedule: ChoreSchedule{Kind: ChoreScheduleInterval, Expression: "1d"},
			Scope:    ChoreScope{Repositories: []string{"sparkwing"}},
			Executor: ChoreExecutorPolicy{Eligible: []string{"reviewer", "codex"}, Preferred: "reviewer"},
		},
	})
	if len(chore.PolicyRefs) != 2 || len(chore.Contract.Scope.Repositories) != 1 {
		t.Fatalf("chore = %+v, want normalized policy and repository scope", chore)
	}
	chore.Prompt = "updated prompt"
	chore.Executor = "codex"
	chore.Contract.Executor.Preferred = "codex"
	chore.Cadence = "2d"
	chore.Contract.Schedule.Expression = "2d"
	updated, err := s.AddChore(context.Background(), chore)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Prompt != "updated prompt" || updated.Executor != "codex" ||
		updated.Contract.Schedule.Expression != "2d" ||
		!slices.Contains(updated.Contract.Executor.Eligible, "codex") {
		t.Fatalf("updated chore = %+v", updated)
	}
}

func TestChoreClaimIsAtomicAndResumable(t *testing.T) {
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "architecture", Prompt: "review", Executor: "reviewer",
		Cadence: "1d", Enabled: true,
	})
	run, err := s.ClaimChore(context.Background(), "architecture", "worker-a")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != ChoreRunRunning || run.Holder != "worker-a" || run.ID == 0 {
		t.Fatalf("claimed run = %+v", run)
	}
	resumed, err := s.ClaimChore(context.Background(), "architecture", "worker-a")
	if err != nil {
		t.Fatal(err)
	}
	if resumed.ID != run.ID {
		t.Fatalf("repeat claim created run %d, want existing %d", resumed.ID, run.ID)
	}
	if _, err := s.ClaimChore(context.Background(), "architecture", "worker-b"); !errors.Is(err, ErrChoreClaimed) {
		t.Fatalf("competing claim error = %v, want ErrChoreClaimed", err)
	}
	due, err := s.DueChores(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("active chore remained due: %+v", due)
	}
}

func TestChoreClaimSerializesIndependentStores(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "claims.db")
	first, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	second, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	addChore(t, first, Chore{
		Name: "architecture", Prompt: "review", Executor: "reviewer",
		Cadence: "1d", Enabled: true,
	})

	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i, store := range []*Store{first, second} {
		wg.Add(1)
		go func(i int, store *Store) {
			defer wg.Done()
			<-start
			_, err := store.ClaimChore(ctx, "architecture", string(rune('a'+i)))
			errs <- err
		}(i, store)
	}
	close(start)
	wg.Wait()
	close(errs)

	var claimed, refused int
	for err := range errs {
		switch {
		case err == nil:
			claimed++
		case errors.Is(err, ErrChoreClaimed):
			refused++
		default:
			t.Fatalf("competing claim returned %v", err)
		}
	}
	if claimed != 1 || refused != 1 {
		t.Fatalf("claim results = %d claimed, %d refused; want one of each", claimed, refused)
	}
}

func TestChoreRunSnapshotsPolicyAndRecordsOutcome(t *testing.T) {
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "architecture", Prompt: "review v1", Executor: "reviewer",
		Cadence: "1d", PolicyRefs: []string{"private:v1"}, Enabled: true,
		Contract: ChoreContract{
			Version:  ChoreContractVersion,
			Schedule: ChoreSchedule{Kind: ChoreScheduleInterval, Expression: "1d"},
			Scope:    ChoreScope{Repositories: []string{"sparkwing", "sample-api"}, ContextRefs: []string{"repo:v1"}},
			Executor: ChoreExecutorPolicy{Eligible: []string{"reviewer", "script"}, Preferred: "reviewer"},
			Output: ChoreOutputContract{
				Schema: "bitwing.findings", Version: 2,
				RequiredEvidence: []string{"report", "receipt"}, Destination: ChoreResultFindings,
			},
			Dedup:       ChoreDedupPolicy{Strategy: "fingerprint", Scope: "repository"},
			Promotion:   ChorePromotionPolicy{Mode: "threshold", Threshold: 3},
			Retry:       ChoreRetryPolicy{MaxAttempts: 2, Backoff: "30m"},
			Escalation:  ChoreEscalationPolicy{AfterAttempts: 2, Audience: "lead"},
			Remediation: ChoreRemediationPolicy{Allowed: true},
		},
	})
	run, err := s.ClaimChore(context.Background(), "architecture", "worker-a")
	if err != nil {
		t.Fatal(err)
	}
	addChore(t, s, Chore{
		Name: "architecture", Prompt: "review v2", Executor: "reviewer",
		Cadence: "2d", PolicyRefs: []string{"private:v2"}, Enabled: true,
	})
	envelope := ChoreOutcomeEnvelope{
		Version: ChoreOutcomeEnvelopeVersion, RunID: run.ID, IdempotencyKey: "architecture:run-1",
		Holder: "worker-a", Schema: run.Contract.Output.Schema, SchemaVersion: run.Contract.Output.Version,
		Destination: run.Contract.Output.Destination, Outcome: ChoreRunSucceeded, Attempt: 1,
		Evidence: []ChoreEvidence{
			{Kind: "report", Value: json.RawMessage(`{"summary":"no meaningful drift"}`)},
			{Kind: "receipt", Value: json.RawMessage(`{"status":"passed"}`)},
		},
	}
	if _, err := s.DeliverChoreOutcome(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	completed, err := s.GetChoreRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if completed.CompletedAt == nil {
		t.Fatalf("completed run = %+v", completed)
	}
	if completed.Prompt != "review v1" || len(completed.PolicyRefs) != 1 || completed.PolicyRefs[0] != "private:v1" {
		t.Fatalf("run policy was rewritten by definition edit: %+v", completed)
	}
	if completed.Cadence != "1d" || completed.PreviousRun != nil {
		t.Fatalf("run schedule snapshot = %+v, want initial 1d run", completed)
	}
	if completed.Contract.Output.Version != 2 || completed.Contract.Promotion.Threshold != 3 ||
		!completed.Contract.Remediation.Allowed || len(completed.Contract.Scope.Repositories) != 2 ||
		completed.Contract.Retry.Backoff != "30m" {
		t.Fatalf("run contract was rewritten by definition edit: %+v", completed.Contract)
	}
	replayed, err := s.DeliverChoreOutcome(context.Background(), envelope)
	if err != nil || !replayed.Replay {
		t.Fatalf("outcome replay = %+v, %v", replayed, err)
	}
	if _, err := s.ClaimChore(context.Background(), "architecture", "worker-b"); !errors.Is(err, ErrChoreNotDue) {
		t.Fatalf("fresh chore claim error = %v, want ErrChoreNotDue", err)
	}
}

func TestEventChoreIsClaimableButNeverTimeDue(t *testing.T) {
	s := openTestStore(t)
	chore := addChore(t, s, Chore{
		Name: "sentry", Prompt: "inspect the event", Executor: "codex", Enabled: true,
		Contract: ChoreContract{
			Version:  ChoreContractVersion,
			Schedule: ChoreSchedule{Kind: ChoreScheduleEvent, Expression: "Sentry.Issue"},
			Executor: ChoreExecutorPolicy{Eligible: []string{"claude", "codex"}, Preferred: "codex"},
		},
	})
	if chore.Cadence != "" || chore.Contract.Schedule.Kind != ChoreScheduleEvent {
		t.Fatalf("event chore = %+v", chore)
	}
	due, err := s.DueChores(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("event chore appeared in interval due list: %+v", due)
	}
	chore.Enabled = false
	preserved, err := s.AddChore(context.Background(), chore)
	if err != nil {
		t.Fatal(err)
	}
	if preserved.Enabled || preserved.Contract.Schedule.Expression != "Sentry.Issue" {
		t.Fatalf("toggle rewrote event contract: %+v", preserved)
	}
	preserved.Enabled = true
	if _, err := s.AddChore(context.Background(), preserved); err != nil {
		t.Fatal(err)
	}
	run, err := s.ClaimChore(context.Background(), chore.Name, "event-delivery-1")
	if err != nil {
		t.Fatal(err)
	}
	if run.Contract.Schedule.Expression != "Sentry.Issue" || run.Contract.Remediation.Allowed {
		t.Fatalf("event run contract = %+v", run.Contract)
	}
}

func TestChoreOutcomeDeliveryRecordsFailureAndRetryFloor(t *testing.T) {
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "security", Prompt: "review", Executor: "reviewer", Cadence: "1d", Enabled: true,
	})
	run, err := s.ClaimChore(context.Background(), "security", "worker-a")
	if err != nil {
		t.Fatal(err)
	}
	envelope := ChoreOutcomeEnvelope{
		Version: ChoreOutcomeEnvelopeVersion, RunID: run.ID, IdempotencyKey: "security:run-1",
		Holder: "worker-a", Schema: run.Contract.Output.Schema, SchemaVersion: run.Contract.Output.Version,
		Destination: run.Contract.Output.Destination, Outcome: ChoreRunCouldNotRun,
		Reason: "private policy unavailable", Attempt: run.Contract.Retry.MaxAttempts,
	}
	if _, err := s.DeliverChoreOutcome(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	completed, err := s.GetChoreRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if completed.Reason != "private policy unavailable" {
		t.Fatalf("completed run = %+v", completed)
	}
	r, err := s.GetChore(context.Background(), "security")
	if err != nil {
		t.Fatal(err)
	}
	// safety: a failed delivery is an attempt, not a satisfied obligation: it advances
	// only the attempt clock and holds the next attempt off for the retry floor.
	if r.LastRun != nil {
		t.Fatalf("failed run advanced the healthy cadence clock: %+v", r)
	}
	if r.LastAttempt == nil || !r.Failing() {
		t.Fatalf("failed run did not record a failing attempt: %+v", r)
	}
	if r.Due(r.LastAttempt.Add(time.Minute)) {
		t.Fatalf("failing chore was re-admitted inside its retry floor: %+v", r)
	}
	if !r.Due(r.LastAttempt.Add(DefaultChoreRetryFloor)) {
		t.Fatalf("failing chore was not retryable after its retry floor: %+v", r)
	}
}

func TestChoreRunSummaryCountsHistoryWithoutReadingPayloads(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, name := range []string{"alpha", "omega"} {
		addChore(t, s, Chore{Name: name, Prompt: "work", Executor: "codex", Cadence: "1d", Enabled: true})
		if _, err := s.ClaimChore(ctx, name, "summary-test"); err != nil {
			t.Fatal(err)
		}
	}
	// perf: history payloads are not needed for counts or active names.
	_, err := s.db.ExecContext(ctx, `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<2000)
 INSERT INTO chore_runs(chore_name,status,holder,executor,prompt,contract_json,started_at)
 SELECT 'alpha','succeeded','worker','codex','old work','not-json','2026-01-01T00:00:00Z' FROM n`)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := s.SummarizeChoreRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Total != 2002 || !slices.Equal(summary.Running, []string{"alpha", "omega"}) {
		t.Fatalf("summary = %+v", summary)
	}
}
