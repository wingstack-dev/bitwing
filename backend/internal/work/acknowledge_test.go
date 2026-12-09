package work

import (
	"context"
	"testing"
)

func boolp(b bool) *bool { return &b }

func TestUpdateTicketSetsAndClearsAcknowledgement(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	tk, _ := s.CreateTicket(ctx, Ticket{Title: "fresh work"})
	if tk.AcknowledgedAt != nil {
		t.Fatalf("AcknowledgedAt = %v, want nil on a fresh ticket", tk.AcknowledgedAt)
	}

	acked, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Ack: boolp(true)}, "ledger-owner")
	if err != nil {
		t.Fatalf("ack: %v", err)
	}
	if acked.AcknowledgedAt == nil {
		t.Fatal("AcknowledgedAt = nil, want a timestamp after acknowledging")
	}

	got, err := s.GetTicket(ctx, tk.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.AcknowledgedAt == nil || !got.AcknowledgedAt.Equal(*acked.AcknowledgedAt) {
		t.Fatalf("persisted AcknowledgedAt = %v, want %v", got.AcknowledgedAt, acked.AcknowledgedAt)
	}

	cleared, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Ack: boolp(false)}, "ledger-owner")
	if err != nil {
		t.Fatalf("clear ack: %v", err)
	}
	if cleared.AcknowledgedAt != nil {
		t.Fatalf("AcknowledgedAt = %v, want nil after clearing", cleared.AcknowledgedAt)
	}
}

func TestAcknowledgeDoneBulk(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	done := "done"
	unseen1, _ := s.CreateTicket(ctx, Ticket{Title: "done, not eyeballed"})
	unseen2, _ := s.CreateTicket(ctx, Ticket{Title: "also done, not eyeballed"})
	seen, _ := s.CreateTicket(ctx, Ticket{Title: "done and already acked"})
	open, _ := s.CreateTicket(ctx, Ticket{Title: "still in triage"})
	for _, id := range []int64{unseen1.ID, unseen2.ID, seen.ID} {
		if _, err := s.UpdateTicket(ctx, id, TicketUpdate{Status: &done}, "ledger-owner"); err != nil {
			t.Fatalf("move to done: %v", err)
		}
	}
	if _, err := s.UpdateTicket(ctx, seen.ID, TicketUpdate{Ack: boolp(true)}, "ledger-owner"); err != nil {
		t.Fatalf("pre-ack: %v", err)
	}

	n, err := s.AcknowledgeDone(ctx, nil)
	if err != nil {
		t.Fatalf("acknowledge all: %v", err)
	}
	if n != 2 {
		t.Fatalf("acknowledged = %d, want 2 (the done-but-unacked pair)", n)
	}
	for _, id := range []int64{unseen1.ID, unseen2.ID} {
		got, err := s.GetTicket(ctx, id)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.AcknowledgedAt == nil {
			t.Errorf("%s AcknowledgedAt = nil, want a timestamp", got.Key)
		}
	}
	if got, _ := s.GetTicket(ctx, open.ID); got.AcknowledgedAt != nil {
		t.Errorf("non-done ticket %s was acknowledged by the sweep", got.Key)
	}

	if n, err = s.AcknowledgeDone(ctx, nil); err != nil || n != 0 {
		t.Fatalf("second sweep = (%d, %v), want (0, nil)", n, err)
	}
}

func TestAcknowledgeDoneByIDs(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	done := "done"
	a, _ := s.CreateTicket(ctx, Ticket{Title: "named and done"})
	b, _ := s.CreateTicket(ctx, Ticket{Title: "done but not named"})
	c, _ := s.CreateTicket(ctx, Ticket{Title: "named but not done"})
	for _, id := range []int64{a.ID, b.ID} {
		if _, err := s.UpdateTicket(ctx, id, TicketUpdate{Status: &done}, "ledger-owner"); err != nil {
			t.Fatalf("move to done: %v", err)
		}
	}

	n, err := s.AcknowledgeDone(ctx, []int64{a.ID, c.ID})
	if err != nil {
		t.Fatalf("acknowledge by ids: %v", err)
	}
	if n != 1 {
		t.Fatalf("acknowledged = %d, want 1 (only the named done ticket)", n)
	}
	if got, _ := s.GetTicket(ctx, a.ID); got.AcknowledgedAt == nil {
		t.Errorf("%s AcknowledgedAt = nil, want a timestamp", got.Key)
	}
	if got, _ := s.GetTicket(ctx, b.ID); got.AcknowledgedAt != nil {
		t.Errorf("unnamed ticket %s was acknowledged", got.Key)
	}
	if got, _ := s.GetTicket(ctx, c.ID); got.AcknowledgedAt != nil {
		t.Errorf("non-done ticket %s was acknowledged", got.Key)
	}

	if n, err = s.AcknowledgeDone(ctx, []int64{a.ID, c.ID}); err != nil || n != 0 {
		t.Fatalf("second call = (%d, %v), want (0, nil)", n, err)
	}
}

func TestListTicketsAcknowledgedFilter(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	seen, _ := s.CreateTicket(ctx, Ticket{Title: "human looked at it"})
	if _, err := s.UpdateTicket(ctx, seen.ID, TicketUpdate{Ack: boolp(true)}, "ledger-owner"); err != nil {
		t.Fatalf("ack: %v", err)
	}
	unseen, _ := s.CreateTicket(ctx, Ticket{Title: "not yet eyeballed"})

	ackd, err := s.ListTickets(ctx, TicketFilter{Acknowledged: boolp(true)})
	if err != nil {
		t.Fatalf("list acknowledged: %v", err)
	}
	if !onlyKeys(ackd, seen.Key) {
		t.Errorf("acknowledged filter = %v, want only %s", keys(ackd), seen.Key)
	}

	unackd, err := s.ListTickets(ctx, TicketFilter{Acknowledged: boolp(false)})
	if err != nil {
		t.Fatalf("list unacknowledged: %v", err)
	}
	if !onlyKeys(unackd, unseen.Key) {
		t.Errorf("unacknowledged filter = %v, want only %s", keys(unackd), unseen.Key)
	}
}
