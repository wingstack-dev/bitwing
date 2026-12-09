package work

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	ChoreOutcomeEnvelopeVersion        = 1
	ChoreOutcomeIdempotencyKeyMaxBytes = 200
)

// ChoreEvidence is one typed proof supplied by an executor. Bitwing checks
// that required kinds exist and never interprets Value.
type ChoreEvidence struct {
	Kind  string          `json:"kind"`
	Value json.RawMessage `json:"value"`
}

// ChoreTicketInput is explicit ticket data; a report string never becomes a
// ticket implicitly.
type ChoreTicketInput struct {
	Title    string   `json:"title"`
	Body     string   `json:"body,omitempty"`
	Priority string   `json:"priority,omitempty"`
	Effort   string   `json:"effort,omitempty"`
	Repo     string   `json:"repo,omitempty"`
	Labels   []string `json:"labels,omitempty"`
}

// ChoreOutcomeEnvelope is the commit request for one run. The run snapshot,
// not the current chore definition, decides what is valid.
type ChoreOutcomeEnvelope struct {
	Version        int               `json:"version"`
	RunID          int64             `json:"run_id"`
	IdempotencyKey string            `json:"idempotency_key"`
	Holder         string            `json:"holder"`
	Schema         string            `json:"schema"`
	SchemaVersion  int               `json:"schema_version"`
	Destination    string            `json:"destination"`
	Outcome        string            `json:"outcome"`
	Reason         string            `json:"reason,omitempty"`
	Attempt        int               `json:"attempt"`
	Evidence       []ChoreEvidence   `json:"evidence"`
	Findings       []FindingInput    `json:"findings,omitempty"`
	Report         string            `json:"report,omitempty"`
	Ticket         *ChoreTicketInput `json:"ticket,omitempty"`
}

type ChoreRetryFact struct {
	Attempt     int    `json:"attempt"`
	MaxAttempts int    `json:"max_attempts"`
	Backoff     string `json:"backoff,omitempty"`
	RetryDue    bool   `json:"retry_due"`
	Exhausted   bool   `json:"exhausted"`
}

type ChoreEscalationFact struct {
	Due           bool   `json:"due"`
	AfterAttempts int    `json:"after_attempts"`
	Audience      string `json:"audience"`
	Reason        string `json:"reason,omitempty"`
}

type ChorePromotionFact struct {
	Fingerprint string `json:"fingerprint"`
	FindingID   int64  `json:"finding_id"`
	Mode        string `json:"mode"`
	Threshold   int    `json:"threshold,omitempty"`
	Streak      int    `json:"streak"`
	Breaches    int    `json:"breaches"`
	Due         bool   `json:"due"`
}

// ChoreOutcomeReceipt is the immutable result of accepting an envelope. Retry,
// escalation, promotion, and remediation are facts only; nothing is dispatched.
type ChoreOutcomeReceipt struct {
	Version             int                  `json:"version"`
	RunID               int64                `json:"run_id"`
	Chore               string               `json:"chore"`
	IdempotencyKey      string               `json:"idempotency_key"`
	Schema              string               `json:"schema"`
	SchemaVersion       int                  `json:"schema_version"`
	Destination         string               `json:"destination"`
	Outcome             string               `json:"outcome"`
	EvidenceKinds       []string             `json:"evidence_kinds"`
	Findings            *RecordResult        `json:"findings,omitempty"`
	Promotion           []ChorePromotionFact `json:"promotion,omitempty"`
	Ticket              string               `json:"ticket,omitempty"`
	Retry               ChoreRetryFact       `json:"retry"`
	Escalation          ChoreEscalationFact  `json:"escalation"`
	RemediationAllowed  bool                 `json:"remediation_allowed"`
	RemediationExecuted bool                 `json:"remediation_executed"`
	DeliveredAt         time.Time            `json:"delivered_at"`
	Replay              bool                 `json:"replay"`
}

type ChoreOutcomeDelivery struct {
	Envelope ChoreOutcomeEnvelope `json:"envelope"`
	Receipt  ChoreOutcomeReceipt  `json:"receipt"`
}

type ChoreOutcomeDiscovery struct {
	EnvelopeVersion int                  `json:"envelope_version"`
	Run             ChoreRun             `json:"run"`
	Outcomes        []string             `json:"outcomes"`
	Envelope        ChoreOutcomeEnvelope `json:"envelope"`
	Command         string               `json:"command"`
}

type preparedChoreTicket struct {
	ticket Ticket
	state  WorkflowState
}

