package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"
)

func testWorkflow(key string) WorkflowDefinition {
	return WorkflowDefinition{
		Key: key, Title: "Test workflow", InitialState: "draft",
		States: []WorkflowState{
			{Name: "draft", Label: "Draft", Order: 10, Queue: "next", Turn: TurnAgent},
			{Name: "building", Label: "Building", Order: 20, Queue: "now", Turn: TurnAgent},
			{Name: "complete", Label: "Complete", Order: 30, Terminal: true},
		},
		Transitions: []WorkflowTransition{
			{Name: "start", From: []string{"draft"}, To: "building"},
			{Name: "complete", From: []string{"building"}, To: "complete", Requirements: []WorkflowEvidenceRequirement{{Kind: "checks", RevisionBound: true}}},
		},
	}
}

func TestWorkflowPreviousMigrationPinsBuiltInIdempotently(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "previous.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE tickets (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		title TEXT NOT NULL,
		body TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'triage',
		priority TEXT NOT NULL DEFAULT 'P2',
		effort TEXT NOT NULL DEFAULT '',
		repo TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		workon_revision INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO tickets (title, status, created_at, updated_at) VALUES ('previous', 'ready', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("migrate previous database: %v", err)
	}
	defer func() { _ = s.Close() }()
	for i := 0; i < 2; i++ {
		if err := s.EnsureSchema(ctx); err != nil {
			t.Fatalf("idempotent migration %d: %v", i+1, err)
		}
	}
	ticket, err := s.GetTicket(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if ticket.WorkflowKey != DefaultWorkflowKey || ticket.WorkflowVersion != DefaultWorkflowVersion || ticket.WorkflowState != StatusReady {
		t.Fatalf("previous workflow pin = %s@%d/%s", ticket.WorkflowKey, ticket.WorkflowVersion, ticket.WorkflowState)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM workflow_versions WHERE workflow_key = ? AND version = ?`, DefaultWorkflowKey, DefaultWorkflowVersion).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("built-in definitions = %d, want 1", count)
	}
}

func TestWorkflowMigrationPreservesBuiltInFacts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "facts.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "preserved", Status: StatusReady})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE tickets SET turn = ?, rank = 7 WHERE id = ?`, TurnOwner, ticket.ID); err != nil {
		t.Fatal(err)
	}
	if err := recordEventWith(ctx, s.db, ticket.ID, EventTurn, TurnAgent, TurnOwner, "claude", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`DROP TABLE ticket_workflow_evidence`,
		`DROP TABLE workflow_versions`,
		`ALTER TABLE tickets DROP COLUMN workflow_state`,
		`ALTER TABLE tickets DROP COLUMN workflow_version`,
		`ALTER TABLE tickets DROP COLUMN workflow_key`,
	} {
		if _, err := db.Exec(statement); err != nil {
			_ = db.Close()
			t.Fatalf("simulate pre-workflow schema with %q: %v", statement, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("migrate built-in facts: %v", err)
	}
	defer func() { _ = s.Close() }()
	got, err := s.GetTicket(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusReady || got.WorkflowState != StatusReady || got.Turn != TurnOwner {
		t.Fatalf("lifecycle facts changed: %+v", got)
	}
	if got.Rank == nil || *got.Rank != 7 {
		t.Fatalf("queue facts changed: %+v", got)
	}
	events, err := s.ListTicketEvents(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Kind != EventTurn || events[0].To != TurnOwner {
		t.Fatalf("history changed: %+v", events)
	}
}

func TestWorkflowVersionPinDoesNotReinterpretExistingTicket(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	first, err := s.PutWorkflow(ctx, testWorkflow("delivery"))
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "pinned", WorkflowKey: first.Key})
	if err != nil {
		t.Fatal(err)
	}
	secondDef := testWorkflow("delivery")
	secondDef.InitialState = "building"
	second, err := s.PutWorkflow(ctx, secondDef)
	if err != nil {
		t.Fatal(err)
	}
	if second.Version != first.Version+1 {
		t.Fatalf("second version = %d, want %d", second.Version, first.Version+1)
	}
	reloaded, err := s.GetTicket(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.WorkflowVersion != first.Version || reloaded.WorkflowState != "draft" {
		t.Fatalf("ticket reinterpreted as %s@%d/%s", reloaded.WorkflowKey, reloaded.WorkflowVersion, reloaded.WorkflowState)
	}
}

func TestDefaultWorkflowKeyCannotBeShadowed(t *testing.T) {
	s := openTestStore(t)
	def := testWorkflow(DefaultWorkflowKey)
	if _, err := s.PutWorkflow(context.Background(), def); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("shadow built-in workflow error = %v", err)
	}
}

func TestWorkflowCacheReturnsIndependentDefinitions(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def, err := s.PutWorkflow(ctx, testWorkflow("cached"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.GetWorkflow(ctx, def.Key, def.Version)
	if err != nil {
		t.Fatal(err)
	}
	first.States[0].Label = "mutated by caller"
	first.Transitions[0].From[0] = "mutated"
	second, err := s.GetWorkflow(ctx, def.Key, def.Version)
	if err != nil {
		t.Fatal(err)
	}
	if second.States[0].Label != "Draft" || second.Transitions[0].From[0] != "draft" {
		t.Fatalf("cached workflow was mutated through a returned slice: %+v", second)
	}
}

func TestWorkflowTransitionRequiresEvidenceAtCurrentRevision(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def, err := s.PutWorkflow(ctx, testWorkflow("evidence"))
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "evidence", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.TransitionTicket(ctx, ticket.ID, "start", "", "builder", "start-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordWorkflowEvidence(ctx, ticket.ID, WorkflowEvidence{Kind: "checks", Revision: "old", Actor: "runner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TransitionTicket(ctx, ticket.ID, "complete", "new", "builder", "complete-1"); err == nil || !strings.Contains(err.Error(), "checks@new") {
		t.Fatalf("stale evidence error = %v", err)
	}
	edges, err := s.TicketTransitions(ctx, ticket.ID, "new")
	if err != nil {
		t.Fatal(err)
	}
	if len(edges) != 1 || len(edges[0].MissingEvidence) != 1 {
		t.Fatalf("transition discovery = %+v", edges)
	}
	if _, err := s.RecordWorkflowEvidence(ctx, ticket.ID, WorkflowEvidence{Kind: "checks", Revision: "new", Actor: "runner"}); err != nil {
		t.Fatal(err)
	}
	finished, err := s.TransitionTicket(ctx, ticket.ID, "complete", "new", "builder", "complete-1")
	if err != nil {
		t.Fatal(err)
	}
	if finished.Ticket.WorkflowState != "complete" || finished.Ticket.WorkflowMeta == nil || !finished.Ticket.WorkflowMeta.Terminal {
		t.Fatalf("finished workflow projection = %+v", finished)
	}
}

func TestWorkflowTransitionCompetesWithStateCAS(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def, err := s.PutWorkflow(ctx, testWorkflow("race"))
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "race", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.TransitionTicket(ctx, ticket.ID, "start", "", "builder", fmt.Sprintf("start-%d", i))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	var successes, failures int
	for err := range errs {
		if err == nil {
			successes++
		} else {
			failures++
		}
	}
	if successes != 1 || failures != 1 {
		t.Fatalf("competing transitions: successes=%d failures=%d", successes, failures)
	}
}

func TestQueueUsesWorkflowMetadataWithoutStateNameKnowledge(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def, err := s.PutWorkflow(ctx, testWorkflow("queue"))
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "custom queued", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	rank := 1
	ticket, err = s.UpdateTicket(ctx, ticket.ID, TicketUpdate{Rank: &rank}, "manager")
	if err != nil {
		t.Fatalf("rank metadata-queued ticket: %v", err)
	}
	if ticket.Rank == nil || *ticket.Rank != rank {
		t.Fatalf("custom queue rank = %v", ticket.Rank)
	}
	queue, err := s.Queue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(queue) != 1 || queue[0].Key != ticket.Key || queue[0].WorkflowMeta == nil || queue[0].WorkflowMeta.Queue != "next" {
		t.Fatalf("queue = %+v", queue)
	}
}

func TestWorkflowTerminalMetadataCannotBeDispatchable(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	badState := WorkflowDefinition{Key: "terminal-queue", InitialState: "open", States: []WorkflowState{
		{Name: "open", Label: "Open", Order: 10, Queue: "next", Turn: TurnAgent},
		{Name: "closed", Label: "Closed", Order: 20, Terminal: true, Queue: "next", Turn: TurnAgent},
	}, Transitions: []WorkflowTransition{{Name: "close", From: []string{"open"}, To: "closed"}}}
	if _, err := s.PutWorkflow(ctx, badState); err == nil || !strings.Contains(err.Error(), "terminal workflow state") {
		t.Fatalf("terminal queue/role publication error = %v", err)
	}

	badEdge := testWorkflow("terminal-edge-role")
	badEdge.Transitions[1].Turn = TurnOwner
	if _, err := s.PutWorkflow(ctx, badEdge); err == nil || !strings.Contains(err.Error(), "terminal state") {
		t.Fatalf("terminal transition role publication error = %v", err)
	}
}

func TestWorkflowTransitionDefensivelyClearsPreviousTerminalDispatchMetadata(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	// safety: an immutable definition published before publication rejected terminal queue and actor metadata.
	def := WorkflowDefinition{Key: "previous-terminal-dispatch", Version: 1, InitialState: "open", States: []WorkflowState{
		{Name: "open", Label: "Open", Order: 10, Queue: "next", Turn: TurnAgent},
		{Name: "closed", Label: "Closed", Order: 20, Terminal: true, Queue: "next", Turn: TurnAgent},
	}, Transitions: []WorkflowTransition{{Name: "close", From: []string{"open"}, To: "closed", Turn: TurnAgent}}}
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO workflow_versions (workflow_key, version, definition_json, created_at) VALUES (?, ?, ?, ?)`,
		def.Key, def.Version, string(raw), now()); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "old terminal metadata", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.TransitionTicket(ctx, ticket.ID, "close", "rev", "builder", "close/rev")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Ticket.Terminal() || result.Ticket.Turn != TurnNone {
		t.Fatalf("terminal transition retained dispatch role: %+v", result.Ticket)
	}
	queue, err := s.Queue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, queued := range queue {
		if queued.ID == ticket.ID {
			t.Fatalf("metadata-terminal ticket remained queued: %+v", queued)
		}
	}
}

func TestListTicketsUsesPinnedTerminalMetadataDespitePreviousNameCollisions(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def := WorkflowDefinition{Key: "previous-name-collisions", InitialState: StatusDone, States: []WorkflowState{
		{Name: StatusDone, Label: "Needs packaging", Order: 10, Queue: "next", Turn: TurnAgent},
		{Name: StatusCancelled, Label: "Needs retry", Order: 20, Queue: "next", Turn: TurnAgent},
		{Name: "released", Label: "Released", Order: 30, Terminal: true},
	}}
	def, err := s.PutWorkflow(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	doneNamed, err := s.CreateTicket(ctx, Ticket{Title: "active done name", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	cancelledNamed, err := s.CreateTicket(ctx, Ticket{Title: "active cancelled name", WorkflowKey: def.Key, WorkflowState: StatusCancelled})
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := s.CreateTicket(ctx, Ticket{Title: "actually terminal", WorkflowKey: def.Key, WorkflowState: "released"})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := s.ListTickets(ctx, TicketFilter{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, ticket := range listed {
		seen[ticket.ID] = true
	}
	if !seen[doneNamed.ID] || !seen[cancelledNamed.ID] || seen[terminal.ID] {
		t.Fatalf("default metadata-terminal list = %+v", listed)
	}
}

func TestDefaultWorkflowRefusesGenericTransitionWithoutMutation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "default workflow"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.TransitionTicket(ctx, ticket.ID, "resume", "", "builder", "resume-1"); err == nil || !strings.Contains(err.Error(), "lifecycle commands") {
		t.Fatalf("generic default-workflow transition error = %v", err)
	}
	got, err := s.GetTicket(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusTriage || got.WorkflowState != StatusTriage {
		t.Fatalf("default-workflow ticket mutated: %+v", got)
	}
	occurrences, err := s.ListWorkflowTransitionOccurrences(ctx, ticket.ID, 0)
	if err != nil || len(occurrences) != 0 {
		t.Fatalf("default-workflow occurrences = %+v, %v", occurrences, err)
	}
}

func TestWorkflowTransitionOccurrenceMakesSelfLoopExactlyOnce(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def := WorkflowDefinition{Key: "occurrences", InitialState: "open", States: []WorkflowState{
		{Name: "open", Label: "Open", Order: 10, Queue: "next", Turn: TurnAgent},
		{Name: "closed", Label: "Closed", Order: 20, Terminal: true},
	}, Transitions: []WorkflowTransition{
		{Name: "refresh", From: []string{"open"}, To: "open"},
		{Name: "close-fast", From: []string{"open"}, To: "closed"},
		{Name: "close-carefully", From: []string{"open"}, To: "closed"},
	}}
	def, err := s.PutWorkflow(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "occurrence", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.TransitionTicket(ctx, ticket.ID, "refresh", "rev-a", "builder", "refresh/rev-a")
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.TransitionTicket(ctx, ticket.ID, "refresh", "rev-a", "builder", "refresh/rev-a")
	if err != nil {
		t.Fatal(err)
	}
	if !replay.Replayed || replay.Occurrence.ID != first.Occurrence.ID {
		t.Fatalf("self-loop replay = %+v, first = %+v", replay, first)
	}
	if _, err := s.TransitionTicket(ctx, ticket.ID, "close-fast", "rev-a", "builder", "refresh/rev-a"); err == nil || !strings.Contains(err.Error(), "already bound") {
		t.Fatalf("reused identity error = %v", err)
	}
	closed, err := s.TransitionTicket(ctx, ticket.ID, "close-carefully", "rev-a", "builder", "close/rev-a")
	if err != nil {
		t.Fatal(err)
	}
	if closed.Occurrence.TransitionName != "close-carefully" || closed.Occurrence.FromState != "open" || closed.Occurrence.ToState != "closed" {
		t.Fatalf("ambiguous-edge receipt = %+v", closed.Occurrence)
	}
	occurrences, err := s.ListWorkflowTransitionOccurrences(ctx, ticket.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(occurrences) != 2 || occurrences[0].ID != first.Occurrence.ID || occurrences[1].ID != closed.Occurrence.ID {
		t.Fatalf("occurrences = %+v", occurrences)
	}
	var events int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ticket_events WHERE ticket_id = ? AND kind = ?`, ticket.ID, EventWorkflow).Scan(&events); err != nil || events != 2 {
		t.Fatalf("workflow events = %d, %v", events, err)
	}
}

func TestWorkflowTransitionConcurrentRetryConvergesOnOneOccurrence(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def := WorkflowDefinition{Key: "retry-race", InitialState: "open", States: []WorkflowState{
		{Name: "open", Label: "Open", Order: 10, Queue: "next", Turn: TurnAgent},
	}, Transitions: []WorkflowTransition{{Name: "refresh", From: []string{"open"}, To: "open"}}}
	def, err := s.PutWorkflow(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "retry race", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan WorkflowTransitionResult, 2)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := s.TransitionTicket(ctx, ticket.ID, "refresh", "rev", "builder", "refresh/rev")
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var occurrenceID int64
	for result := range results {
		if occurrenceID == 0 {
			occurrenceID = result.Occurrence.ID
		}
		if result.Occurrence.ID != occurrenceID {
			t.Fatalf("concurrent retry IDs diverged: %d and %d", occurrenceID, result.Occurrence.ID)
		}
	}
	occurrences, err := s.ListWorkflowTransitionOccurrences(ctx, ticket.ID, 0)
	if err != nil || len(occurrences) != 1 {
		t.Fatalf("concurrent occurrences = %+v, %v", occurrences, err)
	}
}

func TestCustomTransitionTurnHonorsBlockersAndRestoresTurnOverride(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def := WorkflowDefinition{Key: "blocked-overrides", InitialState: "draft", States: []WorkflowState{
		{Name: "draft", Label: "Draft", Order: 10, Queue: "next", Turn: TurnAgent},
		{Name: "active", Label: "Active", Order: 20, Queue: "now", Turn: TurnAgent},
	}, Transitions: []WorkflowTransition{
		{Name: "build", From: []string{"draft"}, To: "active", Turn: TurnAgent},
		// safety: the edge's turn must differ from the destination state's, or there is no override to reconstruct.
		{Name: "ask", From: []string{"draft"}, To: "active", Turn: TurnOwner},
	}}
	def, err := s.PutWorkflow(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := s.CreateTicket(ctx, Ticket{Title: "blocker", Status: StatusReady})
	if err != nil {
		t.Fatal(err)
	}
	blockedTarget, err := s.CreateTicket(ctx, Ticket{Title: "transition while blocked", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkTickets(ctx, blocker.ID, blockedTarget.ID, LinkBlocks); err != nil {
		t.Fatal(err)
	}
	blockedResult, err := s.TransitionTicket(ctx, blockedTarget.ID, "build", "rev", "builder", "build/rev")
	if err != nil {
		t.Fatal(err)
	}
	if blockedResult.Ticket.Turn != TurnNone {
		t.Fatalf("transition made blocked custom ticket dispatchable: %+v", blockedResult.Ticket)
	}

	overrideTarget, err := s.CreateTicket(ctx, Ticket{Title: "preserve override", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	overridden, err := s.TransitionTicket(ctx, overrideTarget.ID, "ask", "rev", "claude", "ask/rev")
	if err != nil {
		t.Fatal(err)
	}
	if overridden.Ticket.Turn != TurnOwner {
		t.Fatalf("the ask edge did not override its destination state's turn: %+v", overridden.Ticket)
	}
	if _, err := s.LinkTickets(ctx, blocker.ID, overrideTarget.ID, LinkBlocks); err != nil {
		t.Fatal(err)
	}
	blocked, err := s.GetTicket(ctx, overrideTarget.ID)
	if err != nil || blocked.Turn != TurnNone {
		t.Fatalf("an open blocker must outrank the edge's turn: %+v, %v", blocked, err)
	}
	if err := s.UnlinkTickets(ctx, blocker.ID, overrideTarget.ID, LinkBlocks); err != nil {
		t.Fatal(err)
	}
	// safety: the restore must reconstruct the edge's turn from its durable occurrence, not the state default.
	unblocked, err := s.GetTicket(ctx, overrideTarget.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unblocked.Turn != TurnOwner {
		t.Fatalf("clearing the blocker restored turn %q, want the ask edge's %q", unblocked.Turn, TurnOwner)
	}
}

func TestCustomTerminalTransitionClearsQueueFactsAndUnblocksDependents(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def := WorkflowDefinition{Key: "terminal", InitialState: "queued", States: []WorkflowState{
		{Name: "queued", Label: "Queued", Order: 10, Queue: "next", Turn: TurnAgent},
		{Name: "shipped", Label: "Shipped", Order: 20, Terminal: true},
	}, Transitions: []WorkflowTransition{{Name: "ship", From: []string{"queued"}, To: "shipped"}}}
	def, err := s.PutWorkflow(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := s.CreateTicket(ctx, Ticket{Title: "custom blocker", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	dependent, err := s.CreateTicket(ctx, Ticket{Title: "custom dependent", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE tickets SET rank = 4, defer_reason = 'queue only' WHERE id = ?`, blocker.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkTickets(ctx, blocker.ID, dependent.ID, LinkBlocks); err != nil {
		t.Fatal(err)
	}
	blocked, err := s.GetTicket(ctx, dependent.ID)
	if err != nil || blocked.Turn != TurnNone {
		t.Fatalf("dependent before terminal = %+v, %v", blocked, err)
	}
	if _, err := s.TransitionTicket(ctx, blocker.ID, "ship", "rev", "builder", "ship/rev"); err != nil {
		t.Fatal(err)
	}
	finished, err := s.GetTicket(ctx, blocker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finished.Rank != nil || finished.DeferReason != "" {
		t.Fatalf("terminal queue facts = rank %v defer %q", finished.Rank, finished.DeferReason)
	}
	unblocked, err := s.GetTicket(ctx, dependent.ID)
	if err != nil || unblocked.Turn != TurnAgent {
		t.Fatalf("dependent after terminal = %+v, %v", unblocked, err)
	}
}
