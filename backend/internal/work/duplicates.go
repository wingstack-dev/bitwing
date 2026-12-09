package work

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// CloseAsDuplicate cancels a ticket and records targetID as the canonical
// survivor it redirects to, returning the updated ticket. A redirect must point
// at a survivor, never at another redirect in either direction, so a target that
// is itself a duplicate and a ticket with duplicates already folded into it are
// both refused. Re-closing against the same target is a no-op.
func (s *Store) CloseAsDuplicate(ctx context.Context, id, targetID int64, actor string) (Ticket, error) {
	if id == targetID {
		return Ticket{}, errors.New("a ticket cannot be a duplicate of itself")
	}
	cur, err := s.GetTicket(ctx, id)
	if err != nil {
		return Ticket{}, err
	}
	if !usesDefaultWorkflow(cur) {
		return Ticket{}, fmt.Errorf("%s uses workflow %s@%d; use an explicit workflow transition", cur.Key, cur.WorkflowKey, cur.WorkflowVersion)
	}
	target, err := s.GetTicket(ctx, targetID)
	if err != nil {
		return Ticket{}, fmt.Errorf("duplicate target %s: %w", TicketKey(targetID), err)
	}
	if target.DuplicateOf != "" {
		return Ticket{}, fmt.Errorf("%s is itself a duplicate of %s; close against the canonical ticket", target.Key, target.DuplicateOf)
	}
	if cur.Status == StatusCancelled && cur.DuplicateOf == target.Key {
		return cur, nil
	}
	inbound, err := s.DuplicatesOf(ctx, id)
	if err != nil {
		return Ticket{}, err
	}
	if len(inbound) > 0 {
		return Ticket{}, fmt.Errorf("%s has duplicates folded into it (%s); close those against the new canonical ticket first",
			cur.Key, strings.Join(inbound, ", "))
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return Ticket{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := clearTicketSnoozeWith(ctx, tx, id, actor); err != nil {
		return Ticket{}, err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE tickets SET status = ?, workflow_state = ?, duplicate_of = ?, rank = NULL, defer_reason = '', cancel_reason = '', turn = '', updated_at = ? WHERE id = ?`,
		StatusCancelled, StatusCancelled, targetID, now(), id)
	if err != nil {
		return Ticket{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Ticket{}, fmt.Errorf("ticket %s %w", TicketKey(id), ErrTicketNotFound)
	}
	if cur.Status != StatusCancelled {
		if err := recordEventWith(ctx, tx, id, EventStatus, cur.Status, StatusCancelled, actor, ""); err != nil {
			return Ticket{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Ticket{}, err
	}
	return s.GetTicket(ctx, id)
}

// DuplicatesOf returns the keys of tickets closed as duplicates of the given
// ticket, oldest first. Empty means nothing folded into it.
func (s *Store) DuplicatesOf(ctx context.Context, id int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM tickets WHERE duplicate_of = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var keys []string
	for rows.Next() {
		var did int64
		if err := rows.Scan(&did); err != nil {
			return nil, err
		}
		keys = append(keys, TicketKey(did))
	}
	return keys, rows.Err()
}
