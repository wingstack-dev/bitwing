package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func previousTurnSchema(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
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
		workon_revision INTEGER NOT NULL DEFAULT 0,
		awaiting_role TEXT NOT NULL DEFAULT '',
		readiness TEXT NOT NULL DEFAULT '',
		requires_review INTEGER NOT NULL DEFAULT 1,
		review_waived_by TEXT NOT NULL DEFAULT '',
		requires_unit_tests INTEGER NOT NULL DEFAULT 1,
		unit_tests_waived_by TEXT NOT NULL DEFAULT '',
		requires_integration_tests INTEGER NOT NULL DEFAULT 1,
		integration_tests_waived_by TEXT NOT NULL DEFAULT ''
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE ticket_links (
		from_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
		to_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
		type TEXT NOT NULL,
		created_at TEXT NOT NULL,
		PRIMARY KEY (from_id, to_id, type)
	)`); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ title, status, role, readiness string }{
		{"builder seat", "in_flight", "builder", "builder"},
		{"reviewer seat", "in_flight", "reviewer", "reviewer"},
		{"manager seat", "triage", "manager", ""},
		{"agent-elm seat", "ready", "agent-elm", ""},
		{"owner seat", "in_flight", "owner", ""},
		{"blanked by the old status writer", "ready", "", ""},
		{"blanked and blocked", "ready", "", ""},
		{"the open blocker", "ready", "", ""},
		{"landed with a stale seat", "done", "builder", "builder"},
		{"parked in finalization", "finalization", "manager", ""},
	} {
		if _, err := db.Exec(
			`INSERT INTO tickets (title, status, awaiting_role, readiness, created_at, updated_at)
			 VALUES (?, ?, ?, ?, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
			row.title, row.status, row.role, row.readiness); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(
		`INSERT INTO ticket_links (from_id, to_id, type, created_at)
		 SELECT b.id, t.id, 'blocks', '2026-01-01T00:00:00Z'
		 FROM tickets t, tickets b
		 WHERE t.title = 'blanked and blocked' AND b.title = 'the open blocker'`); err != nil {
		t.Fatal(err)
	}
	// safety: a pre-existing ticket@1 mirror row, so a regression from upsert back to
	// INSERT OR IGNORE cannot go unnoticed.
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS workflow_versions (
		workflow_key TEXT NOT NULL,
		version INTEGER NOT NULL,
		definition_json TEXT NOT NULL,
		created_at TEXT NOT NULL,
		PRIMARY KEY (workflow_key, version)
	)`); err != nil {
		t.Fatal(err)
	}
	stale := `{"key":"ticket","version":1,"title":"Bitwing ticket lifecycle","initial_state":"triage","states":[
		{"name":"triage","label":"triage","order":10,"role":"manager"},
		{"name":"ready","label":"ready","order":20,"queue":"next","role":"builder"},
		{"name":"in_flight","label":"in flight","order":30,"queue":"now","role":"builder"},
		{"name":"finalization","label":"finalization","order":40,"queue":"now","role":"manager"},
		{"name":"done","label":"done","order":50,"terminal":true},
		{"name":"cancelled","label":"cancelled","order":60,"terminal":true}],
		"transitions":[{"name":"finalize","from":["in_flight"],"to":"finalization","role":"manager"}]}`
	if _, err := db.Exec(
		`INSERT INTO workflow_versions (workflow_key, version, definition_json, created_at)
		 VALUES ('ticket', 1, ?, '2026-01-01T00:00:00Z')`, stale); err != nil {
		t.Fatal(err)
	}
}

func TestTurnMigrationCollapsesSeatsOntoTwoParties(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "previous-turn.db")
	previousTurnSchema(t, path)

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("migrate previous turn schema: %v", err)
	}
	defer func() { _ = s.Close() }()

	want := map[string]string{
		"builder seat":   TurnAgent,
		"reviewer seat":  TurnAgent,
		"manager seat":   TurnAgent,
		"agent-elm seat": TurnAgent,
		"owner seat":     TurnOwner,
		// safety: a blank seat is reseated, unless an open blocker means nobody is waiting.
		"blanked by the old status writer": TurnAgent,
		"blanked and blocked":              TurnNone,
		"the open blocker":                 TurnAgent,
		"landed with a stale seat":         TurnNone,
		"parked in finalization":           TurnAgent,
	}
	tickets, err := s.ListTickets(ctx, TicketFilter{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(tickets) != len(want) {
		t.Fatalf("migrated tickets = %d, want %d", len(tickets), len(want))
	}
	for _, got := range tickets {
		expected, ok := want[got.Title]
		if !ok {
			t.Errorf("unexpected ticket %q", got.Title)
			continue
		}
		if got.Turn != expected {
			t.Errorf("%q turn = %q, want %q", got.Title, got.Turn, expected)
		}
	}
}

func TestTurnMigrationReturnsFinalizationToInFlight(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "finalization.db")
	previousTurnSchema(t, path)

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("migrate previous turn schema: %v", err)
	}
	defer func() { _ = s.Close() }()

	if slices.Contains(TicketStatuses, "finalization") {
		t.Fatal("finalization is still a valid status")
	}
	var stragglers int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tickets WHERE status = 'finalization' OR workflow_state = 'finalization'`).
		Scan(&stragglers); err != nil {
		t.Fatal(err)
	}
	if stragglers != 0 {
		t.Errorf("tickets left in finalization = %d, want 0", stragglers)
	}
	tickets, err := s.ListTickets(ctx, TicketFilter{All: true, Query: "parked"})
	if err != nil || len(tickets) != 1 {
		t.Fatalf("parked ticket lookup = %+v, err = %v", tickets, err)
	}
	if tickets[0].Status != StatusInFlight || tickets[0].WorkflowState != StatusInFlight {
		t.Errorf("parked ticket = %s/%s, want in_flight", tickets[0].Status, tickets[0].WorkflowState)
	}
}

