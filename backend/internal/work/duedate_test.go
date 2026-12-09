package work

import (
	"context"
	"testing"
	"time"
)

func TestParseDueDate(t *testing.T) {
	got, err := ParseDueDate(" 2026-01-31 ")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("parsed = %s, want %s", got, want)
	}
	if _, err := ParseDueDate("31/01/2026"); err == nil {
		t.Error("expected an error for a non-plain-date input")
	}
}

func TestCreateTicketPersistsDueDate(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	due := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	created, err := s.CreateTicket(ctx, Ticket{Title: "with a deadline", DueAt: &due})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := s.GetTicket(ctx, created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.DueAt == nil || !got.DueAt.Equal(due) {
		t.Fatalf("DueAt = %v, want %s", got.DueAt, due)
	}
}

func TestUpdateTicketSetsAndClearsDueDate(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	tk, _ := s.CreateTicket(ctx, Ticket{Title: "no date yet"})
	if tk.DueAt != nil {
		t.Fatalf("DueAt = %v, want nil on a fresh ticket", tk.DueAt)
	}

	set, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Due: strp("2026-02-14")}, "agent-birch")
	if err != nil {
		t.Fatalf("set due: %v", err)
	}
	want := time.Date(2026, 2, 14, 0, 0, 0, 0, time.UTC)
	if set.DueAt == nil || !set.DueAt.Equal(want) {
		t.Fatalf("DueAt = %v, want %s", set.DueAt, want)
	}

	cleared, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Due: strp("")}, "agent-birch")
	if err != nil {
		t.Fatalf("clear due: %v", err)
	}
	if cleared.DueAt != nil {
		t.Fatalf("DueAt = %v, want nil after clearing", cleared.DueAt)
	}
}

func TestUpdateTicketRejectsBadDueDate(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	tk, _ := s.CreateTicket(ctx, Ticket{Title: "guard the input"})
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Due: strp("next tuesday")}, "agent-birch"); err == nil {
		t.Fatal("expected an error for an invalid due date")
	}
}

func TestListTicketsDueFilters(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	today := time.Now().UTC()
	mk := func(title string, days int) Ticket {
		due := today.AddDate(0, 0, days)
		tk, err := s.CreateTicket(ctx, Ticket{Title: title, DueAt: &due})
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return tk
	}
	past := mk("overdue", -2)
	soon := mk("due in three days", 3)
	far := mk("due next month", 30)
	none, _ := s.CreateTicket(ctx, Ticket{Title: "no due date"})

	overdue, err := s.ListTickets(ctx, TicketFilter{Overdue: true})
	if err != nil {
		t.Fatalf("list overdue: %v", err)
	}
	if !onlyKeys(overdue, past.Key) {
		t.Errorf("overdue filter = %v, want only %s", keys(overdue), past.Key)
	}

	within := 7
	due7, err := s.ListTickets(ctx, TicketFilter{DueWithin: &within})
	if err != nil {
		t.Fatalf("list due-within: %v", err)
	}
	if !onlyKeys(due7, past.Key, soon.Key) {
		t.Errorf("due-within 7 = %v, want %s and %s", keys(due7), past.Key, soon.Key)
	}
	_ = far
	_ = none
}

// onlyKeys is order-insensitive.
func onlyKeys(tickets []Ticket, want ...string) bool {
	if len(tickets) != len(want) {
		return false
	}
	have := map[string]bool{}
	for _, t := range tickets {
		have[t.Key] = true
	}
	for _, k := range want {
		if !have[k] {
			return false
		}
	}
	return true
}
