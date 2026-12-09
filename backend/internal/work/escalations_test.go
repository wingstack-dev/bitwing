package work

import (
	"context"
	"strings"
	"testing"
)

func newEscalationTicket(t *testing.T, s *Store) int64 {
	t.Helper()
	ticket, err := s.CreateTicket(context.Background(), Ticket{Title: "decision pending"})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	return ticket.ID
}

func TestEscalationLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	esc, err := s.RaiseEscalation(ctx, tid, "agent-birch", "ship behind a flag or block on legal?", "")
	if err != nil {
		t.Fatalf("raise: %v", err)
	}
	if esc.Status != EscalationOpen || esc.RaisedBy != "agent-birch" {
		t.Fatalf("unexpected escalation: %+v", esc)
	}
	if esc.TicketKey != TicketKey(tid) {
		t.Errorf("ticket key = %q, want %q", esc.TicketKey, TicketKey(tid))
	}

	open, ok, err := s.OpenEscalation(ctx, tid)
	if err != nil || !ok {
		t.Fatalf("open escalation: ok=%v err=%v", ok, err)
	}
	if open.ID != esc.ID {
		t.Errorf("open id = %d, want %d", open.ID, esc.ID)
	}

	resolved, err := s.ResolveEscalation(ctx, tid, "fizz", "ship behind a flag; legal signed off")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Status != EscalationResolved || resolved.ResolvedBy != "fizz" {
		t.Fatalf("unexpected resolved: %+v", resolved)
	}
	if resolved.ResolvedAt == nil {
		t.Error("resolved_at not set")
	}

	if _, ok, _ := s.OpenEscalation(ctx, tid); ok {
		t.Error("escalation still open after resolve")
	}
}

func TestEscalationResolveRecordsComment(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "which API version?", ""); err != nil {
		t.Fatalf("raise: %v", err)
	}
	if _, err := s.ResolveEscalation(ctx, tid, "fizz", "use v2"); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	comments, err := s.ListComments(ctx, tid)
	if err != nil {
		t.Fatalf("list comments: %v", err)
	}
	if len(comments) != 1 {
		t.Fatalf("comments = %d, want 1", len(comments))
	}
	if comments[0].Author != "fizz" {
		t.Errorf("comment author = %q, want fizz", comments[0].Author)
	}
}

func TestRaiseRefusesSecondOpenEscalation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "first question", ""); err != nil {
		t.Fatalf("first raise: %v", err)
	}
	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "second question", ""); err == nil {
		t.Error("expected error raising a second open escalation")
	}

	if _, err := s.ResolveEscalation(ctx, tid, "fizz", "answered"); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "new question", ""); err != nil {
		t.Errorf("raise after resolve: %v", err)
	}
}

func TestEscalationValidation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "  ", ""); err == nil {
		t.Error("expected error for blank question")
	}
	if _, err := s.RaiseEscalation(ctx, 9999, "agent-birch", "question", ""); err == nil {
		t.Error("expected error for missing ticket")
	}
	if _, err := s.ResolveEscalation(ctx, tid, "fizz", "answer"); err == nil {
		t.Error("expected error resolving with no open escalation")
	}
	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "real question", ""); err != nil {
		t.Fatalf("raise: %v", err)
	}
	if _, err := s.ResolveEscalation(ctx, tid, "fizz", "  "); err == nil {
		t.Error("expected error resolving with blank answer")
	}
}

func TestListOpenEscalations(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	t1 := newEscalationTicket(t, s)
	t2 := newEscalationTicket(t, s)
	t3 := newEscalationTicket(t, s)

	if _, err := s.RaiseEscalation(ctx, t1, "agent-birch", "q1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RaiseEscalation(ctx, t2, "agent-birch", "q2", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RaiseEscalation(ctx, t3, "agent-birch", "q3", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveEscalation(ctx, t3, "fizz", "done"); err != nil {
		t.Fatal(err)
	}

	open, err := s.ListOpenEscalations(ctx)
	if err != nil {
		t.Fatalf("list open: %v", err)
	}
	if len(open) != 2 {
		t.Fatalf("open count = %d, want 2", len(open))
	}
	if open[0].TicketKey != TicketKey(t1) {
		t.Errorf("oldest-first ordering broken: first = %s", open[0].TicketKey)
	}
}

