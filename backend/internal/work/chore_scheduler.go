package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	ChoreSchedulerClaimed     = "claimed"
	ChoreSchedulerIdle        = "idle"
	ChoreSchedulerHealthy     = "healthy"
	ChoreSchedulerStale       = "stale"
	ChoreSchedulerAbsent      = "absent"
	ChoreSchedulerQueued      = "queued"
	ChoreSchedulerCouldNotRun = ChoreRunCouldNotRun

	ChoreTriggerInterval = "interval"
	ChoreTriggerEvent    = "event"

	ChoreEventPending = "pending"
	ChoreEventClaimed = "claimed"
)

const DefaultChoreSchedulerStaleAfter = 15 * time.Minute

// ChoreSchedulerClaim is the immutable run plus the scheduler facts that fence
// its external executor. The contract stays the authority for work policy;
// these fields snapshot only delivery and abandoned-claim recovery.
type ChoreSchedulerClaim struct {
	Run                  ChoreRun   `json:"run"`
	AdapterID            string     `json:"adapter_id"`
	StaleAfter           string     `json:"stale_after"`
	RootRunID            int64      `json:"root_run_id"`
	TriggerKind          string     `json:"trigger_kind"`
	TriggerValue         string     `json:"trigger_value,omitempty"`
	DeliveryKey          string     `json:"delivery_key,omitempty"`
	Attempt              int        `json:"attempt"`
	ClaimTimeout         string     `json:"claim_timeout"`
	ClaimExpiresAt       time.Time  `json:"claim_expires_at"`
	RetryBackoff         string     `json:"retry_backoff,omitempty"`
	RetryAfter           *time.Time `json:"retry_after,omitempty"`
	MaxAttempts          int        `json:"max_attempts"`
	EscalateAfter        int        `json:"escalate_after"`
	EscalationAudience   string     `json:"escalation_audience"`
	EscalationDue        bool       `json:"escalation_due"`
	RemediationPerformed bool       `json:"remediation_performed"`
}

type ChoreSchedulerRecovery struct {
	RunID              int64      `json:"run_id"`
	Chore              string     `json:"chore"`
	Attempt            int        `json:"attempt"`
	Outcome            string     `json:"outcome"`
	Reason             string     `json:"reason"`
	RetryAfter         *time.Time `json:"retry_after,omitempty"`
	EscalationDue      bool       `json:"escalation_due"`
	EscalationAudience string     `json:"escalation_audience,omitempty"`
}

type ChoreSchedulerHeartbeat struct {
	AdapterID     string    `json:"adapter_id"`
	LastHeartbeat time.Time `json:"last_heartbeat"`
	Outcome       string    `json:"outcome"`
	Reason        string    `json:"reason,omitempty"`
	RunID         int64     `json:"run_id,omitempty"`
	StaleAfter    string    `json:"stale_after"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type ChoreSchedulerStatus struct {
	AdapterID     string                   `json:"adapter_id"`
	State         string                   `json:"state"`
	LastOutcome   string                   `json:"last_outcome,omitempty"`
	Reason        string                   `json:"reason,omitempty"`
	RunID         int64                    `json:"run_id,omitempty"`
	LastHeartbeat *time.Time               `json:"last_heartbeat,omitempty"`
	StaleAfter    string                   `json:"stale_after"`
	StaleAt       *time.Time               `json:"stale_at,omitempty"`
	Heartbeat     *ChoreSchedulerHeartbeat `json:"heartbeat,omitempty"`
}

// choreSchedulerRunMetadata lets outcome delivery pin the attempt and settle
// scheduler health in the same transaction as the terminal receipt.
type choreSchedulerRunMetadata struct {
	Attempt    int
	AdapterID  string
	StaleAfter string
}

func schedulerRunMetadataFrom(row rowScanner) (choreSchedulerRunMetadata, error) {
	var metadata choreSchedulerRunMetadata
	err := row.Scan(&metadata.Attempt, &metadata.AdapterID, &metadata.StaleAfter)
	return metadata, err
}

func schedulerRunMetadataTx(ctx context.Context, tx *sql.Tx, runID int64) (choreSchedulerRunMetadata, bool, error) {
	metadata, err := schedulerRunMetadataFrom(tx.QueryRowContext(ctx,
		`SELECT attempt, adapter_id, stale_after FROM chore_scheduler_runs WHERE run_id = ?`, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return choreSchedulerRunMetadata{}, false, nil
	}
	return metadata, err == nil, err
}

func (s *Store) schedulerRunMetadata(ctx context.Context, runID int64) (choreSchedulerRunMetadata, bool, error) {
	exists, err := s.hasTable(ctx, "chore_scheduler_runs")
	if err != nil || !exists {
		return choreSchedulerRunMetadata{}, false, err
	}
	metadata, err := schedulerRunMetadataFrom(s.db.QueryRowContext(ctx,
		`SELECT attempt, adapter_id, stale_after FROM chore_scheduler_runs WHERE run_id = ?`, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return choreSchedulerRunMetadata{}, false, nil
	}
	return metadata, err == nil, err
}

func settleSchedulerRun(ctx context.Context, tx *sql.Tx, runID int64, metadata choreSchedulerRunMetadata,
	attempt int, outcome, reason, stamp string, escalationDue bool,
) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE chore_scheduler_runs SET attempt = ?, retry_after = '', escalation_due = ? WHERE run_id = ?`,
		attempt, escalationDue, runID); err != nil {
		return err
	}
	staleAfter, err := time.ParseDuration(metadata.StaleAfter)
	if err != nil || staleAfter <= 0 {
		staleAfter = DefaultChoreSchedulerStaleAfter
	}
	_, err = updateSchedulerHeartbeat(ctx, tx, metadata.AdapterID, staleAfter, parseTime(stamp), outcome, reason, runID)
	return err
}

