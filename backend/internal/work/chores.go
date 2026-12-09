package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Chore is a standing work obligation. It neither starts an agent nor
// interprets its policy references.
type Chore struct {
	Name       string        `json:"name"`
	Prompt     string        `json:"prompt"`
	Executor   string        `json:"executor"`
	Cadence    string        `json:"cadence"`
	PolicyRefs []string      `json:"policy_refs,omitempty"`
	Contract   ChoreContract `json:"contract"`
	Enabled    bool          `json:"enabled"`
	// LastRun is the last delivery that succeeded; LastAttempt is the clock for
	// the newest settled attempt. LastOutcome, not a wall-clock comparison,
	// decides whether that attempt delivered.
	LastRun     *time.Time `json:"last_run,omitempty"`
	LastAttempt *time.Time `json:"last_attempt,omitempty"`
	LastOutcome string     `json:"last_outcome,omitempty"`
}

// Failing reports whether the chore's most recent attempt did not deliver.
func (r Chore) Failing() bool {
	return r.LastOutcome == ChoreRunFailed || r.LastOutcome == ChoreRunCouldNotRun
}

// Due reports whether a chore's cadence has elapsed. A live run is checked by
// DueChores and ClaimChore instead, being execution state.
//
// A failing chore stays due, but only once the contract's retry backoff has
// elapsed, so a broken executor stays owed without being re-claimed every tick.
func (r Chore) Due(at time.Time) bool {
	if r.Contract.Schedule.Kind == ChoreScheduleEvent {
		return false
	}
	if !r.Enabled {
		return false
	}
	if r.LastRun != nil {
		cadence, err := parseCadence(r.Cadence)
		if err != nil || at.Before(r.LastRun.Add(cadence)) {
			return false
		}
	}
	if r.LastRun == nil && strings.TrimSpace(r.Cadence) == "" {
		return false
	}
	return !at.Before(r.retryFloor())
}

// retryFloor is the earliest a failing chore may be attempted again. An
// unparseable or absent backoff falls back to the default so a contract typo
// cannot produce a hot loop.
func (r Chore) retryFloor() time.Time {
	if !r.Failing() {
		return time.Time{}
	}
	backoff, err := parseCadence(r.Contract.Retry.Backoff)
	if err != nil || backoff <= 0 {
		backoff = DefaultChoreRetryFloor
	}
	return r.LastAttempt.Add(backoff)
}

const (
	ChoreRunRunning     = "running"
	ChoreRunSucceeded   = "succeeded"
	ChoreRunFailed      = "failed"
	ChoreRunCouldNotRun = "could_not_run"
)

var ChoreRunOutcomes = []string{ChoreRunSucceeded, ChoreRunFailed, ChoreRunCouldNotRun}

// DefaultChoreRetryFloor bounds how often a chore whose last attempt failed
// may be re-attempted when its contract names no usable backoff.
const DefaultChoreRetryFloor = 30 * time.Minute

var (
	ErrChoreClaimed         = errors.New("chore already has a live run")
	ErrChoreNotDue          = errors.New("chore is not due")
	ErrChoreOutcomeRequired = errors.New("chore requires a versioned outcome envelope")
	// ErrChoreOutcomeMissing is absence, not failure: a live run has no receipt
	// and is perfectly healthy.
	ErrChoreOutcomeMissing = errors.New("no delivered outcome")
	// ErrChoreNotFound and ErrChoreRunNotFound read as the tail of the message
	// that wraps them; match them with errors.Is rather than on that text.
	ErrChoreNotFound    = errors.New("not found")
	ErrChoreRunNotFound = errors.New("not found")
)

// ChoreRun is one execution of a chore. Definition fields are copied at
// claim time so a later edit cannot rewrite what governed an old run; only
// status, report, reason, and completed_at change at completion.
type ChoreRun struct {
	ID          int64         `json:"id"`
	Chore       string        `json:"chore"`
	Status      string        `json:"status"`
	Holder      string        `json:"holder"`
	Executor    string        `json:"executor"`
	Cadence     string        `json:"cadence"`
	PreviousRun *time.Time    `json:"previous_run,omitempty"`
	Prompt      string        `json:"prompt"`
	PolicyRefs  []string      `json:"policy_refs,omitempty"`
	Contract    ChoreContract `json:"contract"`
	Report      string        `json:"report,omitempty"`
	Reason      string        `json:"reason,omitempty"`
	StartedAt   time.Time     `json:"started_at"`
	CompletedAt *time.Time    `json:"completed_at,omitempty"`
}

