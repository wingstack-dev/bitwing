package ledger

import (
	"context"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// EscalationOps raise, pass along, answer and list the questions a ticket is
// waiting on. Every operation takes the ticket key a caller typed and resolves
// it here, so a raw key never needs a round trip of its own.
type EscalationOps interface {
	// RaiseEscalation flags a ticket as awaiting a human decision, with the
	// question, and refuses while the ticket already has an open escalation.
	RaiseEscalation(ctx context.Context, req RaiseEscalationRequest) (RaiseEscalationResponse, error)
	// HandOffEscalation passes a ticket's open escalation to the next
	// audience, recording what the current holder tried.
	HandOffEscalation(ctx context.Context, req HandOffEscalationRequest) (HandOffEscalationResponse, error)
	// ResolveEscalation answers a ticket's open escalation, clearing the flag
	// and landing the answer on the ticket as a comment.
	ResolveEscalation(ctx context.Context, req ResolveEscalationRequest) (ResolveEscalationResponse, error)
	// ListTicketEscalations lists one ticket's escalations, newest first, and
	// reports the ticket missing rather than answering with an empty list.
	ListTicketEscalations(ctx context.Context, req ListTicketEscalationsRequest) (ListTicketEscalationsResponse, error)
	// ListOpenEscalations lists every open escalation across the board, oldest
	// first so the longest-waiting question leads.
	ListOpenEscalations(ctx context.Context, req ListOpenEscalationsRequest) (ListOpenEscalationsResponse, error)
}

// RaiseEscalationRequest names the ticket, who is asking and what is asked.
// An empty Audience means the owner.
type RaiseEscalationRequest struct {
	Ticket   string `json:"ticket"`
	Actor    string `json:"actor"`
	Question string `json:"question"`
	Audience string `json:"audience,omitempty"`
}

// RaiseEscalationResponse carries the escalation as stored, with the id,
// audience and level the ledger assigned.
type RaiseEscalationResponse struct {
	Escalation work.Escalation `json:"escalation"`
}

// HandOffEscalationRequest names the audience the question goes to next and
// what the current holder already tried.
type HandOffEscalationRequest struct {
	Ticket string `json:"ticket"`
	Actor  string `json:"actor"`
	To     string `json:"to"`
	Tried  string `json:"tried"`
}

// HandOffEscalationResponse carries the escalation at its new audience and
// level, which may be the owner rather than the audience asked for once the
// ladder runs out.
type HandOffEscalationResponse struct {
	Escalation work.Escalation `json:"escalation"`
}

// ResolveEscalationRequest carries the answer that clears the flag.
type ResolveEscalationRequest struct {
	Ticket string `json:"ticket"`
	Actor  string `json:"actor"`
	Answer string `json:"answer"`
}

// ResolveEscalationResponse carries the answered escalation, including who
// answered and when.
type ResolveEscalationResponse struct {
	Escalation work.Escalation `json:"escalation"`
}

// ListTicketEscalationsRequest names the ticket whose escalations to list, in
// any accepted spelling of its key.
type ListTicketEscalationsRequest struct {
	Ticket string `json:"ticket"`
}

// ListTicketEscalationsResponse holds the ticket's escalations, open and
// resolved alike, newest first.
type ListTicketEscalationsResponse struct {
	Escalations []work.Escalation `json:"escalations"`
}

// ListOpenEscalationsRequest asks for the whole board and takes no arguments.
type ListOpenEscalationsRequest struct{}

// ListOpenEscalationsResponse holds every unanswered escalation, oldest first.
type ListOpenEscalationsResponse struct {
	Escalations []work.Escalation `json:"escalations"`
}

func (l *Local) RaiseEscalation(ctx context.Context, req RaiseEscalationRequest) (RaiseEscalationResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return RaiseEscalationResponse{}, Invalid(err)
	}
	esc, err := l.store.RaiseEscalation(ctx, id, req.Actor, req.Question, req.Audience)
	if err != nil {
		return RaiseEscalationResponse{}, Conflict(err)
	}
	return RaiseEscalationResponse{Escalation: esc}, nil
}

func (l *Local) HandOffEscalation(ctx context.Context, req HandOffEscalationRequest) (HandOffEscalationResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return HandOffEscalationResponse{}, Invalid(err)
	}
	esc, err := l.store.HandOffEscalation(ctx, id, req.Actor, req.To, req.Tried)
	if err != nil {
		return HandOffEscalationResponse{}, Conflict(err)
	}
	return HandOffEscalationResponse{Escalation: esc}, nil
}

func (l *Local) ResolveEscalation(ctx context.Context, req ResolveEscalationRequest) (ResolveEscalationResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return ResolveEscalationResponse{}, Invalid(err)
	}
	esc, err := l.store.ResolveEscalation(ctx, id, req.Actor, req.Answer)
	if err != nil {
		return ResolveEscalationResponse{}, Conflict(err)
	}
	return ResolveEscalationResponse{Escalation: esc}, nil
}

func (l *Local) ListTicketEscalations(ctx context.Context, req ListTicketEscalationsRequest) (ListTicketEscalationsResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return ListTicketEscalationsResponse{}, Invalid(err)
	}
	if _, err := l.store.GetTicket(ctx, id); err != nil {
		return ListTicketEscalationsResponse{}, Fail(KindInternal, err)
	}
	escs, err := l.store.ListEscalations(ctx, id)
	if err != nil {
		return ListTicketEscalationsResponse{}, err
	}
	return ListTicketEscalationsResponse{Escalations: escs}, nil
}

func (l *Local) ListOpenEscalations(ctx context.Context, _ ListOpenEscalationsRequest) (ListOpenEscalationsResponse, error) {
	escs, err := l.store.ListOpenEscalations(ctx)
	if err != nil {
		return ListOpenEscalationsResponse{}, err
	}
	return ListOpenEscalationsResponse{Escalations: escs}, nil
}

var _ EscalationOps = (*Local)(nil)
