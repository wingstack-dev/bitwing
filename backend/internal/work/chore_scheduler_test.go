package work

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func schedulerContract(kind, expression string) ChoreContract {
	return ChoreContract{
		Version:  ChoreContractVersion,
		Schedule: ChoreSchedule{Kind: kind, Expression: expression},
		Executor: ChoreExecutorPolicy{Eligible: []string{"script", "codex"}, Preferred: "script"},
		Output: ChoreOutputContract{
			Schema: "bitwing.findings", Version: 1, Destination: ChoreResultFindings,
		},
		Dedup:     ChoreDedupPolicy{Strategy: "fingerprint", Scope: "source"},
		Promotion: ChorePromotionPolicy{Mode: "manual"},
		Retry: ChoreRetryPolicy{
			MaxAttempts: 2, Backoff: "10m", ClaimTimeout: "5m",
		},
		Escalation:  ChoreEscalationPolicy{AfterAttempts: 1, Audience: "lead"},
		Remediation: ChoreRemediationPolicy{Allowed: true},
	}
}

func schedulerTick(ctx context.Context, s *Store, holder string, at time.Time) (ChoreSchedulerResult, error) {
	return s.ClaimNextScheduledChore(ctx, holder, "test", DefaultChoreSchedulerStaleAfter, at)
}

func schedulerEvent(ctx context.Context, s *Store, event, key, holder string, at time.Time) (ChoreSchedulerResult, error) {
	return s.DeliverScheduledChoreEvent(ctx, event, key, holder, "test", DefaultChoreSchedulerStaleAfter, at)
}

func deliverScheduledSuccess(t *testing.T, s *Store, claim *ChoreSchedulerClaim, key string) ChoreOutcomeReceipt {
	t.Helper()
	discovery, err := s.DescribeChoreOutcome(context.Background(), claim.Run.ID)
	if err != nil {
		t.Fatalf("describe scheduled outcome: %v", err)
	}
	envelope := discovery.Envelope
	envelope.IdempotencyKey = key
	receipt, err := s.DeliverChoreOutcome(context.Background(), envelope)
	if err != nil {
		t.Fatalf("deliver scheduled outcome: %v", err)
	}
	return receipt
}