func normalizeOutcomeEnvelope(env ChoreOutcomeEnvelope, run ChoreRun) (ChoreOutcomeEnvelope, error) {
	env.IdempotencyKey = strings.TrimSpace(env.IdempotencyKey)
	env.Holder = strings.TrimSpace(env.Holder)
	env.Schema = strings.TrimSpace(env.Schema)
	env.Destination = strings.TrimSpace(strings.ToLower(env.Destination))
	env.Outcome = strings.TrimSpace(strings.ToLower(env.Outcome))
	env.Reason = strings.TrimSpace(env.Reason)
	env.Report = strings.TrimSpace(env.Report)
	if env.Version != ChoreOutcomeEnvelopeVersion {
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore outcome envelope version %d is unsupported; want %d", env.Version, ChoreOutcomeEnvelopeVersion)
	}
	if env.RunID < 1 || env.RunID != run.ID {
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore outcome run_id %d does not match run %d", env.RunID, run.ID)
	}
	if env.IdempotencyKey == "" {
		return ChoreOutcomeEnvelope{}, errors.New("chore outcome idempotency_key is required")
	}
	if len(env.IdempotencyKey) > ChoreOutcomeIdempotencyKeyMaxBytes {
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore outcome idempotency_key exceeds %d bytes", ChoreOutcomeIdempotencyKeyMaxBytes)
	}
	if env.Holder == "" || env.Holder != run.Holder {
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore run %d is held by %q, not %q", run.ID, run.Holder, env.Holder)
	}
	if env.Schema != run.Contract.Output.Schema || env.SchemaVersion != run.Contract.Output.Version {
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore run %d requires output schema %s@%d, got %s@%d",
			run.ID, run.Contract.Output.Schema, run.Contract.Output.Version, env.Schema, env.SchemaVersion)
	}
	if env.Destination != run.Contract.Output.Destination {
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore run %d requires %s disposition, got %s", run.ID, run.Contract.Output.Destination, env.Destination)
	}
	if !slices.Contains(ChoreRunOutcomes, env.Outcome) {
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore run outcome %q is invalid; want %s", env.Outcome, strings.Join(ChoreRunOutcomes, ", "))
	}
	if env.Attempt < 1 || env.Attempt > run.Contract.Retry.MaxAttempts {
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore outcome attempt %d is outside the snapshotted retry range 1..%d", env.Attempt, run.Contract.Retry.MaxAttempts)
	}
	if env.Outcome != ChoreRunSucceeded && env.Reason == "" {
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore run reason is required for %s", env.Outcome)
	}
	if env.Outcome != ChoreRunSucceeded && env.Attempt < run.Contract.Retry.MaxAttempts {
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore run %d cannot accept terminal %s at attempt %d; the executor must finish the snapshotted %d-attempt retry policy first",
			run.ID, env.Outcome, env.Attempt, run.Contract.Retry.MaxAttempts)
	}

	seenEvidence := make(map[string]bool, len(env.Evidence))
	for i := range env.Evidence {
		env.Evidence[i].Kind = strings.TrimSpace(env.Evidence[i].Kind)
		value := bytes.TrimSpace(env.Evidence[i].Value)
		if env.Evidence[i].Kind == "" || len(value) == 0 || bytes.Equal(value, []byte("null")) || !json.Valid(value) {
			return ChoreOutcomeEnvelope{}, fmt.Errorf("chore outcome evidence %d requires a kind and non-null JSON value", i)
		}
		if seenEvidence[env.Evidence[i].Kind] {
			return ChoreOutcomeEnvelope{}, fmt.Errorf("chore outcome evidence kind %q is repeated", env.Evidence[i].Kind)
		}
		seenEvidence[env.Evidence[i].Kind] = true
		env.Evidence[i].Value = append(json.RawMessage(nil), value...)
	}
	for _, required := range run.Contract.Output.RequiredEvidence {
		if !seenEvidence[required] {
			return ChoreOutcomeEnvelope{}, fmt.Errorf("chore run %d requires %q evidence", run.ID, required)
		}
	}

	if env.Outcome != ChoreRunSucceeded {
		if len(env.Findings) > 0 || env.Ticket != nil {
			return ChoreOutcomeEnvelope{}, errors.New("an unsuccessful chore outcome records retry/escalation facts, not findings or a ticket")
		}
		return env, nil
	}
	switch env.Destination {
	case ChoreResultFindings:
		if env.Ticket != nil {
			return ChoreOutcomeEnvelope{}, errors.New("a findings disposition cannot carry ticket data")
		}
		findings, err := normalizeChoreFindings(env.Findings)
		if err != nil {
			return ChoreOutcomeEnvelope{}, err
		}
		env.Findings = findings
	case ChoreResultReport:
		if env.Report == "" {
			return ChoreOutcomeEnvelope{}, errors.New("a report disposition requires report text")
		}
		if len(env.Findings) > 0 || env.Ticket != nil {
			return ChoreOutcomeEnvelope{}, errors.New("a report disposition accepts report text only")
		}
	case ChoreResultTicket:
		if env.Ticket == nil {
			return ChoreOutcomeEnvelope{}, errors.New("a ticket disposition requires explicit structured ticket data")
		}
		if len(env.Findings) > 0 {
			return ChoreOutcomeEnvelope{}, errors.New("a ticket disposition cannot infer a ticket from findings")
		}
	case ChoreResultNone:
		if len(env.Findings) > 0 || env.Ticket != nil || env.Report != "" {
			return ChoreOutcomeEnvelope{}, errors.New("a none disposition cannot carry findings, report, or ticket data")
		}
	default:
		return ChoreOutcomeEnvelope{}, fmt.Errorf("chore run has unsupported disposition %q", env.Destination)
	}
	return env, nil
}

