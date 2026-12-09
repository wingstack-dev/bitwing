package work

import (
	"context"
	"strings"
	"testing"
)

func readyBand(t *testing.T, s *Store, ctx context.Context, n int) []Ticket {
	t.Helper()
	out := make([]Ticket, 0, n)
	for range n {
		tk, err := s.CreateTicket(ctx, Ticket{Title: "band", Status: StatusReady})
		if err != nil {
			t.Fatalf("create ticket: %v", err)
		}
		if _, err := s.RerankTicket(ctx, tk.ID, RerankSpec{Bottom: true}, "agent-cedar"); err != nil {
			t.Fatalf("rank bottom: %v", err)
		}
		out = append(out, tk)
	}
	return out
}

func rankOf(t *testing.T, s *Store, ctx context.Context, id int64) int {
	t.Helper()
	tk, err := s.GetTicket(ctx, id)
	if err != nil {
		t.Fatalf("get ticket: %v", err)
	}
	if tk.Rank == nil {
		t.Fatalf("%s has no rank", tk.Key)
	}
	return *tk.Rank
}

func TestRerankBottomAppendsDensely(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	band := readyBand(t, s, ctx, 3)
	for i, tk := range band {
		if got := rankOf(t, s, ctx, tk.ID); got != i+1 {
			t.Errorf("%s rank = %d, want %d", tk.Key, got, i+1)
		}
	}
}

func TestRerankInsertShiftsOccupantsDown(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	band := readyBand(t, s, ctx, 3)
	newcomer, _ := s.CreateTicket(ctx, Ticket{Title: "insert", Status: StatusReady})

	inserted, err := s.RerankTicket(ctx, newcomer.ID, RerankSpec{At: 2}, "agent-cedar")
	if err != nil {
		t.Fatalf("insert at 2: %v", err)
	}
	if inserted.Rank == nil || *inserted.Rank != 2 {
		t.Fatalf("newcomer rank = %v, want 2", inserted.Rank)
	}
	want := []int{1, 3, 4}
	for i, tk := range band {
		if got := rankOf(t, s, ctx, tk.ID); got != want[i] {
			t.Errorf("%s rank = %d, want %d", tk.Key, got, want[i])
		}
	}
}

func TestRerankTopMovesToFront(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	band := readyBand(t, s, ctx, 3)

	if _, err := s.RerankTicket(ctx, band[2].ID, RerankSpec{Top: true}, "agent-cedar"); err != nil {
		t.Fatalf("rank top: %v", err)
	}
	if got := rankOf(t, s, ctx, band[2].ID); got != 1 {
		t.Errorf("moved ticket rank = %d, want 1", got)
	}
	if got := rankOf(t, s, ctx, band[0].ID); got != 2 {
		t.Errorf("prior head rank = %d, want 2", got)
	}
	if got := rankOf(t, s, ctx, band[1].ID); got != 3 {
		t.Errorf("middle rank = %d, want 3", got)
	}
}

func TestRerankBeforeLandsAheadOfRef(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	band := readyBand(t, s, ctx, 4)

	if _, err := s.RerankTicket(ctx, band[3].ID, RerankSpec{Before: true, Ref: band[1].ID}, "agent-cedar"); err != nil {
		t.Fatalf("rank before: %v", err)
	}
	moved := rankOf(t, s, ctx, band[3].ID)
	ref := rankOf(t, s, ctx, band[1].ID)
	if moved != ref-1 {
		t.Errorf("moved rank %d is not immediately before ref rank %d", moved, ref)
	}
}

func TestRerankAfterLandsBehindRef(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	band := readyBand(t, s, ctx, 4)

	if _, err := s.RerankTicket(ctx, band[0].ID, RerankSpec{After: true, Ref: band[2].ID}, "agent-cedar"); err != nil {
		t.Fatalf("rank after: %v", err)
	}
	moved := rankOf(t, s, ctx, band[0].ID)
	ref := rankOf(t, s, ctx, band[2].ID)
	if moved != ref+1 {
		t.Errorf("moved rank %d is not immediately after ref rank %d", moved, ref)
	}
}

func TestRerankClampsAbsolutePosition(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	readyBand(t, s, ctx, 2)
	tail, _ := s.CreateTicket(ctx, Ticket{Title: "tail", Status: StatusReady})

	inserted, err := s.RerankTicket(ctx, tail.ID, RerankSpec{At: 99}, "agent-cedar")
	if err != nil {
		t.Fatalf("insert past the end: %v", err)
	}
	if inserted.Rank == nil || *inserted.Rank != 3 {
		t.Fatalf("rank = %v, want 3 (clamped to the tail)", inserted.Rank)
	}
}

func TestRerankPromotesTriageToReady(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "inbox"})

	ranked, err := s.RerankTicket(ctx, tk.ID, RerankSpec{Top: true}, "agent-cedar")
	if err != nil {
		t.Fatalf("rank triage: %v", err)
	}
	if ranked.Status != StatusReady {
		t.Errorf("status = %s, want ready", ranked.Status)
	}
	if ranked.Rank == nil || *ranked.Rank != 1 {
		t.Errorf("rank = %v, want 1", ranked.Rank)
	}
}

func TestRerankRejectedOutsidePendingBand(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "done", Status: StatusDone})
	if _, err := s.RerankTicket(ctx, tk.ID, RerankSpec{Top: true}, "agent-cedar"); err == nil {
		t.Fatal("ranking a done ticket should error")
	} else if !strings.Contains(err.Error(), "pending-action") {
		t.Fatalf("error = %q, want it to name the pending-action rule", err)
	}
}

func TestRerankRelativeToUnrankedRefErrors(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	readyBand(t, s, ctx, 1)
	mover, _ := s.CreateTicket(ctx, Ticket{Title: "mover", Status: StatusReady})
	unranked, _ := s.CreateTicket(ctx, Ticket{Title: "unranked", Status: StatusReady})

	if _, err := s.RerankTicket(ctx, mover.ID, RerankSpec{Before: true, Ref: unranked.ID}, "agent-cedar"); err == nil {
		t.Fatal("ranking before an unranked ticket should error")
	} else if !strings.Contains(err.Error(), "not in the ranked queue") {
		t.Fatalf("error = %q, want it to name the missing rank", err)
	}
}

func TestRerankRelativeToSelfErrors(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	band := readyBand(t, s, ctx, 2)

	if _, err := s.RerankTicket(ctx, band[0].ID, RerankSpec{After: true, Ref: band[0].ID}, "agent-cedar"); err == nil {
		t.Fatal("ranking relative to itself should error")
	} else if !strings.Contains(err.Error(), "relative to itself") {
		t.Fatalf("error = %q, want it to name the self reference", err)
	}
}
