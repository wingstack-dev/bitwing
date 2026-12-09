package work

import (
	"context"
	"database/sql"
	"fmt"
)

// RerankSpec names where RerankTicket places a ticket. Exactly one placement is
// selected and the zero value is invalid.
type RerankSpec struct {
	At     int // absolute 1-based position; used when > 0
	Top    bool
	Bottom bool
	Before bool
	After  bool
	Ref    int64 // the ticket id Before/After is relative to
}

// RerankTicket places a ticket in the ranked queue and renumbers the whole band
// 1..n so positions stay dense and unique. A triage ticket is promoted to ready
// as it is ranked. Only pending-action tickets can be ranked.
func (s *Store) RerankTicket(ctx context.Context, id int64, spec RerankSpec, actor string) (Ticket, error) {
	cur, err := s.GetTicket(ctx, id)
	if err != nil {
		return Ticket{}, err
	}
	if cur.Status != StatusTriage && !isPendingAction(cur.Status) {
		return Ticket{}, fmt.Errorf("only pending-action tickets (ready, in_flight) can be ranked; %s is %s", cur.Key, cur.Status)
	}
	if (spec.Before || spec.After) && spec.Ref == id {
		return Ticket{}, fmt.Errorf("cannot rank %s relative to itself", cur.Key)
	}

	others, err := s.rankedBandExcluding(ctx, id)
	if err != nil {
		return Ticket{}, err
	}
	pos, err := s.resolveRerankPos(ctx, spec, others)
	if err != nil {
		return Ticket{}, err
	}

	// safety: promoted before it takes a position, so ordering and readying are one action.
	if cur.Status == StatusTriage {
		ready := StatusReady
		if _, err := s.UpdateTicket(ctx, id, TicketUpdate{Status: &ready}, actor); err != nil {
			return Ticket{}, err
		}
		cur.Status = StatusReady
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return Ticket{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// perf: only rows whose rank actually moves are written, so a rerank that
	// shifts no neighbor touches no neighbor.
	for i, o := range others {
		newRank := i + 1
		if newRank >= pos {
			newRank = i + 2
		}
		if newRank == o.rank {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tickets SET rank = ? WHERE id = ?`, newRank, o.id); err != nil {
			return Ticket{}, err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE tickets SET rank = ?, updated_at = ? WHERE id = ?`, pos, now(), id); err != nil {
		return Ticket{}, err
	}
	if err := tx.Commit(); err != nil {
		return Ticket{}, err
	}
	return s.GetTicket(ctx, id)
}

type rankedEntry struct {
	id   int64
	rank int
}

// rankedBandExcluding returns the ranked pending-action tickets other than id,
// in queue order.
func (s *Store) rankedBandExcluding(ctx context.Context, id int64) ([]rankedEntry, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, rank FROM tickets
		 WHERE status IN (?, ?) AND rank IS NOT NULL AND id != ?
		 ORDER BY rank, id`,
		StatusReady, StatusInFlight, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []rankedEntry
	for rows.Next() {
		var e rankedEntry
		var r sql.NullInt64
		if err := rows.Scan(&e.id, &r); err != nil {
			return nil, err
		}
		e.rank = int(r.Int64)
		out = append(out, e)
	}
	return out, rows.Err()
}

// resolveRerankPos turns a RerankSpec into a 1-based insertion position among a
// band of m others, clamped to [1, m+1].
func (s *Store) resolveRerankPos(ctx context.Context, spec RerankSpec, others []rankedEntry) (int, error) {
	m := len(others)
	switch {
	case spec.Top:
		return 1, nil
	case spec.Bottom:
		return m + 1, nil
	case spec.Before, spec.After:
		j := -1
		for i, o := range others {
			if o.id == spec.Ref {
				j = i
				break
			}
		}
		if j < 0 {
			ref, err := s.GetTicket(ctx, spec.Ref)
			if err != nil {
				return 0, err
			}
			return 0, fmt.Errorf("%s is not in the ranked queue (it is %s); rank it first", ref.Key, ref.Status)
		}
		if spec.Before {
			return j + 1, nil
		}
		return j + 2, nil
	default:
		return min(max(spec.At, 1), m+1), nil
	}
}