func prepareOutcomeTicket(ctx context.Context, s *Store, input ChoreTicketInput) (preparedChoreTicket, error) {
	t := Ticket{
		Title: strings.TrimSpace(input.Title), Body: strings.TrimSpace(input.Body),
		Priority: strings.ToUpper(strings.TrimSpace(input.Priority)), Effort: strings.ToUpper(strings.TrimSpace(input.Effort)),
		Repo:        strings.TrimSpace(input.Repo),
		WorkflowKey: DefaultWorkflowKey, WorkflowVersion: DefaultWorkflowVersion,
	}
	if t.Title == "" {
		return preparedChoreTicket{}, errors.New("ticket output title is required")
	}
	if t.Priority == "" {
		t.Priority = "P2"
	}
	if err := validateOneOf("priority", t.Priority, Priorities); err != nil {
		return preparedChoreTicket{}, err
	}
	if t.Effort != "" {
		if err := validateOneOf("effort", t.Effort, Efforts); err != nil {
			return preparedChoreTicket{}, err
		}
	}
	labels, err := normalizeStrings(input.Labels, "ticket label")
	if err != nil {
		return preparedChoreTicket{}, err
	}
	for i := range labels {
		labels[i] = strings.ToLower(labels[i])
	}
	t.Labels = labels
	def, err := s.GetWorkflow(ctx, t.WorkflowKey, t.WorkflowVersion)
	if err != nil {
		return preparedChoreTicket{}, err
	}
	t.WorkflowVersion = def.Version
	t.WorkflowState = def.InitialState
	t.Status = def.InitialState
	state, ok := workflowState(def, def.InitialState)
	if !ok {
		return preparedChoreTicket{}, fmt.Errorf("workflow %s@%d has no initial state %q", def.Key, def.Version, def.InitialState)
	}
	return preparedChoreTicket{ticket: t, state: state}, nil
}