type ChoreEventDelivery struct {
	Event       string     `json:"event"`
	DeliveryKey string     `json:"delivery_key"`
	Chore       string     `json:"chore"`
	Status      string     `json:"status"`
	RunID       int64      `json:"run_id,omitempty"`
	ReceivedAt  time.Time  `json:"received_at"`
	ClaimedAt   *time.Time `json:"claimed_at,omitempty"`
}

type ChoreSchedulerResult struct {
	Outcome    string                   `json:"outcome"`
	Claim      *ChoreSchedulerClaim     `json:"claim,omitempty"`
	Delivery   *ChoreEventDelivery      `json:"delivery,omitempty"`
	Recovered  []ChoreSchedulerRecovery `json:"recovered"`
	Heartbeat  ChoreSchedulerHeartbeat  `json:"heartbeat"`
	Idempotent bool                     `json:"idempotent,omitempty"`
}

func schedulerTime(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

func updateSchedulerHeartbeat(ctx context.Context, tx *sql.Tx, adapterID string, staleAfter time.Duration, at time.Time, outcome, reason string, runID int64) (ChoreSchedulerHeartbeat, error) {
	adapterID = strings.TrimSpace(adapterID)
	if adapterID == "" {
		adapterID = "default"
	}
	if staleAfter <= 0 {
		staleAfter = DefaultChoreSchedulerStaleAfter
	}
	stamp := schedulerTime(at)
	var nullableRun any
	if runID != 0 {
		nullableRun = runID
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO chore_scheduler_heartbeats
		(adapter_id, last_heartbeat, outcome, reason, run_id, stale_after, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(adapter_id) DO UPDATE SET last_heartbeat = excluded.last_heartbeat,
		outcome = excluded.outcome, reason = excluded.reason, run_id = excluded.run_id,
		stale_after = excluded.stale_after, updated_at = excluded.updated_at`, adapterID, stamp, outcome, reason,
		nullableRun, staleAfter.String(), stamp); err != nil {
		return ChoreSchedulerHeartbeat{}, err
	}
	return ChoreSchedulerHeartbeat{
		AdapterID: adapterID, LastHeartbeat: at.UTC(), Outcome: outcome, Reason: reason,
		RunID: runID, StaleAfter: staleAfter.String(), UpdatedAt: at.UTC(),
	}, nil
}

func (s *Store) hasTable(ctx context.Context, name string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&count)
	return count != 0, err
}

// ChoreSchedulerStatuses classifies every identified adapter, returning an
// absent default status for a database created before the scheduler tables.
func (s *Store) ChoreSchedulerStatuses(ctx context.Context, at time.Time) ([]ChoreSchedulerStatus, error) {
	exists, err := s.hasTable(ctx, "chore_scheduler_heartbeats")
	if err != nil {
		return nil, err
	}
	if !exists {
		return []ChoreSchedulerStatus{{
			AdapterID: "default", State: ChoreSchedulerAbsent,
			StaleAfter: DefaultChoreSchedulerStaleAfter.String(),
		}}, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT adapter_id, last_heartbeat, outcome, reason, run_id, stale_after, updated_at
		FROM chore_scheduler_heartbeats ORDER BY adapter_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var statuses []ChoreSchedulerStatus
	for rows.Next() {
		var heartbeat ChoreSchedulerHeartbeat
		var last, updated string
		var runID sql.NullInt64
		if err := rows.Scan(&heartbeat.AdapterID, &last, &heartbeat.Outcome, &heartbeat.Reason, &runID,
			&heartbeat.StaleAfter, &updated); err != nil {
			return nil, err
		}
		heartbeat.LastHeartbeat, heartbeat.UpdatedAt = parseTime(last), parseTime(updated)
		if runID.Valid {
			heartbeat.RunID = runID.Int64
		}
		staleAfter, err := time.ParseDuration(heartbeat.StaleAfter)
		if err != nil || staleAfter <= 0 {
			staleAfter = DefaultChoreSchedulerStaleAfter
		}
		staleAt := heartbeat.LastHeartbeat.Add(staleAfter)
		state := ChoreSchedulerHealthy
		reason := heartbeat.Reason
		if heartbeat.Outcome == ChoreSchedulerCouldNotRun {
			state = ChoreSchedulerCouldNotRun
		} else if at.UTC().After(staleAt) {
			state = ChoreSchedulerStale
			reason = fmt.Sprintf("last heartbeat expired at %s", staleAt.Format(time.RFC3339))
		}
		h := heartbeat
		lastAt := heartbeat.LastHeartbeat
		statuses = append(statuses, ChoreSchedulerStatus{
			AdapterID: heartbeat.AdapterID, State: state,
			LastOutcome: heartbeat.Outcome, Reason: reason, RunID: heartbeat.RunID, LastHeartbeat: &lastAt,
			StaleAfter: staleAfter.String(), StaleAt: &staleAt, Heartbeat: &h,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(statuses) == 0 {
		statuses = []ChoreSchedulerStatus{{
			AdapterID: "default", State: ChoreSchedulerAbsent,
			StaleAfter: DefaultChoreSchedulerStaleAfter.String(),
		}}
	}
	return statuses, nil
}

// RecordChoreSchedulerHeartbeat lets an external adapter report liveness or an
// inability to invoke its configured executable. It records facts only.
func (s *Store) RecordChoreSchedulerHeartbeat(ctx context.Context, adapterID string, staleAfter time.Duration, outcome, reason string, at time.Time) (ChoreSchedulerHeartbeat, error) {
	outcome = strings.TrimSpace(strings.ToLower(outcome))
	reason = strings.TrimSpace(reason)
	if outcome != ChoreSchedulerHealthy && outcome != ChoreSchedulerCouldNotRun {
		return ChoreSchedulerHeartbeat{}, fmt.Errorf("scheduler heartbeat outcome %q is invalid; want healthy or could_not_run", outcome)
	}
	if outcome == ChoreSchedulerCouldNotRun && reason == "" {
		return ChoreSchedulerHeartbeat{}, errors.New("scheduler heartbeat reason is required for could_not_run")
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return ChoreSchedulerHeartbeat{}, err
	}
	defer func() { _ = tx.Rollback() }()
	heartbeat, err := updateSchedulerHeartbeat(ctx, tx, adapterID, staleAfter, at, outcome, reason, 0)
	if err != nil {
		return ChoreSchedulerHeartbeat{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChoreSchedulerHeartbeat{}, err
	}
	return heartbeat, nil
}

func scheduledClaimFrom(ctx context.Context, tx *sql.Tx, runID int64) (ChoreSchedulerClaim, error) {
	run, err := getChoreRunFrom(ctx, tx, runID)
	if err != nil {
		return ChoreSchedulerClaim{}, err
	}
	claim := ChoreSchedulerClaim{Run: run}
	var expires, retryAfter string
	var escalationDue, remediation int
	err = tx.QueryRowContext(ctx, `SELECT root_run_id, trigger_kind, trigger_value, delivery_key,
		attempt, claim_timeout, claim_expires_at, retry_backoff, retry_after, max_attempts,
		escalate_after, escalation_audience, escalation_due, remediation_performed,
		adapter_id, stale_after
		FROM chore_scheduler_runs WHERE run_id = ?`, runID).Scan(
		&claim.RootRunID, &claim.TriggerKind, &claim.TriggerValue, &claim.DeliveryKey,
		&claim.Attempt, &claim.ClaimTimeout, &expires, &claim.RetryBackoff, &retryAfter,
		&claim.MaxAttempts, &claim.EscalateAfter, &claim.EscalationAudience,
		&escalationDue, &remediation, &claim.AdapterID, &claim.StaleAfter,
	)
	if err != nil {
		return ChoreSchedulerClaim{}, err
	}
	claim.ClaimExpiresAt = parseTime(expires)
	if retryAfter != "" {
		t := parseTime(retryAfter)
		claim.RetryAfter = &t
	}
	claim.EscalationDue = escalationDue != 0
	claim.RemediationPerformed = remediation != 0
	return claim, nil
}

func insertScheduledRun(ctx context.Context, tx *sql.Tx, snapshot ChoreRun, holder, triggerKind, triggerValue,
	deliveryKey string, rootRunID int64, attempt int, adapterID string, staleAfter time.Duration, at time.Time,
) (ChoreSchedulerClaim, error) {
	adapterID = strings.TrimSpace(adapterID)
	if adapterID == "" {
		adapterID = "default"
	}
	if staleAfter <= 0 {
		staleAfter = DefaultChoreSchedulerStaleAfter
	}
	contract := snapshot.Contract
	timeout, err := parseCadence(contract.Retry.ClaimTimeout)
	if err != nil {
		return ChoreSchedulerClaim{}, fmt.Errorf("claim timeout: %w", err)
	}
	policyJSON, err := jsonMarshalStrings(snapshot.PolicyRefs)
	if err != nil {
		return ChoreSchedulerClaim{}, err
	}
	contractJSON, err := encodeChoreContract(contract)
	if err != nil {
		return ChoreSchedulerClaim{}, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO chore_runs
		(chore_name, status, holder, executor, cadence, previous_run, prompt, policy_refs, contract_json, started_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		snapshot.Chore, ChoreRunRunning, holder, snapshot.Executor, snapshot.Cadence,
		nullableTime(snapshot.PreviousRun), snapshot.Prompt, policyJSON,
		contractJSON, schedulerTime(at))
	if err != nil {
		return ChoreSchedulerClaim{}, err
	}
	runID, err := res.LastInsertId()
	if err != nil {
		return ChoreSchedulerClaim{}, err
	}
	if rootRunID == 0 {
		rootRunID = runID
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO chore_scheduler_runs
		(run_id, root_run_id, trigger_kind, trigger_value, delivery_key, attempt,
		 claim_timeout, claim_expires_at, retry_backoff, retry_after, max_attempts,
			 escalate_after, escalation_audience, escalation_due, remediation_performed, adapter_id, stale_after)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?, 0, 0, ?, ?)`,
		runID, rootRunID, triggerKind, triggerValue, deliveryKey, attempt,
		contract.Retry.ClaimTimeout, schedulerTime(at.Add(timeout)), contract.Retry.Backoff,
		contract.Retry.MaxAttempts, contract.Escalation.AfterAttempts, contract.Escalation.Audience,
		adapterID, staleAfter.String()); err != nil {
		return ChoreSchedulerClaim{}, err
	}
	return scheduledClaimFrom(ctx, tx, runID)
}

func jsonMarshalStrings(values []string) (string, error) {
	encoded, err := json.Marshal(values)
	if err != nil {
		return "", fmt.Errorf("encode policy snapshot: %w", err)
	}
	return string(encoded), nil
}

func recoverExpiredSchedulerClaims(ctx context.Context, tx *sql.Tx, at time.Time) ([]ChoreSchedulerRecovery, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.run_id FROM chore_scheduler_runs m
		JOIN chore_runs r ON r.id = m.run_id
		WHERE r.status = ? AND m.claim_expires_at <= ? ORDER BY m.run_id`, ChoreRunRunning, schedulerTime(at))
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	recovered := make([]ChoreSchedulerRecovery, 0, len(ids))
	for _, id := range ids {
		claim, err := scheduledClaimFrom(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		reason := fmt.Sprintf("scheduler claim expired at %s without completion", claim.ClaimExpiresAt.UTC().Format(time.RFC3339))
		var retryAfter *time.Time
		if claim.Attempt < claim.MaxAttempts {
			next := at
			if claim.RetryBackoff != "" {
				backoff, err := parseCadence(claim.RetryBackoff)
				if err != nil {
					return nil, err
				}
				next = at.Add(backoff)
			}
			retryAfter = &next
		}
		escalationDue := claim.Attempt >= claim.EscalateAfter
		if _, err := tx.ExecContext(ctx, `UPDATE chore_runs SET status = ?, reason = ?, completed_at = ? WHERE id = ? AND status = ?`,
			ChoreRunCouldNotRun, reason, schedulerTime(at), id, ChoreRunRunning); err != nil {
			return nil, err
		}
		retryStamp := ""
		if retryAfter != nil {
			retryStamp = schedulerTime(*retryAfter)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE chore_scheduler_runs SET retry_after = ?, escalation_due = ? WHERE run_id = ?`,
			retryStamp, escalationDue, id); err != nil {
			return nil, err
		}
		if err := recordChoreAttempt(ctx, tx, claim.Run.Chore, ChoreRunCouldNotRun, schedulerTime(at)); err != nil {
			return nil, err
		}
		recovered = append(recovered, ChoreSchedulerRecovery{
			RunID: id, Chore: claim.Run.Chore, Attempt: claim.Attempt,
			Outcome: ChoreRunCouldNotRun, Reason: reason, RetryAfter: retryAfter,
			EscalationDue: escalationDue, EscalationAudience: claim.EscalationAudience,
		})
	}
	return recovered, nil
}