func normalizePolicyRefs(refs []string) ([]string, error) {
	out := make([]string, 0, len(refs))
	seen := make(map[string]bool, len(refs))
	for i, raw := range refs {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			return nil, fmt.Errorf("policy reference %d is empty", i)
		}
		if seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out, nil
}

func prepareChore(r Chore) (Chore, string, string, error) {
	r.Name = strings.TrimSpace(r.Name)
	r.Prompt = strings.TrimSpace(r.Prompt)
	r.Executor = strings.TrimSpace(r.Executor)
	r.Cadence = strings.TrimSpace(strings.ToLower(r.Cadence))
	refs, err := normalizePolicyRefs(r.PolicyRefs)
	if err != nil {
		return Chore{}, "", "", err
	}
	r.PolicyRefs = refs
	if r.Name == "" {
		return Chore{}, "", "", errors.New("chore name is required")
	}
	if r.Executor == "" {
		return Chore{}, "", "", errors.New("chore executor is required")
	}
	if r.Prompt == "" {
		return Chore{}, "", "", errors.New("chore prompt is required")
	}
	r.Contract, err = prepareChoreContract(r)
	if err != nil {
		return Chore{}, "", "", err
	}
	if r.Contract.Schedule.Kind == ChoreScheduleInterval {
		r.Cadence = r.Contract.Schedule.Expression
	} else {
		r.Cadence = ""
	}
	r.Executor = r.Contract.Executor.Preferred
	encoded, err := json.Marshal(refs)
	if err != nil {
		return Chore{}, "", "", fmt.Errorf("encode policy references: %w", err)
	}
	contractJSON, err := encodeChoreContract(r.Contract)
	if err != nil {
		return Chore{}, "", "", err
	}
	return r, string(encoded), contractJSON, nil
}

// AddChore inserts or edits a chore while preserving its run clock and
// history.
func (s *Store) AddChore(ctx context.Context, r Chore) (Chore, error) {
	r, policyJSON, contractJSON, err := prepareChore(r)
	if err != nil {
		return Chore{}, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chores (name, prompt, executor, cadence, enabled, last_run, last_attempt, last_outcome, policy_refs, contract_json)
		 VALUES (?, ?, ?, ?, ?, NULL, NULL, '', ?, ?)
		 ON CONFLICT(name) DO UPDATE SET
		   prompt = excluded.prompt, executor = excluded.executor,
		   cadence = excluded.cadence, enabled = excluded.enabled,
		   policy_refs = excluded.policy_refs,
		   contract_json = excluded.contract_json`,
		r.Name, r.Prompt, r.Executor, r.Cadence, r.Enabled, policyJSON, contractJSON); err != nil {
		return Chore{}, err
	}
	return s.GetChore(ctx, r.Name)
}

type choreRowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func getChoreFrom(ctx context.Context, q choreRowQuerier, name string) (Chore, error) {
	row := q.QueryRowContext(ctx,
		`SELECT name, prompt, executor, cadence, enabled, last_run, last_attempt, last_outcome, policy_refs, contract_json
		 FROM chores WHERE name = ?`, strings.TrimSpace(name))
	r, err := scanChore(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Chore{}, fmt.Errorf("chore %q %w", strings.TrimSpace(name), ErrChoreNotFound)
	}
	return r, err
}

func (s *Store) GetChore(ctx context.Context, name string) (Chore, error) {
	return getChoreFrom(ctx, s.db, name)
}

func (s *Store) ListChores(ctx context.Context, executor string) ([]Chore, error) {
	q := `SELECT name, prompt, executor, cadence, enabled, last_run, last_attempt, last_outcome, policy_refs, contract_json FROM chores`
	var args []any
	if executor = strings.TrimSpace(executor); executor != "" {
		q += ` WHERE executor = ?`
		args = append(args, executor)
	}
	q += ` ORDER BY name`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]Chore, 0)
	for rows.Next() {
		r, err := scanChore(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DueChores excludes a definition while one of its runs is active. It is the
// non-mutating discovery surface; ClaimChore repeats the check inside a write
// transaction and is the arbitration boundary.
func (s *Store) DueChores(ctx context.Context, executor string) ([]Chore, error) {
	all, err := s.ListChores(ctx, executor)
	if err != nil {
		return nil, err
	}
	at := time.Now().UTC()
	out := make([]Chore, 0)
	for _, r := range all {
		if !r.Due(at) {
			continue
		}
		var active int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM chore_runs WHERE chore_name = ? AND status = ?`,
			r.Name, ChoreRunRunning).Scan(&active); err != nil {
			return nil, err
		}
		if active == 0 {
			out = append(out, r)
		}
	}
	return out, nil
}