func TestSameSecondSuccessThenFailureRemainsFailingDueAndInboxVisible(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "same-second", Prompt: "inspect", Executor: "script", Cadence: "1m", Enabled: true,
		Contract: schedulerContract(ChoreScheduleInterval, "1m"),
	})
	contractJSON, err := encodeChoreContract(schedulerContract(ChoreScheduleInterval, "1m"))
	if err != nil {
		t.Fatal(err)
	}
	stamp := "2026-08-07T12:00:00Z"
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	insertRun := func(status, reason string) int64 {
		t.Helper()
		res, err := tx.ExecContext(ctx, `INSERT INTO chore_runs
			(chore_name, status, holder, executor, cadence, prompt, policy_refs,
			 contract_json, report, reason, started_at, completed_at)
			VALUES ('same-second', ?, 'runner', 'script', '1m', 'inspect', '[]', ?, '', ?, ?, ?)`,
			status, contractJSON, reason, stamp, stamp)
		if err != nil {
			t.Fatal(err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		if err := recordChoreAttempt(ctx, tx, "same-second", status, stamp); err != nil {
			t.Fatal(err)
		}
		return id
	}
	insertRun(ChoreRunSucceeded, "")
	failedID := insertRun(ChoreRunFailed, "command_failed")
	if _, err := tx.ExecContext(ctx, `INSERT INTO chore_scheduler_runs
		(run_id, root_run_id, trigger_kind, attempt, claim_timeout, claim_expires_at,
		 max_attempts, escalate_after, escalation_audience, escalation_due)
		VALUES (?, ?, 'interval', 2, '5m', ?, 2, 1, 'lead', 1)`, failedID, failedID, stamp); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	chore, err := s.GetChore(ctx, "same-second")
	if err != nil {
		t.Fatal(err)
	}
	if chore.LastRun == nil || chore.LastAttempt == nil || !chore.LastRun.Equal(*chore.LastAttempt) {
		t.Fatalf("fixture clocks do not tie: %+v", chore)
	}
	if chore.LastOutcome != ChoreRunFailed || !chore.Failing() {
		t.Fatalf("same-second failure reads healthy: %+v", chore)
	}
	dueAt := parseTime(stamp).Add(10 * time.Minute)
	if !chore.Due(dueAt) {
		t.Fatalf("same-second failure is not due after backoff: %+v", chore)
	}
	inbox, err := s.NeedsHumanInbox(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox.Items) != 1 || inbox.Items[0].Chore != "same-second" ||
		!strings.Contains(inbox.Items[0].Detail, "command_failed") {
		t.Fatalf("same-second failure missing from inbox: %+v", inbox.Items)
	}
}

func TestSchedulerClaimsAtMostOneDueIntervalChore(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	for _, name := range []string{"b-later", "a-first"} {
		addChore(t, s, Chore{
			Name: name, Prompt: "inspect " + name, Executor: "script", Cadence: "1h", Enabled: true,
			Contract: schedulerContract(ChoreScheduleInterval, "1h"),
		})
	}
	at := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	result, err := schedulerTick(ctx, s, "local-scheduler", at)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != ChoreSchedulerClaimed || result.Claim == nil || result.Claim.Run.Chore != "a-first" {
		t.Fatalf("first tick = %+v", result)
	}
	if result.Claim.Attempt != 1 || result.Claim.RootRunID != result.Claim.Run.ID ||
		!result.Claim.ClaimExpiresAt.Equal(at.Add(5*time.Minute)) || result.Claim.RemediationPerformed {
		t.Fatalf("claim fence = %+v", result.Claim)
	}
	runs, err := s.ListChoreRuns(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("one tick created %d runs, want 1", len(runs))
	}

	second, err := schedulerTick(ctx, s, "local-scheduler", at)
	if err != nil {
		t.Fatal(err)
	}
	if second.Claim == nil || second.Claim.Run.Chore != "b-later" {
		t.Fatalf("second tick = %+v", second)
	}
}

func TestSchedulerIntervalFairnessPrefersNeverRunThenMostOverdue(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	for _, name := range []string{"a-short", "z-waiting"} {
		addChore(t, s, Chore{
			Name: name, Prompt: name, Executor: "script", Cadence: "1m", Enabled: true,
			Contract: schedulerContract(ChoreScheduleInterval, "1m"),
		})
	}
	t0 := time.Now().UTC()
	first, err := schedulerTick(ctx, s, "scheduler", t0)
	if err != nil {
		t.Fatal(err)
	}
	if first.Claim == nil || first.Claim.Run.Chore != "a-short" {
		t.Fatalf("first claim = %+v", first)
	}
	deliverScheduledSuccess(t, s, first.Claim, "fairness:first")
	second, err := schedulerTick(ctx, s, "scheduler", t0.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if second.Claim == nil || second.Claim.Run.Chore != "z-waiting" {
		t.Fatalf("never-run chore was starved by alphabetic short cadence: %+v", second)
	}
}

func TestSchedulerClaimSerializesAcrossProcesses(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "scheduler.db")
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
		Name: "architecture", Prompt: "review", Executor: "script", Cadence: "1h", Enabled: true,
		Contract: schedulerContract(ChoreScheduleInterval, "1h"),
	})
	at := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	start := make(chan struct{})
	results := make(chan ChoreSchedulerResult, 2)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i, store := range []*Store{first, second} {
		wg.Add(1)
		go func(i int, store *Store) {
			defer wg.Done()
			<-start
			result, err := schedulerTick(ctx, store, string(rune('a'+i)), at)
			results <- result
			errs <- err
		}(i, store)
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent scheduler tick: %v", err)
		}
	}
	claimed := 0
	for result := range results {
		if result.Claim != nil {
			claimed++
		}
	}
	if claimed != 1 {
		t.Fatalf("concurrent ticks claimed %d runs, want 1", claimed)
	}
}

func TestSchedulerEventDeliveryIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "sentry", Prompt: "inspect issue", Executor: "codex", Enabled: true,
		Contract: schedulerContract(ChoreScheduleEvent, "sentry.issue"),
	})
	at := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	first, err := schedulerEvent(ctx, s, "sentry.issue", "delivery-42", "hook", at)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := schedulerEvent(ctx, s, "sentry.issue", "delivery-42", "another-hook", at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if first.Claim == nil || repeat.Claim == nil || first.Claim.Run.ID != repeat.Claim.Run.ID || !repeat.Idempotent {
		t.Fatalf("first = %+v, repeat = %+v", first, repeat)
	}
	runs, err := s.ListChoreRuns(ctx, "sentry")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("repeat delivery created %d runs", len(runs))
	}

	missing, err := schedulerEvent(ctx, s, "unknown.event", "delivery-43", "hook", at)
	if err != nil {
		t.Fatal(err)
	}
	if missing.Outcome != ChoreSchedulerCouldNotRun || missing.Claim != nil {
		t.Fatalf("unknown event = %+v", missing)
	}
	statuses, err := s.ChoreSchedulerStatuses(ctx, at)
	if err != nil || len(statuses) != 1 || statuses[0].State != ChoreSchedulerCouldNotRun || statuses[0].Reason == "" {
		t.Fatalf("scheduler status = %+v, %v", statuses, err)
	}
}

func TestSchedulerEventIdentityIncludesEventAndDeliveryKey(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	for _, item := range []struct{ name, event string }{{"github", "github.push"}, {"sentry", "sentry.issue"}} {
		addChore(t, s, Chore{
			Name: item.name, Prompt: "inspect", Executor: "script", Enabled: true,
			Contract: schedulerContract(ChoreScheduleEvent, item.event),
		})
	}
	at := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	github, err := schedulerEvent(ctx, s, "github.push", "shared-key", "hook", at)
	if err != nil {
		t.Fatal(err)
	}
	sentry, err := schedulerEvent(ctx, s, "sentry.issue", "shared-key", "hook", at)
	if err != nil {
		t.Fatal(err)
	}
	if github.Claim == nil || sentry.Claim == nil || github.Claim.Run.ID == sentry.Claim.Run.ID {
		t.Fatalf("composite delivery identities collided: github=%+v sentry=%+v", github, sentry)
	}
}