// FailScheduledChore releases one unsuccessful, non-final scheduler attempt. It
// does not advance the healthy cadence clock or create an outcome receipt: the
// next scheduler tick owns retry admission, and a final attempt must cross the
// atomic outcome boundary instead so the contract cannot end without a receipt.
func (s *Store) FailScheduledChore(ctx context.Context, runID int64, holder, reason string, at time.Time) (ChoreSchedulerRecovery, error) {
	holder = strings.TrimSpace(holder)
	reason = strings.TrimSpace(reason)
	if runID < 1 {
		return ChoreSchedulerRecovery{}, errors.New("scheduler run ID must be positive")
	}
	if holder == "" {
		return ChoreSchedulerRecovery{}, errors.New("scheduler holder is required")
	}
	if reason == "" {
		return ChoreSchedulerRecovery{}, errors.New("scheduler failure reason is required")
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return ChoreSchedulerRecovery{}, err
	}
	defer func() { _ = tx.Rollback() }()
	claim, err := scheduledClaimFrom(ctx, tx, runID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChoreSchedulerRecovery{}, fmt.Errorf("chore run %d is not a scheduler claim", runID)
		}
		return ChoreSchedulerRecovery{}, err
	}
	if claim.Run.Holder != holder {
		return ChoreSchedulerRecovery{}, fmt.Errorf("chore run %d is held by %q, not %q", runID, claim.Run.Holder, holder)
	}
	if claim.Attempt >= claim.MaxAttempts {
		return ChoreSchedulerRecovery{}, fmt.Errorf("scheduler run %d is final attempt %d/%d; use bitwing chore deliver to record its terminal outcome",
			runID, claim.Attempt, claim.MaxAttempts)
	}
	recovery := ChoreSchedulerRecovery{
		RunID: runID, Chore: claim.Run.Chore, Attempt: claim.Attempt,
		Outcome: ChoreRunCouldNotRun, Reason: reason,
		EscalationDue: claim.Attempt >= claim.EscalateAfter, EscalationAudience: claim.EscalationAudience,
	}
	if claim.Run.Status != ChoreRunRunning {
		if claim.Run.Status == ChoreRunCouldNotRun && claim.Run.Reason == reason && claim.RetryAfter != nil {
			recovery.RetryAfter = claim.RetryAfter
			return recovery, nil
		}
		return ChoreSchedulerRecovery{}, fmt.Errorf("chore run %d already completed as %s", runID, claim.Run.Status)
	}
	retryAt := at.UTC()
	if claim.RetryBackoff != "" {
		backoff, err := parseCadence(claim.RetryBackoff)
		if err != nil {
			return ChoreSchedulerRecovery{}, err
		}
		retryAt = retryAt.Add(backoff)
	}
	recovery.RetryAfter = &retryAt
	stamp := schedulerTime(at)
	if _, err := tx.ExecContext(ctx,
		`UPDATE chore_runs SET status = ?, reason = ?, completed_at = ? WHERE id = ? AND status = ?`,
		ChoreRunCouldNotRun, reason, stamp, runID, ChoreRunRunning); err != nil {
		return ChoreSchedulerRecovery{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE chore_scheduler_runs SET retry_after = ?, escalation_due = ? WHERE run_id = ?`,
		schedulerTime(retryAt), recovery.EscalationDue, runID); err != nil {
		return ChoreSchedulerRecovery{}, err
	}
	if err := recordChoreAttempt(ctx, tx, claim.Run.Chore, ChoreRunCouldNotRun, stamp); err != nil {
		return ChoreSchedulerRecovery{}, err
	}
	staleAfter, err := time.ParseDuration(claim.StaleAfter)
	if err != nil || staleAfter <= 0 {
		staleAfter = DefaultChoreSchedulerStaleAfter
	}
	if _, err := updateSchedulerHeartbeat(ctx, tx, claim.AdapterID, staleAfter, at, ChoreRunCouldNotRun, reason, runID); err != nil {
		return ChoreSchedulerRecovery{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChoreSchedulerRecovery{}, err
	}
	return recovery, nil
}

func latestRetryCandidate(ctx context.Context, tx *sql.Tx, at time.Time) (ChoreSchedulerClaim, bool, error) {
	row := tx.QueryRowContext(ctx, `SELECT m.run_id FROM chore_scheduler_runs m
		JOIN chore_runs r ON r.id = m.run_id
		WHERE r.status = ? AND m.attempt < m.max_attempts AND m.retry_after != '' AND m.retry_after <= ?
		  AND NOT EXISTS (SELECT 1 FROM chore_scheduler_runs newer
		                  WHERE newer.root_run_id = m.root_run_id AND newer.attempt > m.attempt)
		  AND NOT EXISTS (SELECT 1 FROM chore_runs active
		                  WHERE active.chore_name = r.chore_name AND active.status = ?)
		ORDER BY m.retry_after, m.run_id LIMIT 1`, ChoreRunCouldNotRun, schedulerTime(at), ChoreRunRunning)
	var id int64
	if err := row.Scan(&id); errors.Is(err, sql.ErrNoRows) {
		return ChoreSchedulerClaim{}, false, nil
	} else if err != nil {
		return ChoreSchedulerClaim{}, false, err
	}
	claim, err := scheduledClaimFrom(ctx, tx, id)
	return claim, err == nil, err
}

func hasPendingSchedulerRetry(ctx context.Context, tx *sql.Tx, chore string) (bool, error) {
	var count int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM chore_scheduler_runs m
		JOIN chore_runs r ON r.id = m.run_id
		WHERE r.chore_name = ? AND r.status = ? AND m.attempt < m.max_attempts AND m.retry_after != ''
		  AND NOT EXISTS (SELECT 1 FROM chore_scheduler_runs newer
		                  WHERE newer.root_run_id = m.root_run_id AND newer.attempt > m.attempt)`,
		chore, ChoreRunCouldNotRun).Scan(&count)
	return count != 0, err
}

