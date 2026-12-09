package work

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

var removedTables = []string{
	"runs", "worker_activities", "approvals", "agent_continuity",
	"messages", "agent_batons", "ticket_sessions", "agent_sessions",
	"agent_registry", "claim_leases", "review_claims", "review_items",
	"ticket_approvals", "group_sync_watermark", "stuck_merge_warning",
	"group_finish_warning", "merge_blockage_warning", "group_finish_attempt",
	"merge_heal_outbox", "merge_queue", "doc_links", "doc_labels", "docs",
	"standard_labels", "standards", "proposals", "decisions", "priorities",
	"ticket_aliases", "ticket_outgoing_messages", "ticket_release_actions",
	"deployment_outcomes", "logs", "fleet_backend_policy", "fleet_triggers",
	"fleet_overseer", "fleet_throttle", "fleet_graph", "ticket_role_map",
	"cycle_preexits", "chore_scheduler_state",
	"finding_run_receipts",
}

var removedColumns = map[string][]string{
	"groups":            {"type", "releasable", "owner"},
	"tickets":           {"session_group_id", "workon_revision", "base_anchor", "claim_generation", "assignee", "owner"},
	"chores":            {"target", "owner"},
	"chore_runs":        {"target"},
	"ticket_deliveries": {"files", "commit_sha", "delivered_at"},
	"ticket_labels":     {"added_at"},
}

func TestOpenDropsRemovedTables(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range removedTables {
		ddl := `CREATE TABLE ` + table + ` (id INTEGER PRIMARY KEY)`
		if table == "chore_scheduler_state" {
			ddl = `CREATE TABLE chore_scheduler_state (
				id INTEGER PRIMARY KEY, last_heartbeat TEXT NOT NULL, outcome TEXT NOT NULL,
				reason TEXT NOT NULL DEFAULT '', run_id INTEGER, updated_at TEXT NOT NULL)`
		}
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			t.Fatalf("seed %s: %v", table, err)
		}
	}
	for table, columns := range removedColumns {
		for _, column := range columns {
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN `+column+` TEXT`); err != nil {
				t.Fatalf("seed %s.%s: %v", table, column, err)
			}
		}
	}
	for _, trigger := range []string{"groups_status_insert_guard", "groups_status_update_guard"} {
		if _, err := s.db.ExecContext(ctx, `DROP TRIGGER `+trigger); err != nil {
			t.Fatal(err)
		}
	}
	groupResult, err := s.db.ExecContext(ctx, `INSERT INTO groups
		(parent_id, title, description, status, repo, created_at, updated_at, type, releasable, owner)
		VALUES (NULL, 'old release box', '', 'merged', '', '2026-01-01T00:00:00Z',
		'2026-01-01T00:00:00Z', 'release', 1, 'retired-dispatcher')`)
	if err != nil {
		t.Fatalf("seed removed group shape: %v", err)
	}
	groupID, err := groupResult.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO group_labels (group_id, label) VALUES (?, 'release'), (?, 'keep')`, groupID, groupID); err != nil {
		t.Fatalf("seed removed group labels: %v", err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "event migration host"})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"claim", "finish", "merge", "assignee"} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO ticket_events
			(ticket_id, kind, from_value, to_value, actor, authorized_by, created_at)
			VALUES (?, ?, '', 'old', 'test', '', '2026-01-01T00:00:00Z')`, ticket.ID, kind); err != nil {
			t.Fatalf("seed removed %s event: %v", kind, err)
		}
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES ('merge_queue_enabled', 'true')`); err != nil {
		t.Fatalf("seed removed setting: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	assertTablesAbsent(t, s, removedTables)
	assertColumnsAbsent(t, s, removedColumns)
	var settingCount int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM settings WHERE key = 'merge_queue_enabled'`).Scan(&settingCount); err != nil {
		t.Fatal(err)
	}
	if settingCount != 0 {
		t.Error("removed merge_queue_enabled setting survived migration")
	}
	var status string
	if err := s.db.QueryRowContext(ctx, `SELECT status FROM groups WHERE id = ?`, groupID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != GroupTriage {
		t.Errorf("migrated group status = %q, want %q", status, GroupTriage)
	}
	var labels []string
	rows, err := s.db.QueryContext(ctx, `SELECT label FROM group_labels WHERE group_id = ? ORDER BY label`, groupID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			t.Fatal(err)
		}
		labels = append(labels, label)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(labels) != 1 || labels[0] != "keep" {
		t.Errorf("migrated group labels = %v, want [keep]", labels)
	}
	var oldEvents int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ticket_events WHERE kind NOT IN (?, ?, ?, ?)`,
		EventStatus, EventGroup, EventTurn, EventWorkflow).Scan(&oldEvents); err != nil {
		t.Fatal(err)
	}
	if oldEvents != 0 {
		t.Errorf("%d unsupported ticket events survived migration", oldEvents)
	}
}

