package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// addChoreForTest registers a chore that is immediately due.
func addChoreForTest(t *testing.T, l *Local, chore work.Chore) work.Chore {
	t.Helper()
	chore.Enabled = true
	if chore.Prompt == "" {
		chore.Prompt = "do the standing work"
	}
	resp, err := l.AddChore(context.Background(), AddChoreRequest{Chore: chore})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Chore
}

func claimChoreForTest(t *testing.T, l *Local, name, holder string) work.ChoreRun {
	t.Helper()
	resp, err := l.ClaimChore(context.Background(), ClaimChoreRequest{Name: name, Holder: holder})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Run
}

// choreEnvelopeFor is the prefilled envelope for run, keyed for delivery.
func choreEnvelopeFor(t *testing.T, l *Local, runID int64, key string) work.ChoreOutcomeEnvelope {
	t.Helper()
	described, err := l.DescribeChoreOutcome(context.Background(), DescribeChoreOutcomeRequest{RunID: runID})
	if err != nil {
		t.Fatal(err)
	}
	envelope := described.Discovery.Envelope
	envelope.IdempotencyKey = key
	return envelope
}

func sameChoreJSON(t *testing.T, what string, local, remote any) {
	t.Helper()
	want, err := json.Marshal(local)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(remote)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, got) {
		t.Fatalf("%s over HTTP = %s, locally = %s", what, got, want)
	}
}

func TestChoreAddNormalizesTheContractAndShowReadsItBack(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	added := addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1D"})
	if added.Cadence != "1d" || added.Contract.Version != work.ChoreContractVersion {
		t.Fatalf("added chore = %+v", added)
	}
	shown, err := local.ShowChore(ctx, ShowChoreRequest{Name: "architecture"})
	if err != nil {
		t.Fatal(err)
	}
	if shown.Chore.Name != added.Name || shown.Chore.Contract.Executor.Preferred != "reviewer" {
		t.Fatalf("shown chore = %+v", shown.Chore)
	}
}

func TestChoreAddRefusesADefinitionWithoutAnExecutor(t *testing.T) {
	local := openLocal(t)
	_, err := local.AddChore(context.Background(), AddChoreRequest{Chore: work.Chore{
		Name: "orphan", Cadence: "1d", Prompt: "no executor", Enabled: true,
	}})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v, want invalid", err)
	}
}

func TestChoreShowReportsAnUnknownNameAsNotFound(t *testing.T) {
	local := openLocal(t)
	_, err := local.ShowChore(context.Background(), ShowChoreRequest{Name: "missing"})
	if KindOf(err) != KindNotFound {
		t.Fatalf("got %v, want not found", err)
	}
}

func TestChoreListFiltersByExecutorAndDueSkipsClaimedDefinitions(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})
	addChoreForTest(t, local, work.Chore{Name: "dependencies", Executor: "auditor", Cadence: "1d"})

	all, err := local.ListChores(ctx, ListChoresRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Chores) != 2 {
		t.Fatalf("listed %d chores, want 2", len(all.Chores))
	}
	filtered, err := local.ListChores(ctx, ListChoresRequest{Executor: "auditor"})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered.Chores) != 1 || filtered.Chores[0].Name != "dependencies" {
		t.Fatalf("filtered chores = %+v", filtered.Chores)
	}

	due, err := local.DueChores(ctx, DueChoresRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(due.Chores) != 2 {
		t.Fatalf("due chores = %+v, want both", due.Chores)
	}
	claimChoreForTest(t, local, "architecture", "executor-1")
	due, err = local.DueChores(ctx, DueChoresRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(due.Chores) != 1 || due.Chores[0].Name != "dependencies" {
		t.Fatalf("due chores after a claim = %+v", due.Chores)
	}
}

func TestChoreClaimResumesForTheSameHolderAndConflictsForAnother(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})

	first := claimChoreForTest(t, local, "architecture", "executor-1")
	resumed := claimChoreForTest(t, local, "architecture", "executor-1")
	if resumed.ID != first.ID || resumed.Status != work.ChoreRunRunning {
		t.Fatalf("resumed run = %+v, first = %+v", resumed, first)
	}
	_, err := local.ClaimChore(ctx, ClaimChoreRequest{Name: "architecture", Holder: "executor-2"})
	if KindOf(err) != KindConflict || !errors.Is(err, work.ErrChoreClaimed) {
		t.Fatalf("got %v (%s), want a conflict carrying ErrChoreClaimed", err, KindOf(err))
	}
}

