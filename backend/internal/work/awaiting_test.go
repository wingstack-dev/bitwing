package work

import (
	"context"
	"strings"
	"testing"
)

func TestTicketAwaiting_NothingAwaitsByDefault(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "plain"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := s.TicketAwaiting(ctx, tk.ID)
	if err != nil {
		t.Fatalf("awaiting: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("awaiting = %v, want none", got)
	}
}

func TestTicketAwaiting_DecisionFromOpenEscalation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "needs a call"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	esc, err := s.RaiseEscalation(ctx, tk.ID, "agent-birch", "ship behind a flag or fully?", "")
	if err != nil {
		t.Fatalf("raise: %v", err)
	}
	got, err := s.TicketAwaiting(ctx, tk.ID)
	if err != nil {
		t.Fatalf("awaiting: %v", err)
	}
	if len(got) != 1 || got[0].Kind != AwaitDecision {
		t.Fatalf("awaiting = %v, want one decision", got)
	}
	if got[0].By != "agent-birch" || got[0].Detail != "ship behind a flag or fully?" {
		t.Errorf("decision by=%q detail=%q, want raiser and question carried", got[0].By, got[0].Detail)
	}
	if !got[0].Since.Equal(esc.CreatedAt) {
		t.Errorf("since = %v, want escalation created_at %v", got[0].Since, esc.CreatedAt)
	}
	if !strings.Contains(got[0].Action, "escalation resolve") {
		t.Errorf("action = %q, want the resolving command", got[0].Action)
	}

	if _, err := s.ResolveEscalation(ctx, tk.ID, "ledger-owner", "fully"); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	got, err = s.TicketAwaiting(ctx, tk.ID)
	if err != nil {
		t.Fatalf("awaiting after resolve: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("awaiting after resolve = %v, want none", got)
	}
}

// An escalation handed down to the agent still holds the ticket's turn, but it
// is no longer on the human's plate.
func TestTicketAwaiting_AnAgentAudienceLeavesTheHumansInbox(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "handed down"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.RaiseEscalation(ctx, tk.ID, "ledger-owner", "who owns this?", TurnOwner); err != nil {
		t.Fatalf("raise: %v", err)
	}
	if got, err := s.TicketAwaiting(ctx, tk.ID); err != nil || len(got) != 1 {
		t.Fatalf("owner-audience awaiting = %v, err = %v, want one decision", got, err)
	}

	if _, err := s.HandOffEscalation(ctx, tk.ID, "ledger-owner", TurnAgent, "checked the obvious"); err != nil {
		t.Fatalf("handoff: %v", err)
	}
	got, err := s.TicketAwaiting(ctx, tk.ID)
	if err != nil {
		t.Fatalf("awaiting after handoff: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("awaiting after handing to the agent = %v, want none", got)
	}
	ticket, err := s.GetTicket(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ticket.Turn != TurnAgent {
		t.Errorf("turn = %q, want %q: the open question still holds the ticket", ticket.Turn, TurnAgent)
	}
	if _, ok, err := s.OpenEscalation(ctx, tk.ID); err != nil || !ok {
		t.Errorf("the escalation must stay open: ok=%v err=%v", ok, err)
	}
}

func TestTicketAwaiting_AckWhenDoneAndUnacknowledged(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "finished"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	done := StatusDone
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Status: &done}, "agent-maple"); err != nil {
		t.Fatalf("finish: %v", err)
	}
	got, err := s.TicketAwaiting(ctx, tk.ID)
	if err != nil {
		t.Fatalf("awaiting: %v", err)
	}
	if len(got) != 1 || got[0].Kind != AwaitAck {
		t.Fatalf("awaiting = %v, want one ack", got)
	}
	if got[0].Since.IsZero() {
		t.Error("ack since is zero, want the done-transition time")
	}
	if !strings.Contains(got[0].Action, "ticket ack") {
		t.Errorf("action = %q, want the resolving command", got[0].Action)
	}

	yes := true
	if _, err := s.UpdateTicket(ctx, tk.ID, TicketUpdate{Ack: &yes}, "ledger-owner"); err != nil {
		t.Fatalf("ack: %v", err)
	}
	got, err = s.TicketAwaiting(ctx, tk.ID)
	if err != nil {
		t.Fatalf("awaiting after ack: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("awaiting after ack = %v, want none", got)
	}
}

func TestTicketAwaitingUsesPinnedTerminalMetadataAndBuiltInAck(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def, err := s.PutWorkflow(ctx, WorkflowDefinition{
		Key: "awaiting-name-collisions", InitialState: StatusDone,
		States: []WorkflowState{
			{Name: StatusDone, Label: "Active done", Order: 10, Queue: "next", Turn: TurnAgent},
			{Name: StatusCancelled, Label: "Active cancelled", Order: 20, Queue: "next", Turn: TurnAgent},
			{Name: "released", Label: "Released", Order: 30, Terminal: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{StatusDone, StatusCancelled, "released"} {
		ticket, err := s.CreateTicket(ctx, Ticket{Title: "custom " + state, WorkflowKey: def.Key, WorkflowState: state})
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.TicketAwaiting(ctx, ticket.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 0 {
			t.Fatalf("custom state %q awaiting = %+v, want no built-in acknowledgement", state, got)
		}
	}
}

func TestTicketAwaiting_DecisionCarriesCommits(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "needs a call"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.RaiseEscalation(ctx, tk.ID, "agent-birch", "flag or full?", ""); err != nil {
		t.Fatalf("raise: %v", err)
	}
	got, err := s.TicketAwaiting(ctx, tk.ID)
	if err != nil {
		t.Fatalf("awaiting: %v", err)
	}
	if len(got) != 1 || !strings.Contains(got[0].Commits, "agent-birch") {
		t.Fatalf("decision commits = %q, want it name the raiser the answer returns to", got[0].Commits)
	}
}
