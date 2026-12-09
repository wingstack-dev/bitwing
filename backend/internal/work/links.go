package work

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// LinkTickets records a typed edge between two tickets, normalizing a relates
// pair to lower id first so the symmetric edge is stored once. It rejects
// self-links, unknown types, missing tickets, and duplicate edges.
func (s *Store) LinkTickets(ctx context.Context, from, to int64, linkType string) (TicketLink, error) {
	if err := validateOneOf("link type", linkType, LinkTypes); err != nil {
		return TicketLink{}, err
	}
	if from == to {
		return TicketLink{}, fmt.Errorf("%s cannot link to itself", TicketKey(from))
	}
	if _, err := s.GetTicket(ctx, from); err != nil {
		return TicketLink{}, err
	}
	if _, err := s.GetTicket(ctx, to); err != nil {
		return TicketLink{}, err
	}
	if linkType == LinkRelates && from > to {
		from, to = to, from
	}
	var exists int
	if err := s.db.QueryRowContext(ctx,
		`SELECT 1 FROM ticket_links WHERE from_id = ? AND to_id = ? AND type = ?`,
		from, to, linkType).Scan(&exists); err == nil {
		return TicketLink{}, fmt.Errorf("%s already %s %s", TicketKey(from), linkType, TicketKey(to))
	} else if !errors.Is(err, sql.ErrNoRows) {
		return TicketLink{}, err
	}
	ts := now()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO ticket_links (from_id, to_id, type, created_at) VALUES (?, ?, ?, ?)`,
		from, to, linkType, ts); err != nil {
		return TicketLink{}, err
	}
	if linkType == LinkBlocks {
		if err := s.rederiveTurn(ctx, to); err != nil {
			return TicketLink{}, err
		}
	}
	return TicketLink{From: TicketKey(from), To: TicketKey(to), Type: linkType, CreatedAt: parseTime(ts)}, nil
}

// UnlinkTickets removes a typed edge between two tickets, erroring when none
// exists. Either direction of a relates edge removes the same edge.
func (s *Store) UnlinkTickets(ctx context.Context, from, to int64, linkType string) error {
	if err := validateOneOf("link type", linkType, LinkTypes); err != nil {
		return err
	}
	if linkType == LinkRelates && from > to {
		from, to = to, from
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM ticket_links WHERE from_id = ? AND to_id = ? AND type = ?`, from, to, linkType)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no %s link from %s to %s", linkType, TicketKey(from), TicketKey(to))
	}
	if linkType == LinkBlocks {
		return s.rederiveTurn(ctx, to)
	}
	return nil
}

// Blocks returns the tickets this ticket blocks, oldest first.
func (s *Store) Blocks(ctx context.Context, id int64) ([]Ticket, error) {
	return s.ticketsForIDs(ctx,
		`SELECT to_id FROM ticket_links WHERE from_id = ? AND type = ? ORDER BY to_id`, id, LinkBlocks)
}

// BlockedBy returns the tickets that block this one, oldest first.
func (s *Store) BlockedBy(ctx context.Context, id int64) ([]Ticket, error) {
	return s.ticketsForIDs(ctx,
		`SELECT from_id FROM ticket_links WHERE to_id = ? AND type = ? ORDER BY from_id`, id, LinkBlocks)
}

// Relates returns the tickets related to this one in either direction, oldest
// first.
func (s *Store) Relates(ctx context.Context, id int64) ([]Ticket, error) {
	return s.ticketsForIDs(ctx,
		`SELECT CASE WHEN from_id = ? THEN to_id ELSE from_id END
		 FROM ticket_links WHERE type = ? AND (from_id = ? OR to_id = ?) ORDER BY 1`,
		id, LinkRelates, id, id)
}

// OpenBlockers returns the tickets that block this one and are not yet
// terminal. Workflow turns and the queue both read it.
func (s *Store) OpenBlockers(ctx context.Context, id int64) ([]Ticket, error) {
	blockers, err := s.BlockedBy(ctx, id)
	if err != nil {
		return nil, err
	}
	var open []Ticket
	for _, b := range blockers {
		if !b.Terminal() {
			open = append(open, b)
		}
	}
	return open, nil
}

func (s *Store) ticketsForIDs(ctx context.Context, query string, args ...any) ([]Ticket, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Ticket, 0, len(ids))
	for _, id := range ids {
		t, err := s.GetTicket(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}