func TestTurnMigrationDropsRemovedColumnsAndRefreshesTheMirror(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "dropped.db")
	previousTurnSchema(t, path)

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("migrate previous turn schema: %v", err)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("reopen after migration: %v", err)
	}
	defer func() { _ = s.Close() }()

	rows, err := s.db.QueryContext(ctx, `SELECT name FROM pragma_table_info('tickets')`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	columns := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !columns["turn"] {
		t.Error("tickets.turn is missing")
	}
	for _, removed := range []string{
		"awaiting_role", "readiness",
		"requires_review", "review_waived_by",
		"requires_unit_tests", "unit_tests_waived_by",
		"requires_integration_tests", "integration_tests_waived_by",
	} {
		if columns[removed] {
			t.Errorf("tickets.%s survived the migration", removed)
		}
	}

	var raw string
	if err := s.db.QueryRowContext(ctx,
		`SELECT definition_json FROM workflow_versions WHERE workflow_key = ? AND version = ?`,
		DefaultWorkflowKey, DefaultWorkflowVersion).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var stored WorkflowDefinition
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		t.Fatal(err)
	}
	for _, state := range stored.States {
		if state.Name == "finalization" {
			t.Error("the mirrored built-in definition still carries finalization")
		}
		if state.Turn != TurnNone && !slices.Contains(Turns, state.Turn) {
			t.Errorf("stored state %q seats unknown turn %q", state.Name, state.Turn)
		}
	}
	if strings.Contains(raw, `"role":`) {
		t.Errorf("the mirrored definition still uses the role key:\n%s", raw)
	}
}

