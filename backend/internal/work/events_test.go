package work

import (
	"context"
	"testing"
)

func TestUpdateTicketRecordsStatusEvent(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "work"})

	ready := StatusReady
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Status: &ready}, "agent-birch"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Status: &ready}, "agent-birch"); err != nil {
		t.Fatalf("noop update: %v", err)
	}
	events, _ := s.ListTicketEvents(ctx, tk.ID)
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1 status event", len(events))
	}
	e := events[0]
	if e.Kind != EventStatus || e.From != StatusTriage || e.To != StatusReady || e.Actor != "agent-birch" {
		t.Errorf("event = %+v, want status triage->ready by agent-birch", e)
	}
}

func TestDelegatedOwnerMoveRecordsAuthorizedBy(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "owner decision"})

	cancelled := StatusCancelled
	human := "ledger-owner (session 4656)"
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Status: &cancelled, AuthorizedBy: human}, "agent-cedar"); err != nil {
		t.Fatalf("delegated move: %v", err)
	}
	events, _ := s.ListTicketEvents(ctx, tk.ID)
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1 status event", len(events))
	}
	e := events[0]
	if e.Actor != "agent-cedar" {
		t.Errorf("actor (executed_by) = %q, want agent-cedar", e.Actor)
	}
	if e.AuthorizedBy != human {
		t.Errorf("authorized_by = %q, want %q", e.AuthorizedBy, human)
	}
}

func TestSelfAuthorizedMoveLeavesAuthorizedByEmpty(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "work"})

	ready := StatusReady
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Status: &ready}, "agent-birch"); err != nil {
		t.Fatalf("update: %v", err)
	}
	events, _ := s.ListTicketEvents(ctx, tk.ID)
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if events[0].AuthorizedBy != "" {
		t.Errorf("authorized_by = %q, want empty for a self-authorized move", events[0].AuthorizedBy)
	}
}