func TestChoreClaimOfADisabledDefinitionIsAConflict(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	if _, err := local.AddChore(ctx, AddChoreRequest{Chore: work.Chore{
		Name: "paused", Executor: "reviewer", Cadence: "1d", Prompt: "paused work",
	}}); err != nil {
		t.Fatal(err)
	}
	_, err := local.ClaimChore(ctx, ClaimChoreRequest{Name: "paused", Holder: "executor-1"})
	if KindOf(err) != KindConflict || !errors.Is(err, work.ErrChoreNotDue) {
		t.Fatalf("got %v (%s), want a conflict carrying ErrChoreNotDue", err, KindOf(err))
	}
}

func TestChoreClaimOfAnUnknownDefinitionIsNotFound(t *testing.T) {
	local := openLocal(t)
	_, err := local.ClaimChore(context.Background(), ClaimChoreRequest{Name: "missing", Holder: "executor-1"})
	if KindOf(err) != KindNotFound {
		t.Fatalf("got %v, want not found", err)
	}
}

func TestChoreOutcomeDescribesTheEnvelopeTheRunSnapshotted(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{
		Name: "architecture", Executor: "reviewer", Cadence: "1d",
		Contract: work.ChoreContract{
			Version:  work.ChoreContractVersion,
			Schedule: work.ChoreSchedule{Kind: work.ChoreScheduleInterval, Expression: "1d"},
			Output: work.ChoreOutputContract{
				Schema: "bitwing.findings", Version: 1,
				RequiredEvidence: []string{"report"}, Destination: work.ChoreResultFindings,
			},
		},
	})
	run := claimChoreForTest(t, local, "architecture", "executor-1")

	described, err := local.DescribeChoreOutcome(ctx, DescribeChoreOutcomeRequest{RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	envelope := described.Discovery.Envelope
	if envelope.RunID != run.ID || envelope.Holder != "executor-1" || len(envelope.Evidence) != 1 {
		t.Fatalf("described envelope = %+v", envelope)
	}
	if envelope.Evidence[0].Kind != "report" || string(envelope.Evidence[0].Value) != `"replace me"` {
		t.Fatalf("evidence placeholder = %+v", envelope.Evidence[0])
	}

	_, err = local.DescribeChoreOutcome(ctx, DescribeChoreOutcomeRequest{RunID: 424242})
	if KindOf(err) != KindNotFound {
		t.Fatalf("missing run: got %v, want not found", err)
	}
}

func TestChoreDeliverAcceptsOnceAndReplaysTheSameEnvelope(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})
	run := claimChoreForTest(t, local, "architecture", "executor-1")
	envelope := choreEnvelopeFor(t, local, run.ID, "architecture/run-1/v1")

	first, err := local.DeliverChoreOutcome(ctx, DeliverChoreOutcomeRequest{Envelope: envelope})
	if err != nil {
		t.Fatal(err)
	}
	if first.Receipt.Replay || first.Receipt.Outcome != work.ChoreRunSucceeded {
		t.Fatalf("first receipt = %+v", first.Receipt)
	}
	replay, err := local.DeliverChoreOutcome(ctx, DeliverChoreOutcomeRequest{Envelope: envelope})
	if err != nil {
		t.Fatal(err)
	}
	if !replay.Receipt.Replay || replay.Receipt.RunID != first.Receipt.RunID {
		t.Fatalf("replay receipt = %+v", replay.Receipt)
	}
}

func TestChoreDeliverRefusesARewrittenEnvelope(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})
	run := claimChoreForTest(t, local, "architecture", "executor-1")
	envelope := choreEnvelopeFor(t, local, run.ID, "architecture/run-1/v1")
	if _, err := local.DeliverChoreOutcome(ctx, DeliverChoreOutcomeRequest{Envelope: envelope}); err != nil {
		t.Fatal(err)
	}

	rewritten := envelope
	rewritten.Report = "a different story"
	_, err := local.DeliverChoreOutcome(ctx, DeliverChoreOutcomeRequest{Envelope: rewritten})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestChoreDeliverRefusesAnEnvelopeFromAnotherHolder(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})
	run := claimChoreForTest(t, local, "architecture", "executor-1")
	envelope := choreEnvelopeFor(t, local, run.ID, "architecture/run-1/v1")
	envelope.Holder = "executor-2"

	_, err := local.DeliverChoreOutcome(ctx, DeliverChoreOutcomeRequest{Envelope: envelope})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestChoreRunsPagesSummariesAndRejectsAnImpossibleLimit(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})
	run := claimChoreForTest(t, local, "architecture", "executor-1")

	listed, err := local.ListChoreRuns(ctx, ListChoreRunsRequest{Filter: work.ChoreRunPageFilter{Page: 1, Limit: 50}})
	if err != nil {
		t.Fatal(err)
	}
	if listed.Page.Total != 1 || len(listed.Page.Runs) != 1 || listed.Page.Runs[0].ID != run.ID {
		t.Fatalf("page = %+v", listed.Page)
	}
	if listed.Page.Runs[0].CompletedAt != nil {
		t.Fatalf("a live run reported a completion at %v", listed.Page.Runs[0].CompletedAt)
	}

	_, err = local.ListChoreRuns(ctx, ListChoreRunsRequest{Filter: work.ChoreRunPageFilter{Page: 1, Limit: 500}})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v, want invalid", err)
	}
}

