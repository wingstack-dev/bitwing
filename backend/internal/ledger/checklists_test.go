package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func publishTestChecklist(t *testing.T, l *Local, name string) work.ChecklistDefinition {
	t.Helper()
	return publishNamedChecklist(t, l, name, "Release check")
}

func publishNamedChecklist(t *testing.T, l *Local, name, title string) work.ChecklistDefinition {
	t.Helper()
	zero := 0
	published, err := l.PublishChecklist(context.Background(), PublishChecklistRequest{Publish: work.ChecklistPublish{
		ExpectedVersion: &zero,
		Definition: work.ChecklistDefinition{
			Name: name, Title: title, Instructions: "Record the target version first.",
			Steps: []work.ChecklistStepDefinition{
				{Key: "check", Title: "Check", Instructions: "Run checks", Required: true},
				{Key: "announce", Title: "Announce", Instructions: "Tell the room"},
			},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return published.Definition
}

func startTestRun(t *testing.T, l *Local, name string) work.ChecklistRun {
	t.Helper()
	started, err := l.StartChecklistRun(context.Background(), StartChecklistRunRequest{
		Start: work.ChecklistStart{Name: name, Title: "First release", Context: "source abc", Actor: "tester"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return started.Run
}

func TestPublishChecklistAllocatesTheNextVersion(t *testing.T) {
	local := openLocal(t)
	first := publishTestChecklist(t, local, "release-check")
	if first.Version != 1 || len(first.Steps) != 2 {
		t.Fatalf("published %+v", first)
	}
	second, err := local.PublishChecklist(t.Context(), PublishChecklistRequest{Publish: work.ChecklistPublish{
		Definition: work.ChecklistDefinition{
			Name: "release-check", Title: "Release check",
			Steps: []work.ChecklistStepDefinition{{Key: "check", Title: "Check", Instructions: "Run checks", Required: true}},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if second.Definition.Version != 2 {
		t.Fatalf("second version = %d, want 2", second.Definition.Version)
	}
}

func TestPublishChecklistReportsAStaleExpectedVersionAsAConflict(t *testing.T) {
	local := openLocal(t)
	publishTestChecklist(t, local, "release-check")
	stale := 0
	_, err := local.PublishChecklist(t.Context(), PublishChecklistRequest{Publish: work.ChecklistPublish{
		ExpectedVersion: &stale,
		Definition: work.ChecklistDefinition{
			Name: "release-check", Title: "Release check",
			Steps: []work.ChecklistStepDefinition{{Key: "check", Title: "Check", Instructions: "Run checks", Required: true}},
		},
	}})
	if !errors.Is(err, work.ErrChecklistConflict) {
		t.Fatalf("got %v (%s), want a conflict", err, KindOf(err))
	}
	if !errors.Is(err, work.ErrChecklistConflict) {
		t.Fatalf("error %v does not wrap the conflict sentinel", err)
	}
}

func TestPublishChecklistRejectsAnInvalidDefinition(t *testing.T) {
	local := openLocal(t)
	_, err := local.PublishChecklist(t.Context(), PublishChecklistRequest{Publish: work.ChecklistPublish{
		Definition: work.ChecklistDefinition{Name: "Not Kebab", Title: "Bad", Steps: []work.ChecklistStepDefinition{{Key: "a", Title: "A", Instructions: "Do"}}},
	}})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestShowChecklistReadsAVersionAndKeepsItsNotFoundSentinel(t *testing.T) {
	local := openLocal(t)
	publishTestChecklist(t, local, "release-check")
	shown, err := local.ShowChecklist(t.Context(), ShowChecklistRequest{Name: "release-check"})
	if err != nil {
		t.Fatal(err)
	}
	if shown.Definition.Instructions != "Record the target version first." {
		t.Fatalf("shown %+v", shown.Definition)
	}
	_, err = local.ShowChecklist(t.Context(), ShowChecklistRequest{Name: "absent"})
	if KindOf(err) != KindChecklistNotFound || !errors.Is(err, work.ErrChecklistNotFound) {
		t.Fatalf("missing checklist: got %v (%s)", err, KindOf(err))
	}
}

func TestListChecklistsFiltersMatchesAndPagesThem(t *testing.T) {
	local := openLocal(t)
	publishNamedChecklist(t, local, "alpha-check", "Alpha")
	publishNamedChecklist(t, local, "beta-check", "Beta")
	publishNamedChecklist(t, local, "gamma-other", "Gamma")
	all, err := local.ListChecklists(t.Context(), ListChecklistsRequest{Query: "check", Page: 1, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if all.Matched != 2 || len(all.Definitions) != 1 || all.Definitions[0].Name != "alpha-check" || !all.More {
		t.Fatalf("first page = %+v", all)
	}
	last, err := local.ListChecklists(t.Context(), ListChecklistsRequest{Query: "check", Page: 2, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Definitions) != 1 || last.Definitions[0].Name != "beta-check" || last.More {
		t.Fatalf("last page = %+v", last)
	}
	beyond, err := local.ListChecklists(t.Context(), ListChecklistsRequest{Page: 1 << 40, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(beyond.Definitions) != 0 || beyond.Matched != 3 || beyond.More {
		t.Fatalf("page past the end = %+v", beyond)
	}
	if _, err := local.ListChecklists(t.Context(), ListChecklistsRequest{Limit: 500}); KindOf(err) != KindInvalid {
		t.Fatalf("oversized limit: got %v", err)
	}
}

func TestStartChecklistRunPinsTheDefinitionSnapshot(t *testing.T) {
	local := openLocal(t)
	publishTestChecklist(t, local, "release-check")
	run := startTestRun(t, local, "release-check")
	if run.Key != "WR-1" || run.Version != 1 || len(run.Steps) != 2 {
		t.Fatalf("run %+v", run)
	}
	if run.Definition.Instructions != "Record the target version first." {
		t.Fatalf("run definition %+v", run.Definition)
	}
	if run.Steps[0].Status != work.ChecklistStepPending {
		t.Fatalf("first step %+v", run.Steps[0])
	}
}

func TestListChecklistRunsFiltersByStatusAndCountsPages(t *testing.T) {
	local := openLocal(t)
	publishTestChecklist(t, local, "release-check")
	startTestRun(t, local, "release-check")
	startTestRun(t, local, "release-check")
	listed, err := local.ListChecklistRuns(t.Context(), ListChecklistRunsRequest{
		Filter: work.ChecklistRunFilter{Status: work.ChecklistRunInProgress, Limit: 1, Page: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if listed.Page.Total != 2 || listed.Page.Pages != 2 || len(listed.Page.Runs) != 1 {
		t.Fatalf("page = %+v", listed.Page)
	}
	if listed.Page.Runs[0].RequiredTotal != 1 || listed.Page.Runs[0].RequiredDone != 0 {
		t.Fatalf("summary = %+v", listed.Page.Runs[0])
	}
	if _, err := local.ListChecklistRuns(t.Context(), ListChecklistRunsRequest{
		Filter: work.ChecklistRunFilter{Status: "nonsense"},
	}); KindOf(err) != KindInvalid {
		t.Fatalf("bad status: got %v", err)
	}
}

func TestShowChecklistRunRejectsAKeyThatIsNotARunKey(t *testing.T) {
	local := openLocal(t)
	_, err := local.ShowChecklistRun(t.Context(), ShowChecklistRunRequest{Run: "nonsense"})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
	_, err = local.ShowChecklistRun(t.Context(), ShowChecklistRunRequest{Run: "WR-404"})
	if KindOf(err) != KindChecklistNotFound {
		t.Fatalf("missing run: got %v (%s)", err, KindOf(err))
	}
}

func TestNextChecklistStepNamesTheFirstUnresolvedStep(t *testing.T) {
	local := openLocal(t)
	publishTestChecklist(t, local, "release-check")
	run := startTestRun(t, local, "release-check")
	first, err := local.NextChecklistStep(t.Context(), NextChecklistStepRequest{Run: run.Key})
	if err != nil {
		t.Fatal(err)
	}
	if first.Next.Step == nil || first.Next.Step.Key != "check" || first.Next.ReadyToFinish {
		t.Fatalf("next = %+v", first.Next)
	}
	if _, err := local.UpdateChecklistStep(t.Context(), UpdateChecklistStepRequest{
		Run: run.Key, Step: "check", Update: work.ChecklistStepUpdate{Status: work.ChecklistStepDone, Evidence: "Checks passed", Actor: "tester"},
	}); err != nil {
		t.Fatal(err)
	}
	after, err := local.NextChecklistStep(t.Context(), NextChecklistStepRequest{Run: run.Key})
	if err != nil {
		t.Fatal(err)
	}
	if after.Next.Step == nil || after.Next.Step.Key != "announce" || !after.Next.ReadyToFinish {
		t.Fatalf("next after the required step = %+v", after.Next)
	}
}

func TestUpdateChecklistStepRefusesDoneWithoutEvidenceAndHonoursTheExpectedRevision(t *testing.T) {
	local := openLocal(t)
	publishTestChecklist(t, local, "release-check")
	run := startTestRun(t, local, "release-check")
	_, err := local.UpdateChecklistStep(t.Context(), UpdateChecklistStepRequest{
		Run: run.Key, Step: "check", Update: work.ChecklistStepUpdate{Status: work.ChecklistStepDone},
	})
	if KindOf(err) != KindInvalid {
		t.Fatalf("done without evidence: got %v (%s)", err, KindOf(err))
	}
	stale := 7
	_, err = local.UpdateChecklistStep(t.Context(), UpdateChecklistStepRequest{
		Run: run.Key, Step: "check", Update: work.ChecklistStepUpdate{Status: work.ChecklistStepDone, Evidence: "Checks passed", ExpectedRevision: &stale},
	})
	if !errors.Is(err, work.ErrChecklistConflict) {
		t.Fatalf("stale revision: got %v (%s)", err, KindOf(err))
	}
	_, err = local.UpdateChecklistStep(t.Context(), UpdateChecklistStepRequest{
		Run: run.Key, Step: "absent", Update: work.ChecklistStepUpdate{Status: work.ChecklistStepInProgress},
	})
	if KindOf(err) != KindChecklistNotFound {
		t.Fatalf("unknown step: got %v (%s)", err, KindOf(err))
	}
}

func TestFinishChecklistRunWaitsForEveryRequiredStep(t *testing.T) {
	local := openLocal(t)
	publishTestChecklist(t, local, "release-check")
	run := startTestRun(t, local, "release-check")
	if _, err := local.FinishChecklistRun(t.Context(), FinishChecklistRunRequest{Run: run.Key, Finish: work.ChecklistFinish{Actor: "tester"}}); KindOf(err) != KindInvalid {
		t.Fatalf("early finish: got %v", err)
	}
	if _, err := local.UpdateChecklistStep(t.Context(), UpdateChecklistStepRequest{
		Run: run.Key, Step: "check", Update: work.ChecklistStepUpdate{Status: work.ChecklistStepDone, Evidence: "Checks passed"},
	}); err != nil {
		t.Fatal(err)
	}
	finished, err := local.FinishChecklistRun(t.Context(), FinishChecklistRunRequest{Run: run.Key, Finish: work.ChecklistFinish{Actor: "tester", Note: "Shipped"}})
	if err != nil {
		t.Fatal(err)
	}
	if finished.Run.Status != work.ChecklistRunDone || finished.Run.CompletedAt == nil {
		t.Fatalf("finished %+v", finished.Run)
	}
}

func TestCancelChecklistRunRequiresAReasonAndKeepsProgress(t *testing.T) {
	local := openLocal(t)
	publishTestChecklist(t, local, "release-check")
	run := startTestRun(t, local, "release-check")
	if _, err := local.CancelChecklistRun(t.Context(), CancelChecklistRunRequest{Run: run.Key, Cancel: work.ChecklistCancel{Actor: "tester"}}); KindOf(err) != KindInvalid {
		t.Fatalf("reasonless cancel: got %v", err)
	}
	cancelled, err := local.CancelChecklistRun(t.Context(), CancelChecklistRunRequest{Run: run.Key, Cancel: work.ChecklistCancel{Actor: "tester", Reason: "Superseded"}})
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Run.Status != work.ChecklistRunCancelled || len(cancelled.Run.Steps) != 2 {
		t.Fatalf("cancelled %+v", cancelled.Run)
	}
}

// A run crosses the wire with a pointer-optional expected revision going out
// and a pointer-optional next step coming back, the filter struct carries no
// JSON tags of its own, and work's run identity is the WR-n key, since the
// store's row id is marked json:"-" and never leaves the ledger host.
func TestChecklistRunsAnswerTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	publishTestChecklist(t, local, "release-check")
	run := startTestRun(t, local, "release-check")
	client := clientFor(t, local, ServerOptions{}, "test")

	revision := 0
	update := UpdateChecklistStepRequest{
		Run: run.Key, Step: "check",
		Update: work.ChecklistStepUpdate{Status: work.ChecklistStepDone, Evidence: "Checks passed", ExpectedRevision: &revision, Actor: "tester"},
	}
	if _, err := client.UpdateChecklistStep(ctx, update); err != nil {
		t.Fatal(err)
	}
	if _, err := client.UpdateChecklistStep(ctx, update); !errors.Is(err, work.ErrChecklistConflict) {
		t.Fatalf("replayed expected revision: got %v (%s)", err, KindOf(err))
	}

	wantNext, err := local.NextChecklistStep(ctx, NextChecklistStepRequest{Run: run.Key})
	if err != nil {
		t.Fatal(err)
	}
	gotNext, err := client.NextChecklistStep(ctx, NextChecklistStepRequest{Run: run.Key})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotNext, wantNext) {
		t.Fatalf("client next %+v, local %+v", gotNext.Next, wantNext.Next)
	}

	filter := ListChecklistRunsRequest{Filter: work.ChecklistRunFilter{Name: "release-check", Status: work.ChecklistRunInProgress, Query: "First", Page: 1, Limit: 10}}
	wantPage, err := local.ListChecklistRuns(ctx, filter)
	if err != nil {
		t.Fatal(err)
	}
	gotPage, err := client.ListChecklistRuns(ctx, filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotPage.Page.Runs) != 1 || gotPage.Page.Runs[0].ID != 0 {
		t.Fatalf("the store's row id is not on the wire, yet the client saw %+v", gotPage.Page.Runs)
	}
	for i := range wantPage.Page.Runs {
		wantPage.Page.Runs[i].ID = 0
	}
	if !reflect.DeepEqual(gotPage, wantPage) {
		t.Fatalf("client page %+v, local %+v", gotPage.Page, wantPage.Page)
	}
}

// ChecklistPublish.ExpectedVersion is a pointer so that requiring version zero
// differs from not requiring a version at all; omitempty must not erase it.
func TestPublishChecklistKeepsAnExpectedVersionOfZeroOverTheWire(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")
	zero := 0
	definition := work.ChecklistDefinition{
		Name: "wire-check", Title: "Wire check",
		Steps: []work.ChecklistStepDefinition{{Key: "check", Title: "Check", Instructions: "Run checks", Required: true}},
	}
	published, err := client.PublishChecklist(ctx, PublishChecklistRequest{Publish: work.ChecklistPublish{Definition: definition, ExpectedVersion: &zero}})
	if err != nil {
		t.Fatal(err)
	}
	if published.Definition.Version != 1 {
		t.Fatalf("published %+v", published.Definition)
	}
	_, err = client.PublishChecklist(ctx, PublishChecklistRequest{Publish: work.ChecklistPublish{Definition: definition, ExpectedVersion: &zero}})
	if !errors.Is(err, work.ErrChecklistConflict) {
		t.Fatalf("replayed expected version zero: got %v (%s)", err, KindOf(err))
	}
}

func TestChecklistNotFoundKeepsItsSentinelAcrossTheWire(t *testing.T) {
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")
	_, err := client.ShowChecklist(context.Background(), ShowChecklistRequest{Name: "absent"})
	if KindOf(err) != KindChecklistNotFound || !errors.Is(err, work.ErrChecklistNotFound) {
		t.Fatalf("remote missing checklist: got %v (%s)", err, KindOf(err))
	}
}

func putTestWorkflow(t *testing.T, l *Local, key string) work.WorkflowDefinition {
	t.Helper()
	published, err := l.PutTicketWorkflow(context.Background(), PutTicketWorkflowRequest{Definition: work.WorkflowDefinition{
		Key: key, Title: "Custom flow", InitialState: "open",
		States: []work.WorkflowState{
			{Name: "open", Label: "Open", Order: 10, Queue: "next", Turn: work.TurnAgent},
			{Name: "closed", Label: "Closed", Order: 20, Terminal: true},
		},
		Transitions: []work.WorkflowTransition{{
			Name: "close", From: []string{"open"}, To: "closed",
			Requirements: []work.WorkflowEvidenceRequirement{{Kind: "checks", RevisionBound: true}},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return published.Definition
}

func createTestTicket(t *testing.T, l *Local, workflowKey string) work.Ticket {
	t.Helper()
	ticket, err := l.Store().CreateTicket(context.Background(), work.Ticket{
		Title: "Custom workflow ticket", Body: "## Summary\nA ticket.\n", WorkflowKey: workflowKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	return ticket
}

func TestPutTicketWorkflowAppendsVersionsAndShowTakesTheLatest(t *testing.T) {
	local := openLocal(t)
	first := putTestWorkflow(t, local, "custom-flow")
	if first.Version != 1 {
		t.Fatalf("first version = %d", first.Version)
	}
	second := putTestWorkflow(t, local, "custom-flow")
	if second.Version != 2 {
		t.Fatalf("second version = %d", second.Version)
	}
	latest, err := local.ShowTicketWorkflow(t.Context(), ShowTicketWorkflowRequest{Key: "custom-flow"})
	if err != nil {
		t.Fatal(err)
	}
	if latest.Definition.Version != 2 {
		t.Fatalf("latest = %+v", latest.Definition)
	}
	pinned, err := local.ShowTicketWorkflow(t.Context(), ShowTicketWorkflowRequest{Key: "custom-flow", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	if pinned.Definition.Version != 1 {
		t.Fatalf("pinned = %+v", pinned.Definition)
	}
	if _, err := local.ShowTicketWorkflow(t.Context(), ShowTicketWorkflowRequest{Key: "absent"}); KindOf(err) != KindNotFound {
		t.Fatalf("missing workflow: got %v", err)
	}
}

func TestPutTicketWorkflowRefusesTheReservedDefaultKey(t *testing.T) {
	local := openLocal(t)
	_, err := local.PutTicketWorkflow(t.Context(), PutTicketWorkflowRequest{Definition: work.WorkflowDefinition{
		Key: work.DefaultWorkflowKey, InitialState: "open",
		States: []work.WorkflowState{{Name: "open", Label: "Open", Order: 10, Terminal: true}},
	}})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestListTicketWorkflowsIncludesTheBuiltInLifecycle(t *testing.T) {
	local := openLocal(t)
	putTestWorkflow(t, local, "custom-flow")
	listed, err := local.ListTicketWorkflows(t.Context(), ListTicketWorkflowsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, def := range listed.Definitions {
		keys[def.Key] = true
	}
	if !keys[work.DefaultWorkflowKey] || !keys["custom-flow"] {
		t.Fatalf("listed %+v", keys)
	}
}

func TestTicketTransitionsNameTheEvidenceStillMissing(t *testing.T) {
	local := openLocal(t)
	def := putTestWorkflow(t, local, "custom-flow")
	ticket := createTestTicket(t, local, def.Key)
	discovered, err := local.TicketTransitions(t.Context(), TicketTransitionsRequest{Ticket: ticket.Key, Revision: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if len(discovered.Transitions) != 1 || len(discovered.Transitions[0].MissingEvidence) != 1 {
		t.Fatalf("transitions = %+v", discovered.Transitions)
	}
	if discovered.Transitions[0].Name != "close" || discovered.Transitions[0].To != "closed" {
		t.Fatalf("transition = %+v", discovered.Transitions[0])
	}
	if _, err := local.TicketTransitions(t.Context(), TicketTransitionsRequest{Ticket: "not-a-key"}); KindOf(err) != KindInvalid {
		t.Fatalf("unparseable key: got %v", err)
	}
}

func TestTransitionTicketAppliesAnEdgeAndReplaysAnIdempotencyKey(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	def := putTestWorkflow(t, local, "custom-flow")
	ticket := createTestTicket(t, local, def.Key)
	if _, err := local.TransitionTicket(ctx, TransitionTicketRequest{
		Ticket: ticket.Key, Name: "close", Revision: "abc", Actor: "tester", IdempotencyKey: "close-abc",
	}); KindOf(err) != KindConflict {
		t.Fatal("closed a ticket whose evidence gate was unmet")
	}
	if _, err := local.RecordWorkflowEvidence(ctx, RecordWorkflowEvidenceRequest{
		Ticket: ticket.Key, Evidence: work.WorkflowEvidence{Kind: "checks", Revision: "abc", Payload: json.RawMessage(`{"ok":true}`), Actor: "tester"},
	}); err != nil {
		t.Fatal(err)
	}
	applied, err := local.TransitionTicket(ctx, TransitionTicketRequest{
		Ticket: ticket.Key, Name: "close", Revision: "abc", Actor: "tester", IdempotencyKey: "close-abc",
	})
	if err != nil {
		t.Fatal(err)
	}
	if applied.Result.Ticket.WorkflowState != "closed" || applied.Result.Replayed {
		t.Fatalf("applied %+v", applied.Result)
	}
	replayed, err := local.TransitionTicket(ctx, TransitionTicketRequest{
		Ticket: ticket.Key, Name: "close", Revision: "abc", Actor: "tester", IdempotencyKey: "close-abc",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !replayed.Result.Replayed || replayed.Result.Occurrence.ID != applied.Result.Occurrence.ID {
		t.Fatalf("replayed %+v", replayed.Result)
	}

	receipts, err := local.TicketTransitionOccurrences(ctx, TicketTransitionOccurrencesRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if len(receipts.Occurrences) != 1 || receipts.Occurrences[0].IdempotencyKey != "close-abc" {
		t.Fatalf("receipts = %+v", receipts.Occurrences)
	}
	after, err := local.TicketTransitionOccurrences(ctx, TicketTransitionOccurrencesRequest{Ticket: ticket.Key, After: receipts.Occurrences[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Occurrences) != 0 {
		t.Fatalf("receipts after the cursor = %+v", after.Occurrences)
	}
}

func TestTransitionTicketRefusesTheBuiltInLifecycle(t *testing.T) {
	local := openLocal(t)
	ticket := createTestTicket(t, local, "")
	_, err := local.TransitionTicket(t.Context(), TransitionTicketRequest{
		Ticket: ticket.Key, Name: "resume", Actor: "tester", IdempotencyKey: "resume-1",
	})
	if KindOf(err) != KindConflict {
		t.Fatalf("got %v (%s), want a conflict", err, KindOf(err))
	}
}

func TestRecordWorkflowEvidenceRejectsAnEmptyKind(t *testing.T) {
	local := openLocal(t)
	ticket := createTestTicket(t, local, "")
	_, err := local.RecordWorkflowEvidence(t.Context(), RecordWorkflowEvidenceRequest{
		Ticket: ticket.Key, Evidence: work.WorkflowEvidence{Payload: json.RawMessage(`{}`)},
	})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

// The evidence payload is opaque: it is never decoded into a Go value, so
// integers wider than a float64 and key order come back exactly as sent.
func TestWorkflowEvidencePayloadSurvivesTheWireByteForByte(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := createTestTicket(t, local, "")
	client := clientFor(t, local, ServerOptions{}, "test")
	payload := json.RawMessage(`{"z":1,"n":123456789012345678901234567890,"f":0.1000000000000000055511151231257827,"s":"é\u0000ü","nested":{"a":[1,2,{"b":null}]}}`)

	recorded, err := client.RecordWorkflowEvidence(ctx, RecordWorkflowEvidenceRequest{
		Ticket: ticket.Key, Evidence: work.WorkflowEvidence{Kind: "checks", Revision: "abc", Payload: payload, Actor: "tester"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(recorded.Evidence.Payload) != string(payload) {
		t.Fatalf("remote payload\n got %s\nwant %s", recorded.Evidence.Payload, payload)
	}
	local2, err := local.RecordWorkflowEvidence(ctx, RecordWorkflowEvidenceRequest{
		Ticket: ticket.Key, Evidence: work.WorkflowEvidence{Kind: "checks", Revision: "abc", Payload: payload, Actor: "tester"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(local2.Evidence.Payload) != string(payload) {
		t.Fatalf("local payload\n got %s\nwant %s", local2.Evidence.Payload, payload)
	}
	if !reflect.DeepEqual(recorded.Evidence.Payload, local2.Evidence.Payload) {
		t.Fatalf("client %s, local %s", recorded.Evidence.Payload, local2.Evidence.Payload)
	}
}

// json.Marshal escapes <, > and & inside a json.RawMessage, so a payload
// carrying them reaches the ledger as an equivalent JSON document rather than
// the same bytes; every other byte is preserved exactly.
func TestWorkflowEvidencePayloadWithHTMLCharactersStaysEquivalent(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := createTestTicket(t, local, "")
	client := clientFor(t, local, ServerOptions{}, "test")
	payload := json.RawMessage(`{"cmd":"a<b>c&d"}`)

	recorded, err := client.RecordWorkflowEvidence(ctx, RecordWorkflowEvidenceRequest{
		Ticket: ticket.Key, Evidence: work.WorkflowEvidence{Kind: "checks", Payload: payload, Actor: "tester"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var want, got map[string]any
	if err := json.Unmarshal(payload, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(recorded.Evidence.Payload, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("remote payload decoded to %+v, want %+v", got, want)
	}
}

func TestTicketTransitionsAnswerTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	def := putTestWorkflow(t, local, "custom-flow")
	ticket := createTestTicket(t, local, def.Key)
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.TicketTransitions(ctx, TicketTransitionsRequest{Ticket: ticket.Key, Revision: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.TicketTransitions(ctx, TicketTransitionsRequest{Ticket: ticket.Key, Revision: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("client %+v, local %+v", got.Transitions, want.Transitions)
	}

	wantDef, err := local.ShowTicketWorkflow(ctx, ShowTicketWorkflowRequest{Key: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	gotDef, err := client.ShowTicketWorkflow(ctx, ShowTicketWorkflowRequest{Key: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDef, wantDef) {
		t.Fatalf("client %+v, local %+v", gotDef.Definition, wantDef.Definition)
	}
}
