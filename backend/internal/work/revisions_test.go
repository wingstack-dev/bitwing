package work

import (
	"context"
	"testing"
)

func TestTicketRevisions(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	tk, _ := s.CreateTicket(ctx, Ticket{Title: "first title", Body: "first body"})

	body2 := "second body"
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Body: &body2}, "tester"); err != nil {
		t.Fatalf("update body: %v", err)
	}
	revs, err := s.ListRevisions(ctx, "ticket", tk.Key)
	if err != nil {
		t.Fatalf("list revisions: %v", err)
	}
	if len(revs) != 1 || revs[0].Field != "body" || revs[0].Value != "first body" {
		t.Fatalf("revisions = %+v, want one body snapshot of the first value", revs)
	}

	body3 := "third body"
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Body: &body3}, "tester"); err != nil {
		t.Fatalf("update body again: %v", err)
	}
	revs, _ = s.ListRevisions(ctx, "ticket", tk.Key)
	if len(revs) != 1 {
		t.Errorf("rapid edits = %d revisions, want 1 (coalesced)", len(revs))
	}

	got, err := s.GetRevision(ctx, revs[0].ID)
	if err != nil || got.Value != "first body" {
		t.Errorf("GetRevision = %+v, %v", got, err)
	}
	if _, err := s.GetRevision(ctx, 999); err == nil {
		t.Error("expected error for missing revision")
	}

	same := "third body"
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Body: &same}, "tester"); err != nil {
		t.Fatalf("no-op update: %v", err)
	}
	revs, _ = s.ListRevisions(ctx, "ticket", tk.Key)
	if len(revs) != 1 {
		t.Errorf("no-op update created a revision, have %d", len(revs))
	}

	blank, _ := s.CreateTicket(ctx, Ticket{Title: "no body yet"})
	body := "first content"
	if _, err := s.UpdateTicket(ctx, blank.ID, TicketUpdate{Body: &body}, "tester"); err != nil {
		t.Fatalf("set first body: %v", err)
	}
	revs, _ = s.ListRevisions(ctx, "ticket", blank.Key)
	if len(revs) != 0 {
		t.Errorf("filling an empty body created %d revisions, want 0", len(revs))
	}
}

func TestTicketCarriesGroupKey(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	g, err := s.CreateGroup(ctx, Group{Title: "release one"})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "grouped work"})
	if tk.Group != "" {
		t.Errorf("new ticket group = %q, want empty", tk.Group)
	}

	if err := s.AddTicketToGroup(ctx, g.ID, tk.ID, "tester"); err != nil {
		t.Fatalf("add to group: %v", err)
	}
	got, _ := s.GetTicket(ctx, tk.ID)
	if got.Group != g.Key {
		t.Errorf("group = %q, want %q", got.Group, g.Key)
	}

	if err := s.RemoveTicketFromGroup(ctx, tk.ID, "tester"); err != nil {
		t.Fatalf("remove from group: %v", err)
	}
	got, _ = s.GetTicket(ctx, tk.ID)
	if got.Group != "" {
		t.Errorf("group after removal = %q, want empty", got.Group)
	}
}
