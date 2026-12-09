package work

import (
	"context"
	"database/sql"
	"fmt"
)

type eventWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func recordEventWith(ctx context.Context, writer eventWriter, ticketID int64, kind, from, to, actor, authorizedBy string) error {
	if _, err := writer.ExecContext(ctx,
		`INSERT INTO ticket_events (ticket_id, kind, from_value, to_value, actor, authorized_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ticketID, kind, from, to, actor, authorizedBy, now()); err != nil {
		return fmt.Errorf("record ticket event: %w", err)
	}
	return nil
}

func (s *Store) ListTicketEvents(ctx context.Context, ticketID int64) ([]TicketEvent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, kind, from_value, to_value, actor, authorized_by, created_at
		 FROM ticket_events WHERE ticket_id = ? AND kind IN (?, ?, ?, ?, ?) ORDER BY id ASC`,
		ticketID, EventStatus, EventGroup, EventTurn, EventWorkflow, EventSnooze)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var events []TicketEvent
	for rows.Next() {
		event := TicketEvent{TicketKey: TicketKey(ticketID)}
		var created string
		if err := rows.Scan(&event.ID, &event.Kind, &event.From, &event.To, &event.Actor, &event.AuthorizedBy, &created); err != nil {
			return nil, err
		}
		event.CreatedAt = parseTime(created)
		events = append(events, event)
	}
	return events, rows.Err()
}
