package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/sqlitepath"

	_ "modernc.org/sqlite"
)

type Store struct {
	db            *sql.DB
	workflowMu    sync.RWMutex
	workflowCache map[string]WorkflowDefinition
	// MaxEscalationLevel bounds escalation travel; zero means DefaultMaxEscalationLevel.
	MaxEscalationLevel int
}

func DBPath() string {
	if p := os.Getenv("BITWING_DB"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".bitwing", "bitwing.db")
	}
	return filepath.Join(home, ".bitwing", "bitwing.db")
}

func refuseDefaultDBInTest(path string) error {
	if !testing.Testing() || os.Getenv("BITWING_DB") != "" {
		return nil
	}
	if filepath.Clean(path) != filepath.Clean(DBPath()) {
		return nil
	}
	return fmt.Errorf("refusing to open the default work database %s from a test: set BITWING_DB to a temp path", path)
}

// Open opens (creating if needed) the work database at path and runs migrations.
// Under `go test` BITWING_DB must point at a temp path or Open fails.
func Open(ctx context.Context, path string) (*Store, error) {
	if err := refuseDefaultDBInTest(path); err != nil {
		return nil, err
	}
	s, err := openWritableStore(path)
	if err != nil {
		return nil, err
	}
	if err := s.migrate(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.activateKeyPrefix(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func openWritableStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	db, err := sql.Open("sqlite", workDSN(path))
	if err != nil {
		return nil, err
	}
	// safety: one connection per process: two pooled connections deadlock under WAL on a read-then-upgrade.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return &Store{db: db}, nil
}

func OpenReadOnly(ctx context.Context, path string) (*Store, error) {
	if err := refuseDefaultDBInTest(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", readOnlyWorkDSN(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	s := &Store{db: db}
	if err := s.activateKeyPrefix(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// _txlock=immediate takes the write lock at BEGIN, so a cross-process wait happens up front.
func workDSN(path string) string {
	return sqlitepath.URI(path) +
		"?_txlock=immediate" +
		"&_pragma=busy_timeout(10000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=foreign_keys(1)"
}

func readOnlyWorkDSN(path string) string {
	return sqlitepath.URI(path) +
		"?mode=ro" +
		"&_pragma=busy_timeout(10000)" +
		"&_pragma=query_only(1)" +
		"&_pragma=foreign_keys(1)"
}

func (s *Store) Close() error { return s.db.Close() }

// EnsureSchema re-applies pending migrations in place so a stale store can retry. Idempotent.
func (s *Store) EnsureSchema(ctx context.Context) error {
	return s.migrate(ctx)
}

func (s *Store) migrate(ctx context.Context) error {
	if err := s.migrateChecklists(ctx); err != nil {
		return err
	}
	if err := s.migrateChoreNames(ctx); err != nil {
		return err
	}
	queries := []string{
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS tickets (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			body TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'triage',
			priority TEXT NOT NULL DEFAULT 'P2',
			effort TEXT NOT NULL DEFAULT '',
			repo TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS workflow_versions (
			workflow_key TEXT NOT NULL,
			version INTEGER NOT NULL,
			definition_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (workflow_key, version)
		);`,
		`CREATE TABLE IF NOT EXISTS ticket_workflow_evidence (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			revision TEXT NOT NULL DEFAULT '',
			payload_json TEXT NOT NULL DEFAULT '{}',
			actor TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			UNIQUE (ticket_id, kind, revision)
		);`,
		`CREATE TABLE IF NOT EXISTS delivery_profile_versions (
			profile_key TEXT NOT NULL,
			version INTEGER NOT NULL,
			definition_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (profile_key, version)
		);`,
		`CREATE TABLE IF NOT EXISTS ticket_delivery_profile_pins (
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			repo TEXT NOT NULL,
			profile_key TEXT NOT NULL,
			profile_version INTEGER NOT NULL,
			definition_json TEXT NOT NULL,
			pinned_at TEXT NOT NULL,
			PRIMARY KEY (ticket_id, repo)
		);`,
		`CREATE TABLE IF NOT EXISTS ticket_delivery_profile_opt_outs (
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			repo TEXT NOT NULL,
			reason TEXT NOT NULL,
			actor TEXT NOT NULL DEFAULT '',
			decided_at TEXT NOT NULL,
			PRIMARY KEY (ticket_id, repo)
		);`,
		`CREATE TABLE IF NOT EXISTS delivery_stage_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			repo TEXT NOT NULL,
			stage_key TEXT NOT NULL,
			attempt INTEGER NOT NULL,
			holder TEXT NOT NULL,
			started_at TEXT NOT NULL,
			completed_at TEXT,
			outcome TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			evidence_ids_json TEXT NOT NULL DEFAULT '[]',
			revision TEXT NOT NULL DEFAULT '',
			release_id TEXT NOT NULL DEFAULT '',
			UNIQUE (ticket_id, repo, stage_key, attempt)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_delivery_stage_runs_ticket
			ON delivery_stage_runs(ticket_id, id);`,
		`CREATE TABLE IF NOT EXISTS workflow_transition_occurrences (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			workflow_key TEXT NOT NULL,
			workflow_version INTEGER NOT NULL,
			transition_name TEXT NOT NULL,
			from_state TEXT NOT NULL,
			to_state TEXT NOT NULL,
			revision TEXT NOT NULL DEFAULT '',
			actor TEXT NOT NULL DEFAULT '',
			idempotency_key TEXT NOT NULL,
			created_at TEXT NOT NULL,
			UNIQUE (ticket_id, idempotency_key)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_workflow_transition_occurrences_ticket
		 ON workflow_transition_occurrences(ticket_id, id);`,
		`CREATE TABLE IF NOT EXISTS ticket_labels (
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			label TEXT NOT NULL,
			PRIMARY KEY (ticket_id, label)
		);`,
		`CREATE TABLE IF NOT EXISTS ticket_comments (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			author TEXT NOT NULL,
			body TEXT NOT NULL,
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS groups (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			parent_id INTEGER REFERENCES groups(id),
			title TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'triage',
			repo TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS group_labels (
			group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
			label TEXT NOT NULL,
			PRIMARY KEY (group_id, label)
		);`,
		`CREATE TABLE IF NOT EXISTS revisions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entity TEXT NOT NULL,
			entity_key TEXT NOT NULL,
			field TEXT NOT NULL,
			value TEXT NOT NULL,
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS escalations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			question TEXT NOT NULL,
			raised_by TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'open',
			audience TEXT NOT NULL DEFAULT 'owner',
			level INTEGER NOT NULL DEFAULT 1,
			resolution TEXT NOT NULL DEFAULT '',
			resolved_by TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			resolved_at TEXT
		);`,
		`CREATE TABLE IF NOT EXISTS ticket_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			from_value TEXT NOT NULL DEFAULT '',
			to_value TEXT NOT NULL DEFAULT '',
			actor TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS findings (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			fingerprint TEXT NOT NULL UNIQUE,
			source TEXT NOT NULL,
			kind TEXT NOT NULL DEFAULT 'check',
			severity TEXT NOT NULL DEFAULT 'medium',
			title TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'open',
			repo TEXT NOT NULL DEFAULT '',
			actor TEXT NOT NULL DEFAULT '',
			linked_ticket TEXT NOT NULL DEFAULT '',
			ticket_id INTEGER REFERENCES tickets(id) ON DELETE SET NULL,
			dismiss_reason TEXT NOT NULL DEFAULT '',
			streak INTEGER NOT NULL DEFAULT 0,
			breaches INTEGER NOT NULL DEFAULT 0,
			first_seen TEXT NOT NULL,
			last_seen TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS check_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source TEXT NOT NULL,
			outcome TEXT NOT NULL,
			reason TEXT NOT NULL DEFAULT '',
			reported INTEGER NOT NULL DEFAULT 0,
			at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS chores (
			name TEXT PRIMARY KEY,
			prompt TEXT NOT NULL,
			executor TEXT NOT NULL,
			cadence TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			last_run TEXT,
			last_attempt TEXT,
			last_outcome TEXT NOT NULL DEFAULT '',
			policy_refs TEXT NOT NULL DEFAULT '[]',
			contract_json TEXT NOT NULL DEFAULT '{}'
		);`,
		`CREATE TABLE IF NOT EXISTS chore_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			chore_name TEXT NOT NULL REFERENCES chores(name) ON DELETE CASCADE,
			status TEXT NOT NULL,
			holder TEXT NOT NULL,
			executor TEXT NOT NULL,
			cadence TEXT NOT NULL DEFAULT '',
			previous_run TEXT,
			prompt TEXT NOT NULL,
			policy_refs TEXT NOT NULL DEFAULT '[]',
			contract_json TEXT NOT NULL DEFAULT '{}',
			report TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL,
			completed_at TEXT
		);`,
		`CREATE TABLE IF NOT EXISTS chore_outcome_deliveries (
			run_id INTEGER PRIMARY KEY REFERENCES chore_runs(id) ON DELETE CASCADE,
			idempotency_key TEXT NOT NULL,
			envelope_version INTEGER NOT NULL,
			envelope_hash TEXT NOT NULL,
			envelope_json TEXT NOT NULL,
			receipt_json TEXT NOT NULL,
			delivered_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS chore_scheduler_runs (
			run_id INTEGER PRIMARY KEY REFERENCES chore_runs(id) ON DELETE CASCADE,
			root_run_id INTEGER NOT NULL,
			trigger_kind TEXT NOT NULL,
			trigger_value TEXT NOT NULL DEFAULT '',
			delivery_key TEXT NOT NULL DEFAULT '',
			attempt INTEGER NOT NULL,
			claim_timeout TEXT NOT NULL,
			claim_expires_at TEXT NOT NULL,
			retry_backoff TEXT NOT NULL DEFAULT '',
			retry_after TEXT NOT NULL DEFAULT '',
			max_attempts INTEGER NOT NULL,
			escalate_after INTEGER NOT NULL,
			escalation_audience TEXT NOT NULL,
			escalation_due INTEGER NOT NULL DEFAULT 0,
			remediation_performed INTEGER NOT NULL DEFAULT 0,
			adapter_id TEXT NOT NULL DEFAULT 'default',
			stale_after TEXT NOT NULL DEFAULT '15m0s'
		);`,
		`CREATE TABLE IF NOT EXISTS chore_scheduler_heartbeats (
			adapter_id TEXT PRIMARY KEY,
			last_heartbeat TEXT NOT NULL,
			outcome TEXT NOT NULL,
			reason TEXT NOT NULL DEFAULT '',
			run_id INTEGER,
			stale_after TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS chore_event_deliveries (
			event TEXT NOT NULL,
			delivery_key TEXT NOT NULL,
			chore_name TEXT NOT NULL REFERENCES chores(name) ON DELETE CASCADE,
			status TEXT NOT NULL,
			run_id INTEGER REFERENCES chore_runs(id) ON DELETE SET NULL,
			received_at TEXT NOT NULL,
			claimed_at TEXT,
			PRIMARY KEY (event, delivery_key)
		);`,
		// safety: opaque per-consumer JSON. Nothing in bitwing may branch on it; see ext.go.
		`CREATE TABLE IF NOT EXISTS ticket_ext (
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			namespace TEXT NOT NULL,
			data TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (ticket_id, namespace)
		);`,
		`CREATE TABLE IF NOT EXISTS ticket_links (
			from_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			to_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			type TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (from_id, to_id, type)
		);`,
		`CREATE TABLE IF NOT EXISTS ticket_deliveries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
			repo TEXT NOT NULL,
			status TEXT NOT NULL,
			note TEXT NOT NULL DEFAULT '',
			declared_by TEXT NOT NULL DEFAULT '',
			withdrawn_reason TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			UNIQUE (ticket_id, repo)
		);`,
		`CREATE TABLE IF NOT EXISTS activities (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			message TEXT NOT NULL,
			kind TEXT NOT NULL DEFAULT 'other',
			actor TEXT NOT NULL DEFAULT '',
			ticket TEXT NOT NULL DEFAULT '',
			grp TEXT NOT NULL DEFAULT '',
			commit_sha TEXT NOT NULL DEFAULT '',
			standard TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS finding_labels (
			finding_id INTEGER NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
			label TEXT NOT NULL,
			added_at TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (finding_id, label)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_finding_labels_label ON finding_labels(label, finding_id);`,
		`CREATE INDEX IF NOT EXISTS idx_findings_source_status ON findings(source, status);`,
		`CREATE INDEX IF NOT EXISTS idx_check_runs_source ON check_runs(source, id);`,
		`CREATE INDEX IF NOT EXISTS idx_chore_runs_chore ON chore_runs(chore_name, id);`,
		`CREATE INDEX IF NOT EXISTS idx_chore_outcomes_delivered ON chore_outcome_deliveries(delivered_at, run_id);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_chore_runs_active
		 ON chore_runs(chore_name) WHERE status = 'running';`,
		`CREATE INDEX IF NOT EXISTS idx_chore_scheduler_root
		 ON chore_scheduler_runs(root_run_id, attempt);`,
		`DROP INDEX IF EXISTS idx_chore_scheduler_delivery;`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_chore_scheduler_delivery_v2
		 ON chore_scheduler_runs(trigger_kind, trigger_value, delivery_key) WHERE delivery_key != '' AND attempt = 1;`,
		`CREATE INDEX IF NOT EXISTS idx_chore_event_deliveries_pending
		 ON chore_event_deliveries(status, received_at, event, delivery_key);`,
		`CREATE INDEX IF NOT EXISTS idx_ticket_events_ticket ON ticket_events(ticket_id, id);`,
		`CREATE INDEX IF NOT EXISTS idx_ticket_workflow_evidence ON ticket_workflow_evidence(ticket_id, kind, revision);`,
		`CREATE INDEX IF NOT EXISTS idx_escalations_ticket ON escalations(ticket_id, status);`,
		`CREATE INDEX IF NOT EXISTS idx_tickets_status ON tickets(status);`,
		`CREATE INDEX IF NOT EXISTS idx_revisions_entity ON revisions(entity, entity_key, field);`,
		`CREATE INDEX IF NOT EXISTS idx_ticket_links_from ON ticket_links(from_id, type);`,
		`CREATE INDEX IF NOT EXISTS idx_ticket_links_to ON ticket_links(to_id, type);`,
		`CREATE INDEX IF NOT EXISTS idx_activities_ticket ON activities(ticket, id);`,
		`CREATE INDEX IF NOT EXISTS idx_activities_kind ON activities(kind, id);`,
	}
	for _, q := range queries {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	var schedulerState int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'chore_scheduler_state'`).Scan(&schedulerState); err != nil {
		return fmt.Errorf("inspect scheduler state migration source: %w", err)
	}
	if schedulerState != 0 {
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO chore_scheduler_heartbeats
			(adapter_id, last_heartbeat, outcome, reason, run_id, stale_after, updated_at)
		 SELECT 'default', last_heartbeat, outcome, reason, run_id, '15m0s', updated_at
		 FROM chore_scheduler_state WHERE id = 1`); err != nil {
			return fmt.Errorf("migrate scheduler state: %w", err)
		}
		if _, err := s.db.ExecContext(ctx, `DROP TABLE chore_scheduler_state`); err != nil {
			return fmt.Errorf("drop migrated scheduler state: %w", err)
		}
	}
	// hack: SQLite has no ADD COLUMN IF NOT EXISTS; a duplicate-column error means already current.
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE tickets ADD COLUMN effort TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate effort column: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE tickets SET effort = UPPER(effort)`); err != nil {
		return fmt.Errorf("migrate effort case: %w", err)
	}
	if err := s.migrateChoreClocks(ctx); err != nil {
		return err
	}
	if err := s.migrateChoreOutcome(ctx); err != nil {
		return err
	}
	for _, column := range []struct {
		name string
		ddl  string
	}{
		{"policy_refs", `ALTER TABLE chores ADD COLUMN policy_refs TEXT NOT NULL DEFAULT '[]'`},
		{"contract_json", `ALTER TABLE chores ADD COLUMN contract_json TEXT NOT NULL DEFAULT '{}'`},
	} {
		if _, err := s.db.ExecContext(ctx, column.ddl); err != nil &&
			!strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate chore %s column: %w", column.name, err)
		}
	}
	for _, column := range []struct {
		name string
		ddl  string
	}{
		{"adapter_id", `ALTER TABLE chore_scheduler_runs ADD COLUMN adapter_id TEXT NOT NULL DEFAULT 'default'`},
		{"stale_after", `ALTER TABLE chore_scheduler_runs ADD COLUMN stale_after TEXT NOT NULL DEFAULT '15m0s'`},
	} {
		if _, err := s.db.ExecContext(ctx, column.ddl); err != nil &&
			!strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate chore scheduler %s column: %w", column.name, err)
		}
	}
	for _, column := range []struct {
		name string
		ddl  string
	}{
		{"cadence", `ALTER TABLE chore_runs ADD COLUMN cadence TEXT NOT NULL DEFAULT ''`},
		{"previous_run", `ALTER TABLE chore_runs ADD COLUMN previous_run TEXT`},
		{"contract_json", `ALTER TABLE chore_runs ADD COLUMN contract_json TEXT NOT NULL DEFAULT '{}'`},
	} {
		if _, err := s.db.ExecContext(ctx, column.ddl); err != nil &&
			!strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate chore run %s column: %w", column.name, err)
		}
	}
	if err := s.migrateChoreContracts(ctx); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE escalations ADD COLUMN audience TEXT NOT NULL DEFAULT 'owner'`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate escalation audience column: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE escalations ADD COLUMN level INTEGER NOT NULL DEFAULT 1`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate escalation level column: %w", err)
	}
	// safety: the streak back-fill skips resolved rows: a completed run did not report them.
	for _, c := range []struct {
		column   string
		backfill string
		args     []any
	}{
		{"streak", `UPDATE findings SET streak = 1 WHERE status IN (?, ?)`, []any{FindingOpen, FindingPromoted}},
		{"breaches", `UPDATE findings SET breaches = 1`, nil},
	} {
		if _, err := s.db.ExecContext(ctx,
			`ALTER TABLE findings ADD COLUMN `+c.column+` INTEGER NOT NULL DEFAULT 0`); err != nil {
			if !strings.Contains(err.Error(), "duplicate column name") {
				return fmt.Errorf("migrate findings %s column: %w", c.column, err)
			}
			continue
		}
		if _, err := s.db.ExecContext(ctx, c.backfill, c.args...); err != nil {
			return fmt.Errorf("back-fill findings %s column: %w", c.column, err)
		}
	}
	for _, column := range []struct {
		name string
		ddl  string
	}{
		{"kind", `ALTER TABLE findings ADD COLUMN kind TEXT NOT NULL DEFAULT 'check'`},
		{"repo", `ALTER TABLE findings ADD COLUMN repo TEXT NOT NULL DEFAULT ''`},
		{"actor", `ALTER TABLE findings ADD COLUMN actor TEXT NOT NULL DEFAULT ''`},
		{"linked_ticket", `ALTER TABLE findings ADD COLUMN linked_ticket TEXT NOT NULL DEFAULT ''`},
	} {
		if _, err := s.db.ExecContext(ctx, column.ddl); err != nil &&
			!strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate findings %s column: %w", column.name, err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE findings SET kind = 'check' WHERE kind = ''`); err != nil {
		return fmt.Errorf("migrate finding kinds: %w", err)
	}
	for _, q := range []string{
		`CREATE INDEX IF NOT EXISTS idx_findings_kind ON findings(kind, status);`,
		`CREATE INDEX IF NOT EXISTS idx_findings_linked_ticket ON findings(linked_ticket, id);`,
	} {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("migrate findings indexes: %w", err)
		}
	}
	if err := s.migrateFrictionIntoFindings(ctx); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE tickets ADD COLUMN group_id INTEGER REFERENCES groups(id)`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate tickets group column: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE tickets ADD COLUMN rank INTEGER`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate tickets rank column: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE tickets ADD COLUMN defer_reason TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate tickets defer_reason column: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE tickets ADD COLUMN duplicate_of INTEGER REFERENCES tickets(id)`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate tickets duplicate_of column: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE tickets ADD COLUMN due_at TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate tickets due_at column: %w", err)
	}
	// safety: turn replaced the awaiting_role/readiness pair; migrateTurnTwoParty drops those columns.
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE tickets ADD COLUMN turn TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate tickets turn column: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE tickets ADD COLUMN cancel_reason TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate tickets cancel_reason column: %w", err)
	}
	// safety: authorized_by names the human behind a delegated owner move; empty means self-authorized.
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE ticket_events ADD COLUMN authorized_by TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate ticket_events authorized_by column: %w", err)
	}
	// safety: old clients delete event kinds they do not recognize while opening the store.
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER IF NOT EXISTS ticket_snooze_history_guard BEFORE DELETE ON ticket_events
 WHEN OLD.kind = 'snooze' AND EXISTS (SELECT 1 FROM tickets WHERE id = OLD.ticket_id)
 BEGIN SELECT RAISE(ABORT, 'unsupported snooze history cleanup: update bitwing'); END`); err != nil {
		return fmt.Errorf("guard snooze history: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM ticket_events WHERE kind NOT IN (?, ?, ?, ?, ?)`,
		EventStatus, EventGroup, EventTurn, EventWorkflow, EventSnooze); err != nil {
		return fmt.Errorf("remove unsupported ticket events: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE tickets ADD COLUMN acknowledged_at TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate tickets acknowledged_at column: %w", err)
	}
	for _, col := range []struct {
		sql  string
		name string
	}{
		{`ALTER TABLE tickets ADD COLUMN workflow_key TEXT NOT NULL DEFAULT ''`, "workflow_key"},
		{`ALTER TABLE tickets ADD COLUMN workflow_version INTEGER NOT NULL DEFAULT 0`, "workflow_version"},
		{`ALTER TABLE tickets ADD COLUMN workflow_state TEXT NOT NULL DEFAULT ''`, "workflow_state"},
	} {
		if _, err := s.db.ExecContext(ctx, col.sql); err != nil &&
			!strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate tickets %s column: %w", col.name, err)
		}
	}
	// safety: overwritten, not INSERT OR IGNOREd: ticket@1 is the built-in
	// lifecycle definition and GetWorkflow reads the stored row.
	defaultDef, rawDefault, err := defaultWorkflowJSON()
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO workflow_versions (workflow_key, version, definition_json, created_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(workflow_key, version) DO UPDATE SET definition_json = excluded.definition_json`,
		defaultDef.Key, defaultDef.Version, rawDefault, defaultDef.CreatedAt.Format(time.RFC3339)); err != nil {
		return fmt.Errorf("install default workflow: %w", err)
	}
	if err := s.migrateSnooze(ctx); err != nil {
		return err
	}
	if err := s.migrateWorkflowTurns(ctx); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE tickets SET workflow_key = ?, workflow_version = ?, workflow_state = status
		 WHERE workflow_key = '' OR workflow_version = 0 OR workflow_state = ''`,
		defaultDef.Key, defaultDef.Version); err != nil {
		return fmt.Errorf("pin unversioned ticket workflows: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE ticket_deliveries ADD COLUMN withdrawn_reason TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate ticket_deliveries withdrawn_reason column: %w", err)
	}
	if err := s.migrateTicketDeliveries(ctx); err != nil {
		return err
	}
	if err := s.migrateReleasesToGroups(ctx); err != nil {
		return err
	}
	var groupTypeColumn int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('groups') WHERE name = 'type'`).Scan(&groupTypeColumn); err != nil {
		return fmt.Errorf("inspect group type migration source: %w", err)
	}
	if groupTypeColumn != 0 {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM group_labels
			WHERE label = 'release' AND group_id IN (SELECT id FROM groups WHERE type = 'release')`); err != nil {
			return fmt.Errorf("remove release group labels: %w", err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE groups SET status = CASE status
 WHEN 'closed' THEN ? ELSE ? END WHERE status NOT IN (?, ?, ?, ?, ?)`,
		GroupDone, GroupTriage, GroupTriage, GroupReady, GroupInFlight, GroupDone, GroupCancelled); err != nil {
		return fmt.Errorf("normalize group statuses: %w", err)
	}
	// safety: older binaries rewrite unfamiliar states to open on every database open.
	for _, query := range []string{
		`CREATE TRIGGER IF NOT EXISTS groups_status_insert_guard BEFORE INSERT ON groups
         WHEN NEW.status NOT IN ('triage','ready','in_flight','done','cancelled')
         BEGIN SELECT RAISE(ABORT, 'unsupported group status: update bitwing'); END`,
		`CREATE TRIGGER IF NOT EXISTS groups_status_update_guard BEFORE UPDATE OF status ON groups
         WHEN NEW.status NOT IN ('triage','ready','in_flight','done','cancelled')
         BEGIN SELECT RAISE(ABORT, 'unsupported group status: update bitwing'); END`,
	} {
		if _, err := s.db.ExecContext(ctx, query); err != nil {
			return fmt.Errorf("guard group statuses: %w", err)
		}
	}
	for _, column := range []struct{ table, name string }{
		{"groups", "type"},
		{"groups", "releasable"},
		{"groups", "owner"},
		{"tickets", "session_group_id"},
		{"tickets", "workon_revision"},
		{"tickets", "base_anchor"},
		{"tickets", "claim_generation"},
		{"tickets", "owner"},
	} {
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE `+column.table+` DROP COLUMN `+column.name); err != nil &&
			!strings.Contains(err.Error(), "no such column") {
			return fmt.Errorf("drop migrated %s.%s: %w", column.table, column.name, err)
		}
	}
	// safety: the order matters: the ranked-todo split runs before the catch-all todo sweep.
	if done, err := s.getSetting(ctx, statusRecarveBackfill); err != nil {
		return err
	} else if done == "" {
		stmts := []string{
			`UPDATE tickets SET status = 'ready' WHERE status = 'todo' AND rank IS NOT NULL AND defer_reason = ''`,
			`UPDATE tickets SET status = 'triage' WHERE status = 'todo'`,
			`UPDATE tickets SET status = 'in_flight' WHERE status IN ('in_progress', 'in_review')`,
			`UPDATE tickets SET status = 'triage' WHERE status = 'backlog'`,
		}
		for _, q := range stmts {
			if _, err := s.db.ExecContext(ctx, q); err != nil {
				return fmt.Errorf("status re-carve: %w", err)
			}
		}
		if err := s.setSetting(ctx, statusRecarveBackfill, "done"); err != nil {
			return err
		}
	}
	if err := s.migrateTurnTwoParty(ctx); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE tickets SET workflow_state = status WHERE workflow_key = ? AND workflow_version = ? AND workflow_state != status`,
		DefaultWorkflowKey, DefaultWorkflowVersion); err != nil {
		return fmt.Errorf("sync default workflow states: %w", err)
	}
	for _, drop := range []string{
		`DROP TABLE IF EXISTS runs`,
		`DROP TABLE IF EXISTS worker_activities`,
		`DROP TABLE IF EXISTS approvals`,
		`DROP TABLE IF EXISTS agent_continuity`,
		`DROP TABLE IF EXISTS review_claims`,
		`DROP TABLE IF EXISTS claim_leases`,
		`DROP TABLE IF EXISTS messages`,
		`DROP TABLE IF EXISTS agent_batons`,
		`DROP TABLE IF EXISTS ticket_sessions`,
		`DROP TABLE IF EXISTS agent_sessions`,
		`DROP TABLE IF EXISTS agent_registry`,
	} {
		if _, err := s.db.ExecContext(ctx, drop); err != nil {
			return fmt.Errorf("drop removed orchestrator table: %w", err)
		}
	}
	// safety: children go before their parents so the foreign_keys pragma has nothing to say.
	for _, drop := range []string{
		`DROP TABLE IF EXISTS doc_links`,
		`DROP TABLE IF EXISTS doc_labels`,
		`DROP TABLE IF EXISTS docs`,
		`DROP TABLE IF EXISTS standard_labels`,
		`DROP TABLE IF EXISTS standards`,
		`DROP TABLE IF EXISTS proposals`,
		`DROP TABLE IF EXISTS decisions`,
		`DROP TABLE IF EXISTS priorities`,
		`DROP TABLE IF EXISTS ticket_aliases`,
		`DROP TABLE IF EXISTS ticket_outgoing_messages`,
		`DROP TABLE IF EXISTS ticket_release_actions`,
		`DROP TABLE IF EXISTS deployment_outcomes`,
		`DROP TABLE IF EXISTS logs`,
		`DROP TABLE IF EXISTS fleet_backend_policy`,
		`DROP TABLE IF EXISTS fleet_triggers`,
		`DROP TABLE IF EXISTS fleet_overseer`,
		`DROP TABLE IF EXISTS fleet_throttle`,
		`DROP TABLE IF EXISTS fleet_graph`,
		`DROP TABLE IF EXISTS ticket_role_map`,
		`DROP TABLE IF EXISTS cycle_preexits`,
		`DROP TABLE IF EXISTS review_items`,
		`DROP TABLE IF EXISTS ticket_approvals`,
		`DROP TABLE IF EXISTS group_sync_watermark`,
		`DROP TABLE IF EXISTS stuck_merge_warning`,
		`DROP TABLE IF EXISTS group_finish_warning`,
		`DROP TABLE IF EXISTS merge_blockage_warning`,
		`DROP TABLE IF EXISTS group_finish_attempt`,
		`DROP TABLE IF EXISTS merge_heal_outbox`,
		`DROP TABLE IF EXISTS merge_queue`,
		`DROP TABLE IF EXISTS finding_run_receipts`,
	} {
		if _, err := s.db.ExecContext(ctx, drop); err != nil {
			return fmt.Errorf("drop removed table: %w", err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = 'merge_queue_enabled'`); err != nil {
		return fmt.Errorf("remove merge queue setting: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE ticket_labels DROP COLUMN added_at`); err != nil &&
		!strings.Contains(err.Error(), "no such column") {
		return fmt.Errorf("drop ticket_labels.added_at: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE tickets DROP COLUMN assignee`); err != nil &&
		!strings.Contains(err.Error(), "no such column") {
		return fmt.Errorf("drop tickets.assignee: %w", err)
	}
	return nil
}

// migrateChoreNames moves stored runs to the canonical chore vocabulary before
// the current schema and its foreign keys are created.
func (s *Store) migrateChoreNames(ctx context.Context) error {
	tableExists := func(name string) (bool, error) {
		var count int
		err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&count)
		return count != 0, err
	}
	columnExists := func(table, column string) (bool, error) {
		var count int
		err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pragma_table_info('`+table+`') WHERE name = ?`, column).Scan(&count)
		return count != 0, err
	}
	chores, err := tableExists("chores")
	if err != nil {
		return fmt.Errorf("inspect chore definitions: %w", err)
	}
	if chores {
		owner, err := columnExists("chores", "owner")
		if err != nil {
			return fmt.Errorf("inspect chore executor migration source: %w", err)
		}
		executor, err := columnExists("chores", "executor")
		if err != nil {
			return fmt.Errorf("inspect chore executor migration destination: %w", err)
		}
		if owner && !executor {
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE chores RENAME COLUMN owner TO executor`); err != nil {
				return fmt.Errorf("rename chore owner to executor: %w", err)
			}
		} else if owner {
			if _, err := s.db.ExecContext(ctx, `UPDATE chores SET executor = owner WHERE trim(executor) = ''`); err != nil {
				return fmt.Errorf("copy chore executor: %w", err)
			}
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE chores DROP COLUMN owner`); err != nil {
				return fmt.Errorf("drop chore owner: %w", err)
			}
		}
	}
	for _, rename := range []struct{ from, to string }{
		{"routine_runs", "chore_runs"},
		{"routine_outcome_deliveries", "chore_outcome_deliveries"},
	} {
		from, err := tableExists(rename.from)
		if err != nil {
			return fmt.Errorf("inspect %s migration source: %w", rename.from, err)
		}
		to, err := tableExists(rename.to)
		if err != nil {
			return fmt.Errorf("inspect %s migration destination: %w", rename.to, err)
		}
		if from && !to {
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE `+rename.from+` RENAME TO `+rename.to); err != nil {
				return fmt.Errorf("rename %s to %s: %w", rename.from, rename.to, err)
			}
		}
	}
	for _, table := range []string{"chore_runs", "chore_event_deliveries"} {
		present, err := tableExists(table)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", table, err)
		}
		if !present {
			continue
		}
		oldColumn, err := columnExists(table, "routine_name")
		if err != nil {
			return fmt.Errorf("inspect %s name column: %w", table, err)
		}
		newColumn, err := columnExists(table, "chore_name")
		if err != nil {
			return fmt.Errorf("inspect %s name column: %w", table, err)
		}
		if oldColumn && !newColumn {
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE `+table+` RENAME COLUMN routine_name TO chore_name`); err != nil {
				return fmt.Errorf("rename %s routine column: %w", table, err)
			}
		}
	}
	for _, index := range []string{"idx_routine_runs_routine", "idx_routine_runs_active", "idx_routine_outcomes_delivered"} {
		if _, err := s.db.ExecContext(ctx, `DROP INDEX IF EXISTS `+index); err != nil {
			return fmt.Errorf("drop migrated chore index %s: %w", index, err)
		}
	}
	outcomes, err := tableExists("chore_outcome_deliveries")
	if err != nil {
		return fmt.Errorf("inspect chore outcome deliveries: %w", err)
	}
	receipts, err := columnExists("chore_outcome_deliveries", "receipt_json")
	if err != nil {
		return fmt.Errorf("inspect chore outcome receipt schema: %w", err)
	}
	if outcomes && receipts {
		type storedReceipt struct {
			runID int64
			raw   string
		}
		rows, err := s.db.QueryContext(ctx, `SELECT run_id, receipt_json FROM chore_outcome_deliveries`)
		if err != nil {
			return fmt.Errorf("read chore outcome receipts for migration: %w", err)
		}
		stored := []storedReceipt{}
		for rows.Next() {
			var receipt storedReceipt
			if err := rows.Scan(&receipt.runID, &receipt.raw); err != nil {
				_ = rows.Close()
				return err
			}
			stored = append(stored, receipt)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, receipt := range stored {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(receipt.raw), &fields); err != nil {
				return fmt.Errorf("decode chore outcome receipt for run %d: %w", receipt.runID, err)
			}
			oldName, old := fields["routine"]
			if !old {
				continue
			}
			if _, current := fields["chore"]; !current {
				fields["chore"] = oldName
			}
			delete(fields, "routine")
			raw, err := json.Marshal(fields)
			if err != nil {
				return fmt.Errorf("encode chore outcome receipt for run %d: %w", receipt.runID, err)
			}
			if _, err := s.db.ExecContext(ctx,
				`UPDATE chore_outcome_deliveries SET receipt_json = ? WHERE run_id = ?`, string(raw), receipt.runID); err != nil {
				return fmt.Errorf("write chore outcome receipt for run %d: %w", receipt.runID, err)
			}
		}
	}
	return nil
}

func (s *Store) migrateWorkflowTurns(ctx context.Context) error {
	type storedWorkflow struct {
		key     string
		version int
		raw     string
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT workflow_key, version, definition_json FROM workflow_versions`)
	if err != nil {
		return fmt.Errorf("read workflow definitions for turn migration: %w", err)
	}
	var stored []storedWorkflow
	for rows.Next() {
		var row storedWorkflow
		if err := rows.Scan(&row.key, &row.version, &row.raw); err != nil {
			_ = rows.Close()
			return err
		}
		stored = append(stored, row)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, row := range stored {
		var definition map[string]any
		if err := json.Unmarshal([]byte(row.raw), &definition); err != nil {
			return fmt.Errorf("decode workflow %s@%d for turn migration: %w", row.key, row.version, err)
		}
		changed := false
		for _, field := range []string{"states", "transitions"} {
			items, _ := definition[field].([]any)
			for _, item := range items {
				values, _ := item.(map[string]any)
				role, hasRole := values["role"].(string)
				if !hasRole {
					continue
				}
				if turn, _ := values["turn"].(string); strings.TrimSpace(turn) == "" {
					values["turn"] = NormalizeTurn(role)
				}
				delete(values, "role")
				changed = true
			}
		}
		if !changed {
			continue
		}
		raw, err := json.Marshal(definition)
		if err != nil {
			return fmt.Errorf("encode workflow %s@%d turn migration: %w", row.key, row.version, err)
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE workflow_versions SET definition_json = ? WHERE workflow_key = ? AND version = ?`,
			string(raw), row.key, row.version); err != nil {
			return fmt.Errorf("write workflow %s@%d turn migration: %w", row.key, row.version, err)
		}
	}
	return nil
}

// readiness is dropped rather than migrated: it could not tell the human's turn from nobody's.
func (s *Store) migrateTurnTwoParty(ctx context.Context) error {
	if done, err := s.getSetting(ctx, turnTwoPartyBackfill); err != nil {
		return err
	} else if done == "" {
		for _, q := range []string{
			`UPDATE tickets SET turn = CASE
				WHEN awaiting_role = '' THEN ''
				WHEN awaiting_role = 'owner' THEN 'owner'
				ELSE 'agent' END`,
			// safety: a terminal ticket waits on nobody; older rows can carry a stale seat.
			`UPDATE tickets SET turn = '' WHERE status IN ('done', 'cancelled')`,
		} {
			if _, err := s.db.ExecContext(ctx, q); err != nil &&
				!strings.Contains(err.Error(), "no such column") {
				return fmt.Errorf("two-party turn migration: %w", err)
			}
		}
		if err := s.healBlankTurns(ctx); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE tickets SET status = 'in_flight', workflow_state = 'in_flight'
			 WHERE status = 'finalization' OR workflow_state = 'finalization'`); err != nil {
			return fmt.Errorf("normalize removed ticket status: %w", err)
		}
		if err := s.setSetting(ctx, turnTwoPartyBackfill, "done"); err != nil {
			return err
		}
	}
	for _, col := range []string{
		"awaiting_role", "readiness",
		"requires_review", "review_waived_by",
		"requires_unit_tests", "unit_tests_waived_by",
		"requires_integration_tests", "integration_tests_waived_by",
	} {
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE tickets DROP COLUMN `+col); err != nil &&
			!strings.Contains(err.Error(), "no such column") {
			return fmt.Errorf("drop tickets.%s: %w", col, err)
		}
	}
	return nil
}

// Rederives rather than writing 'agent' in SQL, so a blocked ticket keeps the turn it earned.
func (s *Store) healBlankTurns(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM tickets WHERE turn = '' AND status NOT IN (?, ?)`,
		StatusDone, StatusCancelled)
	if err != nil {
		// safety: a fresh database has no turn column yet at this point and no rows to heal.
		if strings.Contains(err.Error(), "no such column") {
			return nil
		}
		return fmt.Errorf("find blank turns: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.rederiveTurn(ctx, id); err != nil {
			return fmt.Errorf("reseat turn on %s: %w", TicketKey(id), err)
		}
	}
	return nil
}

// Existing friction rows become ordinary manual findings, then the source
// table is dropped. The table-existence guard makes fresh and migrated stores
// share the same schema path.
func (s *Store) migrateFrictionIntoFindings(ctx context.Context) error {
	var present int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'frictions'`).Scan(&present); err != nil {
		return fmt.Errorf("inspect friction migration source: %w", err)
	}
	if present == 0 {
		return nil
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return fmt.Errorf("migrate frictions into findings: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// safety: A partial earlier migration may have copied rows without dropping
	// the source table, so normalize those copies before inserting missing rows.
	if _, err := tx.ExecContext(ctx, `
		UPDATE findings
		SET fingerprint = 'manual:friction:migrated:' || substr(source, 3),
			source = 'manual'
		WHERE kind = 'friction'
			AND source GLOB 'F-[0-9]*'
			AND EXISTS (
				SELECT 1 FROM frictions fr
				WHERE 'F-' || fr.id = findings.source
			)`); err != nil {
		return fmt.Errorf("normalize migrated friction findings: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO findings
			(fingerprint, source, kind, severity, title, detail, status, actor, linked_ticket, streak, breaches, first_seen, last_seen)
		SELECT 'manual:friction:migrated:' || fr.id,
			'manual',
			'friction',
			'medium',
			CASE WHEN instr(fr.message, char(10)) > 0
				THEN substr(fr.message, 1, instr(fr.message, char(10)) - 1)
				ELSE fr.message END,
			CASE WHEN instr(fr.message, char(10)) > 0
				THEN substr(fr.message, instr(fr.message, char(10)) + 1)
				ELSE '' END,
			'open', fr.actor, fr.ticket, 1, 1, fr.created_at, fr.created_at
		FROM frictions fr ORDER BY fr.id`); err != nil {
		return fmt.Errorf("migrate frictions into findings: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO finding_labels (finding_id, label, added_at)
		SELECT f.id, fr.kind, fr.created_at FROM frictions fr
		JOIN findings f ON f.fingerprint = 'manual:friction:migrated:' || fr.id
		WHERE fr.kind != ''`); err != nil {
		return fmt.Errorf("migrate friction kinds into labels: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO finding_labels (finding_id, label, added_at)
		SELECT f.id, 'retro', fr.created_at FROM frictions fr
		JOIN findings f ON f.fingerprint = 'manual:friction:migrated:' || fr.id
		WHERE fr.source = 'retro'`); err != nil {
		return fmt.Errorf("migrate friction retro marker into labels: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE frictions`); err != nil {
		return fmt.Errorf("drop migrated friction table: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate frictions into findings: %w", err)
	}
	return nil
}

func (s *Store) migrateChoreContracts(ctx context.Context) error {
	hasColumn := func(table, column string) (bool, error) {
		var count int
		err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pragma_table_info('`+table+`') WHERE name = ?`, column).Scan(&count)
		return count != 0, err
	}
	definitionTarget, err := hasColumn("chores", "target")
	if err != nil {
		return fmt.Errorf("inspect chore definition schema: %w", err)
	}
	runTarget, err := hasColumn("chore_runs", "target")
	if err != nil {
		return fmt.Errorf("inspect chore run schema: %w", err)
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return fmt.Errorf("migrate chore contracts: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	definitionTargetExpr := `''`
	if definitionTarget {
		definitionTargetExpr = "target"
	}
	runTargetExpr := `''`
	if runTarget {
		runTargetExpr = "rr.target"
	}
	type definition struct {
		name, executor, cadence, target, contract string
	}
	type run struct {
		id                                  int64
		executor, cadence, target, contract string
	}
	definitionWhere := ` WHERE trim(contract_json) IN ('', '{}')`
	if definitionTarget {
		definitionWhere = ""
	}
	definitions := []definition{}
	rows, err := tx.QueryContext(ctx,
		`SELECT name, executor, cadence, `+definitionTargetExpr+`, contract_json FROM chores`+definitionWhere)
	if err != nil {
		return fmt.Errorf("read chore definitions for contract migration: %w", err)
	}
	for rows.Next() {
		var item definition
		if err := rows.Scan(&item.name, &item.executor, &item.cadence, &item.target, &item.contract); err != nil {
			_ = rows.Close()
			return err
		}
		definitions = append(definitions, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("read chore definitions for contract migration: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close chore definitions for contract migration: %w", err)
	}
	runWhere := ` WHERE trim(rr.contract_json) IN ('', '{}')`
	if runTarget {
		runWhere = ""
	}
	runs := []run{}
	rows, err = tx.QueryContext(ctx,
		`SELECT rr.id, rr.executor, COALESCE(NULLIF(rr.cadence, ''), c.cadence), `+runTargetExpr+`, rr.contract_json
		 FROM chore_runs rr JOIN chores c ON c.name = rr.chore_name`+runWhere)
	if err != nil {
		return fmt.Errorf("read chore runs for contract migration: %w", err)
	}
	for rows.Next() {
		var item run
		if err := rows.Scan(&item.id, &item.executor, &item.cadence, &item.target, &item.contract); err != nil {
			_ = rows.Close()
			return err
		}
		runs = append(runs, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("read chore runs for contract migration: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close chore runs for contract migration: %w", err)
	}
	migrateContract := func(raw, executor, cadence, target string) (ChoreContract, error) {
		var contract ChoreContract
		var err error
		if trimmed := strings.TrimSpace(raw); trimmed == "" || trimmed == "{}" {
			contract, err = prepareChoreContract(Chore{Executor: executor, Cadence: cadence})
		} else {
			contract, err = decodeChoreContract(raw)
		}
		if err != nil {
			return ChoreContract{}, err
		}
		if target = strings.TrimSpace(target); target != "" {
			contract.Scope.Repositories = append(contract.Scope.Repositories, target)
		}
		return prepareChoreContract(Chore{Executor: executor, Cadence: cadence, Contract: contract})
	}
	for _, item := range definitions {
		contract, err := migrateContract(item.contract, item.executor, item.cadence, item.target)
		if err != nil {
			return fmt.Errorf("migrate chore %s contract: %w", item.name, err)
		}
		raw, err := encodeChoreContract(contract)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE chores SET contract_json = ? WHERE name = ?`, raw, item.name); err != nil {
			return fmt.Errorf("write chore %s contract migration: %w", item.name, err)
		}
	}
	for _, item := range runs {
		contract, err := migrateContract(item.contract, item.executor, item.cadence, item.target)
		if err != nil {
			return fmt.Errorf("migrate chore run %d contract: %w", item.id, err)
		}
		raw, err := encodeChoreContract(contract)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE chore_runs SET contract_json = ? WHERE id = ?`, raw, item.id); err != nil {
			return fmt.Errorf("write chore run %d contract migration: %w", item.id, err)
		}
	}
	if runTarget {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE chore_runs DROP COLUMN target`); err != nil {
			return fmt.Errorf("drop migrated chore run target column: %w", err)
		}
	}
	if definitionTarget {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE chores DROP COLUMN target`); err != nil {
			return fmt.Errorf("drop migrated chore target column: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate chore contracts: %w", err)
	}
	return nil
}

// A pre-upgrade last_run stamped every settled outcome, so carrying it forward would hand
// a broken chore a healthy cadence stamp. Rebuilds only on first add; after that the run rows own the clocks.
func (s *Store) migrateChoreClocks(ctx context.Context) error {
	var present int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('chores') WHERE name = 'last_attempt'`).Scan(&present); err != nil {
		return fmt.Errorf("inspect chores clock columns: %w", err)
	}
	if present != 0 {
		return nil
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return fmt.Errorf("migrate chore clocks: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `ALTER TABLE chores ADD COLUMN last_attempt TEXT`); err != nil {
		return fmt.Errorf("migrate chore last_attempt column: %w", err)
	}
	// safety: newest-by-id, not MAX(completed_at): the timestamps mix RFC3339 and RFC3339Nano.
	settled := `AND r.status IN ('` + ChoreRunSucceeded + `', '` + ChoreRunFailed + `', '` + ChoreRunCouldNotRun + `')
	            AND r.completed_at IS NOT NULL AND r.completed_at != ''`
	if _, err := tx.ExecContext(ctx,
		`UPDATE chores SET
		   last_run = (SELECT r.completed_at FROM chore_runs r
		               WHERE r.chore_name = chores.name AND r.status = '`+ChoreRunSucceeded+`'
		                 AND r.completed_at IS NOT NULL AND r.completed_at != ''
		               ORDER BY r.id DESC LIMIT 1),
		   last_attempt = (SELECT r.completed_at FROM chore_runs r
		                   WHERE r.chore_name = chores.name `+settled+`
		                   ORDER BY r.id DESC LIMIT 1)
		 WHERE EXISTS (SELECT 1 FROM chore_runs r
		               WHERE r.chore_name = chores.name `+settled+`)`); err != nil {
		return fmt.Errorf("rebuild chore clocks from run history: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE chores SET last_attempt = last_run WHERE last_attempt IS NULL`); err != nil {
		return fmt.Errorf("carry pre-upgrade chore clock forward: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate chore clocks: %w", err)
	}
	return nil
}

// By run id, not completion timestamp: clocks can tie or move backwards.
func (s *Store) migrateChoreOutcome(ctx context.Context) error {
	var present int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('chores') WHERE name = 'last_outcome'`).Scan(&present); err != nil {
		return fmt.Errorf("inspect chore outcome column: %w", err)
	}
	if present != 0 {
		return nil
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return fmt.Errorf("migrate chore outcome: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `ALTER TABLE chores ADD COLUMN last_outcome TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("migrate chore outcome column: %w", err)
	}
	settled := `r.status IN ('` + ChoreRunSucceeded + `', '` + ChoreRunFailed + `', '` + ChoreRunCouldNotRun + `')
	            AND r.completed_at IS NOT NULL AND r.completed_at != ''`
	if _, err := tx.ExecContext(ctx,
		`UPDATE chores SET last_outcome =
		   (SELECT r.status FROM chore_runs r
		    WHERE r.chore_name = chores.name AND `+settled+`
		    ORDER BY r.id DESC LIMIT 1)
		 WHERE EXISTS (SELECT 1 FROM chore_runs r
		               WHERE r.chore_name = chores.name AND `+settled+`)`); err != nil {
		return fmt.Errorf("rebuild chore outcome from run history: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE chores SET last_outcome = ? WHERE last_outcome = '' AND last_run IS NOT NULL AND last_run != ''`,
		ChoreRunSucceeded); err != nil {
		return fmt.Errorf("carry pre-upgrade chore outcome forward: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate chore outcome: %w", err)
	}
	return nil
}

func (s *Store) migrateTicketDeliveries(ctx context.Context) error {
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return fmt.Errorf("migrate ticket deliveries: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM ticket_deliveries WHERE status = 'delivered'`); err != nil {
		return fmt.Errorf("remove settled deliveries from the replaced schema: %w", err)
	}
	for _, column := range []string{"files", "commit_sha", "delivered_at"} {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE ticket_deliveries DROP COLUMN `+column); err != nil &&
			!strings.Contains(err.Error(), "no such column") {
			return fmt.Errorf("drop ticket_deliveries.%s: %w", column, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate ticket deliveries: %w", err)
	}
	return nil
}

func (s *Store) migrateReleasesToGroups(ctx context.Context) error {
	var hasReleases int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'releases'`).
		Scan(&hasReleases); err != nil || hasReleases == 0 {
		return err
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT name, created_at FROM releases`)
	if err != nil {
		return err
	}
	type rel struct{ name, created string }
	var rels []rel
	for rows.Next() {
		var r rel
		if err := rows.Scan(&r.name, &r.created); err != nil {
			_ = rows.Close()
			return err
		}
		rels = append(rels, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, r := range rels {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO groups (parent_id, title, description, status, repo, created_at, updated_at)
			 VALUES (NULL, ?, '', ?, '', ?, ?)`, r.name, GroupTriage, r.created, now())
		if err != nil {
			return err
		}
		gid, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tickets SET group_id = ? WHERE id IN (SELECT ticket_id FROM release_tickets WHERE release_name = ?) AND group_id IS NULL`,
			gid, r.name); err != nil {
			return err
		}
	}
	for _, t := range []string{"release_tickets", "releases"} {
		if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+t); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func dueColumn(due *time.Time) string {
	if due == nil {
		return ""
	}
	return due.UTC().Format(DateLayout)
}

func parseDueColumn(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.ParseInLocation(DateLayout, s, time.UTC)
	if err != nil {
		return nil
	}
	return &t
}

func parseTimestampColumn(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return &t
}

func (s *Store) prepareTicket(ctx context.Context, t Ticket) (Ticket, WorkflowState, error) {
	if strings.TrimSpace(t.Title) == "" {
		return Ticket{}, WorkflowState{}, errors.New("ticket title is required")
	}
	if t.WorkflowKey == "" {
		t.WorkflowKey = DefaultWorkflowKey
		if t.WorkflowVersion == 0 {
			t.WorkflowVersion = DefaultWorkflowVersion
		}
	}
	def, err := s.GetWorkflow(ctx, t.WorkflowKey, t.WorkflowVersion)
	if err != nil {
		return Ticket{}, WorkflowState{}, err
	}
	t.WorkflowVersion = def.Version
	if t.WorkflowState == "" {
		t.WorkflowState = t.Status
	}
	if t.WorkflowState == "" {
		t.WorkflowState = def.InitialState
	}
	state, ok := workflowState(def, t.WorkflowState)
	if !ok {
		return Ticket{}, WorkflowState{}, fmt.Errorf("workflow %s@%d has no state %q", def.Key, def.Version, t.WorkflowState)
	}
	t.Status = t.WorkflowState
	if state.Terminal {
		state.Turn = TurnNone
	}
	if t.Priority == "" {
		t.Priority = "P2"
	}
	if err := validateOneOf("priority", t.Priority, Priorities); err != nil {
		return Ticket{}, WorkflowState{}, err
	}
	t.Effort = strings.ToUpper(t.Effort)
	if t.Effort != "" {
		if err := validateOneOf("effort", t.Effort, Efforts); err != nil {
			return Ticket{}, WorkflowState{}, err
		}
	}
	return t, state, nil
}

type ticketExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func insertTicket(ctx context.Context, exec ticketExecer, t Ticket, state WorkflowState, groupID int64) (int64, error) {
	ts := now()
	var group any
	if groupID > 0 {
		group = groupID
	}
	res, err := exec.ExecContext(ctx,
		`INSERT INTO tickets (title, body, status, workflow_key, workflow_version, workflow_state, priority, effort, repo, group_id, due_at, turn, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.Title, t.Body, t.Status, t.WorkflowKey, t.WorkflowVersion, t.WorkflowState,
		t.Priority, t.Effort, t.Repo, group, dueColumn(t.DueAt),
		state.Turn, ts, ts)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, label := range t.Labels {
		label = strings.TrimSpace(strings.ToLower(label))
		if label == "" {
			continue
		}
		if _, err := exec.ExecContext(ctx,
			`INSERT OR IGNORE INTO ticket_labels (ticket_id, label) VALUES (?, ?)`, id, label); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (s *Store) CreateTicket(ctx context.Context, t Ticket) (Ticket, error) {
	t, state, err := s.prepareTicket(ctx, t)
	if err != nil {
		return Ticket{}, err
	}
	id, err := insertTicket(ctx, s.db, t, state, 0)
	if err != nil {
		return Ticket{}, err
	}
	created, err := s.GetTicket(ctx, id)
	if err != nil {
		return Ticket{}, err
	}
	return created, nil
}

// CreateTicketInGroup creates a ticket already filed in groupID, recording the
// same group event a later `group add` would. The group check, the insert, and
// the event share one transaction, so a group that is missing or closed refuses
// before any ticket exists. The ticket keeps its own repo; the group's repo is
// a label, as it is for a ticket added afterwards.
//
//	created, err := store.CreateTicketInGroup(ctx, work.Ticket{Title: "audit cli"}, 52, "ledger-owner")
func (s *Store) CreateTicketInGroup(ctx context.Context, t Ticket, groupID int64, actor string) (Ticket, error) {
	if groupID <= 0 {
		return Ticket{}, fmt.Errorf("invalid group id %d: expected a positive group id", groupID)
	}
	t, state, err := s.prepareTicket(ctx, t)
	if err != nil {
		return Ticket{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Ticket{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var present int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM groups WHERE id = ?`, groupID).Scan(&present); errors.Is(err, sql.ErrNoRows) {
		return Ticket{}, fmt.Errorf("group %s %w", GroupKey(groupID), ErrGroupNotFound)
	} else if err != nil {
		return Ticket{}, err
	}

	id, err := insertTicket(ctx, tx, t, state, groupID)
	if err != nil {
		return Ticket{}, err
	}
	if err := recordEventWith(ctx, tx, id, EventGroup, "", GroupKey(groupID), actor, ""); err != nil {
		return Ticket{}, err
	}
	if err := tx.Commit(); err != nil {
		return Ticket{}, err
	}
	return s.GetTicket(ctx, id)
}

const ticketColumns = `t.id, t.title, t.body, t.status, t.workflow_key, t.workflow_version, t.workflow_state, t.priority, t.effort, t.repo, t.group_id, t.rank, t.defer_reason, t.cancel_reason, t.duplicate_of, t.due_at, t.turn, t.acknowledged_at, t.created_at, t.updated_at, ` + ticketSnoozeColumns

func scanTicket(row rowScanner) (Ticket, error) { return scanTicketAt(row, time.Now()) }

func scanTicketAt(row rowScanner, at time.Time) (Ticket, error) {
	var t Ticket
	var created, updated, due, acked string
	var snoozed, effective sql.NullString
	var source sql.NullInt64
	var groupID, rank, dupOf sql.NullInt64
	err := row.Scan(&t.ID, &t.Title, &t.Body, &t.Status, &t.WorkflowKey, &t.WorkflowVersion, &t.WorkflowState, &t.Priority, &t.Effort, &t.Repo, &groupID, &rank, &t.DeferReason, &t.CancelReason, &dupOf, &due, &t.Turn, &acked, &created, &updated, &snoozed, &effective, &source)
	if err != nil {
		return Ticket{}, err
	}
	t.Key = TicketKey(t.ID)
	if groupID.Valid {
		t.Group = GroupKey(groupID.Int64)
	}
	if rank.Valid {
		r := int(rank.Int64)
		t.Rank = &r
	}
	if dupOf.Valid {
		t.DuplicateOf = TicketKey(dupOf.Int64)
	}
	t.SnoozedUntil = parseTimestampColumn(snoozed.String)
	t.EffectiveSnoozedUntil = futureSnooze(effective, at)
	if source.Valid && t.EffectiveSnoozedUntil != nil {
		t.SnoozedByGroup = GroupKey(source.Int64)
	}
	t.DueAt = parseDueColumn(due)
	t.AcknowledgedAt = parseTimestampColumn(acked)
	t.CreatedAt = parseTime(created)
	t.UpdatedAt = parseTime(updated)
	return t, nil
}

func (s *Store) GetTicket(ctx context.Context, id int64) (Ticket, error) {
	t, err := scanTicket(s.db.QueryRowContext(ctx, `SELECT `+ticketColumns+` FROM tickets t WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Ticket{}, fmt.Errorf("ticket %s %w", TicketKey(id), ErrTicketNotFound)
	}
	if err != nil {
		return Ticket{}, err
	}

	def, err := s.GetWorkflow(ctx, t.WorkflowKey, t.WorkflowVersion)
	if err != nil {
		return Ticket{}, fmt.Errorf("load %s workflow pin: %w", t.Key, err)
	}
	state, ok := workflowState(def, t.WorkflowState)
	if !ok {
		return Ticket{}, fmt.Errorf("%s pins unknown workflow state %q in %s@%d", t.Key, t.WorkflowState, t.WorkflowKey, t.WorkflowVersion)
	}
	t.WorkflowMeta = &state
	rows, err := s.db.QueryContext(ctx,
		`SELECT label FROM ticket_labels WHERE ticket_id = ? ORDER BY label`, id)
	if err != nil {
		return Ticket{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return Ticket{}, err
		}
		t.Labels = append(t.Labels, l)
	}
	if err := rows.Err(); err != nil {
		return Ticket{}, err
	}
	return t, nil
}

// TicketFilter narrows ListTickets results. Zero values mean "any"; string fields take
// comma-separated lists. Query terms must all match, and a -prefixed term must not.
type TicketFilter struct {
	Snooze   SnoozeFilter
	Status   string
	Priority string
	Effort   string
	Repo     string
	Label    string
	// "none" is the wire spelling for the empty turn; an empty list element means no filter.
	Turn string
	// Group matches the named group and every group beneath it; groupIDs
	// matches exactly the groups listed.
	Group    string
	Query    string
	groupIDs []int64
	// All includes done and cancelled tickets, which are hidden by default.
	All       bool
	Escalated bool
	Overdue   bool
	// A ticket with no due date never matches either due filter.
	DueWithin    *int
	Acknowledged *bool
}

func splitCSV(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// RepoNames includes repos whose tickets are all done or cancelled: the checkout still exists.
func (s *Store) RepoNames(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT repo FROM tickets WHERE repo != '' ORDER BY repo`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func (s *Store) ListTickets(ctx context.Context, f TicketFilter) ([]Ticket, error) {
	return s.listTicketsAt(ctx, f, time.Now())
}

func (s *Store) listTicketsAt(ctx context.Context, f TicketFilter, at time.Time) ([]Ticket, error) {
	q := `SELECT DISTINCT t.id FROM tickets t`
	condition, args, err := ticketSnoozePredicate(f.Snooze, at)
	if err != nil {
		return nil, err
	}
	conds := []string{condition}
	addIn := func(col, csv string) {
		vals := splitCSV(csv)
		if len(vals) == 0 {
			return
		}
		marks := strings.Repeat("?, ", len(vals))
		conds = append(conds, col+` IN (`+marks[:len(marks)-2]+`)`)
		for _, v := range vals {
			args = append(args, v)
		}
	}
	if f.Label != "" {
		q += ` JOIN ticket_labels tl ON tl.ticket_id = t.id`
		addIn(`tl.label`, f.Label)
	}
	if f.Status != "" {
		addIn(`t.status`, f.Status)
	}
	if turns := splitCSV(f.Turn); len(turns) > 0 {
		marks := strings.Repeat("?, ", len(turns))
		conds = append(conds, `t.turn IN (`+marks[:len(marks)-2]+`)`)
		for _, v := range turns {
			if v == "none" {
				v = TurnNone
			}
			args = append(args, v)
		}
	}
	addIn(`t.priority`, f.Priority)
	addIn(`t.effort`, strings.ToUpper(f.Effort))
	addIn(`t.repo`, f.Repo)
	if f.Group != "" {
		gid, err := ParseGroupKey(f.Group)
		if err != nil {
			return nil, err
		}
		// bug: a parent group's work lives in its children, so a listing that
		// stopped at the named group reported a populated parent as empty.
		conds = append(conds, `t.group_id IN (WITH RECURSIVE subtree(id) AS (`+
			`SELECT ? UNION SELECT g.id FROM groups g JOIN subtree ON g.parent_id = subtree.id`+
			`) SELECT id FROM subtree)`)
		args = append(args, gid)
	}
	if len(f.groupIDs) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(f.groupIDs)), ",")
		conds = append(conds, `t.group_id IN (`+marks+`)`)
		for _, id := range f.groupIDs {
			args = append(args, id)
		}
	}
	if f.Escalated {
		conds = append(conds, `EXISTS (SELECT 1 FROM escalations e WHERE e.ticket_id = t.id AND e.status = ?)`)
		args = append(args, EscalationOpen)
	}
	if f.Overdue {
		conds = append(conds, `t.due_at != '' AND t.due_at < ?`)
		args = append(args, at.UTC().Format(DateLayout))
	}
	if f.DueWithin != nil {
		conds = append(conds, `t.due_at != '' AND t.due_at <= ?`)
		args = append(args, at.UTC().AddDate(0, 0, *f.DueWithin).Format(DateLayout))
	}
	if f.Acknowledged != nil {
		if *f.Acknowledged {
			conds = append(conds, `t.acknowledged_at != ''`)
		} else {
			conds = append(conds, `t.acknowledged_at = ''`)
		}
	}
	for term := range strings.FieldsSeq(f.Query) {
		negate := len(term) > 1 && strings.HasPrefix(term, "-")
		term = strings.TrimPrefix(term, "-")
		cond := `(t.title LIKE ? ESCAPE '\' OR t.body LIKE ? ESCAPE '\' OR ('BW-' || t.id) LIKE ? ESCAPE '\')`
		if negate {
			cond = `NOT ` + cond
		}
		conds = append(conds, cond)
		pat := "%" + escapeLike(term) + "%"
		args = append(args, pat, pat, pat)
	}
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	q += ` ORDER BY t.id DESC`
	rows, err := s.db.QueryContext(ctx, strings.Replace(q, "SELECT DISTINCT t.id", "SELECT DISTINCT "+ticketColumns, 1), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	tickets := make([]Ticket, 0)
	for rows.Next() {
		ticket, err := scanTicketAt(rows, at)
		if err != nil {
			return nil, err
		}
		tickets = append(tickets, ticket)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	out := make([]Ticket, 0, len(tickets))
	definitions := make(map[string]WorkflowDefinition)
	for _, t := range tickets {
		pin := workflowCacheKey(t.WorkflowKey, t.WorkflowVersion)
		def, ok := definitions[pin]
		if !ok {
			def, err = s.GetWorkflow(ctx, t.WorkflowKey, t.WorkflowVersion)
			if err != nil {
				return nil, fmt.Errorf("load %s workflow pin: %w", t.Key, err)
			}
			definitions[pin] = def
		}
		state, ok := workflowState(def, t.WorkflowState)
		if !ok {
			return nil, fmt.Errorf("%s pins unknown workflow state %q in %s@%d", t.Key, t.WorkflowState, t.WorkflowKey, t.WorkflowVersion)
		}
		t.WorkflowMeta = &state
		if f.Status == "" && !f.All && state.Terminal {
			continue
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return out, nil
	}
	byID := make(map[int64]*Ticket, len(out))
	for i := range out {
		byID[out[i].ID] = &out[i]
	}
	// perf: a query per ticket makes history size dominate every dashboard read.
	labels, err := s.db.QueryContext(ctx, `SELECT ticket_id, label FROM ticket_labels WHERE ticket_id IN (`+q+`) ORDER BY ticket_id, label`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = labels.Close() }()
	for labels.Next() {
		var id int64
		var label string
		if err := labels.Scan(&id, &label); err != nil {
			return nil, err
		}
		if ticket := byID[id]; ticket != nil {
			ticket.Labels = append(ticket.Labels, label)
		}
	}
	if err := labels.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Queue excludes triage. Order: rank -> blockers -> priority -> drain-toward-done ->
// score -> age. Every returned ticket carries its Score and open BlockedBy.
func (s *Store) Queue(ctx context.Context) ([]Ticket, error) {
	all, err := s.ListTickets(ctx, TicketFilter{All: true})
	if err != nil {
		return nil, err
	}
	tickets := make([]Ticket, 0, len(all))
	for _, ticket := range all {
		if ticket.WorkflowMeta != nil && !ticket.WorkflowMeta.Terminal &&
			(ticket.WorkflowMeta.Queue == "now" || ticket.WorkflowMeta.Queue == "next") {
			tickets = append(tickets, ticket)
		}
	}
	for i := range tickets {
		open, err := s.OpenBlockers(ctx, tickets[i].ID)
		if err != nil {
			return nil, err
		}
		for _, b := range open {
			tickets[i].BlockedBy = append(tickets[i].BlockedBy, b.Key)
		}
		blocks, err := s.Blocks(ctx, tickets[i].ID)
		if err != nil {
			return nil, err
		}
		sc := ScoreTicket(tickets[i], blocks, time.Now())
		tickets[i].Score = &sc
	}
	sort.SliceStable(tickets, func(i, j int) bool {
		a, b := tickets[i], tickets[j]
		ra, rb := a.Rank != nil, b.Rank != nil
		if ra != rb {
			return ra
		}
		if ra && rb && *a.Rank != *b.Rank {
			return *a.Rank < *b.Rank
		}
		// safety: the blocker pull is advisory: the ticket stays pickable, and a rank above wins.
		if ba, bb := blocked(a), blocked(b); ba != bb {
			return !ba
		}
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		if qa, qb := drainBucket(a), drainBucket(b); qa != qb {
			return qa < qb
		}
		if queueNext(a) && queueNext(b) &&
			a.Score != nil && b.Score != nil && a.Score.Total != b.Score.Total {
			return a.Score.Total > b.Score.Total
		}
		return a.ID < b.ID
	})
	return tickets, nil
}

func queueNext(t Ticket) bool {
	return t.WorkflowMeta.Queue == "next"
}

func blocked(t Ticket) bool { return len(t.BlockedBy) > 0 }

// drainBucket orders in_flight ahead of ready: at equal priority, finish what is open.
func drainBucket(t Ticket) int {
	if !usesDefaultWorkflow(t) {
		// safety: higher lifecycle order is closer to completion; the offset avoids state-name knowledge.
		return 100000 - t.WorkflowMeta.Order
	}
	if t.Status == StatusInFlight {
		return 0
	}
	return 1
}

// Nil pointers are left untouched; a non-nil Rank of zero or less clears the rank.
type TicketUpdate struct {
	Title    *string
	Body     *string
	Status   *string
	Priority *string
	Effort   *string
	Repo     *string
	Rank     *int
	// Defer marks a triage ticket deferred (clearing any rank); empty clears the mark.
	Defer *string
	// Cancel records why the ticket was cancelled. It is accepted only alongside a
	// move to cancelled, or on a ticket already cancelled; leaving cancelled clears it.
	Cancel *string
	// Due sets the due date from a plain 2006-01-02 string; empty clears it.
	Due *string
	// Ack sets the human acknowledgement mark. Nothing gates on it.
	Ack *bool
	// AuthorizedBy is recorded on the status transition event, never stored on the ticket.
	AuthorizedBy string
	// onlyFromStatus, when non-empty, turns the update into a no-op if the
	// ticket has already moved out of that status before the write lock.
	onlyFromStatus string
}

func (s *Store) UpdateTicket(ctx context.Context, id int64, u TicketUpdate, actor string) (Ticket, error) {
	if u.Status != nil {
		if err := validateOneOf("status", *u.Status, TicketStatuses); err != nil {
			return Ticket{}, err
		}
	}
	if u.Priority != nil {
		if err := validateOneOf("priority", *u.Priority, Priorities); err != nil {
			return Ticket{}, err
		}
	}
	if u.Effort != nil {
		up := strings.ToUpper(*u.Effort)
		u.Effort = &up
		if up != "" {
			if err := validateOneOf("effort", up, Efforts); err != nil {
				return Ticket{}, err
			}
		}
	}
	dueColValue := ""
	if u.Due != nil && *u.Due != "" {
		d, err := ParseDueDate(*u.Due)
		if err != nil {
			return Ticket{}, err
		}
		dueColValue = d.Format(DateLayout)
	}
	var cur Ticket
	var haveCur bool
	if u.Title != nil || u.Body != nil || u.Status != nil || u.Repo != nil || u.Rank != nil || u.Defer != nil || u.Cancel != nil {
		var err error
		cur, err = s.GetTicket(ctx, id)
		if err != nil {
			return Ticket{}, err
		}
		haveCur = true
		if u.Status != nil && !usesDefaultWorkflow(cur) {
			return Ticket{}, fmt.Errorf("%s uses workflow %s@%d; use an explicit workflow transition", cur.Key, cur.WorkflowKey, cur.WorkflowVersion)
		}
		if u.Title != nil && *u.Title != cur.Title {
			if err := s.snapshotRevision(ctx, "ticket", cur.Key, "title", cur.Title); err != nil {
				return Ticket{}, err
			}
		}
		if u.Body != nil && *u.Body != cur.Body {
			if err := s.snapshotRevision(ctx, "ticket", cur.Key, "body", cur.Body); err != nil {
				return Ticket{}, err
			}
		}
	}
	var sets []string
	var args []any
	set := func(col string, v *string) {
		if v != nil {
			sets = append(sets, col+" = ?")
			args = append(args, *v)
		}
	}
	set("title", u.Title)
	set("body", u.Body)
	// safety: status moves through commitTransition below, so the actor and event are written there.
	set("priority", u.Priority)
	set("effort", u.Effort)
	set("repo", u.Repo)
	if u.Due != nil {
		sets = append(sets, "due_at = ?")
		args = append(args, dueColValue)
	}
	if u.Ack != nil {
		sets = append(sets, "acknowledged_at = ?")
		if *u.Ack {
			args = append(args, now())
		} else {
			args = append(args, "")
		}
	}
	// safety: rank and defer are mutually exclusive; leaving the pending-action band drops both.
	if u.Status == nil && u.Rank != nil && *u.Rank > 0 && usesDefaultWorkflow(cur) && cur.Status == StatusTriage {
		ready := StatusReady
		u.Status = &ready
	}
	effectiveStatus := cur.Status
	if u.Status != nil {
		effectiveStatus = *u.Status
	}
	// safety: at most one assignment per column, so a single SET never names a column twice.
	var rankClause, deferClause string
	var rankArg *int
	var deferArg *string
	switch {
	case u.Status != nil && !isPendingAction(*u.Status):
		if haveCur && cur.Rank != nil {
			rankClause = "rank = NULL"
		}
		if haveCur && cur.DeferReason != "" {
			deferClause = "defer_reason = ''"
		}
	default:
		if u.Status != nil && *u.Status != StatusTriage && haveCur && cur.DeferReason != "" {
			deferClause = "defer_reason = ''"
		}
		switch {
		case u.Rank != nil && *u.Rank > 0:
			pending := isPendingAction(effectiveStatus)
			if !usesDefaultWorkflow(cur) && cur.WorkflowMeta != nil {
				pending = cur.WorkflowMeta.Queue == "now" || cur.WorkflowMeta.Queue == "next"
			}
			if !pending {
				return Ticket{}, fmt.Errorf("only pending-action workflow states projected into the now/next queue can be ranked; %s is %s", TicketKey(id), effectiveStatus)
			}
			rankClause, rankArg = "rank = ?", u.Rank
			if u.Defer == nil {
				deferClause = "defer_reason = ''"
			}
		case u.Rank != nil:
			rankClause = "rank = NULL"
		}
		if u.Defer != nil {
			if *u.Defer != "" {
				if effectiveStatus != StatusTriage {
					return Ticket{}, fmt.Errorf("only triage tickets can be deferred; %s is %s", TicketKey(id), effectiveStatus)
				}
				deferClause, deferArg = "defer_reason = ?", u.Defer
				if u.Rank == nil {
					rankClause = "rank = NULL"
				}
			} else {
				deferClause = "defer_reason = ''"
			}
		}
	}
	if rankClause != "" {
		sets = append(sets, rankClause)
		if rankArg != nil {
			args = append(args, *rankArg)
		}
	}
	if deferClause != "" {
		sets = append(sets, deferClause)
		if deferArg != nil {
			args = append(args, *deferArg)
		}
	}
	// safety: status is the only thing that clears the reason, so a blank Cancel
	// cannot strip the record from a ticket that is still cancelled.
	if u.Cancel != nil && effectiveStatus != StatusCancelled {
		return Ticket{}, fmt.Errorf("only cancelled tickets carry a cancellation reason; %s is %s", TicketKey(id), effectiveStatus)
	}
	switch {
	case u.Cancel != nil && strings.TrimSpace(*u.Cancel) != "":
		sets = append(sets, "cancel_reason = ?")
		args = append(args, *u.Cancel)
	case u.Cancel != nil:
		return Ticket{}, fmt.Errorf("a cancellation reason cannot be blank; %s already records one", TicketKey(id))
	case effectiveStatus != StatusCancelled && haveCur && cur.CancelReason != "":
		sets = append(sets, "cancel_reason = ''")
	}
	if u.Status != nil {
		sets = append(sets, "snoozed_until = NULL")
	}
	statusChanging := u.Status != nil && *u.Status != cur.Status
	if len(sets) == 0 && !statusChanging {
		return s.GetTicket(ctx, id)
	}
	transitionCommitted := false
	if len(sets) > 0 {
		sets = append(sets, "updated_at = ?")
		args = append(args, now(), id)
		if u.Repo != nil || u.Status != nil {
			conn, err := s.beginWriteConn(ctx)
			if err != nil {
				return Ticket{}, err
			}
			defer func() { _ = conn.Close() }()
			committed := false
			defer func() {
				if !committed {
					_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
				}
			}()
			lockedTicket, err := deliveryTicketSnapshotWith(ctx, conn, id)
			if err != nil {
				return Ticket{}, err
			}
			if u.onlyFromStatus != "" && lockedTicket.Status != u.onlyFromStatus {
				_, _ = conn.ExecContext(ctx, `ROLLBACK`)
				committed = true
				if err := conn.Close(); err != nil {
					return Ticket{}, err
				}
				return s.GetTicket(ctx, id)
			}
			lockedStatusChanging := u.Status != nil && *u.Status != lockedTicket.Status
			statusChanging = lockedStatusChanging
			targetStatus := lockedTicket.Status
			if u.Status != nil {
				targetStatus = *u.Status
				transitionCommitted = true
			}
			if u.Status != nil {
				if err := clearTicketSnoozeWith(ctx, conn, id, actor); err != nil {
					return Ticket{}, err
				}
			}
			updateWhere := ` WHERE id = ? AND status = ? AND repo = ?`
			updateArgs := append([]any(nil), args...)
			updateArgs = append(updateArgs, lockedTicket.Status, lockedTicket.Repo)
			res, err := conn.ExecContext(ctx, `UPDATE tickets SET `+strings.Join(sets, ", ")+updateWhere, updateArgs...)
			if err != nil {
				return Ticket{}, err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return Ticket{}, fmt.Errorf("ticket %s status or repository changed while updating repository", TicketKey(id))
			}
			contractTicket, err := deliveryTicketSnapshotWith(ctx, conn, id)
			if err != nil {
				return Ticket{}, err
			}
			activateContract := targetStatus != StatusCancelled && (u.Repo != nil || targetStatus == StatusInFlight)
			if activateContract {
				if _, err := activateDeliveryContractsWith(ctx, conn, contractTicket); err != nil {
					return Ticket{}, fmt.Errorf("activate delivery contracts for %s: %w", cur.Key, err)
				}
			}
			if lockedStatusChanging && targetStatus == StatusDone {
				missing, err := deliveryCompletionBlockersWith(ctx, conn, id)
				if err != nil {
					return Ticket{}, err
				}
				if len(missing) > 0 {
					return Ticket{}, fmt.Errorf("%s is %w: %s", cur.Key, ErrDeliveryDispositions, strings.Join(missing, ", "))
				}
			}
			if lockedStatusChanging {
				if _, err := s.writeLedgerTransition(ctx, conn, id, lockedTicket.Status, targetStatus, EventStatus, actor, u.AuthorizedBy); err != nil {
					return Ticket{}, err
				}
			}
			if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
				return Ticket{}, err
			}
			committed = true
			if err := conn.Close(); err != nil {
				return Ticket{}, err
			}
		} else {
			res, err := s.db.ExecContext(ctx,
				`UPDATE tickets SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
			if err != nil {
				return Ticket{}, err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return Ticket{}, fmt.Errorf("ticket %s %w", TicketKey(id), ErrTicketNotFound)
			}
		}
	}
	if statusChanging {
		if !transitionCommitted {
			if err := s.commitLedgerTransition(ctx, id, cur.Status, *u.Status, EventStatus, actor, u.AuthorizedBy); err != nil {
				return Ticket{}, err
			}
		} else if err := s.afterLedgerTransition(ctx, id, *u.Status); err != nil {
			return Ticket{}, err
		}
	}
	return s.GetTicket(ctx, id)
}

func (s *Store) AddLabels(ctx context.Context, id int64, labels ...string) error {
	for _, l := range labels {
		l = strings.TrimSpace(strings.ToLower(l))
		if l == "" {
			continue
		}
		if _, err := s.db.ExecContext(ctx,
			`INSERT OR IGNORE INTO ticket_labels (ticket_id, label) VALUES (?, ?)`, id, l); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) RemoveLabel(ctx context.Context, id int64, label string) error {
	label = strings.TrimSpace(strings.ToLower(label))
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM ticket_labels WHERE ticket_id = ? AND label = ?`, id, label); err != nil {
		return err
	}
	return nil
}

func (s *Store) AddComment(ctx context.Context, id int64, author, body string) (Comment, error) {
	if strings.TrimSpace(body) == "" {
		return Comment{}, errors.New("comment body is required")
	}
	if author == "" {
		author = "unknown"
	}
	if _, err := s.GetTicket(ctx, id); err != nil {
		return Comment{}, err
	}
	ts := now()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO ticket_comments (ticket_id, author, body, created_at) VALUES (?, ?, ?, ?)`,
		id, author, body, ts)
	if err != nil {
		return Comment{}, err
	}
	cid, err := res.LastInsertId()
	if err != nil {
		return Comment{}, err
	}
	return Comment{ID: cid, TicketKey: TicketKey(id), Author: author, Body: body, CreatedAt: parseTime(ts)}, nil
}

func (s *Store) ListComments(ctx context.Context, id int64) ([]Comment, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, author, body, created_at FROM ticket_comments WHERE ticket_id = ? ORDER BY id ASC`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]Comment, 0)
	for rows.Next() {
		c := Comment{TicketKey: TicketKey(id)}
		var created string
		if err := rows.Scan(&c.ID, &c.Author, &c.Body, &created); err != nil {
			return nil, err
		}
		c.CreatedAt = parseTime(created)
		out = append(out, c)
	}
	return out, rows.Err()
}

type rowScanner interface{ Scan(dest ...any) error }

// Revision reports SQLite's data_version, which moves when another connection
// commits. A caller polls it to learn that some other process changed the
// ledger; its own writes leave it alone, so a writer tracks those itself. The
// value is opaque and only meaningful compared with an earlier reading of it.
func (s *Store) Revision(ctx context.Context) (int64, error) {
	var version int64
	if err := s.db.QueryRowContext(ctx, "PRAGMA data_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("read data version: %w", err)
	}
	return version, nil
}