func TestSchedulerQueuesEventBehindActiveHandlerAndClaimsItLater(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "sentry", Prompt: "inspect", Executor: "script", Enabled: true,
		Contract: schedulerContract(ChoreScheduleEvent, "sentry.issue"),
	})
	t0 := time.Now().UTC()
	first, err := schedulerEvent(ctx, s, "sentry.issue", "delivery-1", "hook", t0)
	if err != nil || first.Claim == nil {
		t.Fatalf("first delivery = %+v, %v", first, err)
	}
	queued, err := schedulerEvent(ctx, s, "sentry.issue", "delivery-2", "hook", t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if queued.Outcome != ChoreSchedulerQueued || queued.Delivery == nil || queued.Delivery.Status != ChoreEventPending {
		t.Fatalf("active-handler delivery was not durable: %+v", queued)
	}
	repeat, err := schedulerEvent(ctx, s, "sentry.issue", "delivery-2", "hook", t0.Add(2*time.Second))
	if err != nil || !repeat.Idempotent || repeat.Delivery == nil || repeat.Delivery.Status != ChoreEventPending {
		t.Fatalf("queued replay = %+v, %v", repeat, err)
	}
	deliverScheduledSuccess(t, s, first.Claim, "backlog:first")
	claimed, err := schedulerTick(ctx, s, "scheduler", t0.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if claimed.Claim == nil || claimed.Claim.DeliveryKey != "delivery-2" || claimed.Delivery == nil ||
		claimed.Delivery.Status != ChoreEventClaimed {
		t.Fatalf("queued delivery was not claimed later: %+v", claimed)
	}
}

func TestScheduledOutcomeDeliverySettlesHeartbeatAtomicallyAndReplayIsNoop(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "settlement", Prompt: "inspect", Executor: "script", Enabled: true,
		Contract: schedulerContract(ChoreScheduleEvent, "test.settlement"),
	})
	at := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	result, err := s.DeliverScheduledChoreEvent(ctx, "test.settlement", "delivery-1", "worker", "timer-a", time.Hour, at)
	if err != nil || result.Claim == nil {
		t.Fatalf("claim = %+v, %v", result, err)
	}
	discovery, err := s.DescribeChoreOutcome(ctx, result.Claim.Run.ID)
	if err != nil || discovery.Envelope.Attempt != result.Claim.Attempt {
		t.Fatalf("discovery attempt = %+v, %v", discovery.Envelope, err)
	}
	envelope := discovery.Envelope
	envelope.IdempotencyKey = "settlement:success"
	receipt, err := s.DeliverChoreOutcome(ctx, envelope)
	if err != nil || receipt.Replay {
		t.Fatalf("delivery = %+v, %v", receipt, err)
	}
	var retryAfter string
	var settledAttempt int
	var escalationDue int
	if err := s.db.QueryRowContext(ctx,
		`SELECT attempt, retry_after, escalation_due FROM chore_scheduler_runs WHERE run_id = ?`, result.Claim.Run.ID).
		Scan(&settledAttempt, &retryAfter, &escalationDue); err != nil {
		t.Fatal(err)
	}
	if settledAttempt != 1 || retryAfter != "" || escalationDue != 0 {
		t.Fatalf("scheduler settlement attempt=%d retry_after=%q escalation_due=%d", settledAttempt, retryAfter, escalationDue)
	}
	var heartbeatOutcome, heartbeatUpdated string
	var heartbeatRunID int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT outcome, run_id, updated_at FROM chore_scheduler_heartbeats WHERE adapter_id = 'timer-a'`).
		Scan(&heartbeatOutcome, &heartbeatRunID, &heartbeatUpdated); err != nil {
		t.Fatal(err)
	}
	if heartbeatOutcome != ChoreRunSucceeded || heartbeatRunID != result.Claim.Run.ID {
		t.Fatalf("settled heartbeat outcome=%q run=%d", heartbeatOutcome, heartbeatRunID)
	}
	replay, err := s.DeliverChoreOutcome(ctx, envelope)
	if err != nil || !replay.Replay {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	var replayUpdated string
	if err := s.db.QueryRowContext(ctx,
		`SELECT updated_at FROM chore_scheduler_heartbeats WHERE adapter_id = 'timer-a'`).Scan(&replayUpdated); err != nil {
		t.Fatal(err)
	}
	if replayUpdated != heartbeatUpdated {
		t.Fatalf("replay rewrote heartbeat: %q -> %q", heartbeatUpdated, replayUpdated)
	}
}

func TestScheduledRetryOutcomeUsesSchedulerAttemptAndReportsCouldNotRun(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "retry-settlement", Prompt: "inspect", Executor: "script", Cadence: "1h", Enabled: true,
		Contract: schedulerContract(ChoreScheduleInterval, "1h"),
	})
	t0 := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	first, err := s.ClaimNextScheduledChore(ctx, "worker", "timer-b", time.Hour, t0)
	if err != nil || first.Claim == nil {
		t.Fatalf("first claim = %+v, %v", first, err)
	}
	if _, err := s.ClaimNextScheduledChore(ctx, "worker", "timer-b", time.Hour, t0.Add(6*time.Minute)); err != nil {
		t.Fatal(err)
	}
	retry, err := s.ClaimNextScheduledChore(ctx, "worker", "timer-b", time.Hour, t0.Add(16*time.Minute))
	if err != nil || retry.Claim == nil || retry.Claim.Attempt != 2 {
		t.Fatalf("retry claim = %+v, %v", retry, err)
	}
	discovery, err := s.DescribeChoreOutcome(ctx, retry.Claim.Run.ID)
	if err != nil || discovery.Envelope.Attempt != 2 {
		t.Fatalf("retry discovery = %+v, %v", discovery.Envelope, err)
	}
	backward := discovery.Envelope
	backward.IdempotencyKey = "retry-settlement:backward"
	backward.Attempt = 1
	if _, err := s.DeliverChoreOutcome(ctx, backward); err == nil || !strings.Contains(err.Error(), "scheduler attempt") {
		t.Fatalf("backward scheduler attempt error = %v", err)
	}
	envelope := discovery.Envelope
	envelope.IdempotencyKey = "retry-settlement:terminal"
	envelope.Outcome = ChoreRunCouldNotRun
	envelope.Reason = "executor unavailable"
	receipt, err := s.DeliverChoreOutcome(ctx, envelope)
	if err != nil || !receipt.Retry.Exhausted {
		t.Fatalf("terminal delivery = %+v, %v", receipt, err)
	}
	statuses, err := s.ChoreSchedulerStatuses(ctx, time.Now().UTC())
	if err != nil || len(statuses) != 1 || statuses[0].State != ChoreSchedulerCouldNotRun || statuses[0].RunID != retry.Claim.Run.ID {
		t.Fatalf("scheduler status = %+v, %v", statuses, err)
	}
}

func TestSchedulerFailureReleasesOneAttemptAndBitwingOwnsRetryAdmission(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "one-pass", Prompt: "inspect", Executor: "script", Cadence: "1h", Enabled: true,
		Contract: schedulerContract(ChoreScheduleInterval, "1h"),
	})
	t0 := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	first, err := s.ClaimNextScheduledChore(ctx, "one-pass-runner", "timer-c", time.Hour, t0)
	if err != nil || first.Claim == nil || first.Claim.Attempt != 1 {
		t.Fatalf("first claim = %+v, %v", first, err)
	}
	failureAt := t0.Add(time.Minute)
	failure, err := s.FailScheduledChore(ctx, first.Claim.Run.ID, "one-pass-runner", "provider unavailable", failureAt)
	if err != nil || failure.RetryAfter == nil || !failure.RetryAfter.Equal(failureAt.Add(10*time.Minute)) {
		t.Fatalf("failure = %+v, %v", failure, err)
	}
	replay, err := s.FailScheduledChore(ctx, first.Claim.Run.ID, "one-pass-runner", "provider unavailable", failureAt.Add(time.Minute))
	if err != nil || replay.RetryAfter == nil || !replay.RetryAfter.Equal(*failure.RetryAfter) {
		t.Fatalf("failure replay = %+v, %v", replay, err)
	}
	before, err := s.ClaimNextScheduledChore(ctx, "one-pass-runner", "timer-c", time.Hour, failure.RetryAfter.Add(-time.Second))
	if err != nil || before.Claim != nil {
		t.Fatalf("early retry = %+v, %v", before, err)
	}
	retryAt := *failure.RetryAfter
	retry, err := s.ClaimNextScheduledChore(ctx, "one-pass-runner", "timer-c", time.Hour, retryAt)
	if err != nil || retry.Claim == nil || retry.Claim.Attempt != 2 ||
		!retry.Claim.ClaimExpiresAt.Equal(retryAt.Add(5*time.Minute)) {
		t.Fatalf("admitted retry = %+v, %v", retry, err)
	}
	if _, err := s.FailScheduledChore(ctx, retry.Claim.Run.ID, "one-pass-runner", "provider unavailable", retryAt); err == nil ||
		!strings.Contains(err.Error(), "final attempt") || !strings.Contains(err.Error(), "chore deliver") {
		t.Fatalf("final failure error = %v", err)
	}
	discovery, err := s.DescribeChoreOutcome(ctx, retry.Claim.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	envelope := discovery.Envelope
	envelope.IdempotencyKey = "one-pass:terminal"
	envelope.Outcome = ChoreRunCouldNotRun
	envelope.Reason = "provider unavailable"
	if _, err := s.DeliverChoreOutcome(ctx, envelope); err != nil {
		t.Fatalf("terminal atomic delivery: %v", err)
	}
}

func TestSchedulerExpiresAndRetriesImmutableClaimWithoutRemediation(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	contract := schedulerContract(ChoreScheduleInterval, "1h")
	addChore(t, s, Chore{
		Name: "architecture", Prompt: "review v1", Executor: "script", Cadence: "1h", Enabled: true,
		PolicyRefs: []string{"private:v1"}, Contract: contract,
	})
	t0 := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	first, err := schedulerTick(ctx, s, "scheduler", t0)
	if err != nil {
		t.Fatal(err)
	}
	if first.Claim == nil {
		t.Fatal("initial tick did not claim")
	}

	contract.Remediation.Allowed = false
	addChore(t, s, Chore{
		Name: "architecture", Prompt: "review v2", Executor: "codex", Cadence: "2h", Enabled: true,
		PolicyRefs: []string{"private:v2"}, Contract: contract,
	})
	expired, err := schedulerTick(ctx, s, "scheduler", t0.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if expired.Claim != nil || expired.Outcome != ChoreSchedulerCouldNotRun || len(expired.Recovered) != 1 {
		t.Fatalf("expiry tick = %+v", expired)
	}
	recovery := expired.Recovered[0]
	if !recovery.EscalationDue || recovery.EscalationAudience != "lead" || recovery.RetryAfter == nil ||
		!recovery.RetryAfter.Equal(t0.Add(15*time.Minute)) {
		t.Fatalf("recovery facts = %+v", recovery)
	}

	retry, err := schedulerTick(ctx, s, "scheduler", t0.Add(15*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if retry.Claim == nil || retry.Claim.Attempt != 2 || retry.Claim.RootRunID != first.Claim.Run.ID {
		t.Fatalf("retry = %+v", retry)
	}
	if retry.Claim.Run.Prompt != "review v1" || retry.Claim.Run.Executor != "script" ||
		len(retry.Claim.Run.PolicyRefs) != 1 || retry.Claim.Run.PolicyRefs[0] != "private:v1" ||
		!retry.Claim.Run.Contract.Remediation.Allowed || retry.Claim.RemediationPerformed {
		t.Fatalf("retry did not preserve immutable, non-remediating contract: %+v", retry.Claim)
	}
}

func TestSchedulerHeartbeatRequiresFailureReason(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	if _, err := s.RecordChoreSchedulerHeartbeat(ctx, "test", 10*time.Minute, ChoreSchedulerCouldNotRun, "", at); err == nil {
		t.Fatal("could_not_run heartbeat accepted without reason")
	}
	heartbeat, err := s.RecordChoreSchedulerHeartbeat(ctx, "test", 10*time.Minute, ChoreSchedulerHealthy, "adapter active", at)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ChoreSchedulerStatuses(ctx, at)
	if err != nil || len(got) != 1 || got[0].State != ChoreSchedulerHealthy ||
		got[0].LastHeartbeat == nil || *got[0].LastHeartbeat != heartbeat.LastHeartbeat {
		t.Fatalf("status = %+v, %v", got, err)
	}
}

func TestSchedulerStatusSeparatesAdaptersAndClassifiesAbsentHealthyStaleAndFailure(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	t0 := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	absent, err := s.ChoreSchedulerStatuses(ctx, t0)
	if err != nil || len(absent) != 1 || absent[0].State != ChoreSchedulerAbsent {
		t.Fatalf("absent status = %+v, %v", absent, err)
	}
	if _, err := s.RecordChoreSchedulerHeartbeat(ctx, "cron-a", 5*time.Minute, ChoreSchedulerHealthy, "", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordChoreSchedulerHeartbeat(ctx, "launchd-b", time.Hour, ChoreSchedulerCouldNotRun, "missing executable", t0); err != nil {
		t.Fatal(err)
	}
	statuses, err := s.ChoreSchedulerStatuses(ctx, t0.Add(6*time.Minute))
	if err != nil || len(statuses) != 2 {
		t.Fatalf("statuses = %+v, %v", statuses, err)
	}
	if statuses[0].AdapterID != "cron-a" || statuses[0].State != ChoreSchedulerStale ||
		statuses[1].AdapterID != "launchd-b" || statuses[1].State != ChoreSchedulerCouldNotRun {
		t.Fatalf("adapter statuses masked each other: %+v", statuses)
	}
}

func TestSchedulerStatusReadsPreSchedulerDatabaseAsAbsent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	statuses, err := s.ChoreSchedulerStatuses(ctx, time.Now())
	if err != nil || len(statuses) != 1 || statuses[0].State != ChoreSchedulerAbsent {
		t.Fatalf("pre-scheduler status = %+v, %v", statuses, err)
	}
}

func deliverScheduledFailure(t *testing.T, s *Store, claim *ChoreSchedulerClaim, key, reason string) ChoreOutcomeReceipt {
	t.Helper()
	discovery, err := s.DescribeChoreOutcome(context.Background(), claim.Run.ID)
	if err != nil {
		t.Fatalf("describe scheduled outcome: %v", err)
	}
	envelope := discovery.Envelope
	envelope.IdempotencyKey = key
	envelope.Outcome = ChoreRunCouldNotRun
	envelope.Reason = reason
	receipt, err := s.DeliverChoreOutcome(context.Background(), envelope)
	if err != nil {
		t.Fatalf("deliver scheduled failure: %v", err)
	}
	return receipt
}

func TestExhaustedSchedulerFailureLeavesTheChoreOwedAndVisiblyFailing(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "security-review", Prompt: "inspect", Executor: "script", Cadence: "7d", Enabled: true,
		Contract: schedulerContract(ChoreScheduleInterval, "7d"),
	})
	at := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	first, err := schedulerTick(ctx, s, "local", at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FailScheduledChore(ctx, first.Claim.Run.ID, "local", "command_failed", at); err != nil {
		t.Fatal(err)
	}
	retryAt := at.Add(10 * time.Minute)
	second, err := schedulerTick(ctx, s, "local", retryAt)
	if err != nil {
		t.Fatal(err)
	}
	if second.Claim == nil || second.Claim.Attempt != 2 {
		t.Fatalf("retry tick = %+v", second)
	}
	receipt := deliverScheduledFailure(t, s, second.Claim, "security-review/run-2", "command_failed")
	if !receipt.Retry.Exhausted || !receipt.Escalation.Due {
		t.Fatalf("terminal failure did not exhaust and escalate: %+v", receipt)
	}

	r, err := s.GetChore(ctx, "security-review")
	if err != nil {
		t.Fatal(err)
	}
	if r.LastRun != nil {
		t.Fatalf("an exhausted failure advanced the healthy cadence clock: %+v", r)
	}
	if !r.Failing() || r.LastAttempt == nil {
		t.Fatalf("an exhausted failure is not visible as failing: %+v", r)
	}
	// safety: retryable, not a hot loop: the contract's 10m backoff is the floor,
	// measured from the stamp the delivery makes.
	if r.Due(r.LastAttempt.Add(time.Minute)) {
		t.Fatalf("failing chore was re-admitted inside its retry floor: %+v", r)
	}
	if !r.Due(r.LastAttempt.Add(11 * time.Minute)) {
		t.Fatalf("failing chore stopped being retryable after its floor: %+v", r)
	}
	due, err := s.DueChores(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("failing chore was due inside its retry floor: %+v", due)
	}
}

func TestExhaustedChoreEscalationEntersTheAttentionInbox(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	addChore(t, s, Chore{
		Name: "structural-audit", Prompt: "inspect", Executor: "script", Cadence: "7d", Enabled: true,
		Contract: schedulerContract(ChoreScheduleInterval, "7d"),
	})
	at := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	first, err := schedulerTick(ctx, s, "local", at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FailScheduledChore(ctx, first.Claim.Run.ID, "local", "command_failed", at); err != nil {
		t.Fatal(err)
	}
	earlyInbox, err := s.NeedsHumanInbox(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var early *AttentionItem
	for i := range earlyInbox.Items {
		if earlyInbox.Items[i].Chore == "structural-audit" {
			early = &earlyInbox.Items[i]
		}
	}
	if early == nil || !strings.Contains(early.Subject, "escalation due after 1 of 2 attempts") {
		t.Fatalf("first-attempt escalation is not worded truthfully: %+v", earlyInbox.Items)
	}
	if strings.Contains(early.Subject, "exhausted") {
		t.Fatalf("retryable first attempt claims exhaustion: %+v", early)
	}
	second, err := schedulerTick(ctx, s, "local", at.Add(10*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	deliverScheduledFailure(t, s, second.Claim, "structural-audit/run-2", "provider_unavailable")

	inbox, err := s.NeedsHumanInbox(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var row *AttentionItem
	for i := range inbox.Items {
		if inbox.Items[i].Chore == "structural-audit" {
			row = &inbox.Items[i]
		}
	}
	if row == nil {
		t.Fatalf("exhausted chore escalation is not in the default inbox: %+v", inbox.Items)
	}
	if row.Kind != AwaitDecision || row.Ticket != "" {
		t.Fatalf("chore row is not a ticket-free decision: %+v", row)
	}
	if !strings.Contains(row.Subject, "exhausted 2 of 2 attempts") {
		t.Fatalf("terminal escalation does not state exhaustion: %+v", row)
	}
	if !strings.Contains(row.Detail, "provider_unavailable") {
		t.Fatalf("inbox row does not name the recorded failure: %+v", row)
	}

	failing, err := s.GetChore(ctx, "structural-audit")
	if err != nil {
		t.Fatal(err)
	}
	third, err := schedulerTick(ctx, s, "local", failing.LastAttempt.Add(11*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if third.Claim == nil {
		t.Fatalf("failing chore was not retryable after its floor: %+v", third)
	}
	deliverScheduledSuccess(t, s, third.Claim, "structural-audit/run-3")
	escalations, err := s.ChoreEscalations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(escalations) != 0 {
		t.Fatalf("a delivered chore still shows an escalation: %+v", escalations)
	}
	r, err := s.GetChore(ctx, "structural-audit")
	if err != nil {
		t.Fatal(err)
	}
	if r.Failing() || r.LastRun == nil {
		t.Fatalf("a delivered chore still reads as failing: %+v", r)
	}
}