func TestTurnMigrationFinishesAfterACrashBeforeTheDrops(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "crashed.db")
	previousTurnSchema(t, path)

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE tickets ADD COLUMN awaiting_role TEXT NOT NULL DEFAULT 'builder'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen after a crash before the drops: %v", err)
	}
	defer func() { _ = s.Close() }()

	var resurrected int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('tickets') WHERE name = 'awaiting_role'`).
		Scan(&resurrected); err != nil {
		t.Fatal(err)
	}
	if resurrected != 0 {
		t.Error("the reopen left awaiting_role in place; the drops must not be guarded by the backfill mark")
	}
	tickets, err := s.ListTickets(ctx, TicketFilter{All: true, Query: "owner seat"})
	if err != nil || len(tickets) != 1 {
		t.Fatalf("owner-seat lookup = %+v, err = %v", tickets, err)
	}
	if tickets[0].Turn != TurnOwner {
		t.Errorf("turn = %q, want %q: the crash recovery rewrote a migrated value", tickets[0].Turn, TurnOwner)
	}
}

func TestWorkflowRoleKeysMigrateToTurn(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	previous := `{"key":"previous","version":1,"initial_state":"drafting","states":[
		{"name":"drafting","label":"Drafting","order":10,"queue":"next","role":"builder"},
		{"name":"checking","label":"Checking","order":20,"queue":"now","role":"reviewer"},
		{"name":"asking","label":"Asking","order":30,"queue":"now","role":"owner"},
		{"name":"shipped","label":"Shipped","order":40,"terminal":true}],
		"transitions":[
		{"name":"check","from":["drafting"],"to":"checking","role":"reviewer"},
		{"name":"ask","from":["checking"],"to":"asking","role":"owner"}]}`
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO workflow_versions (workflow_key, version, definition_json, created_at)
		 VALUES ('previous', 1, ?, '2026-01-01T00:00:00Z')`, previous); err != nil {
		t.Fatal(err)
	}
	if err := s.migrateWorkflowTurns(ctx); err != nil {
		t.Fatal(err)
	}

	def, err := s.GetWorkflow(ctx, "previous", 1)
	if err != nil {
		t.Fatalf("read migrated definition: %v", err)
	}
	wantStates := map[string]string{
		"drafting": TurnAgent,
		"checking": TurnAgent,
		"asking":   TurnOwner,
		"shipped":  TurnNone,
	}
	for _, state := range def.States {
		if want := wantStates[state.Name]; state.Turn != want {
			t.Errorf("state %q turn = %q, want %q", state.Name, state.Turn, want)
		}
	}
	wantEdges := map[string]string{"check": TurnAgent, "ask": TurnOwner}
	for _, edge := range def.Transitions {
		if want := wantEdges[edge.Name]; edge.Turn != want {
			t.Errorf("transition %q turn = %q, want %q", edge.Name, edge.Turn, want)
		}
	}

	ticket, err := s.CreateTicket(ctx, Ticket{Title: "pinned to a previous workflow", WorkflowKey: "previous", WorkflowVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	if ticket.Turn != TurnAgent {
		t.Errorf("pinned ticket turn = %q, want %q", ticket.Turn, TurnAgent)
	}
	if _, err := s.TransitionTicket(ctx, ticket.ID, "check", "", "claude", "check-1"); err != nil {
		t.Fatal(err)
	}
	asked, err := s.TransitionTicket(ctx, ticket.ID, "ask", "", "claude", "ask-1")
	if err != nil {
		t.Fatal(err)
	}
	if asked.Ticket.Turn != TurnOwner {
		t.Errorf("after the ask edge turn = %q, want %q", asked.Ticket.Turn, TurnOwner)
	}
}

// A comma-separated list cannot carry an empty element, so "none" spells the
// empty turn.
func TestTurnFilterSelectsEachPartyIncludingNobody(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	agent, err := s.CreateTicket(ctx, Ticket{Title: "on the agent", Status: StatusInFlight})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := s.CreateTicket(ctx, Ticket{Title: "on the human", Status: StatusInFlight})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RaiseEscalation(ctx, owner.ID, "claude", "which way?", TurnOwner); err != nil {
		t.Fatal(err)
	}
	landed, err := s.CreateTicket(ctx, Ticket{Title: "on nobody", Status: StatusDone})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		filter string
		want   []string
	}{
		{TurnAgent, []string{agent.Key}},
		{TurnOwner, []string{owner.Key}},
		{"none", []string{landed.Key}},
		{TurnOwner + ",none", []string{owner.Key, landed.Key}},
	} {
		got, err := s.ListTickets(ctx, TicketFilter{Turn: tc.filter, All: true})
		if err != nil {
			t.Fatalf("--turn %s: %v", tc.filter, err)
		}
		keys := make([]string, len(got))
		for i, ticket := range got {
			keys[i] = ticket.Key
		}
		slices.Sort(keys)
		wanted := slices.Clone(tc.want)
		slices.Sort(wanted)
		if !slices.Equal(keys, wanted) {
			t.Errorf("--turn %s matched %v, want %v", tc.filter, keys, wanted)
		}
	}
}
