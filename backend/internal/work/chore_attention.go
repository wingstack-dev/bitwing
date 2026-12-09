package work

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ChoreEscalation is one enabled chore whose newest scheduler attempt asked for its audience.
type ChoreEscalation struct {
	Chore       string    `json:"chore"`
	RunID       int64     `json:"run_id"`
	Attempt     int       `json:"attempt"`
	MaxAttempts int       `json:"max_attempts"`
	Audience    string    `json:"audience"`
	Reason      string    `json:"reason,omitempty"`
	Since       time.Time `json:"since"`
}

// ChoreEscalations returns the unanswered escalations for enabled chores, oldest first. A
// chore is listed only while its newest scheduler run is the failed one.
func (s *Store) ChoreEscalations(ctx context.Context) ([]ChoreEscalation, error) {
	exists, err := s.hasTable(ctx, "chore_scheduler_runs")
	if err != nil || !exists {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT r.chore_name, r.id, m.attempt, m.max_attempts,
			m.escalation_audience, r.reason, r.started_at, r.completed_at
		FROM chore_scheduler_runs m
		JOIN chore_runs r ON r.id = m.run_id
		JOIN chores c ON c.name = r.chore_name
		WHERE m.escalation_due = 1 AND c.enabled = 1 AND r.status IN (?, ?)
		  AND NOT EXISTS (SELECT 1 FROM chore_runs later
		                  WHERE later.chore_name = r.chore_name AND later.id > r.id)
		ORDER BY r.completed_at, r.id`, ChoreRunCouldNotRun, ChoreRunFailed)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ChoreEscalation, 0)
	for rows.Next() {
		var e ChoreEscalation
		var started string
		var completed sql.NullString
		if err := rows.Scan(&e.Chore, &e.RunID, &e.Attempt, &e.MaxAttempts,
			&e.Audience, &e.Reason, &started, &completed); err != nil {
			return nil, err
		}
		e.Since = parseTime(started)
		if completed.Valid && completed.String != "" {
			e.Since = parseTime(completed.String)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) choreAttentionItems(ctx context.Context) ([]AttentionItem, error) {
	escalations, err := s.ChoreEscalations(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]AttentionItem, 0, len(escalations))
	for _, e := range escalations {
		state := fmt.Sprintf("escalation due after %d of %d attempts", e.Attempt, e.MaxAttempts)
		if e.Attempt >= e.MaxAttempts {
			state = fmt.Sprintf("exhausted %d of %d attempts", e.Attempt, e.MaxAttempts)
		}
		items = append(items, AttentionItem{
			Kind:    AwaitDecision,
			Chore:   e.Chore,
			Subject: fmt.Sprintf("chore %s %s", e.Chore, state),
			Since:   e.Since,
			By:      e.Audience,
			Detail:  choreEscalationDetail(e),
			Commits: "shows the failed runs and their recorded diagnostic; the row clears itself once the chore delivers again",
			Action:  fmt.Sprintf("bitwing chore runs --name %s", e.Chore),
		})
	}
	return items, nil
}

// The reason is the recorded explanation, never captured output, so the inbox carries no private review content.
func choreEscalationDetail(e ChoreEscalation) string {
	if e.Reason == "" {
		return fmt.Sprintf("%s has not delivered; run %d recorded no reason", e.Chore, e.RunID)
	}
	return fmt.Sprintf("%s has not delivered: %s", e.Chore, e.Reason)
}
