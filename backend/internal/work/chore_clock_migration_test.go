package work

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// oldChoreSchemaDB builds a database as the older binary left it: no
// last_attempt column, and last_run holding the newest settled run of any
// outcome, because every settled outcome used to stamp it.
func oldChoreSchemaDB(t *testing.T) (string, func(query string, args ...any)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "previous.db")
	s, err := openWritableStore(path)
	if err != nil {
		t.Fatalf("open previous store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for _, ddl := range []string{
		`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,
		`CREATE TABLE chores (
			name TEXT PRIMARY KEY,
			prompt TEXT NOT NULL,
			owner TEXT NOT NULL,
			cadence TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			last_run TEXT,
			target TEXT NOT NULL DEFAULT '',
			policy_refs TEXT NOT NULL DEFAULT '[]',
			contract_json TEXT NOT NULL DEFAULT '{}'
		);`,
		`CREATE TABLE routine_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			routine_name TEXT NOT NULL REFERENCES chores(name) ON DELETE CASCADE,
			status TEXT NOT NULL,
			holder TEXT NOT NULL,
			executor TEXT NOT NULL,
			cadence TEXT NOT NULL DEFAULT '',
			previous_run TEXT,
			target TEXT NOT NULL DEFAULT '',
			prompt TEXT NOT NULL,
			policy_refs TEXT NOT NULL DEFAULT '[]',
			contract_json TEXT NOT NULL DEFAULT '{}',
			report TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL,
			completed_at TEXT
		);`,
		`CREATE TABLE routine_outcome_deliveries (
			run_id INTEGER PRIMARY KEY REFERENCES routine_runs(id) ON DELETE CASCADE,
			idempotency_key TEXT NOT NULL,
			envelope_version INTEGER NOT NULL,
			envelope_hash TEXT NOT NULL,
			envelope_json TEXT NOT NULL,
			receipt_json TEXT NOT NULL,
			delivered_at TEXT NOT NULL
		);`,
		`CREATE TABLE chore_scheduler_runs (
				run_id INTEGER PRIMARY KEY REFERENCES routine_runs(id) ON DELETE CASCADE,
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
		`CREATE TABLE chore_event_deliveries (
			event TEXT NOT NULL,
			delivery_key TEXT NOT NULL,
			routine_name TEXT NOT NULL REFERENCES chores(name) ON DELETE CASCADE,
			status TEXT NOT NULL,
			run_id INTEGER REFERENCES routine_runs(id) ON DELETE SET NULL,
			received_at TEXT NOT NULL,
			claimed_at TEXT,
			PRIMARY KEY (event, delivery_key)
		);`,
	} {
		if _, err := s.db.Exec(ddl); err != nil {
			t.Fatalf("build previous schema: %v", err)
		}
	}
	return path, func(query string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(query, args...); err != nil {
			t.Fatalf("seed previous row: %v\n%s", err, query)
		}
	}
}

