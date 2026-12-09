package ledger

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func escalationTicket(t *testing.T, l *Local, title string) work.Ticket {
	t.Helper()
	ticket, err := l.Store().CreateTicket(context.Background(), work.Ticket{Title: title, Body: "## Summary\nWork.\n"})
	if err != nil {
		t.Fatal(err)
	}
	return ticket
}

func TestRaiseEscalationFlagsTheTicketAndRefusesASecondOne(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := escalationTicket(t, local, "Needs a call")

	raised, err := local.RaiseEscalation(ctx, RaiseEscalationRequest{
		Ticket: ticket.Key, Actor: "agent-birch", Question: "flag or block?",
	})
	if err != nil {
		t.Fatal(err)
	}
	if raised.Escalation.Status != work.EscalationOpen || raised.Escalation.Question != "flag or block?" {
		t.Fatalf("raised %+v", raised.Escalation)
	}
	if raised.Escalation.EffectiveAudience() != work.AudienceOwner {
		t.Fatalf("audience = %q, want the owner by default", raised.Escalation.Audience)
	}

	_, err = local.RaiseEscalation(ctx, RaiseEscalationRequest{
		Ticket: ticket.Key, Actor: "agent-birch", Question: "again?",
	})
	if KindOf(err) != KindConflict {
		t.Fatalf("second raise gave %v (%s), want a conflict", err, KindOf(err))
	}
}