func TestEscalatedFilter(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	t1 := newEscalationTicket(t, s)
	newEscalationTicket(t, s)

	if _, err := s.RaiseEscalation(ctx, t1, "agent-birch", "needs a call", ""); err != nil {
		t.Fatal(err)
	}

	got, err := s.ListTickets(ctx, TicketFilter{Escalated: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 1 || got[0].Key != TicketKey(t1) {
		t.Fatalf("escalated filter = %+v, want only %s", got, TicketKey(t1))
	}

	if _, err := s.ResolveEscalation(ctx, t1, "fizz", "made the call"); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListTickets(ctx, TicketFilter{Escalated: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("escalated filter after resolve = %d tickets, want 0", len(got))
	}
}

func TestEscalationsCascadeOnTicketDelete(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)
	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "q", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM tickets WHERE id = ?`, tid); err != nil {
		t.Fatalf("delete ticket: %v", err)
	}
	open, err := s.ListOpenEscalations(ctx)
	if err != nil {
		t.Fatalf("list open: %v", err)
	}
	if len(open) != 0 {
		t.Errorf("escalations survived ticket delete: %d", len(open))
	}
}

func TestRaiseWithoutAnAudienceSeatsTheOwner(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	esc, err := s.RaiseEscalation(ctx, tid, "agent-birch", "which way?", "")
	if err != nil {
		t.Fatalf("raise: %v", err)
	}
	if esc.Audience != AudienceOwner || esc.Level != 1 {
		t.Errorf("audience/level = %q/%d, want %q/1", esc.Audience, esc.Level, AudienceOwner)
	}
	ticket, err := s.GetTicket(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if ticket.Turn != TurnOwner {
		t.Errorf("turn = %q, want %q", ticket.Turn, TurnOwner)
	}
}

func TestRaiseWithANonOwnerAudienceSeatsTheAgent(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	esc, err := s.RaiseEscalation(ctx, tid, "agent-birch", "gate refuses an untouched file", "sre")
	if err != nil {
		t.Fatalf("raise: %v", err)
	}
	if esc.Audience != "sre" {
		t.Errorf("audience = %q, want %q", esc.Audience, "sre")
	}
	ticket, err := s.GetTicket(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if ticket.Turn != TurnAgent {
		t.Errorf("turn = %q, want %q -- the audience never reached the turn",
			ticket.Turn, TurnAgent)
	}
}

func TestAnAudienceBitwingHasNeverSeenRoundTrips(t *testing.T) {
	for _, audience := range []string{"sre", "triage", "lead"} {
		t.Run(audience, func(t *testing.T) {
			s := openTestStore(t)
			ctx := context.Background()
			tid := newEscalationTicket(t, s)

			esc, err := s.RaiseEscalation(ctx, tid, "someone", "who owns this?", audience)
			if err != nil {
				t.Fatalf("raise with audience %q: %v", audience, err)
			}
			if esc.Audience != audience {
				t.Errorf("audience = %q, want %q", esc.Audience, audience)
			}
			open, ok, err := s.OpenEscalation(ctx, tid)
			if err != nil || !ok {
				t.Fatalf("open escalation: %v ok=%v", err, ok)
			}
			if open.Audience != audience {
				t.Errorf("read back audience = %q, want %q", open.Audience, audience)
			}
		})
	}
}

func TestHandOffMovesTheAudienceAndCountsTheLevel(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "gate refuses", "sre"); err != nil {
		t.Fatalf("raise: %v", err)
	}
	esc, err := s.HandOffEscalation(ctx, tid, "agent-cedar", TurnOwner, "retried twice, gate still refuses")
	if err != nil {
		t.Fatalf("handoff: %v", err)
	}
	if esc.Audience != TurnOwner || esc.Level != 2 {
		t.Errorf("audience/level = %q/%d, want %q/2", esc.Audience, esc.Level, TurnOwner)
	}
	ticket, err := s.GetTicket(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if ticket.Turn != TurnOwner {
		t.Errorf("turn = %q, want %q -- the handoff never reached the turn", ticket.Turn, TurnOwner)
	}
}

func TestHandOffAtTheBoundGoesToTheOwnerWhateverWasAsked(t *testing.T) {
	s := openTestStore(t)
	s.MaxEscalationLevel = 2
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "gate refuses", "lead"); err != nil {
		t.Fatalf("raise: %v", err)
	}
	esc, err := s.HandOffEscalation(ctx, tid, "agent-cedar", "sre", "no idea, passing along")
	if err != nil {
		t.Fatalf("handoff: %v", err)
	}
	if esc.Audience != AudienceOwner {
		t.Fatalf("audience = %q, want %q -- the level bound did not force the owner",
			esc.Audience, AudienceOwner)
	}
}

func TestHandOffRefusesTheAudienceAlreadyHoldingIt(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "gate refuses", "lead"); err != nil {
		t.Fatalf("raise: %v", err)
	}
	if _, err := s.HandOffEscalation(ctx, tid, "agent-cedar", "lead", "passing to myself"); err == nil {
		t.Fatal("a manager handed the question back to the manager; the self-loop was allowed")
	}
}

func TestHandOffDemandsWhatWasTried(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "gate refuses", "lead"); err != nil {
		t.Fatalf("raise: %v", err)
	}
	if _, err := s.HandOffEscalation(ctx, tid, "agent-cedar", TurnOwner, "   "); err == nil {
		t.Fatal("a handoff with no note was accepted")
	}
}

func TestHandOffRecordsWhatWasTriedOnTheTicket(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newEscalationTicket(t, s)

	if _, err := s.RaiseEscalation(ctx, tid, "agent-birch", "gate refuses", "lead"); err != nil {
		t.Fatalf("raise: %v", err)
	}
	const tried = "retried the merge twice, the gate refuses on an unrelated file"
	if _, err := s.HandOffEscalation(ctx, tid, "agent-cedar", TurnOwner, tried); err != nil {
		t.Fatalf("handoff: %v", err)
	}
	comments, err := s.ListComments(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, c := range comments {
		if strings.Contains(c.Body, tried) {
			found = true
		}
	}
	if !found {
		t.Error("the handoff note is not on the ticket; the next holder starts from zero")
	}
}