func TestChoreOutcomesReadsOneRunAndTheWholeHistory(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})
	addChoreForTest(t, local, work.Chore{Name: "dependencies", Executor: "auditor", Cadence: "1d"})
	for _, chore := range []string{"architecture", "dependencies"} {
		run := claimChoreForTest(t, local, chore, "executor-1")
		envelope := choreEnvelopeFor(t, local, run.ID, chore+"/v1")
		if _, err := local.DeliverChoreOutcome(ctx, DeliverChoreOutcomeRequest{Envelope: envelope}); err != nil {
			t.Fatal(err)
		}
	}

	all, err := local.ListChoreOutcomes(ctx, ListChoreOutcomesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Deliveries) != 2 {
		t.Fatalf("history = %d deliveries, want 2", len(all.Deliveries))
	}
	byChore, err := local.ListChoreOutcomes(ctx, ListChoreOutcomesRequest{Chore: "dependencies"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byChore.Deliveries) != 1 || byChore.Deliveries[0].Receipt.Chore != "dependencies" {
		t.Fatalf("filtered history = %+v", byChore.Deliveries)
	}
	one, err := local.ListChoreOutcomes(ctx, ListChoreOutcomesRequest{RunID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(one.Deliveries) != 1 || one.Deliveries[0].Receipt.RunID != 1 {
		t.Fatalf("one run's history = %+v", one.Deliveries)
	}
}

func TestChoreOutcomesReportsAnUndeliveredRunAsTheMissingSentinel(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})
	run := claimChoreForTest(t, local, "architecture", "executor-1")
	client := clientFor(t, local, ServerOptions{}, "test")

	_, localErr := local.ListChoreOutcomes(ctx, ListChoreOutcomesRequest{RunID: run.ID})
	_, remoteErr := client.ListChoreOutcomes(ctx, ListChoreOutcomesRequest{RunID: run.ID})
	for name, err := range map[string]error{"local": localErr, "remote": remoteErr} {
		if !errors.Is(err, work.ErrChoreOutcomeMissing) || KindOf(err) != KindChoreOutcomeMissing {
			t.Fatalf("%s error %v (%s) does not carry the missing-outcome sentinel", name, err, KindOf(err))
		}
	}
}

