package work

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func outcomeEvidence(kind string) []ChoreEvidence {
	return []ChoreEvidence{{Kind: kind, Value: json.RawMessage(`{"command":"go test ./...","exit":0}`)}}
}

func addOutcomeChore(t *testing.T, s *Store, name, destination string, configure func(*ChoreContract)) Chore {
	t.Helper()
	contract := ChoreContract{
		Version:  ChoreContractVersion,
		Schedule: ChoreSchedule{Kind: ChoreScheduleEvent, Expression: "test." + name},
		Executor: ChoreExecutorPolicy{Eligible: []string{"codex", "script"}, Preferred: "codex"},
		Output: ChoreOutputContract{
			Schema: "test." + destination, Version: 2, RequiredEvidence: []string{"receipt"}, Destination: destination,
		},
		Dedup:      ChoreDedupPolicy{Strategy: "fingerprint", Scope: "source"},
		Promotion:  ChorePromotionPolicy{Mode: "manual"},
		Retry:      ChoreRetryPolicy{MaxAttempts: 2, Backoff: "30m"},
		Escalation: ChoreEscalationPolicy{AfterAttempts: 2, Audience: "owner"},
	}
	if configure != nil {
		configure(&contract)
	}
	chore, err := s.AddChore(context.Background(), Chore{
		Name: name, Prompt: "inspect", Executor: "codex", Enabled: true, Contract: contract,
	})
	if err != nil {
		t.Fatalf("add chore: %v", err)
	}
	return chore
}

func claimOutcomeRun(t *testing.T, s *Store, chore, holder string) ChoreRun {
	t.Helper()
	run, err := s.ClaimChore(context.Background(), chore, holder)
	if err != nil {
		t.Fatalf("claim chore: %v", err)
	}
	return run
}

func envelopeFor(run ChoreRun, key string) ChoreOutcomeEnvelope {
	return ChoreOutcomeEnvelope{
		Version: ChoreOutcomeEnvelopeVersion, RunID: run.ID, IdempotencyKey: key,
		Holder: run.Holder, Schema: run.Contract.Output.Schema,
		SchemaVersion: run.Contract.Output.Version, Destination: run.Contract.Output.Destination,
		Outcome: ChoreRunSucceeded, Attempt: 1, Evidence: outcomeEvidence("receipt"),
	}
}

