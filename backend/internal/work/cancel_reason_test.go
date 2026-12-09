package work

import (
	"context"
	"strings"
	"testing"
)

func TestCancelReasonPersists(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "obsolete work"})

	cancelled := StatusCancelled
	reason := "the daemon it patched is gone"
	got, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Status: &cancelled, Cancel: &reason}, "sweep")
	if err != nil {
		t.Fatalf("cancel with a reason: %v", err)
	}
	if got.CancelReason != reason {
		t.Errorf("cancel_reason = %q, want %q", got.CancelReason, reason)
	}
	reread, err := s.GetTicket(ctx, tk.ID)
	if err != nil {
		t.Fatalf("reread: %v", err)
	}
	if reread.CancelReason != reason {
		t.Errorf("reread cancel_reason = %q, want %q", reread.CancelReason, reason)
	}
}

func TestCancelReasonRejectedOutsideCancelled(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "live work"})

	ready := StatusReady
	reason := "not a cancellation"
	_, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Status: &ready, Cancel: &reason}, "sweep")
	if err == nil {
		t.Fatal("a reason was accepted on a ticket that is not cancelled")
	}
	if !strings.Contains(err.Error(), "cancelled") {
		t.Errorf("error = %v, want it to name the cancelled requirement", err)
	}
}

func TestBlankReasonIsRefusedRatherThanErasingTheRecord(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "obsolete work"})

	cancelled := StatusCancelled
	reason := "the daemon it patched is gone"
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Status: &cancelled, Cancel: &reason}, "sweep"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	blank := ""
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Cancel: &blank}, "sweep"); err == nil {
		t.Fatal("a blank reason was accepted on a cancelled ticket")
	}
	reread, err := s.GetTicket(ctx, tk.ID)
	if err != nil {
		t.Fatalf("reread: %v", err)
	}
	if reread.CancelReason != reason {
		t.Errorf("cancel_reason = %q, want the record left intact", reread.CancelReason)
	}
}

// Two explanations that disagree is worse than one: the survivor key is the
// duplicate's whole story, so an earlier cancel's reason goes with it.
func TestClosingAsADuplicateClearsAnEarlierCancelReason(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	survivor, _ := s.CreateTicket(ctx, Ticket{Title: "survivor"})
	dup, _ := s.CreateTicket(ctx, Ticket{Title: "dup"})

	cancelled := StatusCancelled
	reason := "the daemon it patched is gone"
	if _, err := s.UpdateTicket(ctx, dup.ID, TicketUpdate{Status: &cancelled, Cancel: &reason}, "sweep"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	closed, err := s.CloseAsDuplicate(ctx, dup.ID, survivor.ID, "sweep")
	if err != nil {
		t.Fatalf("close as duplicate: %v", err)
	}
	if closed.CancelReason != "" {
		t.Errorf("cancel_reason = %q, want it cleared so it cannot contradict the redirect", closed.CancelReason)
	}
	if closed.DuplicateOf != TicketKey(survivor.ID) {
		t.Errorf("duplicate_of = %q, want the survivor", closed.DuplicateOf)
	}
}

func TestReopeningClearsCancelReason(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "revived work"})

	cancelled := StatusCancelled
	reason := "superseded"
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Status: &cancelled, Cancel: &reason}, "sweep"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	ready := StatusReady
	revived, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Status: &ready}, "sweep")
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if revived.CancelReason != "" {
		t.Errorf("cancel_reason = %q, want it cleared when the ticket leaves cancelled", revived.CancelReason)
	}
}