// ClaimChore atomically creates the one active run a due chore may have.
// Repeating the claim with the same holder resumes that run; a different holder
// receives ErrChoreClaimed. The holder is opaque.
func (s *Store) ClaimChore(ctx context.Context, name, holder string) (ChoreRun, error) {
	holder = strings.TrimSpace(holder)
	if holder == "" {
		return ChoreRun{}, errors.New("chore run holder is required")
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return ChoreRun{}, err
	}
	defer func() { _ = tx.Rollback() }()

	active, err := getActiveChoreRunFrom(ctx, tx, strings.TrimSpace(name))
	if err == nil {
		if active.Holder == holder {
			return active, nil
		}
		return ChoreRun{}, fmt.Errorf("%w: %s is held by %q", ErrChoreClaimed, active.Chore, active.Holder)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ChoreRun{}, err
	}

	r, err := getChoreFrom(ctx, tx, name)
	if err != nil {
		return ChoreRun{}, err
	}
	if !r.Enabled || (r.Contract.Schedule.Kind == ChoreScheduleInterval && !r.Due(time.Now().UTC())) {
		return ChoreRun{}, fmt.Errorf("%w: %s", ErrChoreNotDue, r.Name)
	}
	policyJSON, err := json.Marshal(r.PolicyRefs)
	if err != nil {
		return ChoreRun{}, fmt.Errorf("encode policy snapshot: %w", err)
	}
	contractJSON, err := encodeChoreContract(r.Contract)
	if err != nil {
		return ChoreRun{}, err
	}
	ts := now()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO chore_runs
		 (chore_name, status, holder, executor, cadence, previous_run, prompt, policy_refs, contract_json, started_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Name, ChoreRunRunning, holder, r.Executor, r.Cadence, nullableTime(r.LastRun),
		r.Prompt, string(policyJSON), contractJSON, ts)
	if err != nil {
		if strings.Contains(err.Error(), "idx_chore_runs_active") || strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return ChoreRun{}, fmt.Errorf("%w: %s", ErrChoreClaimed, r.Name)
		}
		return ChoreRun{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return ChoreRun{}, err
	}
	run, err := getChoreRunFrom(ctx, tx, id)
	if err != nil {
		return ChoreRun{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChoreRun{}, err
	}
	return run, nil
}

func getActiveChoreRunFrom(ctx context.Context, q choreRowQuerier, name string) (ChoreRun, error) {
	return scanChoreRun(q.QueryRowContext(ctx,
		`SELECT id, chore_name, status, holder, executor, cadence, previous_run, prompt, policy_refs, contract_json,
		        report, reason, started_at, completed_at
		 FROM chore_runs WHERE chore_name = ? AND status = ? ORDER BY id DESC LIMIT 1`,
		name, ChoreRunRunning))
}

func getChoreRunFrom(ctx context.Context, q choreRowQuerier, id int64) (ChoreRun, error) {
	run, err := scanChoreRun(q.QueryRowContext(ctx,
		`SELECT id, chore_name, status, holder, executor, cadence, previous_run, prompt, policy_refs, contract_json,
		        report, reason, started_at, completed_at
		 FROM chore_runs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ChoreRun{}, fmt.Errorf("chore run %d %w", id, ErrChoreRunNotFound)
	}
	return run, err
}

func (s *Store) GetChoreRun(ctx context.Context, id int64) (ChoreRun, error) {
	return getChoreRunFrom(ctx, s.db, id)
}

// ChoreRunSummary keeps dashboard counts independent of stored run payloads.
type ChoreRunSummary struct {
	Total   int      `json:"total"`
	Running []string `json:"running"`
}

// SummarizeChoreRuns counts all history and names chores with an active run.
func (s *Store) SummarizeChoreRuns(ctx context.Context) (ChoreRunSummary, error) {
	summary := ChoreRunSummary{Running: []string{}}
	rows, err := s.db.QueryContext(ctx, `SELECT chore_name, status, COUNT(*) FROM chore_runs GROUP BY chore_name, status ORDER BY chore_name, status`)
	if err != nil {
		return summary, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, status string
		var count int
		if err := rows.Scan(&name, &status, &count); err != nil {
			return summary, err
		}
		summary.Total += count
		if status == ChoreRunRunning {
			summary.Running = append(summary.Running, name)
		}
	}
	return summary, rows.Err()
}

func (s *Store) ListChoreRuns(ctx context.Context, chore string) ([]ChoreRun, error) {
	q := `SELECT id, chore_name, status, holder, executor, cadence, previous_run, prompt, policy_refs, contract_json,
	             report, reason, started_at, completed_at FROM chore_runs`
	var args []any
	if chore = strings.TrimSpace(chore); chore != "" {
		q += ` WHERE chore_name = ?`
		args = append(args, chore)
	}
	q += ` ORDER BY id DESC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ChoreRun, 0)
	for rows.Next() {
		run, err := scanChoreRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

func scanChore(row rowScanner) (Chore, error) {
	var r Chore
	var enabled int64
	var last, attempt sql.NullString
	var policyJSON, contractJSON string
	if err := row.Scan(&r.Name, &r.Prompt, &r.Executor, &r.Cadence, &enabled, &last, &attempt, &r.LastOutcome, &policyJSON, &contractJSON); err != nil {
		return Chore{}, err
	}
	r.Enabled = enabled != 0
	r.LastRun, r.LastAttempt = runClocks(last, attempt)
	if err := json.Unmarshal([]byte(policyJSON), &r.PolicyRefs); err != nil {
		return Chore{}, fmt.Errorf("chore %s has invalid policy references: %w", r.Name, err)
	}
	if r.PolicyRefs == nil {
		r.PolicyRefs = []string{}
	}
	contract, err := decodeChoreContract(contractJSON)
	if err != nil {
		return Chore{}, fmt.Errorf("chore %s has invalid chore contract: %w", r.Name, err)
	}
	r.Contract = contract
	return r, nil
}

func scanChoreRun(row rowScanner) (ChoreRun, error) {
	var run ChoreRun
	var policyJSON, contractJSON, started string
	var previous, completed sql.NullString
	if err := row.Scan(&run.ID, &run.Chore, &run.Status, &run.Holder, &run.Executor,
		&run.Cadence, &previous, &run.Prompt, &policyJSON, &contractJSON,
		&run.Report, &run.Reason, &started, &completed); err != nil {
		return ChoreRun{}, err
	}
	if err := json.Unmarshal([]byte(policyJSON), &run.PolicyRefs); err != nil {
		return ChoreRun{}, fmt.Errorf("chore run %d has invalid policy references: %w", run.ID, err)
	}
	if run.PolicyRefs == nil {
		run.PolicyRefs = []string{}
	}
	contract, err := decodeChoreContract(contractJSON)
	if err != nil {
		return ChoreRun{}, fmt.Errorf("chore run %d has invalid chore contract: %w", run.ID, err)
	}
	run.Contract = contract
	run.StartedAt = parseTime(started)
	if previous.Valid && previous.String != "" {
		t := parseTime(previous.String)
		run.PreviousRun = &t
	}
	if completed.Valid && completed.String != "" {
		t := parseTime(completed.String)
		run.CompletedAt = &t
	}
	return run, nil
}

// recordChoreAttempt advances the definition clocks in the same transaction
// as the settled run. Only a success advances the last-run clock.
func recordChoreAttempt(ctx context.Context, tx *sql.Tx, chore, outcome, ts string) error {
	if outcome == ChoreRunSucceeded {
		_, err := tx.ExecContext(ctx,
			`UPDATE chores SET last_run = ?, last_attempt = ?, last_outcome = ? WHERE name = ?`, ts, ts, outcome, chore)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE chores SET last_attempt = ?, last_outcome = ? WHERE name = ?`, ts, outcome, chore)
	return err
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}