func insertOutcomeTicket(ctx context.Context, tx *sql.Tx, prepared preparedChoreTicket, ts string) (int64, error) {
	t, state := prepared.ticket, prepared.state
	res, err := tx.ExecContext(ctx,
		`INSERT INTO tickets (title, body, status, workflow_key, workflow_version, workflow_state, priority, effort, repo, due_at, turn, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?)`,
		t.Title, t.Body, t.Status, t.WorkflowKey, t.WorkflowVersion, t.WorkflowState,
		t.Priority, t.Effort, t.Repo, state.Turn, ts, ts)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, label := range t.Labels {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO ticket_labels (ticket_id, label) VALUES (?, ?)`, id, label); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func findingSourceForChore(run ChoreRun) string {
	source := "chore:" + run.Chore
	if scope := strings.TrimSpace(run.Contract.Dedup.Scope); scope != "" && scope != "source" {
		source += ":" + scope
	}
	if run.Contract.Dedup.Strategy == "none" {
		source += fmt.Sprintf(":run:%d", run.ID)
	}
	return source
}

func normalizeChoreFindings(inputs []FindingInput) ([]FindingInput, error) {
	out := make([]FindingInput, len(inputs))
	seenRaw := make(map[string]bool, len(inputs))
	for i, input := range inputs {
		raw := strings.TrimSpace(input.Fingerprint)
		if raw == "" {
			return nil, fmt.Errorf("chore finding %d: fingerprint is required", i)
		}
		if seenRaw[raw] {
			return nil, fmt.Errorf("chore finding fingerprint %q is repeated", raw)
		}
		seenRaw[raw] = true
		input.Fingerprint = raw
		out[i] = input
	}
	return out, nil
}

func effectiveChoreFindings(run ChoreRun, inputs []FindingInput) (string, []FindingInput, error) {
	source := findingSourceForChore(run)
	out := make([]FindingInput, len(inputs))
	seen := make(map[string]bool, len(inputs))
	for i, input := range inputs {
		input.Fingerprint = source + ":" + input.Fingerprint
		if run.Contract.Dedup.Strategy == "none" {
			input.Fingerprint = fmt.Sprintf("%s:%d:%s", source, i+1, inputs[i].Fingerprint)
		}
		if seen[input.Fingerprint] {
			return "", nil, fmt.Errorf("chore finding effective fingerprint %q is repeated", input.Fingerprint)
		}
		seen[input.Fingerprint] = true
		out[i] = input
	}
	return source, out, nil
}

func findingFromTx(ctx context.Context, tx *sql.Tx, fingerprint string) (Finding, error) {
	return scanFinding(tx.QueryRowContext(ctx,
		`SELECT `+findingColumns+` FROM findings WHERE fingerprint = ?`, fingerprint))
}

func promotionFact(policy ChorePromotionPolicy, finding Finding) ChorePromotionFact {
	fact := ChorePromotionFact{
		Fingerprint: finding.Fingerprint, FindingID: finding.ID, Mode: policy.Mode,
		Threshold: policy.Threshold, Streak: finding.Streak, Breaches: finding.Breaches,
	}
	switch policy.Mode {
	case "threshold":
		fact.Due = finding.Status == FindingOpen && finding.Streak >= policy.Threshold
	case "manual":
		fact.Due = finding.Status == FindingOpen && finding.Promotable()
	case "never":
		fact.Due = false
	}
	return fact
}

func outcomeEnvelopeJSON(env ChoreOutcomeEnvelope) ([]byte, string, error) {
	raw, err := json.Marshal(env)
	if err != nil {
		return nil, "", fmt.Errorf("encode chore outcome envelope: %w", err)
	}
	digest := sha256.Sum256(raw)
	return raw, hex.EncodeToString(digest[:]), nil
}

func choreOutcomeFromRow(row rowScanner) (ChoreOutcomeDelivery, string, string, error) {
	var envelopeJSON, receiptJSON, key, digest string
	if err := row.Scan(&key, &digest, &envelopeJSON, &receiptJSON); err != nil {
		return ChoreOutcomeDelivery{}, "", "", err
	}
	var delivery ChoreOutcomeDelivery
	if err := json.Unmarshal([]byte(envelopeJSON), &delivery.Envelope); err != nil {
		return ChoreOutcomeDelivery{}, "", "", fmt.Errorf("decode chore outcome envelope: %w", err)
	}
	if err := json.Unmarshal([]byte(receiptJSON), &delivery.Receipt); err != nil {
		return ChoreOutcomeDelivery{}, "", "", fmt.Errorf("decode chore outcome receipt: %w", err)
	}
	return delivery, key, digest, nil
}

// DeliverChoreOutcome validates and commits one envelope: its artifacts and
// the run's terminal state share one transaction. An exact replay is a no-op;
// any rewrite is rejected.
func (s *Store) DeliverChoreOutcome(ctx context.Context, input ChoreOutcomeEnvelope) (ChoreOutcomeReceipt, error) {
	snapshot, err := s.GetChoreRun(ctx, input.RunID)
	if err != nil {
		return ChoreOutcomeReceipt{}, err
	}
	env, err := normalizeOutcomeEnvelope(input, snapshot)
	if err != nil {
		return ChoreOutcomeReceipt{}, err
	}
	var ticket *preparedChoreTicket
	var findingsSource string
	var findings []FindingInput
	if env.Outcome == ChoreRunSucceeded && env.Destination == ChoreResultFindings {
		findingsSource, findings, err = effectiveChoreFindings(snapshot, env.Findings)
		if err != nil {
			return ChoreOutcomeReceipt{}, err
		}
	}
	if env.Outcome == ChoreRunSucceeded && env.Destination == ChoreResultTicket {
		prepared, err := prepareOutcomeTicket(ctx, s, *env.Ticket)
		if err != nil {
			return ChoreOutcomeReceipt{}, err
		}
		ticket = &prepared
	}
	envelopeJSON, digest, err := outcomeEnvelopeJSON(env)
	if err != nil {
		return ChoreOutcomeReceipt{}, err
	}

	tx, err := s.beginWrite(ctx)
	if err != nil {
		return ChoreOutcomeReceipt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if existing, key, acceptedDigest, err := choreOutcomeFromRow(tx.QueryRowContext(ctx,
		`SELECT idempotency_key, envelope_hash, envelope_json, receipt_json FROM chore_outcome_deliveries WHERE run_id = ?`, env.RunID)); err == nil {
		if key != env.IdempotencyKey || acceptedDigest != digest {
			return ChoreOutcomeReceipt{}, fmt.Errorf("chore run %d already accepted an immutable outcome; idempotency replay does not match", env.RunID)
		}
		existing.Receipt.Replay = true
		return existing.Receipt, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return ChoreOutcomeReceipt{}, err
	}
	run, err := getChoreRunFrom(ctx, tx, env.RunID)
	if err != nil {
		return ChoreOutcomeReceipt{}, err
	}
	if run.Status != ChoreRunRunning {
		return ChoreOutcomeReceipt{}, fmt.Errorf("chore run %d already completed as %s without an outcome envelope", run.ID, run.Status)
	}
	if run.Holder != env.Holder {
		return ChoreOutcomeReceipt{}, fmt.Errorf("chore run %d is held by %q, not %q", run.ID, run.Holder, env.Holder)
	}
	schedulerMetadata, scheduled, err := schedulerRunMetadataTx(ctx, tx, run.ID)
	if err != nil {
		return ChoreOutcomeReceipt{}, err
	}
	if scheduled && env.Attempt != schedulerMetadata.Attempt {
		return ChoreOutcomeReceipt{}, fmt.Errorf("chore run %d is scheduler attempt %d, not %d", run.ID, schedulerMetadata.Attempt, env.Attempt)
	}

	ts := now()
	deliveredAt := parseTime(ts)
	retry := ChoreRetryFact{
		Attempt: env.Attempt, MaxAttempts: run.Contract.Retry.MaxAttempts, Backoff: run.Contract.Retry.Backoff,
	}
	if env.Outcome != ChoreRunSucceeded {
		retry.Exhausted = env.Attempt >= retry.MaxAttempts
		retry.RetryDue = !retry.Exhausted
	}
	escalation := ChoreEscalationFact{
		AfterAttempts: run.Contract.Escalation.AfterAttempts,
		Audience:      run.Contract.Escalation.Audience,
		Reason:        env.Reason,
	}
	escalation.Due = env.Outcome != ChoreRunSucceeded && env.Attempt >= escalation.AfterAttempts
	receipt := ChoreOutcomeReceipt{
		Version: ChoreOutcomeEnvelopeVersion, RunID: run.ID, Chore: run.Chore,
		IdempotencyKey: env.IdempotencyKey, Schema: env.Schema, SchemaVersion: env.SchemaVersion,
		Destination: env.Destination, Outcome: env.Outcome, Retry: retry, Escalation: escalation,
		RemediationAllowed: run.Contract.Remediation.Allowed, RemediationExecuted: false,
		DeliveredAt: deliveredAt, EvidenceKinds: make([]string, 0, len(env.Evidence)),
	}
	for _, evidence := range env.Evidence {
		receipt.EvidenceKinds = append(receipt.EvidenceKinds, evidence.Kind)
	}

	if env.Outcome == ChoreRunSucceeded {
		switch env.Destination {
		case ChoreResultFindings:
			prepared, err := prepareRunReport(RunReport{Source: findingsSource, Findings: findings})
			if err != nil {
				return ChoreOutcomeReceipt{}, err
			}
			result, err := applyPreparedRun(ctx, tx, prepared, ts)
			if err != nil {
				return ChoreOutcomeReceipt{}, err
			}
			for _, input := range prepared.findings {
				finding, err := findingFromTx(ctx, tx, input.fingerprint)
				if err != nil {
					return ChoreOutcomeReceipt{}, err
				}
				fact := promotionFact(run.Contract.Promotion, finding)
				receipt.Promotion = append(receipt.Promotion, fact)
				if fact.Due {
					result.Sustained++
				}
			}
			receipt.Findings = &result
		case ChoreResultTicket:
			ticketID, err := insertOutcomeTicket(ctx, tx, *ticket, ts)
			if err != nil {
				return ChoreOutcomeReceipt{}, err
			}
			receipt.Ticket = TicketKey(ticketID)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE chore_runs SET status = ?, report = ?, reason = ?, completed_at = ? WHERE id = ? AND status = ?`,
		env.Outcome, env.Report, env.Reason, ts, run.ID, ChoreRunRunning); err != nil {
		return ChoreOutcomeReceipt{}, err
	}
	if err := recordChoreAttempt(ctx, tx, run.Chore, env.Outcome, ts); err != nil {
		return ChoreOutcomeReceipt{}, err
	}
	if scheduled {
		if err := settleSchedulerRun(ctx, tx, run.ID, schedulerMetadata, env.Attempt, env.Outcome, env.Reason, ts, escalation.Due); err != nil {
			return ChoreOutcomeReceipt{}, err
		}
	}
	receiptJSON, err := json.Marshal(receipt)
	if err != nil {
		return ChoreOutcomeReceipt{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO chore_outcome_deliveries
		 (run_id, idempotency_key, envelope_version, envelope_hash, envelope_json, receipt_json, delivered_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		run.ID, env.IdempotencyKey, env.Version, digest, string(envelopeJSON), string(receiptJSON), ts); err != nil {
		return ChoreOutcomeReceipt{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChoreOutcomeReceipt{}, err
	}
	return receipt, nil
}

func (s *Store) GetChoreOutcome(ctx context.Context, runID int64) (ChoreOutcomeDelivery, error) {
	delivery, _, _, err := choreOutcomeFromRow(s.db.QueryRowContext(ctx,
		`SELECT idempotency_key, envelope_hash, envelope_json, receipt_json FROM chore_outcome_deliveries WHERE run_id = ?`, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return ChoreOutcomeDelivery{}, fmt.Errorf("chore run %d has %w", runID, ErrChoreOutcomeMissing)
	}
	return delivery, err
}

// ListChoreOutcomes reads receipts newest delivery first, which is not run
// order: a retried run delivers after runs created later. A zero limit returns
// the whole history.
func (s *Store) ListChoreOutcomes(ctx context.Context, chore string, limit int) ([]ChoreOutcomeDelivery, error) {
	q := `SELECT d.idempotency_key, d.envelope_hash, d.envelope_json, d.receipt_json
	      FROM chore_outcome_deliveries d JOIN chore_runs r ON r.id = d.run_id`
	var args []any
	if chore = strings.TrimSpace(chore); chore != "" {
		q += ` WHERE r.chore_name = ?`
		args = append(args, chore)
	}
	q += ` ORDER BY d.delivered_at DESC, d.run_id DESC`
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ChoreOutcomeDelivery, 0)
	for rows.Next() {
		delivery, _, _, err := choreOutcomeFromRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, delivery)
	}
	return out, rows.Err()
}

func (s *Store) DescribeChoreOutcome(ctx context.Context, runID int64) (ChoreOutcomeDiscovery, error) {
	run, err := s.GetChoreRun(ctx, runID)
	if err != nil {
		return ChoreOutcomeDiscovery{}, err
	}
	evidence := make([]ChoreEvidence, 0, len(run.Contract.Output.RequiredEvidence))
	for _, kind := range run.Contract.Output.RequiredEvidence {
		evidence = append(evidence, ChoreEvidence{Kind: kind, Value: json.RawMessage(`"replace me"`)})
	}
	attempt := 1
	if metadata, scheduled, err := s.schedulerRunMetadata(ctx, runID); err != nil {
		return ChoreOutcomeDiscovery{}, err
	} else if scheduled {
		attempt = metadata.Attempt
	}
	return ChoreOutcomeDiscovery{
		EnvelopeVersion: ChoreOutcomeEnvelopeVersion,
		Run:             run,
		Outcomes:        append([]string(nil), ChoreRunOutcomes...),
		Envelope: ChoreOutcomeEnvelope{
			Version: ChoreOutcomeEnvelopeVersion, RunID: run.ID, Holder: run.Holder,
			Schema: run.Contract.Output.Schema, SchemaVersion: run.Contract.Output.Version,
			Destination: run.Contract.Output.Destination, Outcome: ChoreRunSucceeded,
			Attempt: attempt, Evidence: evidence,
		},
		Command: "bitwing chore deliver --file outcome.json -o json",
	}, nil
}