func TestChoreOutcomeDiscoveryAnswersTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{
		Name: "architecture", Executor: "reviewer", Cadence: "1d",
		Contract: work.ChoreContract{
			Version:  work.ChoreContractVersion,
			Schedule: work.ChoreSchedule{Kind: work.ChoreScheduleInterval, Expression: "1d"},
			Output: work.ChoreOutputContract{
				Schema: "bitwing.findings", Version: 1,
				RequiredEvidence: []string{"report", "command_receipt"}, Destination: work.ChoreResultFindings,
			},
		},
	})
	run := claimChoreForTest(t, local, "architecture", "executor-1")
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.DescribeChoreOutcome(ctx, DescribeChoreOutcomeRequest{RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.DescribeChoreOutcome(ctx, DescribeChoreOutcomeRequest{RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	sameChoreJSON(t, "outcome discovery", want, got)
}

// A ticket disposition carries the two shapes a receipt can lose on the wire:
// the envelope's optional ticket pointer and its raw evidence values.
func TestChoreDeliveryOverHTTPStoresTheSameEnvelopeAndReceipt(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{
		Name: "architecture", Executor: "reviewer", Cadence: "1d",
		Contract: work.ChoreContract{
			Version:  work.ChoreContractVersion,
			Schedule: work.ChoreSchedule{Kind: work.ChoreScheduleInterval, Expression: "1d"},
			Output: work.ChoreOutputContract{
				Schema: "bitwing.findings", Version: 1,
				RequiredEvidence: []string{"report"}, Destination: work.ChoreResultTicket,
			},
		},
	})
	run := claimChoreForTest(t, local, "architecture", "executor-1")
	envelope := choreEnvelopeFor(t, local, run.ID, "architecture/run-1/v1")
	envelope.Evidence[0].Value = json.RawMessage(`{"lines":[1,2,3],"ok":true}`)
	envelope.Ticket = &work.ChoreTicketInput{Title: "Raise the audit finding", Body: "## Summary\nFound it.\n", Labels: []string{"audit"}}
	client := clientFor(t, local, ServerOptions{}, "test")

	delivered, err := client.DeliverChoreOutcome(ctx, DeliverChoreOutcomeRequest{Envelope: envelope})
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Receipt.Ticket == "" {
		t.Fatalf("receipt named no ticket: %+v", delivered.Receipt)
	}
	stored, err := local.ListChoreOutcomes(ctx, ListChoreOutcomesRequest{RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	sameChoreJSON(t, "delivered receipt", stored.Deliveries[0].Receipt, delivered.Receipt)
	sameChoreJSON(t, "stored envelope", envelope, stored.Deliveries[0].Envelope)
}

// work.ChoreRunPageFilter carries no JSON tags, so the request travels under
// Go field names; the page it selects must still match a local call.
func TestChoreRunsAnswerTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})
	run := claimChoreForTest(t, local, "architecture", "executor-1")
	envelope := choreEnvelopeFor(t, local, run.ID, "architecture/run-1/v1")
	if _, err := local.DeliverChoreOutcome(ctx, DeliverChoreOutcomeRequest{Envelope: envelope}); err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	filter := work.ChoreRunPageFilter{Chore: "architecture", Page: 1, Limit: 2, Snapshot: run.ID}
	want, err := local.ListChoreRuns(ctx, ListChoreRunsRequest{Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ListChoreRuns(ctx, ListChoreRunsRequest{Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	if got.Page.Snapshot != run.ID || got.Page.Limit != 2 || len(got.Page.Runs) != 1 {
		t.Fatalf("page over HTTP = %+v", got.Page)
	}
	sameChoreJSON(t, "run page", want, got)
}

// A settled chore carries optional timestamps; they must survive the wire as
// the same instants rather than as nulls.
func TestChoreDefinitionKeepsItsRunClockOverHTTP(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})
	run := claimChoreForTest(t, local, "architecture", "executor-1")
	envelope := choreEnvelopeFor(t, local, run.ID, "architecture/run-1/v1")
	if _, err := local.DeliverChoreOutcome(ctx, DeliverChoreOutcomeRequest{Envelope: envelope}); err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.ShowChore(ctx, ShowChoreRequest{Name: "architecture"})
	if err != nil {
		t.Fatal(err)
	}
	if want.Chore.LastRun == nil || want.Chore.LastAttempt == nil {
		t.Fatalf("settled chore = %+v", want.Chore)
	}
	got, err := client.ShowChore(ctx, ShowChoreRequest{Name: "architecture"})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Chore.LastRun.Equal(*want.Chore.LastRun) {
		t.Fatalf("last run over HTTP = %v, locally = %v", got.Chore.LastRun, want.Chore.LastRun)
	}
	sameChoreJSON(t, "chore definition", want, got)
}

func TestChoreAddAndListAnswerTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")

	added, err := client.AddChore(ctx, AddChoreRequest{Chore: work.Chore{
		Name: "sentry", Executor: "codex", Prompt: "inspect the issue", Enabled: true,
		PolicyRefs: []string{"repo:AGENTS.md"},
		Contract: work.ChoreContract{
			Version:  work.ChoreContractVersion,
			Schedule: work.ChoreSchedule{Kind: work.ChoreScheduleEvent, Expression: "sentry.issue"},
			Scope:    work.ChoreScope{Repositories: []string{"sparkwing"}},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if added.Chore.Contract.Schedule.Kind != work.ChoreScheduleEvent || added.Chore.Cadence != "" {
		t.Fatalf("added chore = %+v", added.Chore)
	}
	want, err := local.ListChores(ctx, ListChoresRequest{Executor: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ListChores(ctx, ListChoresRequest{Executor: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	sameChoreJSON(t, "chore listing", want, got)

	due, err := client.DueChores(ctx, DueChoresRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(due.Chores) != 0 {
		t.Fatalf("an event chore reported itself due: %+v", due.Chores)
	}
}

func TestChoreClaimOverHTTPCarriesTheConflictKind(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addChoreForTest(t, local, work.Chore{Name: "architecture", Executor: "reviewer", Cadence: "1d"})
	claimChoreForTest(t, local, "architecture", "executor-1")
	client := clientFor(t, local, ServerOptions{}, "test")

	resumed, err := client.ClaimChore(ctx, ClaimChoreRequest{Name: "architecture", Holder: "executor-1"})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Run.Holder != "executor-1" || resumed.Run.Status != work.ChoreRunRunning {
		t.Fatalf("resumed run over HTTP = %+v", resumed.Run)
	}
	_, err = client.ClaimChore(ctx, ClaimChoreRequest{Name: "architecture", Holder: "executor-2"})
	if KindOf(err) != KindConflict {
		t.Fatalf("got %v (%s), want a conflict", err, KindOf(err))
	}
}