func TestRaiseEscalationRejectsAKeyItCannotParse(t *testing.T) {
	local := openLocal(t)
	_, err := local.RaiseEscalation(context.Background(), RaiseEscalationRequest{
		Ticket: "not-a-key", Actor: "agent-birch", Question: "?",
	})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestHandOffEscalationSeatsTheQuestionWithTheNextAudience(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := escalationTicket(t, local, "Gate refuses")
	if _, err := local.RaiseEscalation(ctx, RaiseEscalationRequest{
		Ticket: ticket.Key, Actor: "agent-birch", Question: "why?", Audience: "agent",
	}); err != nil {
		t.Fatal(err)
	}

	handed, err := local.HandOffEscalation(ctx, HandOffEscalationRequest{
		Ticket: ticket.Key, Actor: "agent-birch", To: work.AudienceOwner, Tried: "retried twice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if handed.Escalation.Audience != work.AudienceOwner || handed.Escalation.Level != 2 {
		t.Fatalf("handed off to %q at level %d", handed.Escalation.Audience, handed.Escalation.Level)
	}

	_, err = local.HandOffEscalation(ctx, HandOffEscalationRequest{
		Ticket: ticket.Key, Actor: "agent-birch", To: work.AudienceOwner, Tried: "again",
	})
	if KindOf(err) != KindConflict {
		t.Fatalf("handing to the holder gave %v (%s), want a conflict", err, KindOf(err))
	}
}

func TestHandOffEscalationRefusesATicketWithNothingOpen(t *testing.T) {
	local := openLocal(t)
	ticket := escalationTicket(t, local, "Quiet")
	_, err := local.HandOffEscalation(context.Background(), HandOffEscalationRequest{
		Ticket: ticket.Key, Actor: "agent-birch", To: work.AudienceOwner, Tried: "nothing",
	})
	if KindOf(err) != KindConflict {
		t.Fatalf("got %v (%s), want a conflict", err, KindOf(err))
	}
}

func TestResolveEscalationClearsTheFlagAndKeepsTheAnswer(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := escalationTicket(t, local, "Needs a call")
	if _, err := local.RaiseEscalation(ctx, RaiseEscalationRequest{
		Ticket: ticket.Key, Actor: "agent-birch", Question: "flag or block?",
	}); err != nil {
		t.Fatal(err)
	}

	resolved, err := local.ResolveEscalation(ctx, ResolveEscalationRequest{
		Ticket: ticket.Key, Actor: "ledger-owner", Answer: "ship behind a flag",
	})
	if err != nil {
		t.Fatal(err)
	}
	esc := resolved.Escalation
	if esc.Status != work.EscalationResolved || esc.Resolution != "ship behind a flag" || esc.ResolvedBy != "ledger-owner" {
		t.Fatalf("resolved %+v", esc)
	}
	if esc.ResolvedAt == nil {
		t.Fatal("resolved escalation has no resolved_at")
	}

	_, err = local.ResolveEscalation(ctx, ResolveEscalationRequest{
		Ticket: ticket.Key, Actor: "ledger-owner", Answer: "again",
	})
	if KindOf(err) != KindConflict {
		t.Fatalf("second resolve gave %v (%s), want a conflict", err, KindOf(err))
	}
}

func TestListTicketEscalationsReportsAMissingTicketAsNotFound(t *testing.T) {
	local := openLocal(t)
	_, err := local.ListTicketEscalations(context.Background(), ListTicketEscalationsRequest{Ticket: "BW-424242"})
	if KindOf(err) != KindTicketNotFound {
		t.Fatalf("got %v (%s), want not found", err, KindOf(err))
	}
}

func TestListTicketEscalationsAnswersNewestFirst(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := escalationTicket(t, local, "Two questions")
	for _, question := range []string{"first", "second"} {
		if _, err := local.RaiseEscalation(ctx, RaiseEscalationRequest{
			Ticket: ticket.Key, Actor: "agent-birch", Question: question,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := local.ResolveEscalation(ctx, ResolveEscalationRequest{
			Ticket: ticket.Key, Actor: "ledger-owner", Answer: "answered " + question,
		}); err != nil {
			t.Fatal(err)
		}
	}

	listed, err := local.ListTicketEscalations(ctx, ListTicketEscalationsRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Escalations) != 2 || listed.Escalations[0].Question != "second" {
		t.Fatalf("listed %+v", listed.Escalations)
	}
}

func TestListOpenEscalationsSpansTheBoardLongestWaitFirst(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	first := escalationTicket(t, local, "One")
	second := escalationTicket(t, local, "Two")
	for _, ticket := range []work.Ticket{first, second} {
		if _, err := local.RaiseEscalation(ctx, RaiseEscalationRequest{
			Ticket: ticket.Key, Actor: "agent-birch", Question: "q " + ticket.Key,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := local.ResolveEscalation(ctx, ResolveEscalationRequest{
		Ticket: second.Key, Actor: "ledger-owner", Answer: "done",
	}); err != nil {
		t.Fatal(err)
	}

	open, err := local.ListOpenEscalations(ctx, ListOpenEscalationsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(open.Escalations) != 1 || open.Escalations[0].TicketKey != first.Key {
		t.Fatalf("open escalations = %+v", open.Escalations)
	}
}

// A resolved escalation carries both a time.Time and a *time.Time, the two
// shapes most likely to differ between the store and the wire.
func TestResolvedEscalationSurvivesTheWireUnchanged(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := escalationTicket(t, local, "Round trip")
	if _, err := local.RaiseEscalation(ctx, RaiseEscalationRequest{
		Ticket: ticket.Key, Actor: "agent-birch", Question: "flag or block?",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := local.ResolveEscalation(ctx, ResolveEscalationRequest{
		Ticket: ticket.Key, Actor: "ledger-owner", Answer: "ship behind a flag",
	}); err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.ListTicketEscalations(ctx, ListTicketEscalationsRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ListTicketEscalations(ctx, ListTicketEscalationsRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if wantJSON, gotJSON := wireShapeJSON(t, want), wireShapeJSON(t, got); wantJSON != gotJSON {
		t.Fatalf("client answered %s, local %s", gotJSON, wantJSON)
	}
	if got.Escalations[0].ResolvedAt == nil {
		t.Fatal("resolved_at was dropped on the wire")
	}
}

func wireShapeJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
