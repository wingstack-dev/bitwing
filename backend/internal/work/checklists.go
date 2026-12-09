package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	ChecklistRunInProgress  = "in_progress"
	ChecklistRunDone        = "done"
	ChecklistRunCancelled   = "cancelled"
	ChecklistStepPending    = "pending"
	ChecklistStepInProgress = "in_progress"
	ChecklistStepBlocked    = "blocked"
	ChecklistStepDone       = "done"
	ChecklistStepSkipped    = "skipped"
)

// ChecklistStepDefinition identifies one ordered instruction in a published checklist.
type ChecklistStepDefinition struct {
	Key          string `json:"key"`
	Title        string `json:"title"`
	Instructions string `json:"instructions"`
	Required     bool   `json:"required"`
}

// ChecklistDefinition is an immutable named checklist version. Runs retain their own snapshot.
type ChecklistDefinition struct {
	Name         string                    `json:"name"`
	Version      int                       `json:"version"`
	Title        string                    `json:"title"`
	Instructions string                    `json:"instructions,omitempty"`
	Steps        []ChecklistStepDefinition `json:"steps"`
	CreatedAt    time.Time                 `json:"created_at"`
}

// ChecklistPublish appends a version, optionally checking the latest version before writing.
type ChecklistPublish struct {
	Definition      ChecklistDefinition `json:"definition"`
	ExpectedVersion *int                `json:"expected_version,omitempty"`
}

// ChecklistStart selects a version and records context for an independent run.
type ChecklistStart struct {
	Name           string `json:"name"`
	Version        int    `json:"version,omitempty"`
	Title          string `json:"title,omitempty"`
	Context        string `json:"context,omitempty"`
	Repo           string `json:"repo,omitempty"`
	Actor          string `json:"actor,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// ChecklistRunStep combines the pinned instructions with the latest recorded progress.
type ChecklistRunStep struct {
	ChecklistStepDefinition
	Status    string    `json:"status"`
	Evidence  string    `json:"evidence,omitempty"`
	Note      string    `json:"note,omitempty"`
	Actor     string    `json:"actor,omitempty"`
	Revision  int       `json:"revision"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ChecklistRunEvent retains who changed a run and the evidence submitted at that time.
type ChecklistRunEvent struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"` // started, step, done, cancelled
	Step      string    `json:"step,omitempty"`
	From      string    `json:"from,omitempty"`
	To        string    `json:"to"`
	Evidence  string    `json:"evidence,omitempty"`
	Note      string    `json:"note,omitempty"`
	Actor     string    `json:"actor,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ChecklistRun contains a definition snapshot, current progress, and ordered audit history.
type ChecklistRun struct {
	ID          int64               `json:"-"`
	Key         string              `json:"id"` // WR-<n>
	Name        string              `json:"name"`
	Version     int                 `json:"version"`
	Title       string              `json:"title"`
	Context     string              `json:"context,omitempty"`
	Repo        string              `json:"repo,omitempty"`
	Status      string              `json:"status"`
	Actor       string              `json:"actor,omitempty"`
	Definition  ChecklistDefinition `json:"definition"` // immutable snapshot
	Steps       []ChecklistRunStep  `json:"steps"`
	Events      []ChecklistRunEvent `json:"events"`
	StartedAt   time.Time           `json:"started_at"`
	UpdatedAt   time.Time           `json:"updated_at"`
	CompletedAt *time.Time          `json:"completed_at,omitempty"`
}

// ChecklistRunSummary omits instructions and evidence from bounded run listings.
type ChecklistRunSummary struct {
	ID            int64      `json:"-"`
	Key           string     `json:"id"`
	Name          string     `json:"name"`
	Version       int        `json:"version"`
	Title         string     `json:"title"`
	Repo          string     `json:"repo,omitempty"`
	Status        string     `json:"status"`
	Actor         string     `json:"actor,omitempty"`
	RequiredDone  int        `json:"required_done"`
	RequiredTotal int        `json:"required_total"`
	StartedAt     time.Time  `json:"started_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	CompletedAt   *time.Time `json:"completed_at,omitempty"`
}