func TestOpenRemovesSettledLegacyDeliveriesAndTheirColumns(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.CreateTicket(ctx, Ticket{Title: "still owed"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateTicket(ctx, Ticket{Title: "already settled"})
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		`ALTER TABLE ticket_deliveries ADD COLUMN files TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ticket_deliveries ADD COLUMN commit_sha TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ticket_deliveries ADD COLUMN delivered_at TEXT NOT NULL DEFAULT ''`,
	} {
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DeclareDelivery(ctx, first.ID, "vault", "lead", "still needed"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ticket_deliveries
		(ticket_id, repo, status, note, declared_by, withdrawn_reason, created_at, files, commit_sha, delivered_at)
		VALUES (?, 'archive', 'delivered', '', 'lead', '', ?, 'a.md', 'abc123', ?)`, second.ID, now(), now()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	rows, err := s.ListDeliveries(ctx, first.ID)
	if err != nil || len(rows) != 1 || rows[0].Status != DeliveryPending {
		t.Fatalf("pending delivery did not survive: %+v, err=%v", rows, err)
	}
	rows, err = s.ListDeliveries(ctx, second.ID)
	if err != nil || len(rows) != 0 {
		t.Fatalf("settled legacy delivery remains: %+v, err=%v", rows, err)
	}
	assertColumnsAbsent(t, s, map[string][]string{
		"ticket_deliveries": {"files", "commit_sha", "delivered_at"},
	})
}

func TestReleaseMigrationRetriesWithoutDuplicateGroups(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE releases (name TEXT PRIMARY KEY, created_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE release_tickets (release_name TEXT NOT NULL, ticket_id INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO releases VALUES
		('one', '2026-01-01T00:00:00Z'), ('two', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_second_release BEFORE INSERT ON groups
		WHEN NEW.title = 'two' BEGIN SELECT RAISE(ABORT, 'retry me'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, path); err == nil {
		t.Fatal("release migration unexpectedly succeeded")
	}
	raw, err := sql.Open("sqlite", workDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	var groups, releases int
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE title IN ('one', 'two')`).Scan(&groups); err != nil {
		t.Fatal(err)
	}
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM releases`).Scan(&releases); err != nil {
		t.Fatal(err)
	}
	if groups != 0 || releases != 2 {
		t.Fatalf("failed migration escaped transaction: groups=%d releases=%d", groups, releases)
	}
	if _, err := raw.ExecContext(ctx, `DROP TRIGGER reject_second_release`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE title IN ('one', 'two')`).Scan(&groups); err != nil {
		t.Fatal(err)
	}
	if groups != 2 {
		t.Fatalf("retry created %d migrated groups, want 2", groups)
	}
	assertTablesAbsent(t, s, []string{"releases", "release_tickets"})
}

func TestFreshLedgerCreatesNoRemovedTables(t *testing.T) {
	s := openTestStore(t)
	assertTablesAbsent(t, s, removedTables)
	assertColumnsAbsent(t, s, removedColumns)
}

func assertTablesAbsent(t *testing.T, s *Store, tables []string) {
	t.Helper()
	for _, table := range tables {
		var count int
		if err := s.db.QueryRowContext(context.Background(),
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("removed table %s still exists", table)
		}
	}
}

func assertColumnsAbsent(t *testing.T, s *Store, tables map[string][]string) {
	t.Helper()
	for table, columns := range tables {
		for _, column := range columns {
			var count int
			if err := s.db.QueryRowContext(context.Background(),
				`SELECT COUNT(*) FROM pragma_table_info('`+table+`') WHERE name = ?`, column).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Errorf("removed column %s.%s still exists", table, column)
			}
		}
	}
}
