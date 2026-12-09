package work

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Delivery statuses distinguish an active obligation from one explicitly dropped.
const (
	DeliveryPending   = "pending"
	DeliveryWithdrawn = "withdrawn"
)

// Delivery records work a ticket owes in another repository or why that
// obligation was withdrawn.
type Delivery struct {
	ID              int64  `json:"id"`
	TicketKey       string `json:"ticket"`
	Repo            string `json:"repo"`
	Status          string `json:"status"`
	Note            string `json:"note,omitempty"`
	DeclaredBy      string `json:"declared_by,omitempty"`
	WithdrawnReason string `json:"withdrawn_reason,omitempty"`

	CreatedAt time.Time `json:"created_at"`
}

// DeclareDelivery records that a ticket owes work to repo and returns the
// delivery. It is idempotent, and re-declaring a withdrawn obligation makes it
// pending again.
func (s *Store) DeclareDelivery(ctx context.Context, ticketID int64, repo, declaredBy, note string) (Delivery, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return Delivery{}, errors.New("a delivery needs the repo it goes to")
	}
	conn, err := s.beginWriteConn(ctx)
	if err != nil {
		return Delivery{}, err
	}
	defer func() { _ = conn.Close() }()
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()
	ticket, err := deliveryTicketSnapshotWith(ctx, conn, ticketID)
	if err != nil {
		return Delivery{}, err
	}
	delivery, err := declareDeliveryWith(ctx, conn, ticketID, repo, declaredBy, note)
	if err != nil {
		return Delivery{}, err
	}
	if ticket.Status != StatusCancelled {
		if _, _, err := activateDeliveryContractWith(ctx, conn, ticket, repo); err != nil {
			return Delivery{}, fmt.Errorf("activate delivery contract for %s/%s: %w", ticket.Key, repo, err)
		}
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return Delivery{}, err
	}
	committed = true
	if err := conn.Close(); err != nil {
		return Delivery{}, err
	}
	return delivery, nil
}

func declareDeliveryWith(ctx context.Context, w deliveryWriter, ticketID int64, repo, declaredBy, note string) (Delivery, error) {
	if existing, ok, err := deliveryForWith(ctx, w, ticketID, repo); err != nil {
		return Delivery{}, err
	} else if ok {
		if existing.Status != DeliveryWithdrawn {
			return existing, nil
		}
		rearmed, err := rearmDeliveryWith(ctx, w, ticketID, repo, existing, note)
		if err != nil {
			return Delivery{}, err
		}
		return rearmed, nil
	}
	if declaredBy == "" {
		declaredBy = "unknown"
	}
	if _, err := w.ExecContext(ctx,
		`INSERT INTO ticket_deliveries (ticket_id, repo, status, note, declared_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		ticketID, repo, DeliveryPending, note, declaredBy, now()); err != nil {
		return Delivery{}, err
	}
	d, _, err := deliveryForWith(ctx, w, ticketID, repo)
	return d, err
}

func rearmDeliveryWith(ctx context.Context, w deliveryWriter, ticketID int64, repo string, d Delivery, note string) (Delivery, error) {
	if note == "" {
		note = d.Note
	}
	if _, err := w.ExecContext(ctx,
		`UPDATE ticket_deliveries SET status = ?, note = ?, withdrawn_reason = '' WHERE id = ?`,
		DeliveryPending, note, d.ID); err != nil {
		return Delivery{}, err
	}
	out, _, err := deliveryForWith(ctx, w, ticketID, repo)
	return out, err
}

// WithdrawDelivery clears a ticket's pending delivery to repo, recording why it
// is no longer owed. Withdrawing twice keeps the first reason.
func (s *Store) WithdrawDelivery(ctx context.Context, ticketID int64, repo, reason string) (Delivery, error) {
	repo = strings.TrimSpace(repo)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Delivery{}, errors.New("a reason for withdrawing the delivery is required")
	}
	d, ok, err := s.deliveryFor(ctx, ticketID, repo)
	if err != nil {
		return Delivery{}, err
	}
	if !ok {
		return Delivery{}, fmt.Errorf("%s has no delivery declared to %s", TicketKey(ticketID), repo)
	}
	switch d.Status {
	case DeliveryWithdrawn:
		return d, nil
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE ticket_deliveries SET status = ?, withdrawn_reason = ? WHERE id = ?`,
		DeliveryWithdrawn, reason, d.ID); err != nil {
		return Delivery{}, err
	}
	out, _, err := s.deliveryFor(ctx, ticketID, repo)
	return out, err
}

// ListDeliveries returns a ticket's deliveries, oldest first.
func (s *Store) ListDeliveries(ctx context.Context, ticketID int64) ([]Delivery, error) {
	rows, err := s.db.QueryContext(ctx, deliverySelect+` WHERE ticket_id = ? ORDER BY id ASC`, ticketID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanDeliveries(rows)
}

const deliverySelect = `SELECT id, ticket_id, repo, status, note, declared_by, withdrawn_reason, created_at
	 FROM ticket_deliveries`

func (s *Store) deliveryFor(ctx context.Context, ticketID int64, repo string) (Delivery, bool, error) {
	return deliveryForWith(ctx, s.db, ticketID, repo)
}

func deliveryForWith(ctx context.Context, q deliveryQueryer, ticketID int64, repo string) (Delivery, bool, error) {
	row := q.QueryRowContext(ctx, deliverySelect+` WHERE ticket_id = ? AND repo = ?`, ticketID, repo)
	d, err := scanDelivery(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Delivery{}, false, nil
	}
	if err != nil {
		return Delivery{}, false, err
	}
	return d, true, nil
}

func scanDeliveries(rows *sql.Rows) ([]Delivery, error) {
	out := make([]Delivery, 0)
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func scanDelivery(row rowScanner) (Delivery, error) {
	var d Delivery
	var ticketID int64
	var created string
	if err := row.Scan(&d.ID, &ticketID, &d.Repo, &d.Status, &d.Note,
		&d.DeclaredBy, &d.WithdrawnReason, &created); err != nil {
		return Delivery{}, err
	}
	d.TicketKey = TicketKey(ticketID)
	d.CreatedAt = parseTime(created)
	return d, nil
}

// DeliveryLine renders a delivery for a one-line listing.
func DeliveryLine(d Delivery) string {
	if d.WithdrawnReason != "" {
		return fmt.Sprintf("%s [%s] %s: %s", d.TicketKey, d.Status, d.Repo, d.WithdrawnReason)
	}
	return fmt.Sprintf("%s [%s] %s", d.TicketKey, d.Status, d.Repo)
}