// ChecklistRunFilter selects runs before counting and pagination.
type ChecklistRunFilter struct {
	Name   string
	Status string
	Repo   string
	Query  string
	Page   int
	Limit  int
}

// ChecklistRunPage provides a bounded set of run summaries and continuation metadata.
type ChecklistRunPage struct {
	Runs  []ChecklistRunSummary `json:"runs"`
	Total int                   `json:"total"`
	Page  int                   `json:"page"`
	Pages int                   `json:"pages"`
	Limit int                   `json:"limit"`
}

// ChecklistStepUpdate replaces a step status, evidence, and note in one audited write.
type ChecklistStepUpdate struct {
	Status           string `json:"status"`
	Evidence         string `json:"evidence,omitempty"`
	Note             string `json:"note,omitempty"`
	Actor            string `json:"actor,omitempty"`
	ExpectedRevision *int   `json:"expected_revision,omitempty"`
	IdempotencyKey   string `json:"idempotency_key,omitempty"`
}

// ChecklistFinish records who explicitly completed a run and an optional completion note.
type ChecklistFinish struct {
	Actor string `json:"actor,omitempty"`
	Note  string `json:"note,omitempty"`
}

// ChecklistCancel records why a run ended without completing its checklist.
type ChecklistCancel struct {
	Actor  string `json:"actor,omitempty"`
	Reason string `json:"reason"`
}

// ChecklistNext identifies the first unresolved step and whether required work permits finish.
type ChecklistNext struct {
	Title         string            `json:"title"`
	Context       string            `json:"context,omitempty"`
	Instructions  string            `json:"instructions,omitempty"`
	Repo          string            `json:"repo,omitempty"`
	Run           string            `json:"run"`
	Status        string            `json:"status"`
	Step          *ChecklistRunStep `json:"step,omitempty"`
	ReadyToFinish bool              `json:"ready_to_finish"`
}

var (
	ErrChecklistConflict = errors.New("workflow conflict")
	ErrChecklistNotFound = errors.New("workflow record not found")
	checklistNamePattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
)

// ChecklistRunKey formats the stable external identity of a run.
func ChecklistRunKey(id int64) string { return fmt.Sprintf("WR-%d", id) }

// ParseChecklistRunKey accepts a WR-prefixed key or a positive numeric ID.
func ParseChecklistRunKey(raw string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(raw)), "WR-"), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid workflow run %q: expected WR-<n>", raw)
	}
	return id, nil
}

