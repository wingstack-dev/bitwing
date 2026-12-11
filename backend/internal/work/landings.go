package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// EvidenceLandedCommit is the evidence kind a recorded landing carries. Its
// revision is the commit hash, so one commit is recorded once per ticket.
const EvidenceLandedCommit = "landed-commit"

const landingCursorSettingPrefix = "landing_cursor:"

// Landing is one commit on a repository's default branch that names a ticket.
type Landing struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
	Subject    string `json:"subject"`
}

// Landing outcomes. A skipped landing names its reason.
const (
	LandingRecorded        = "recorded"
	LandingAlreadyRecorded = "already_recorded"
	LandingSkipped         = "skipped"
)

// LandingResult says what recording one landing against one ticket did.
type LandingResult struct {
	Ticket     string `json:"ticket"`
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
	Subject    string `json:"subject"`
	Outcome    string `json:"outcome"`
	Reason     string `json:"reason,omitempty"`
	MovedTo    string `json:"moved_to,omitempty"`
}

// LandingCursor returns the last commit recorded for a repository, or "" when
// none has been read.
func (s *Store) LandingCursor(ctx context.Context, repository string) (string, error) {
	return s.getSetting(ctx, landingCursorSettingPrefix+repository)
}

// AdvanceLandingCursor remembers the commit a repository has been read through.
// When expected is non-nil, the cursor moves only if it still holds *expected
// (empty means no cursor yet), so a slower concurrent run cannot clobber a
// newer one.
func (s *Store) AdvanceLandingCursor(ctx context.Context, repository, commit string, expected *string) error {
	if strings.TrimSpace(repository) == "" || strings.TrimSpace(commit) == "" {
		return errors.New("a landing cursor needs a repository and a commit")
	}
	key := landingCursorSettingPrefix + repository
	if expected == nil {
		return s.setSetting(ctx, key, commit)
	}
	if *expected == "" {
		_, err := s.db.ExecContext(ctx,
			`INSERT OR IGNORE INTO settings (key, value) VALUES (?, ?)`, key, commit)
		if err != nil {
			return fmt.Errorf("write setting %s: %w", key, err)
		}
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE settings SET value = ? WHERE key = ? AND value = ?`, commit, key, *expected)
	if err != nil {
		return fmt.Errorf("write setting %s: %w", key, err)
	}
	return nil
}

// RecordLanding adds a landed commit as evidence on a ticket and moves a triage
// ticket to in_flight. A commit already recorded on the ticket changes nothing,
// and a done, cancelled or missing ticket is skipped.
func (s *Store) RecordLanding(ctx context.Context, id int64, landing Landing, actor string) (LandingResult, error) {
	result := LandingResult{
		Ticket: TicketKey(id), Repository: landing.Repository, Commit: landing.Commit, Subject: landing.Subject,
	}
	ticket, err := s.GetTicket(ctx, id)
	if errors.Is(err, ErrTicketNotFound) {
		result.Outcome, result.Reason = LandingSkipped, "no such ticket"
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if ticket.Terminal() {
		result.Outcome, result.Reason = LandingSkipped, "ticket is "+ticket.Status
		return result, nil
	}
	recorded, err := s.hasWorkflowEvidence(ctx, id, EvidenceLandedCommit, landing.Commit)
	if err != nil {
		return result, err
	}
	if recorded {
		result.Outcome = LandingAlreadyRecorded
		return result, nil
	}
	payload, err := json.Marshal(landing)
	if err != nil {
		return result, err
	}
	if _, err := s.RecordWorkflowEvidence(ctx, id, WorkflowEvidence{
		Kind: EvidenceLandedCommit, Revision: landing.Commit, Payload: payload, Actor: actor,
	}); err != nil {
		return result, fmt.Errorf("record %s on %s: %w", landing.Commit, ticket.Key, err)
	}
	result.Outcome = LandingRecorded
	if ticket.Status == StatusTriage && ticket.UsesDefaultWorkflow() {
		inFlight := StatusInFlight
		updated, err := s.UpdateTicket(ctx, id, TicketUpdate{Status: &inFlight, onlyFromStatus: StatusTriage}, actor)
		if err != nil {
			return result, fmt.Errorf("move %s to in_flight: %w", ticket.Key, err)
		}
		if updated.Status == StatusInFlight {
			result.MovedTo = StatusInFlight
		}
	}
	return result, nil
}

// ListWorkflowEvidence returns every piece of evidence on a ticket, oldest
// first.
func (s *Store) ListWorkflowEvidence(ctx context.Context, id int64) ([]WorkflowEvidence, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, kind, revision, payload_json, actor, created_at FROM ticket_workflow_evidence
		 WHERE ticket_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []WorkflowEvidence
	for rows.Next() {
		var e WorkflowEvidence
		var payload, created string
		if err := rows.Scan(&e.ID, &e.Kind, &e.Revision, &payload, &e.Actor, &created); err != nil {
			return nil, err
		}
		e.Ticket, e.Payload, e.CreatedAt = TicketKey(id), json.RawMessage(payload), parseTime(created)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) hasWorkflowEvidence(ctx context.Context, id int64, kind, revision string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ticket_workflow_evidence WHERE ticket_id = ? AND kind = ? AND revision = ?`,
		id, kind, revision).Scan(&n)
	return n > 0, err
}