func previousContractJSON(t *testing.T) string {
	t.Helper()
	raw, err := json.Marshal(schedulerContract(ChoreScheduleInterval, "7d"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestMigrationRebuildsChoreClocksFromRunHistory(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	stamp := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	path, seed := oldChoreSchemaDB(t)
	contract := previousContractJSON(t)

	addChore := func(name, lastRun string) {
		seed(`INSERT INTO chores (name, prompt, owner, cadence, enabled, last_run, contract_json)
		      VALUES (?, 'inspect', 'script', '7d', 1, NULLIF(?, ''), ?)`, name, lastRun, contract)
	}
	addRun := func(name, status, completed string) int64 {
		seed(`INSERT INTO routine_runs (routine_name, status, holder, executor, prompt, started_at, completed_at)
		      VALUES (?, ?, 'local', 'script', 'inspect', ?, ?)`, name, status, completed, completed)
		return 0
	}

	addChore("never-succeeded", stamp(2*time.Hour))
	addRun("never-succeeded", ChoreRunCouldNotRun, stamp(3*time.Hour))
	addRun("never-succeeded", ChoreRunCouldNotRun, stamp(2*time.Hour))
	seed(`INSERT INTO chore_scheduler_runs (run_id, root_run_id, trigger_kind, attempt,
	        claim_timeout, claim_expires_at, max_attempts, escalate_after, escalation_audience, escalation_due)
	      SELECT id, id, 'interval', 2, '5m', ?, 2, 1, 'owner', 1
		      FROM routine_runs WHERE routine_name = 'never-succeeded' ORDER BY id DESC LIMIT 1`, stamp(2*time.Hour))

	addChore("regressed", stamp(2*time.Hour))
	addRun("regressed", ChoreRunSucceeded, stamp(72*time.Hour))
	addRun("regressed", ChoreRunFailed, stamp(2*time.Hour))

	addChore("healthy", stamp(24*time.Hour))
	addRun("healthy", ChoreRunFailed, stamp(48*time.Hour))
	addRun("healthy", ChoreRunSucceeded, stamp(24*time.Hour))

	addChore("no-history", stamp(24*time.Hour))
	addChore("never-ran", "")
	addChore("receipt", stamp(24*time.Hour))
	seed(`INSERT INTO routine_runs (id, routine_name, status, holder, executor, prompt, started_at, completed_at)
	      VALUES (99, 'receipt', ?, 'local', 'script', 'inspect', ?, ?)`, ChoreRunSucceeded, stamp(24*time.Hour), stamp(24*time.Hour))
	seed(`INSERT INTO routine_outcome_deliveries
	      (run_id, idempotency_key, envelope_version, envelope_hash, envelope_json, receipt_json, delivered_at)
	      VALUES (99, 'old-receipt', 1, 'hash', '{}', '{"version":1,"run_id":99,"routine":"receipt"}', ?)`, stamp(24*time.Hour))
	seed(`INSERT INTO chores (name, prompt, owner, cadence, enabled, target, contract_json)
	      VALUES ('scoped', 'inspect', 'script', '7d', 1, 'sparkwing', '{}')`)
	scopedContract := schedulerContract(ChoreScheduleInterval, "7d")
	scopedContract.Scope.Repositories = []string{"bitwing"}
	scopedRaw, err := json.Marshal(scopedContract)
	if err != nil {
		t.Fatal(err)
	}
	seed(`INSERT INTO chores (name, prompt, owner, cadence, enabled, target, contract_json)
	      VALUES ('scoped-existing', 'inspect', 'script', '7d', 1, 'sparkwing', ?)`, string(scopedRaw))
	seed(`INSERT INTO routine_runs
	      (id, routine_name, status, holder, executor, cadence, target, prompt, contract_json, started_at, completed_at)
	      VALUES (100, 'scoped-existing', ?, 'local', 'script', '7d', 'sample-guide', 'inspect', ?, ?, ?)`,
		ChoreRunSucceeded, string(scopedRaw), stamp(24*time.Hour), stamp(24*time.Hour))

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("migrate previous database: %v", err)
	}
	defer func() { _ = s.Close() }()

	get := func(name string) Chore {
		t.Helper()
		r, err := s.GetChore(ctx, name)
		if err != nil {
			t.Fatalf("read %s after migration: %v", name, err)
		}
		return r
	}

	never := get("never-succeeded")
	if never.LastRun != nil {
		t.Fatalf("never-succeeded kept a delivery stamp it never earned: %+v", never)
	}
	if never.LastAttempt == nil || never.LastOutcome != ChoreRunCouldNotRun || !never.Failing() {
		t.Fatalf("never-succeeded does not read as failing: %+v", never)
	}
	// safety: owed on the retry floor, not on a fresh week of cadence.
	if never.Due(never.LastAttempt.Add(time.Minute)) {
		t.Fatalf("never-succeeded was re-admitted inside its retry floor: %+v", never)
	}
	if !never.Due(never.LastAttempt.Add(11 * time.Minute)) {
		t.Fatalf("never-succeeded is not owed after its retry floor: %+v", never)
	}

	regressed := get("regressed")
	if regressed.LastRun == nil || now.Sub(*regressed.LastRun) < 71*time.Hour {
		t.Fatalf("regressed did not recover its real delivery time: %+v", regressed)
	}
	if regressed.LastAttempt == nil || regressed.LastOutcome != ChoreRunFailed || !regressed.Failing() {
		t.Fatalf("regressed does not read as failing: %+v", regressed)
	}

	healthy := get("healthy")
	if healthy.Failing() || healthy.LastOutcome != ChoreRunSucceeded || healthy.LastRun == nil || healthy.LastAttempt == nil ||
		!healthy.LastRun.Equal(*healthy.LastAttempt) {
		t.Fatalf("healthy chore misread after migration: %+v", healthy)
	}

	previous := get("no-history")
	if previous.Failing() || previous.LastOutcome != ChoreRunSucceeded || previous.LastRun == nil || previous.LastAttempt == nil ||
		!previous.LastRun.Equal(*previous.LastAttempt) {
		t.Fatalf("no-history chore lost its previous clock: %+v", previous)
	}
	if fresh := get("never-ran"); fresh.LastRun != nil || fresh.LastAttempt != nil {
		t.Fatalf("never-ran chore invented a clock: %+v", fresh)
	}
	if scoped := get("scoped"); len(scoped.Contract.Scope.Repositories) != 1 ||
		scoped.Contract.Scope.Repositories[0] != "sparkwing" {
		t.Fatalf("repository scope was not migrated: %+v", scoped.Contract.Scope)
	}
	if scoped := get("scoped-existing"); !slices.Equal(scoped.Contract.Scope.Repositories, []string{"bitwing", "sparkwing"}) {
		t.Fatalf("existing definition scope lost target: %+v", scoped.Contract.Scope)
	}
	scopedRun, err := s.GetChoreRun(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(scopedRun.Contract.Scope.Repositories, []string{"bitwing", "sample-guide"}) {
		t.Fatalf("existing run scope lost target: %+v", scopedRun.Contract.Scope)
	}
	delivery, err := s.GetChoreOutcome(ctx, 99)
	if err != nil || delivery.Receipt.Chore != "receipt" {
		t.Fatalf("migrated outcome receipt = %+v, err = %v", delivery.Receipt, err)
	}
	var receiptJSON string
	if err := s.db.QueryRow(`SELECT receipt_json FROM chore_outcome_deliveries WHERE run_id = 99`).Scan(&receiptJSON); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(receiptJSON, `"routine"`) {
		t.Fatalf("outcome receipt kept old field: %s", receiptJSON)
	}
	for _, table := range []string{"chores", "chore_runs"} {
		var count int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('` + table + `') WHERE name = 'target'`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("%s.target survived migration", table)
		}
	}
	for _, table := range []string{"routine_runs", "routine_outcome_deliveries"} {
		var count int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("%s survived migration", table)
		}
	}

	due, err := s.DueChores(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool, len(due))
	for _, r := range due {
		names[r.Name] = true
	}
	if !names["never-succeeded"] {
		t.Fatalf("exhausted chore is not due after migration: %+v", due)
	}
	if names["healthy"] || names["no-history"] {
		t.Fatalf("a delivered chore became due out of turn: %+v", due)
	}

	inbox, err := s.NeedsHumanInbox(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range inbox.Items {
		found = found || item.Chore == "never-succeeded"
	}
	if !found {
		t.Fatalf("pre-upgrade exhausted chore is missing from the inbox: %+v", inbox.Items)
	}
}

// Equal timestamps provide no ordering signal; the newest settled run ID is the
// only authoritative order.
func TestMigrationAddsOutcomeToAttemptClockSchemaByNewestRunID(t *testing.T) {
	ctx := context.Background()
	path, seed := oldChoreSchemaDB(t)
	seed(`ALTER TABLE chores ADD COLUMN last_attempt TEXT`)
	stamp := "2026-08-07T12:00:00Z"
	seed(`INSERT INTO chores (name, prompt, owner, cadence, enabled, last_run, last_attempt, contract_json)
	      VALUES ('tied', 'inspect', 'script', '7d', 1, ?, ?, ?)`, stamp, stamp, previousContractJSON(t))
	seed(`INSERT INTO routine_runs (routine_name, status, holder, executor, prompt, started_at, completed_at)
	      VALUES ('tied', ?, 'local', 'script', 'inspect', ?, ?)`, ChoreRunSucceeded, stamp, stamp)
	seed(`INSERT INTO routine_runs (routine_name, status, holder, executor, prompt, reason, started_at, completed_at)
	      VALUES ('tied', ?, 'local', 'script', 'inspect', 'command_failed', ?, ?)`, ChoreRunFailed, stamp, stamp)

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("migrate attempt-clock database: %v", err)
	}
	defer func() { _ = s.Close() }()
	chore, err := s.GetChore(ctx, "tied")
	if err != nil {
		t.Fatal(err)
	}
	if chore.LastRun == nil || chore.LastAttempt == nil || !chore.LastRun.Equal(*chore.LastAttempt) {
		t.Fatalf("fixture clocks do not tie after migration: %+v", chore)
	}
	if chore.LastOutcome != ChoreRunFailed || !chore.Failing() {
		t.Fatalf("newest run ID was not authoritative: %+v", chore)
	}
}

// The rebuild is a one-time schema event: once the column exists, reopening the
// store must not regress the clocks from history.
func TestChoreClockRebuildRunsOnlyWhenColumnIsAdded(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	if _, err := s.AddChore(ctx, Chore{Name: "clock", Prompt: "p", Executor: "o", Cadence: "1h", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE chores SET last_run = ?, last_attempt = ? WHERE name = 'clock'`,
		time.Now().UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	before, err := s.GetChore(ctx, "clock")
	if err != nil || before.LastRun == nil {
		t.Fatalf("chore did not record its run: %+v, %v", before, err)
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}
	after, err := s.GetChore(ctx, "clock")
	if err != nil {
		t.Fatal(err)
	}
	if after.LastRun == nil || !after.LastRun.Equal(*before.LastRun) {
		t.Fatalf("re-running migration rewrote a live clock: %+v -> %+v", before, after)
	}
}