func activeChoreRun(ctx context.Context, tx *sql.Tx, chore string) (bool, error) {
	var count int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM chore_runs WHERE chore_name = ? AND status = ?`,
		chore, ChoreRunRunning).Scan(&count)
	return count != 0, err
}

func choreSnapshots(ctx context.Context, tx *sql.Tx) ([]Chore, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name, prompt, executor, cadence, enabled, last_run, last_attempt, last_outcome, policy_refs, contract_json
		FROM chores WHERE enabled = 1`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Chore
	for rows.Next() {
		chore, err := scanChore(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, chore)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func intervalDueAt(r Chore) time.Time {
	if r.LastRun == nil {
		return time.Time{}
	}
	cadence, err := parseCadence(r.Contract.Schedule.Expression)
	if err != nil {
		return time.Time{}
	}
	return r.LastRun.Add(cadence)
}

func sortIntervalFair(chores []Chore) {
	sort.SliceStable(chores, func(i, j int) bool {
		left, right := intervalDueAt(chores[i]), intervalDueAt(chores[j])
		if left.Equal(right) {
			return chores[i].Name < chores[j].Name
		}
		return left.Before(right)
	})
}

func runSnapshot(r Chore) ChoreRun {
	return ChoreRun{
		Chore: r.Name, Executor: r.Executor, Cadence: r.Cadence, PreviousRun: r.LastRun,
		Prompt: r.Prompt, PolicyRefs: r.PolicyRefs, Contract: r.Contract,
	}
}

func finishSchedulerResult(ctx context.Context, tx *sql.Tx, adapterID string, staleAfter time.Duration, at time.Time,
	outcome, reason string, claim *ChoreSchedulerClaim, delivery *ChoreEventDelivery,
	recovered []ChoreSchedulerRecovery, idempotent bool,
) (ChoreSchedulerResult, error) {
	runID := int64(0)
	if claim != nil {
		runID = claim.Run.ID
	}
	heartbeat, err := updateSchedulerHeartbeat(ctx, tx, adapterID, staleAfter, at, outcome, reason, runID)
	if err != nil {
		return ChoreSchedulerResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChoreSchedulerResult{}, err
	}
	if recovered == nil {
		recovered = []ChoreSchedulerRecovery{}
	}
	return ChoreSchedulerResult{
		Outcome: outcome, Claim: claim, Delivery: delivery, Recovered: recovered,
		Heartbeat: heartbeat, Idempotent: idempotent,
	}, nil
}

// ClaimNextScheduledChore expires abandoned claims, retries one eligible
// snapshot first, then atomically claims at most one due interval definition.
// It never invokes the executor.
func (s *Store) ClaimNextScheduledChore(ctx context.Context, holder, adapterID string, staleAfter time.Duration, at time.Time) (ChoreSchedulerResult, error) {
	holder = strings.TrimSpace(holder)
	if holder == "" {
		return ChoreSchedulerResult{}, errors.New("scheduler holder is required")
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return ChoreSchedulerResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	recovered, err := recoverExpiredSchedulerClaims(ctx, tx, at)
	if err != nil {
		return ChoreSchedulerResult{}, err
	}
	if previous, ok, err := latestRetryCandidate(ctx, tx, at); err != nil {
		return ChoreSchedulerResult{}, err
	} else if ok {
		claim, err := insertScheduledRun(ctx, tx, previous.Run, holder, previous.TriggerKind,
			previous.TriggerValue, previous.DeliveryKey, previous.RootRunID, previous.Attempt+1,
			adapterID, staleAfter, at)
		if err != nil {
			return ChoreSchedulerResult{}, err
		}
		return finishSchedulerResult(ctx, tx, adapterID, staleAfter, at, ChoreSchedulerClaimed,
			"retrying expired claim", &claim, nil, recovered, false)
	}
	if delivery, chore, ok, err := nextPendingEvent(ctx, tx); err != nil {
		return ChoreSchedulerResult{}, err
	} else if ok {
		claim, err := claimEventDelivery(ctx, tx, delivery, chore, holder, adapterID, staleAfter, at)
		if err != nil {
			return ChoreSchedulerResult{}, err
		}
		delivery.Status, delivery.RunID = ChoreEventClaimed, claim.Run.ID
		claimed := at.UTC()
		delivery.ClaimedAt = &claimed
		return finishSchedulerResult(ctx, tx, adapterID, staleAfter, at, ChoreSchedulerClaimed,
			"claiming queued event delivery", &claim, &delivery, recovered, false)
	}
	chores, err := choreSnapshots(ctx, tx)
	if err != nil {
		return ChoreSchedulerResult{}, err
	}
	sortIntervalFair(chores)
	for _, chore := range chores {
		if chore.Contract.Schedule.Kind != ChoreScheduleInterval || !chore.Due(at) {
			continue
		}
		active, err := activeChoreRun(ctx, tx, chore.Name)
		if err != nil {
			return ChoreSchedulerResult{}, err
		}
		pending, err := hasPendingSchedulerRetry(ctx, tx, chore.Name)
		if err != nil {
			return ChoreSchedulerResult{}, err
		}
		if active || pending {
			continue
		}
		claim, err := insertScheduledRun(ctx, tx, runSnapshot(chore), holder,
			ChoreTriggerInterval, chore.Contract.Schedule.Expression, "", 0, 1, adapterID, staleAfter, at)
		if err != nil {
			return ChoreSchedulerResult{}, err
		}
		return finishSchedulerResult(ctx, tx, adapterID, staleAfter, at, ChoreSchedulerClaimed,
			"", &claim, nil, recovered, false)
	}
	outcome, reason := ChoreSchedulerIdle, "no eligible interval chore"
	if len(recovered) > 0 {
		outcome, reason = ChoreSchedulerCouldNotRun, "one or more abandoned claims expired"
	}
	return finishSchedulerResult(ctx, tx, adapterID, staleAfter, at, outcome, reason, nil, nil, recovered, false)
}

func scanEventDelivery(row rowScanner) (ChoreEventDelivery, error) {
	var delivery ChoreEventDelivery
	var runID sql.NullInt64
	var received string
	var claimed sql.NullString
	if err := row.Scan(&delivery.Event, &delivery.DeliveryKey, &delivery.Chore, &delivery.Status,
		&runID, &received, &claimed); err != nil {
		return ChoreEventDelivery{}, err
	}
	if runID.Valid {
		delivery.RunID = runID.Int64
	}
	delivery.ReceivedAt = parseTime(received)
	if claimed.Valid {
		at := parseTime(claimed.String)
		delivery.ClaimedAt = &at
	}
	return delivery, nil
}

func eventDeliveryFrom(ctx context.Context, tx *sql.Tx, event, key string) (ChoreEventDelivery, bool, error) {
	delivery, err := scanEventDelivery(tx.QueryRowContext(ctx, `SELECT event, delivery_key, chore_name, status,
		run_id, received_at, claimed_at FROM chore_event_deliveries WHERE event = ? AND delivery_key = ?`, event, key))
	if errors.Is(err, sql.ErrNoRows) {
		return ChoreEventDelivery{}, false, nil
	}
	return delivery, err == nil, err
}

func choreSnapshotFrom(ctx context.Context, tx *sql.Tx, name string) (Chore, error) {
	return scanChore(tx.QueryRowContext(ctx, `SELECT name, prompt, executor, cadence, enabled, last_run, last_attempt, last_outcome, policy_refs, contract_json
		FROM chores WHERE name = ?`, name))
}

func nextPendingEvent(ctx context.Context, tx *sql.Tx) (ChoreEventDelivery, Chore, bool, error) {
	delivery, err := scanEventDelivery(tx.QueryRowContext(ctx, `SELECT d.event, d.delivery_key, d.chore_name,
		d.status, d.run_id, d.received_at, d.claimed_at
		FROM chore_event_deliveries d JOIN chores c ON c.name = d.chore_name
		WHERE d.status = ? AND c.enabled = 1
		  AND NOT EXISTS (SELECT 1 FROM chore_runs active
		                  WHERE active.chore_name = d.chore_name AND active.status = ?)
		  AND NOT EXISTS (SELECT 1 FROM chore_scheduler_runs m
		                  JOIN chore_runs failed ON failed.id = m.run_id
		                  WHERE failed.chore_name = d.chore_name AND failed.status = ?
		                    AND m.attempt < m.max_attempts AND m.retry_after != ''
		                    AND NOT EXISTS (SELECT 1 FROM chore_scheduler_runs newer
		                                    WHERE newer.root_run_id = m.root_run_id AND newer.attempt > m.attempt))
		ORDER BY d.received_at, d.event, d.delivery_key LIMIT 1`, ChoreEventPending, ChoreRunRunning, ChoreRunCouldNotRun))
	if errors.Is(err, sql.ErrNoRows) {
		return ChoreEventDelivery{}, Chore{}, false, nil
	}
	if err != nil {
		return ChoreEventDelivery{}, Chore{}, false, err
	}
	chore, err := choreSnapshotFrom(ctx, tx, delivery.Chore)
	return delivery, chore, err == nil, err
}

func claimEventDelivery(ctx context.Context, tx *sql.Tx, delivery ChoreEventDelivery, chore Chore, holder,
	adapterID string, staleAfter time.Duration, at time.Time,
) (ChoreSchedulerClaim, error) {
	claim, err := insertScheduledRun(ctx, tx, runSnapshot(chore), holder,
		ChoreTriggerEvent, delivery.Event, delivery.DeliveryKey, 0, 1, adapterID, staleAfter, at)
	if err != nil {
		return ChoreSchedulerClaim{}, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE chore_event_deliveries SET status = ?, run_id = ?, claimed_at = ?
		WHERE event = ? AND delivery_key = ? AND status = ?`, ChoreEventClaimed, claim.Run.ID, schedulerTime(at),
		delivery.Event, delivery.DeliveryKey, ChoreEventPending)
	if err != nil {
		return ChoreSchedulerClaim{}, err
	}
	if affected, err := res.RowsAffected(); err != nil || affected != 1 {
		return ChoreSchedulerClaim{}, errors.New("event delivery was no longer pending while being claimed")
	}
	return claim, nil
}

// DeliverScheduledChoreEvent maps one opaque event and caller idempotency key to
// at most one run. Re-delivery returns the existing claim and mutates nothing
// beyond the scheduler heartbeat.
func (s *Store) DeliverScheduledChoreEvent(ctx context.Context, event, key, holder, adapterID string,
	staleAfter time.Duration, at time.Time,
) (ChoreSchedulerResult, error) {
	event, key, holder = strings.TrimSpace(event), strings.TrimSpace(key), strings.TrimSpace(holder)
	if event == "" || key == "" || holder == "" {
		return ChoreSchedulerResult{}, errors.New("event, idempotency key, and scheduler holder are required")
	}
	if len(key) > 512 {
		return ChoreSchedulerResult{}, errors.New("event idempotency key must be 512 bytes or fewer")
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return ChoreSchedulerResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	recovered, err := recoverExpiredSchedulerClaims(ctx, tx, at)
	if err != nil {
		return ChoreSchedulerResult{}, err
	}
	if delivery, ok, err := eventDeliveryFrom(ctx, tx, event, key); err != nil {
		return ChoreSchedulerResult{}, err
	} else if ok {
		if delivery.RunID != 0 {
			claim, err := scheduledClaimFrom(ctx, tx, delivery.RunID)
			if err != nil {
				return ChoreSchedulerResult{}, err
			}
			delivery.Status, delivery.RunID = ChoreEventClaimed, claim.Run.ID
			claimed := at.UTC()
			delivery.ClaimedAt = &claimed
			return finishSchedulerResult(ctx, tx, adapterID, staleAfter, at, ChoreSchedulerClaimed,
				"event delivery already recorded", &claim, &delivery, recovered, true)
		}
		active, err := activeChoreRun(ctx, tx, delivery.Chore)
		if err != nil {
			return ChoreSchedulerResult{}, err
		}
		pendingRetry, err := hasPendingSchedulerRetry(ctx, tx, delivery.Chore)
		if err != nil {
			return ChoreSchedulerResult{}, err
		}
		if !active && !pendingRetry {
			chore, err := choreSnapshotFrom(ctx, tx, delivery.Chore)
			if err != nil {
				return ChoreSchedulerResult{}, err
			}
			claim, err := claimEventDelivery(ctx, tx, delivery, chore, holder, adapterID, staleAfter, at)
			if err != nil {
				return ChoreSchedulerResult{}, err
			}
			delivery.Status, delivery.RunID = ChoreEventClaimed, claim.Run.ID
			claimed := at.UTC()
			delivery.ClaimedAt = &claimed
			return finishSchedulerResult(ctx, tx, adapterID, staleAfter, at, ChoreSchedulerClaimed,
				"claiming queued event delivery", &claim, &delivery, recovered, true)
		}
		return finishSchedulerResult(ctx, tx, adapterID, staleAfter, at, ChoreSchedulerQueued,
			"event delivery is durably queued behind its active handler", nil, &delivery, recovered, true)
	}
	chores, err := choreSnapshots(ctx, tx)
	if err != nil {
		return ChoreSchedulerResult{}, err
	}
	sort.SliceStable(chores, func(i, j int) bool { return chores[i].Name < chores[j].Name })
	for _, chore := range chores {
		if chore.Contract.Schedule.Kind != ChoreScheduleEvent || chore.Contract.Schedule.Expression != event {
			continue
		}
		delivery := ChoreEventDelivery{
			Event: event, DeliveryKey: key, Chore: chore.Name,
			Status: ChoreEventPending, ReceivedAt: at.UTC(),
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO chore_event_deliveries
			(event, delivery_key, chore_name, status, received_at) VALUES (?, ?, ?, ?, ?)`,
			event, key, chore.Name, ChoreEventPending, schedulerTime(at)); err != nil {
			return ChoreSchedulerResult{}, err
		}
		active, err := activeChoreRun(ctx, tx, chore.Name)
		if err != nil {
			return ChoreSchedulerResult{}, err
		}
		pendingRetry, err := hasPendingSchedulerRetry(ctx, tx, chore.Name)
		if err != nil {
			return ChoreSchedulerResult{}, err
		}
		if active || pendingRetry {
			return finishSchedulerResult(ctx, tx, adapterID, staleAfter, at, ChoreSchedulerQueued,
				"event delivery is durably queued behind its active handler", nil, &delivery, recovered, false)
		}
		claim, err := claimEventDelivery(ctx, tx, delivery, chore, holder, adapterID, staleAfter, at)
		if err != nil {
			return ChoreSchedulerResult{}, err
		}
		delivery.Status, delivery.RunID = ChoreEventClaimed, claim.Run.ID
		claimed := at.UTC()
		delivery.ClaimedAt = &claimed
		return finishSchedulerResult(ctx, tx, adapterID, staleAfter, at, ChoreSchedulerClaimed,
			"", &claim, &delivery, recovered, false)
	}
	reason := fmt.Sprintf("no eligible chore handles event %q", event)
	return finishSchedulerResult(ctx, tx, adapterID, staleAfter, at, ChoreSchedulerCouldNotRun,
		reason, nil, nil, recovered, false)
}