func (s *Store) migrateChecklists(ctx context.Context) error {
	for _, query := range []string{
		`CREATE TABLE IF NOT EXISTS checklist_versions (name TEXT NOT NULL, version INTEGER NOT NULL, definition_json TEXT NOT NULL, PRIMARY KEY(name,version))`,
		`CREATE TABLE IF NOT EXISTS checklist_runs (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, version INTEGER NOT NULL, title TEXT NOT NULL, context TEXT NOT NULL, repo TEXT NOT NULL, status TEXT NOT NULL, actor TEXT NOT NULL, definition_json TEXT NOT NULL, started_at TEXT NOT NULL, updated_at TEXT NOT NULL, completed_at TEXT, start_key TEXT, start_request TEXT NOT NULL, FOREIGN KEY(name,version) REFERENCES checklist_versions(name,version))`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_checklist_start_key ON checklist_runs(start_key) WHERE start_key IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_checklist_runs_name ON checklist_runs(name,id)`,
		`CREATE TABLE IF NOT EXISTS checklist_run_steps (run_id INTEGER NOT NULL REFERENCES checklist_runs(id), step_key TEXT NOT NULL, position INTEGER NOT NULL, status TEXT NOT NULL, evidence TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', actor TEXT NOT NULL DEFAULT '', revision INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL, PRIMARY KEY(run_id,step_key))`,
		`CREATE TABLE IF NOT EXISTS checklist_run_events (id INTEGER PRIMARY KEY AUTOINCREMENT, run_id INTEGER NOT NULL REFERENCES checklist_runs(id), event_json TEXT NOT NULL, idempotency_key TEXT, request_json TEXT NOT NULL DEFAULT '')`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_checklist_event_key ON checklist_run_events(run_id,idempotency_key) WHERE idempotency_key IS NOT NULL`,
	} {
		if _, err := s.db.ExecContext(ctx, query); err != nil {
			return fmt.Errorf("migrate checklists: %w", err)
		}
	}
	return nil
}

// PublishChecklist appends a validated immutable version under a named checklist.
func (s *Store) PublishChecklist(ctx context.Context, input ChecklistPublish) (ChecklistDefinition, error) {
	def := input.Definition
	if !checklistNamePattern.MatchString(def.Name) {
		return def, errors.New("workflow name must be lowercase kebab-case")
	}
	if def.Version != 0 {
		return def, errors.New("workflow version must be zero; publication allocates the next version")
	}
	if strings.TrimSpace(def.Title) == "" {
		return def, errors.New("workflow title is required")
	}
	if len(def.Steps) == 0 || len(def.Steps) > 50 {
		return def, errors.New("workflow requires between 1 and 50 steps")
	}
	seen := map[string]bool{}
	for _, step := range def.Steps {
		if !checklistNamePattern.MatchString(step.Key) || seen[step.Key] {
			return def, fmt.Errorf("invalid or duplicate step key %q", step.Key)
		}
		seen[step.Key] = true
		if strings.TrimSpace(step.Title) == "" || strings.TrimSpace(step.Instructions) == "" {
			return def, fmt.Errorf("step %s requires title and instructions", step.Key)
		}
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return def, err
	}
	defer func() { _ = tx.Rollback() }()
	var latest int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM checklist_versions WHERE name=?`, def.Name).Scan(&latest); err != nil {
		return def, err
	}
	if input.ExpectedVersion != nil && *input.ExpectedVersion != latest {
		return def, fmt.Errorf("%w: expected version %d, latest is %d", ErrChecklistConflict, *input.ExpectedVersion, latest)
	}
	def.Version, def.CreatedAt = latest+1, time.Now().UTC()
	raw, err := json.Marshal(def)
	if err != nil {
		return def, err
	}
	if len(raw) > 100*1024 {
		return def, errors.New("workflow definition exceeds 100 KiB")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO checklist_versions(name,version,definition_json) VALUES(?,?,?)`, def.Name, def.Version, string(raw)); err != nil {
		return def, err
	}
	return def, tx.Commit()
}

type checklistQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func getChecklistWith(ctx context.Context, q checklistQueryer, name string, version int) (ChecklistDefinition, error) {
	var def ChecklistDefinition
	if version < 0 {
		return def, errors.New("version must be nonnegative")
	}
	query, args := `SELECT definition_json FROM checklist_versions WHERE name=?`, []any{name}
	if version > 0 {
		query += ` AND version=?`
		args = append(args, version)
	}
	query += ` ORDER BY version DESC LIMIT 1`
	var raw string
	err := q.QueryRowContext(ctx, query, args...).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return def, fmt.Errorf("%w: workflow %s@%d", ErrChecklistNotFound, name, version)
	}
	if err != nil {
		return def, err
	}
	return def, json.Unmarshal([]byte(raw), &def)
}

// GetChecklist reads a published version; version zero selects the latest.
func (s *Store) GetChecklist(ctx context.Context, name string, version int) (ChecklistDefinition, error) {
	return getChecklistWith(ctx, s.db, name, version)
}

// ListChecklists returns the latest published definition for each name, ordered by name.
func (s *Store) ListChecklists(ctx context.Context) ([]ChecklistDefinition, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT definition_json FROM checklist_versions v WHERE version=(SELECT MAX(version) FROM checklist_versions WHERE name=v.name) ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ChecklistDefinition{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var def ChecklistDefinition
		if err := json.Unmarshal([]byte(raw), &def); err != nil {
			return nil, err
		}
		out = append(out, def)
	}
	return out, rows.Err()
}

func checklistEvent(ctx context.Context, tx *sql.Tx, id int64, event ChecklistRunEvent, key, request string) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	var nullableKey any
	if key != "" {
		nullableKey = key
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO checklist_run_events(run_id,event_json,idempotency_key,request_json) VALUES(?,?,?,?)`, id, string(raw), nullableKey, request)
	return err
}

// StartChecklistRun snapshots a definition and records an independent checklist execution.
func (s *Store) StartChecklistRun(ctx context.Context, input ChecklistStart) (ChecklistRun, error) {
	var empty ChecklistRun
	raw, err := json.Marshal(input)
	if err != nil {
		return empty, err
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback() }()
	if input.IdempotencyKey != "" {
		var id int64
		var previous string
		err := tx.QueryRowContext(ctx, `SELECT id,start_request FROM checklist_runs WHERE start_key=?`, input.IdempotencyKey).Scan(&id, &previous)
		if err == nil {
			if previous != string(raw) {
				return empty, fmt.Errorf("%w: start idempotency key reused", ErrChecklistConflict)
			}
			return getChecklistRunWith(ctx, tx, id)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return empty, err
		}
	}
	def, err := getChecklistWith(ctx, tx, input.Name, input.Version)
	if err != nil {
		return empty, err
	}
	snapshot, err := json.Marshal(def)
	if err != nil {
		return empty, err
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		title = def.Title
	}
	stamp := now()
	var key any
	if input.IdempotencyKey != "" {
		key = input.IdempotencyKey
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO checklist_runs(name,version,title,context,repo,status,actor,definition_json,started_at,updated_at,start_key,start_request) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, def.Name, def.Version, title, input.Context, strings.TrimSpace(input.Repo), ChecklistRunInProgress, input.Actor, string(snapshot), stamp, stamp, key, string(raw))
	if err != nil {
		return empty, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return empty, err
	}
	for i, step := range def.Steps {
		if _, err := tx.ExecContext(ctx, `INSERT INTO checklist_run_steps(run_id,step_key,position,status,updated_at) VALUES(?,?,?,?,?)`, id, step.Key, i, ChecklistStepPending, stamp); err != nil {
			return empty, err
		}
	}
	if err := checklistEvent(ctx, tx, id, ChecklistRunEvent{Kind: "started", To: ChecklistRunInProgress, Actor: input.Actor, CreatedAt: parseTime(stamp)}, "", ""); err != nil {
		return empty, err
	}
	run, err := getChecklistRunWith(ctx, tx, id)
	if err != nil {
		return empty, err
	}
	return run, tx.Commit()
}

func getChecklistRunWith(ctx context.Context, q checklistQueryer, id int64) (ChecklistRun, error) {
	run := ChecklistRun{ID: id, Key: ChecklistRunKey(id), Steps: []ChecklistRunStep{}, Events: []ChecklistRunEvent{}}
	var definition, started, updated string
	var completed sql.NullString
	err := q.QueryRowContext(ctx, `SELECT name,version,title,context,repo,status,actor,definition_json,started_at,updated_at,completed_at FROM checklist_runs WHERE id=?`, id).Scan(&run.Name, &run.Version, &run.Title, &run.Context, &run.Repo, &run.Status, &run.Actor, &definition, &started, &updated, &completed)
	if errors.Is(err, sql.ErrNoRows) {
		return run, fmt.Errorf("%w: run %s", ErrChecklistNotFound, run.Key)
	}
	if err != nil {
		return run, err
	}
	if err := json.Unmarshal([]byte(definition), &run.Definition); err != nil {
		return run, err
	}
	run.StartedAt, run.UpdatedAt = parseTime(started), parseTime(updated)
	if completed.Valid {
		stamp := parseTime(completed.String)
		run.CompletedAt = &stamp
	}
	rows, err := q.QueryContext(ctx, `SELECT position,status,evidence,note,actor,revision,updated_at FROM checklist_run_steps WHERE run_id=? ORDER BY position`, id)
	if err != nil {
		return run, err
	}
	for rows.Next() {
		var step ChecklistRunStep
		var position int
		var stamp string
		if err := rows.Scan(&position, &step.Status, &step.Evidence, &step.Note, &step.Actor, &step.Revision, &stamp); err != nil {
			_ = rows.Close()
			return run, err
		}
		if position < 0 || position >= len(run.Definition.Steps) {
			_ = rows.Close()
			return run, errors.New("invalid workflow step position")
		}
		step.ChecklistStepDefinition = run.Definition.Steps[position]
		step.UpdatedAt = parseTime(stamp)
		run.Steps = append(run.Steps, step)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return run, err
	}
	if err := rows.Close(); err != nil {
		return run, err
	}
	rows, err = q.QueryContext(ctx, `SELECT id,event_json FROM checklist_run_events WHERE run_id=? ORDER BY id`, id)
	if err != nil {
		return run, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var event ChecklistRunEvent
		var raw string
		var eventID int64
		if err := rows.Scan(&eventID, &raw); err != nil {
			return run, err
		}
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			return run, err
		}
		event.ID = eventID
		run.Events = append(run.Events, event)
	}
	return run, rows.Err()
}

