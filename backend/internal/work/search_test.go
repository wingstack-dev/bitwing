package work

import (
	"context"
	"testing"
)

func TestSearchMatchesTicketsOnly(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.CreateTicket(ctx, Ticket{Title: "fix deploy race"}); err != nil {
		t.Fatalf("ticket: %v", err)
	}
	if _, err := s.CreateTicket(ctx, Ticket{Title: "unrelated work"}); err != nil {
		t.Fatalf("ticket: %v", err)
	}

	results, err := s.Search(ctx, "deploy")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results.Tickets) != 1 || results.Tickets[0].Title != "fix deploy race" {
		t.Errorf("search = %+v, want the one matching ticket", results.Tickets)
	}
}
