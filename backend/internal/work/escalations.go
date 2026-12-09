package work

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Escalation statuses. A ticket has at most one open escalation at a time.
const (
	EscalationOpen     = "open"
	EscalationResolved = "resolved"
)

// AudienceOwner is the audience an escalation carries when none is named, and
// the only one the ledger guarantees exists.
const AudienceOwner = "owner"

// DefaultMaxEscalationLevel bounds how far a question may travel before the
// audience is forced to the owner, keeping a ladder finite by construction.
const DefaultMaxEscalationLevel = 3

// Escalation marks a ticket as awaiting a human decision. Raising one does not
// change the ticket's lifecycle status; resolving it clears the flag and records
// the answer as a ticket comment. A terminal ticket leaves its unanswered
// escalation open, because completing work does not answer the question that
// work surfaced.
//
// Audience is unvalidated so an external workflow with its own party vocabulary can use
// the field; the ticket turn reads it through NormalizeTurn, so an unrecognized
// audience still lands on the agent rather than the human.
type Escalation struct {
	ID         int64      `json:"id"`
	TicketKey  string     `json:"ticket"`
	Question   string     `json:"question"`
	RaisedBy   string     `json:"raised_by"`
	Status     string     `json:"status"`
	Audience   string     `json:"audience"`
	Level      int        `json:"level"`
	Resolution string     `json:"resolution,omitempty"`
	ResolvedBy string     `json:"resolved_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}

// EffectiveAudience treats a row written before the column existed as the
// owner's, so a migrated escalation keeps the behavior it was raised under.
func (e Escalation) EffectiveAudience() string {
	if e.Audience == "" {
		return AudienceOwner
	}
	return e.Audience
}

// RaiseEscalation flags a ticket as awaiting the human, with a question, and
// refuses while the ticket already has an open one. An empty audience means the
// owner.
func (s *Store) RaiseEscalation(ctx context.Context, ticketID int64, raisedBy, question, audience string) (Escalation, error) {
	if strings.TrimSpace(question) == "" {
		return Escalation{}, errors.New("an escalation question is required")
	}
	if raisedBy == "" {
		raisedBy = "unknown"
	}
	audience = strings.TrimSpace(audience)
	if audience == "" {
		audience = AudienceOwner
	}
	if _, err := s.GetTicket(ctx, ticketID); err != nil {
		return Escalation{}, err
	}
	if open, ok, err := s.OpenEscalation(ctx, ticketID); err != nil {
		return Escalation{}, err
	} else if ok {
		return Escalation{}, fmt.Errorf("%s already has an open escalation (#%d); resolve it before raising another",
			TicketKey(ticketID), open.ID)
	}
	ts := now()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO escalations (ticket_id, question, raised_by, status, audience, level, created_at)
		 VALUES (?, ?, ?, ?, ?, 1, ?)`,
		ticketID, question, raisedBy, EscalationOpen, audience, ts)
	if err != nil {
		return Escalation{}, err
	}
	// safety: rederive reads the escalation row this insert just wrote.
	if err := s.rederiveTurn(ctx, ticketID); err != nil {
		return Escalation{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Escalation{}, err
	}
	return s.GetEscalation(ctx, id)
}

