package work

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// Entering active work snapshots matching repository contracts atomically;
// entering done refuses while any required stage lacks a disposition.
func (s *Store) commitLedgerTransition(ctx context.Context, id int64, prev, target, event, actor, authorizedBy string) error {
	if target != prev && (target == StatusInFlight || target == StatusDone) {
		conn, err := s.beginWriteConn(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		committed := false
		defer func() {
			if !committed {
				_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
			}
		}()

		var ticket Ticket
		if target == StatusInFlight {
			ticket, err = deliveryTicketSnapshotWith(ctx, conn, id)
			if err != nil {
				return err
			}
		}
		if target == StatusDone {
			missing, err := deliveryCompletionBlockersWith(ctx, conn, id)
			if err != nil {
				return err
			}
			if len(missing) > 0 {
				return fmt.Errorf("%s is %w: %s", TicketKey(id), ErrDeliveryDispositions, strings.Join(missing, ", "))
			}
		}
		if _, err := s.writeLedgerTransition(ctx, conn, id, prev, target, event, actor, authorizedBy); err != nil {
			return err
		}
		if target == StatusInFlight {
			if _, err := activateDeliveryContractsWith(ctx, conn, ticket); err != nil {
				return fmt.Errorf("activate delivery contracts for %s: %w", ticket.Key, err)
			}
		}
		if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
			return err
		}
		committed = true
		if err := conn.Close(); err != nil {
			return err
		}
		return s.afterLedgerTransition(ctx, id, target)
	}
	if _, err := s.writeLedgerTransition(ctx, s.db, id, prev, target, event, actor, authorizedBy); err != nil {
		return err
	}
	return s.afterLedgerTransition(ctx, id, target)
}

// Terminal work releases its dependents; live work is reseated on the turn its
// new stage carries. The reseat is unconditional because the write inside the
// transaction clears the turn, and a blank turn on live work reads as "nobody is
// waiting on this".
func (s *Store) afterLedgerTransition(ctx context.Context, id int64, target string) error {
	if target == StatusDone || target == StatusCancelled {
		return s.releaseDependents(ctx, id)
	}
	return s.rederiveTurn(ctx, id)
}

type ledgerTransitionWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (s *Store) writeLedgerTransition(ctx context.Context, writer ledgerTransitionWriter, id int64, prev, target, event, actor, authorizedBy string) (bool, error) {
	if target == prev {
		return false, nil
	}
	res, err := writer.ExecContext(ctx,
		`UPDATE tickets SET status = ?, workflow_state = ?, turn = '', updated_at = ? WHERE id = ? AND status = ?`,
		target, target, now(), id, prev)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, fmt.Errorf("ticket %s status changed while moving from %s to %s", TicketKey(id), prev, target)
	}
	if event != "" {
		if err := recordEventWith(ctx, writer, id, event, prev, target, actor, authorizedBy); err != nil {
			return false, err
		}
	}
	return true, nil
}