// GetChecklistRun reads progress and history from one consistent database snapshot.
func (s *Store) GetChecklistRun(ctx context.Context, id int64) (ChecklistRun, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ChecklistRun{}, err
	}
	defer func() { _ = tx.Rollback() }()
	run, err := getChecklistRunWith(ctx, tx, id)
	if err != nil {
		return run, err
	}
	return run, tx.Commit()
}

// UpdateChecklistStep validates ordering, evidence, and revision before recording progress.
func (s *Store) UpdateChecklistStep(ctx context.Context, id int64, key string, input ChecklistStepUpdate) (ChecklistRun, error) {
	var empty ChecklistRun
	raw, err := json.Marshal(struct {
		Step  string              `json:"step"`
		Input ChecklistStepUpdate `json:"input"`
	}{key, input})
	if err != nil {
		return empty, err
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback() }()
	run, err := getChecklistRunWith(ctx, tx, id)
	if err != nil {
		return empty, err
	}
	if input.IdempotencyKey != "" {
		var previous string
		err := tx.QueryRowContext(ctx, `SELECT request_json FROM checklist_run_events WHERE run_id=? AND idempotency_key=?`, id, input.IdempotencyKey).Scan(&previous)
		if err == nil {
			if previous != string(raw) {
				return empty, fmt.Errorf("%w: step idempotency key reused", ErrChecklistConflict)
			}
			return run, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return empty, err
		}
	}
	if run.Status != ChecklistRunInProgress {
		return empty, fmt.Errorf("run %s is %s; terminal runs cannot be edited", run.Key, run.Status)
	}
	index := -1
	for i, step := range run.Steps {
		if step.Key == key {
			index = i
			break
		}
	}
	if index < 0 {
		return empty, fmt.Errorf("%w: step %s", ErrChecklistNotFound, key)
	}
	step := run.Steps[index]
	if input.ExpectedRevision != nil && *input.ExpectedRevision != step.Revision {
		return empty, fmt.Errorf("%w: step %s expected revision %d, current is %d", ErrChecklistConflict, key, *input.ExpectedRevision, step.Revision)
	}
	if err := validateOneOf("step status", input.Status, []string{ChecklistStepPending, ChecklistStepInProgress, ChecklistStepBlocked, ChecklistStepDone, ChecklistStepSkipped}); err != nil {
		return empty, err
	}
	input.Evidence, input.Note = strings.TrimSpace(input.Evidence), strings.TrimSpace(input.Note)
	if input.Status == ChecklistStepDone && input.Evidence == "" {
		return empty, errors.New("done steps require evidence")
	}
	if input.Status == ChecklistStepBlocked && input.Note == "" {
		return empty, errors.New("blocked steps require a note")
	}
	if input.Status == ChecklistStepSkipped && (step.Required || input.Note == "") {
		return empty, errors.New("only optional steps can be skipped, with a note")
	}
	if input.Status == ChecklistStepDone || input.Status == ChecklistStepInProgress {
		var blockers []string
		for _, previous := range run.Steps[:index] {
			if previous.Required && previous.Status != ChecklistStepDone {
				blockers = append(blockers, previous.Key)
			}
		}
		if len(blockers) > 0 {
			return empty, fmt.Errorf("complete preceding required steps first: %s", strings.Join(blockers, ", "))
		}
	}
	if step.Required && step.Status == ChecklistStepDone && input.Status != ChecklistStepDone {
		var blockers []string
		for _, later := range run.Steps[index+1:] {
			if later.Status == ChecklistStepDone || later.Status == ChecklistStepInProgress {
				blockers = append(blockers, later.Key)
			}
		}
		if len(blockers) > 0 {
			return empty, fmt.Errorf("reset downstream steps first: %s", strings.Join(blockers, ", "))
		}
	}
	stamp := now()
	if _, err := tx.ExecContext(ctx, `UPDATE checklist_run_steps SET status=?,evidence=?,note=?,actor=?,revision=revision+1,updated_at=? WHERE run_id=? AND step_key=?`, input.Status, input.Evidence, input.Note, input.Actor, stamp, id, key); err != nil {
		return empty, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE checklist_runs SET updated_at=? WHERE id=?`, stamp, id); err != nil {
		return empty, err
	}
	if err := checklistEvent(ctx, tx, id, ChecklistRunEvent{Kind: "step", Step: key, From: step.Status, To: input.Status, Evidence: input.Evidence, Note: input.Note, Actor: input.Actor, CreatedAt: parseTime(stamp)}, input.IdempotencyKey, string(raw)); err != nil {
		return empty, err
	}
	run, err = getChecklistRunWith(ctx, tx, id)
	if err != nil {
		return empty, err
	}
	return run, tx.Commit()
}

// FinishChecklistRun closes a run only after all required steps are done.
func (s *Store) FinishChecklistRun(ctx context.Context, id int64, input ChecklistFinish) (ChecklistRun, error) {
	return s.settleChecklistRun(ctx, id, ChecklistRunDone, input.Actor, input.Note)
}

// CancelChecklistRun preserves progress and records a reason for stopping the run.
func (s *Store) CancelChecklistRun(ctx context.Context, id int64, input ChecklistCancel) (ChecklistRun, error) {
	if strings.TrimSpace(input.Reason) == "" {
		return ChecklistRun{}, errors.New("cancelling a workflow run requires a reason")
	}
	return s.settleChecklistRun(ctx, id, ChecklistRunCancelled, input.Actor, input.Reason)
}

func (s *Store) settleChecklistRun(ctx context.Context, id int64, status, actor, note string) (ChecklistRun, error) {
	var empty ChecklistRun
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback() }()
	run, err := getChecklistRunWith(ctx, tx, id)
	if err != nil {
		return empty, err
	}
	if run.Status == status {
		return run, nil
	}
	if run.Status != ChecklistRunInProgress {
		return empty, fmt.Errorf("run %s is already %s", run.Key, run.Status)
	}
	if status == ChecklistRunDone {
		var blockers []string
		for _, step := range run.Steps {
			if step.Required && step.Status != ChecklistStepDone {
				blockers = append(blockers, step.Key)
			}
		}
		if len(blockers) > 0 {
			return empty, fmt.Errorf("complete required steps first: %s", strings.Join(blockers, ", "))
		}
	}
	stamp := now()
	if _, err := tx.ExecContext(ctx, `UPDATE checklist_runs SET status=?,updated_at=?,completed_at=? WHERE id=?`, status, stamp, stamp, id); err != nil {
		return empty, err
	}
	if err := checklistEvent(ctx, tx, id, ChecklistRunEvent{Kind: status, From: run.Status, To: status, Actor: actor, Note: strings.TrimSpace(note), CreatedAt: parseTime(stamp)}, "", ""); err != nil {
		return empty, err
	}
	run, err = getChecklistRunWith(ctx, tx, id)
	if err != nil {
		return empty, err
	}
	return run, tx.Commit()
}

// NextChecklistStep returns the first unresolved step without dispatching execution.
func (s *Store) NextChecklistStep(ctx context.Context, id int64) (ChecklistNext, error) {
	run, err := s.GetChecklistRun(ctx, id)
	if err != nil {
		return ChecklistNext{}, err
	}
	next := ChecklistNext{Run: run.Key, Status: run.Status, Title: run.Title, Context: run.Context, Instructions: run.Definition.Instructions, Repo: run.Repo}
	if run.Status != ChecklistRunInProgress {
		return next, nil
	}
	next.ReadyToFinish = true
	for i := range run.Steps {
		step := &run.Steps[i]
		if step.Required && step.Status != ChecklistStepDone {
			next.ReadyToFinish = false
		}
		if next.Step == nil && step.Status != ChecklistStepDone && step.Status != ChecklistStepSkipped {
			next.Step = step
		}
	}
	return next, nil
}

// PageChecklistRuns filters and counts runs before reading bounded summaries.
func (s *Store) PageChecklistRuns(ctx context.Context, f ChecklistRunFilter) (ChecklistRunPage, error) {
	out := ChecklistRunPage{Runs: []ChecklistRunSummary{}, Page: max(1, f.Page), Limit: f.Limit}
	if out.Limit == 0 {
		out.Limit = 50
	}
	if out.Limit < 1 || out.Limit > 200 {
		return out, errors.New("limit must be between 1 and 200")
	}
	if f.Status != "" {
		if err := validateOneOf("run status", f.Status, []string{ChecklistRunInProgress, ChecklistRunDone, ChecklistRunCancelled}); err != nil {
			return out, err
		}
	}
	where, args := ` WHERE 1=1`, []any{}
	for _, filter := range []struct{ column, value string }{{"name", f.Name}, {"status", f.Status}, {"repo", f.Repo}} {
		if filter.value != "" {
			where += ` AND r.` + filter.column + `=?`
			args = append(args, filter.value)
		}
	}
	if f.Query != "" {
		where += ` AND (instr(lower(r.title),lower(?))>0 OR instr(lower(r.name),lower(?))>0 OR instr(lower(r.repo),lower(?))>0 OR instr(lower('WR-' || r.id),lower(?))>0)`
		for range 4 {
			args = append(args, f.Query)
		}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM checklist_runs r`+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	out.Pages = max(1, (out.Total+out.Limit-1)/out.Limit)
	out.Page = min(out.Page, out.Pages)
	args = append(args, out.Limit, (out.Page-1)*out.Limit)
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.name,r.version,r.title,r.repo,r.status,r.actor,r.started_at,r.updated_at,r.completed_at,
 (SELECT COUNT(*) FROM json_each(r.definition_json,'$.steps') d WHERE json_extract(d.value,'$.required')=1),
 (SELECT COUNT(*) FROM checklist_run_steps s JOIN json_each(r.definition_json,'$.steps') d ON json_extract(d.value,'$.key')=s.step_key WHERE s.run_id=r.id AND s.status='done' AND json_extract(d.value,'$.required')=1)
 FROM checklist_runs r`+where+` ORDER BY r.id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var run ChecklistRunSummary
		var started, updated string
		var completed sql.NullString
		if err := rows.Scan(&run.ID, &run.Name, &run.Version, &run.Title, &run.Repo, &run.Status, &run.Actor, &started, &updated, &completed, &run.RequiredTotal, &run.RequiredDone); err != nil {
			return out, err
		}
		run.Key = ChecklistRunKey(run.ID)
		run.StartedAt, run.UpdatedAt = parseTime(started), parseTime(updated)
		if completed.Valid {
			stamp := parseTime(completed.String)
			run.CompletedAt = &stamp
		}
		out.Runs = append(out.Runs, run)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if err := rows.Close(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}