// HandOffEscalation passes an open escalation to the next audience, requiring a
// note of what the current holder tried so the receiver does not start over.
//
// Two invariants keep the ladder finite, both enforced here rather than trusted
// to callers: past the level bound the audience is forced to the owner, and an
// escalation is never handed to the audience already holding it, so even a
// miscounted level cannot produce an endless ladder.
func (s *Store) HandOffEscalation(ctx context.Context, ticketID int64, actor, toAudience, tried string) (Escalation, error) {
	if strings.TrimSpace(tried) == "" {
		return Escalation{}, errors.New("a handoff must say what was tried, so the next holder does not start over")
	}
	toAudience = strings.TrimSpace(toAudience)
	if toAudience == "" {
		return Escalation{}, errors.New("a handoff must name the audience it goes to")
	}
	if actor == "" {
		actor = "unknown"
	}
	open, ok, err := s.OpenEscalation(ctx, ticketID)
	if err != nil {
		return Escalation{}, err
	}
	if !ok {
		return Escalation{}, fmt.Errorf("%s has no open escalation to hand off", TicketKey(ticketID))
	}
	from := open.EffectiveAudience()
	if toAudience == from {
		return Escalation{}, fmt.Errorf("%s already holds this escalation; a handoff must change the audience",
			from)
	}
	level := open.Level + 1
	if level >= s.maxEscalationLevel() {
		toAudience = AudienceOwner
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE escalations SET audience = ?, level = ? WHERE id = ?`,
		toAudience, level, open.ID); err != nil {
		return Escalation{}, err
	}
	if err := s.rederiveTurn(ctx, ticketID); err != nil {
		return Escalation{}, err
	}
	note := fmt.Sprintf("escalation handed from %s to %s (level %d): %s", from, toAudience, level, tried)
	if _, err := s.AddComment(ctx, ticketID, actor, note); err != nil {
		return Escalation{}, err
	}
	return s.GetEscalation(ctx, open.ID)
}

func (s *Store) maxEscalationLevel() int {
	if s.MaxEscalationLevel > 0 {
		return s.MaxEscalationLevel
	}
	return DefaultMaxEscalationLevel
}

// ResolveEscalation clears a ticket's open escalation with the human's answer
// and records that answer as a comment, refusing when there is none open.
func (s *Store) ResolveEscalation(ctx context.Context, ticketID int64, actor, answer string) (Escalation, error) {
	if strings.TrimSpace(answer) == "" {
		return Escalation{}, errors.New("an answer is required to resolve an escalation")
	}
	if actor == "" {
		actor = "unknown"
	}
	if _, err := s.GetTicket(ctx, ticketID); err != nil {
		return Escalation{}, err
	}
	open, ok, err := s.OpenEscalation(ctx, ticketID)
	if err != nil {
		return Escalation{}, err
	}
	if !ok {
		return Escalation{}, fmt.Errorf("%s has no open escalation to resolve", TicketKey(ticketID))
	}
	ts := now()
	if _, err := s.db.ExecContext(ctx,
		`UPDATE escalations SET status = ?, resolution = ?, resolved_by = ?, resolved_at = ? WHERE id = ?`,
		EscalationResolved, answer, actor, ts, open.ID); err != nil {
		return Escalation{}, err
	}
	if err := s.rederiveTurn(ctx, ticketID); err != nil {
		return Escalation{}, err
	}
	comment := fmt.Sprintf("escalation resolved: %s\n\nQ: %s", answer, open.Question)
	if _, err := s.AddComment(ctx, ticketID, actor, comment); err != nil {
		return Escalation{}, err
	}
	return s.GetEscalation(ctx, open.ID)
}

func (s *Store) GetEscalation(ctx context.Context, id int64) (Escalation, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, ticket_id, question, raised_by, status, audience, level, resolution, resolved_by, created_at, resolved_at
		 FROM escalations WHERE id = ?`, id)
	e, err := scanEscalation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Escalation{}, fmt.Errorf("escalation %d not found", id)
	}
	return e, err
}

// OpenEscalation returns false when the ticket has no open escalation.
func (s *Store) OpenEscalation(ctx context.Context, ticketID int64) (Escalation, bool, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, ticket_id, question, raised_by, status, audience, level, resolution, resolved_by, created_at, resolved_at
		 FROM escalations WHERE ticket_id = ? AND status = ? ORDER BY id DESC LIMIT 1`,
		ticketID, EscalationOpen)
	e, err := scanEscalation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Escalation{}, false, nil
	}
	if err != nil {
		return Escalation{}, false, err
	}
	return e, true, nil
}

// ListEscalations returns a ticket's escalations, newest first.
func (s *Store) ListEscalations(ctx context.Context, ticketID int64) ([]Escalation, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, ticket_id, question, raised_by, status, audience, level, resolution, resolved_by, created_at, resolved_at
		 FROM escalations WHERE ticket_id = ? ORDER BY id DESC`, ticketID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanEscalations(rows)
}

// ListOpenEscalations returns every open escalation across the board, oldest
// first so the longest-waiting question surfaces at the top. This is the
// queryable state behind a needs-human inbox.
func (s *Store) ListOpenEscalations(ctx context.Context) ([]Escalation, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, ticket_id, question, raised_by, status, audience, level, resolution, resolved_by, created_at, resolved_at
		 FROM escalations WHERE status = ? ORDER BY id ASC`, EscalationOpen)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanEscalations(rows)
}

func scanEscalations(rows *sql.Rows) ([]Escalation, error) {
	out := make([]Escalation, 0)
	for rows.Next() {
		e, err := scanEscalation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func scanEscalation(row rowScanner) (Escalation, error) {
	var e Escalation
	var ticketID int64
	var created string
	var resolved sql.NullString
	if err := row.Scan(&e.ID, &ticketID, &e.Question, &e.RaisedBy, &e.Status,
		&e.Audience, &e.Level, &e.Resolution, &e.ResolvedBy, &created, &resolved); err != nil {
		return Escalation{}, err
	}
	e.TicketKey = TicketKey(ticketID)
	e.CreatedAt = parseTime(created)
	if resolved.Valid && resolved.String != "" {
		t := parseTime(resolved.String)
		e.ResolvedAt = &t
	}
	return e, nil
}