func TestDeliverChoreFindingsIsAtomicImmutableAndPromotionAware(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	addOutcomeChore(t, s, "architecture", ChoreResultFindings, func(contract *ChoreContract) {
		contract.Promotion = ChorePromotionPolicy{Mode: "threshold", Threshold: 2}
	})
	run := claimOutcomeRun(t, s, "architecture", "session-1")
	envelope := envelopeFor(run, "architecture:1")
	envelope.Findings = []FindingInput{{Fingerprint: "layering", Severity: SeverityHigh, Title: "layer drift", Detail: "ui imports storage"}}

	first, err := s.DeliverChoreOutcome(ctx, envelope)
	if err != nil {
		t.Fatal(err)
	}
	if first.Findings == nil || first.Findings.New != 1 || len(first.Promotion) != 1 || first.Promotion[0].Due {
		t.Fatalf("first receipt = %+v", first)
	}
	if first.Promotion[0].Fingerprint != "chore:architecture:layering" {
		t.Fatalf("effective fingerprint = %q", first.Promotion[0].Fingerprint)
	}
	completed, err := s.GetChoreRun(ctx, run.ID)
	if err != nil || completed.Status != ChoreRunSucceeded || completed.CompletedAt == nil {
		t.Fatalf("completed run = %+v, %v", completed, err)
	}

	replay, err := s.DeliverChoreOutcome(ctx, envelope)
	if err != nil || !replay.Replay {
		t.Fatalf("exact replay = %+v, %v", replay, err)
	}
	finding, err := s.GetFinding(ctx, first.Promotion[0].FindingID)
	if err != nil || finding.Streak != 1 || finding.Breaches != 1 {
		t.Fatalf("replay changed finding = %+v, %v", finding, err)
	}
	rewrite := envelope
	rewrite.Findings = []FindingInput{{Fingerprint: "layering", Severity: SeverityCritical, Title: "rewritten"}}
	if _, err := s.DeliverChoreOutcome(ctx, rewrite); err == nil || !strings.Contains(err.Error(), "immutable outcome") {
		t.Fatalf("rewrite error = %v", err)
	}
	rekeyed := envelope
	rekeyed.IdempotencyKey = "architecture:different"
	if _, err := s.DeliverChoreOutcome(ctx, rekeyed); err == nil || !strings.Contains(err.Error(), "immutable outcome") {
		t.Fatalf("rekey error = %v", err)
	}

	secondRun := claimOutcomeRun(t, s, "architecture", "session-2")
	second := envelopeFor(secondRun, "architecture:2")
	second.Findings = envelope.Findings
	receipt, err := s.DeliverChoreOutcome(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	if len(receipt.Promotion) != 1 || !receipt.Promotion[0].Due || receipt.Promotion[0].Streak != 2 {
		t.Fatalf("threshold fact = %+v", receipt.Promotion)
	}
	finding, err = s.GetFinding(ctx, receipt.Promotion[0].FindingID)
	if err != nil || finding.Status != FindingOpen || finding.TicketKey != "" {
		t.Fatalf("promotion happened silently: %+v, %v", finding, err)
	}
	history, err := s.ListChoreOutcomes(ctx, "architecture", 0)
	if err != nil || len(history) != 2 || history[0].Receipt.RunID != secondRun.ID || history[0].Envelope.Findings[0].Title != "layer drift" {
		t.Fatalf("history = %+v, %v", history, err)
	}
}

// backdateDelivery moves one accepted delivery in time, column and receipt together.
// The envelope and its digest stay exactly as they were accepted.
func backdateDelivery(t *testing.T, s *Store, runID int64, at string) {
	t.Helper()
	ctx := context.Background()
	delivery, err := s.GetChoreOutcome(ctx, runID)
	if err != nil {
		t.Fatalf("read delivery %d: %v", runID, err)
	}
	delivery.Receipt.DeliveredAt = parseTime(at)
	receiptJSON, err := json.Marshal(delivery.Receipt)
	if err != nil {
		t.Fatalf("encode receipt %d: %v", runID, err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE chore_outcome_deliveries SET delivered_at = ?, receipt_json = ? WHERE run_id = ?`,
		at, string(receiptJSON), runID); err != nil {
		t.Fatalf("backdate delivery %d: %v", runID, err)
	}
}

// Outcome history is ordered by when evidence arrived, not by the order runs were
// created; delivery timestamps are only second-resolution, so the run id settles ties.
func TestChoreOutcomeHistoryOrdersByDeliveryThenRun(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	addOutcomeChore(t, s, "summary", ChoreResultReport, nil)
	runs := make([]int64, 0, 3)
	for i := 1; i <= 3; i++ {
		run := claimOutcomeRun(t, s, "summary", fmt.Sprintf("session-%d", i))
		envelope := envelopeFor(run, fmt.Sprintf("summary:%d", i))
		envelope.Report = "no drift"
		if _, err := s.DeliverChoreOutcome(ctx, envelope); err != nil {
			t.Fatalf("deliver run %d: %v", run.ID, err)
		}
		runs = append(runs, run.ID)
	}
	backdateDelivery(t, s, runs[0], "2026-08-06T12:00:09Z")
	backdateDelivery(t, s, runs[1], "2026-08-06T12:00:01Z")
	backdateDelivery(t, s, runs[2], "2026-08-06T12:00:01Z")
	want := []int64{runs[0], runs[2], runs[1]}

	history, err := s.ListChoreOutcomes(ctx, "summary", 0)
	if err != nil || len(history) != 3 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	for i, delivery := range history {
		if delivery.Receipt.RunID != want[i] {
			t.Fatalf("history order = %d at %d, want %d (full order %+v)", delivery.Receipt.RunID, i, want[i], history)
		}
	}
	if !history[0].Receipt.DeliveredAt.After(history[1].Receipt.DeliveredAt) {
		t.Fatalf("newest delivery is not first: %s then %s",
			history[0].Receipt.DeliveredAt, history[1].Receipt.DeliveredAt)
	}

	bounded, err := s.ListChoreOutcomes(ctx, "summary", 2)
	if err != nil || len(bounded) != 2 ||
		bounded[0].Receipt.RunID != want[0] || bounded[1].Receipt.RunID != want[1] {
		t.Fatalf("bounded history = %+v, %v", bounded, err)
	}
}

func TestDeliverChoreOutcomeValidatesSnapshotAndEvidenceBeforeWriting(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	addOutcomeChore(t, s, "summary", ChoreResultReport, nil)
	run := claimOutcomeRun(t, s, "summary", "reporter")
	envelope := envelopeFor(run, "summary:1")
	envelope.Report = "No drift"

	badSchema := envelope
	badSchema.SchemaVersion++
	if _, err := s.DeliverChoreOutcome(ctx, badSchema); err == nil || !strings.Contains(err.Error(), "requires output schema") {
		t.Fatalf("schema error = %v", err)
	}
	missingEvidence := envelope
	missingEvidence.Evidence = nil
	if _, err := s.DeliverChoreOutcome(ctx, missingEvidence); err == nil || !strings.Contains(err.Error(), "requires \"receipt\" evidence") {
		t.Fatalf("evidence error = %v", err)
	}
	missingReport := envelope
	missingReport.Report = ""
	if _, err := s.DeliverChoreOutcome(ctx, missingReport); err == nil || !strings.Contains(err.Error(), "requires report text") {
		t.Fatalf("report error = %v", err)
	}
	stillRunning, err := s.GetChoreRun(ctx, run.ID)
	if err != nil || stillRunning.Status != ChoreRunRunning {
		t.Fatalf("invalid delivery changed run = %+v, %v", stillRunning, err)
	}
	if _, err := s.DeliverChoreOutcome(ctx, envelope); err != nil {
		t.Fatalf("valid report: %v", err)
	}
	completed, _ := s.GetChoreRun(ctx, run.ID)
	if completed.Report != "No drift" {
		t.Fatalf("stored report = %+v", completed)
	}
	delivery, err := s.GetChoreOutcome(ctx, run.ID)
	if err != nil || delivery.Envelope.Report != "No drift" || delivery.Envelope.Evidence[0].Kind != "receipt" {
		t.Fatalf("inspectable report delivery = %+v, %v", delivery, err)
	}
}

func TestDeliverChoreTicketRequiresStructuredDataAndCreatesExactlyOne(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	addOutcomeChore(t, s, "sentry", ChoreResultTicket, nil)
	run := claimOutcomeRun(t, s, "sentry", "triager")
	envelope := envelopeFor(run, "sentry:evt-1")
	if _, err := s.DeliverChoreOutcome(ctx, envelope); err == nil || !strings.Contains(err.Error(), "structured ticket data") {
		t.Fatalf("implicit ticket error = %v", err)
	}
	envelope.Ticket = &ChoreTicketInput{
		Title: "Crash in parser", Body: "stack trace", Priority: "P1", Repo: "sparkwing", Labels: []string{"sentry"},
	}
	receipt, err := s.DeliverChoreOutcome(ctx, envelope)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Ticket == "" {
		t.Fatalf("ticket receipt = %+v", receipt)
	}
	id, err := ParseTicketKey(receipt.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.GetTicket(ctx, id)
	if err != nil || ticket.Title != "Crash in parser" || ticket.Priority != "P1" || ticket.Repo != "sparkwing" {
		t.Fatalf("ticket = %+v, %v", ticket, err)
	}
	if _, err := s.DeliverChoreOutcome(ctx, envelope); err != nil {
		t.Fatal(err)
	}
	delivery, err := s.GetChoreOutcome(ctx, run.ID)
	if err != nil || delivery.Envelope.Ticket == nil || delivery.Envelope.Ticket.Title != "Crash in parser" ||
		delivery.Receipt.Ticket != receipt.Ticket {
		t.Fatalf("inspectable ticket delivery = %+v, %v", delivery, err)
	}
	all, err := s.ListTickets(ctx, TicketFilter{All: true})
	if err != nil || len(all) != 1 {
		t.Fatalf("replay created duplicate ticket: %+v, %v", all, err)
	}
}

func TestFailedChoreOutcomeRecordsFactsButTakesNoAction(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	addOutcomeChore(t, s, "private-review", ChoreResultNone, func(contract *ChoreContract) {
		contract.Remediation.Allowed = true
	})
	run := claimOutcomeRun(t, s, "private-review", "reviewer")
	envelope := envelopeFor(run, "private-review:1")
	envelope.Outcome = ChoreRunCouldNotRun
	envelope.Reason = "private context unavailable"
	envelope.Attempt = 2
	receipt, err := s.DeliverChoreOutcome(ctx, envelope)
	if err != nil {
		t.Fatal(err)
	}
	if !receipt.Retry.Exhausted || receipt.Retry.RetryDue || !receipt.Escalation.Due ||
		receipt.Escalation.Audience != "owner" || !receipt.RemediationAllowed || receipt.RemediationExecuted {
		t.Fatalf("facts = %+v", receipt)
	}
	if escalations, err := s.ListOpenEscalations(ctx); err != nil || len(escalations) != 0 {
		t.Fatalf("delivery executed escalation: %+v, %v", escalations, err)
	}
	if tickets, err := s.ListTickets(ctx, TicketFilter{All: true}); err != nil || len(tickets) != 0 {
		t.Fatalf("delivery created work: %+v, %v", tickets, err)
	}
	stored, err := s.GetChoreOutcome(ctx, run.ID)
	if err != nil || !stored.Receipt.Retry.Exhausted || !stored.Receipt.Escalation.Due || stored.Envelope.Reason != envelope.Reason {
		t.Fatalf("stored facts = %+v, %v", stored, err)
	}
}

func TestChoreOutcomeRejectsPrematureFailureAndOversizedIdempotencyKey(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	addOutcomeChore(t, s, "retry-boundary", ChoreResultNone, nil)
	run := claimOutcomeRun(t, s, "retry-boundary", "reviewer")
	envelope := envelopeFor(run, "retry-boundary:1")
	envelope.Outcome = ChoreRunFailed
	envelope.Reason = "first attempt failed"
	if _, err := s.DeliverChoreOutcome(ctx, envelope); err == nil || !strings.Contains(err.Error(), "finish the snapshotted 2-attempt retry policy") {
		t.Fatalf("premature terminal failure error = %v", err)
	}
	stillRunning, err := s.GetChoreRun(ctx, run.ID)
	if err != nil || stillRunning.Status != ChoreRunRunning || stillRunning.CompletedAt != nil {
		t.Fatalf("premature failure advanced run = %+v, %v", stillRunning, err)
	}

	overlong := envelopeFor(run, strings.Repeat("k", ChoreOutcomeIdempotencyKeyMaxBytes+1))
	if _, err := s.DeliverChoreOutcome(ctx, overlong); err == nil || !strings.Contains(err.Error(), "exceeds 200 bytes") {
		t.Fatalf("idempotency bound error = %v", err)
	}
}

func TestChoreOutcomeRejectsBlankAndDuplicateFindingFingerprints(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	addOutcomeChore(t, s, "unique-findings", ChoreResultFindings, func(contract *ChoreContract) {
		contract.Promotion = ChorePromotionPolicy{Mode: "threshold", Threshold: 1}
	})
	run := claimOutcomeRun(t, s, "unique-findings", "reviewer")

	blank := envelopeFor(run, "unique-findings:blank")
	blank.Findings = []FindingInput{{Fingerprint: " ", Title: "blank"}}
	if _, err := s.DeliverChoreOutcome(ctx, blank); err == nil || !strings.Contains(err.Error(), "fingerprint is required") {
		t.Fatalf("blank fingerprint error = %v", err)
	}

	duplicate := envelopeFor(run, "unique-findings:duplicate")
	duplicate.Findings = []FindingInput{
		{Fingerprint: "same", Severity: SeverityHigh, Title: "first"},
		{Fingerprint: " same ", Severity: SeverityLow, Title: "second"},
	}
	if _, err := s.DeliverChoreOutcome(ctx, duplicate); err == nil || !strings.Contains(err.Error(), "fingerprint \"same\" is repeated") {
		t.Fatalf("duplicate fingerprint error = %v", err)
	}
	if findings := listAll(t, s); len(findings) != 0 {
		t.Fatalf("invalid batch wrote findings: %+v", findings)
	}
	if current, err := s.GetChoreRun(ctx, run.ID); err != nil || current.Status != ChoreRunRunning {
		t.Fatalf("invalid batch completed run = %+v, %v", current, err)
	}

	valid := envelopeFor(run, "unique-findings:valid")
	valid.Findings = []FindingInput{
		{Fingerprint: "first", Severity: SeverityHigh, Title: "first"},
		{Fingerprint: "second", Severity: SeverityLow, Title: "second"},
	}
	receipt, err := s.DeliverChoreOutcome(ctx, valid)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Findings == nil || receipt.Findings.Seen != 2 || receipt.Findings.New != 2 || receipt.Findings.Sustained != 2 || len(receipt.Promotion) != 2 {
		t.Fatalf("one-to-one findings receipt = %+v", receipt)
	}
	if receipt.Promotion[0].Fingerprint == receipt.Promotion[1].Fingerprint ||
		receipt.Promotion[0].FindingID == receipt.Promotion[1].FindingID {
		t.Fatalf("promotion facts are not unique: %+v", receipt.Promotion)
	}
	stored, err := s.GetChoreOutcome(ctx, run.ID)
	if err != nil || stored.Envelope.Findings[0].Fingerprint != "first" ||
		stored.Envelope.Findings[1].Fingerprint != "second" {
		t.Fatalf("normalized accepted envelope = %+v, %v", stored, err)
	}
	if replay, err := s.DeliverChoreOutcome(ctx, stored.Envelope); err != nil || !replay.Replay {
		t.Fatalf("accepted envelope replay = %+v, %v", replay, err)
	}
}

func TestChoreOutcomeRollbackLeavesNoPartialFindingsOrCompletion(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	addOutcomeChore(t, s, "atomic", ChoreResultFindings, nil)
	run := claimOutcomeRun(t, s, "atomic", "worker")
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER fail_chore_outcome BEFORE INSERT ON chore_outcome_deliveries
		BEGIN SELECT RAISE(ABORT, 'injected receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	envelope := envelopeFor(run, "atomic:1")
	envelope.Findings = []FindingInput{{Fingerprint: "partial", Title: "must roll back"}}
	if _, err := s.DeliverChoreOutcome(ctx, envelope); err == nil {
		t.Fatal("injected receipt failure accepted")
	}
	if findings := listAll(t, s); len(findings) != 0 {
		t.Fatalf("partial findings committed: %+v", findings)
	}
	var checkRuns int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM check_runs`).Scan(&checkRuns); err != nil || checkRuns != 0 {
		t.Fatalf("partial check run count = %d, %v", checkRuns, err)
	}
	unchanged, err := s.GetChoreRun(ctx, run.ID)
	if err != nil || unchanged.Status != ChoreRunRunning || unchanged.CompletedAt != nil {
		t.Fatalf("partial completion committed: %+v, %v", unchanged, err)
	}
}
