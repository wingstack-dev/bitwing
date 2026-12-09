package work

import (
	"context"
	"fmt"
	"time"
)

type AwaitKind string

const (
	AwaitDecision AwaitKind = "decision"
	// AwaitDue marks an open ticket that is overdue or due within DueSoonWindow days.
	AwaitDue AwaitKind = "due"
	// AwaitStalled marks an in-progress workflow run with no event for more
	// than StalledRunDays days.
	AwaitStalled AwaitKind = "stalled"
	AwaitAck     AwaitKind = "ack"
)

type AttentionItem struct {
	Kind    AwaitKind `json:"kind"`
	Ticket  string    `json:"ticket,omitempty"`
	Chore   string    `json:"chore,omitempty"`
	Run     string    `json:"run,omitempty"`
	Subject string    `json:"subject,omitempty"`
	Since   time.Time `json:"since"`
	By      string    `json:"by,omitempty"`
	Detail  string    `json:"detail,omitempty"`
	Commits string    `json:"commits,omitempty"`
	Action  string    `json:"action"`
}

func (k AwaitKind) Gating() bool { return k == AwaitDecision }

// Decisions block agent work, so they lead. A due date is an outside deadline
// that slips whether or not anyone looks. A stalled run is a procedure someone
// started and left half done. Both outrank acknowledgements, which gate nothing.
func attentionRank(k AwaitKind) int {
	switch k {
	case AwaitDecision:
		return 0
	case AwaitDue:
		return 1
	case AwaitStalled:
		return 2
	default:
		return 3
	}
}

type AwaitingHuman struct {
	Kind    AwaitKind `json:"kind"`
	Since   time.Time `json:"since"`
	By      string    `json:"by,omitempty"`
	Detail  string    `json:"detail,omitempty"`
	Commits string    `json:"commits,omitempty"`
	Action  string    `json:"action"`
}

// TicketAwaiting reports explicit human questions and optional acknowledgement
// only. Only a question addressed to the owner awaits the human; one handed
// down to the agent is not.
func (s *Store) TicketAwaiting(ctx context.Context, id int64) ([]AwaitingHuman, error) {
	ticket, err := s.GetTicket(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []AwaitingHuman
	if escalation, ok, err := s.OpenEscalation(ctx, id); err != nil {
		return nil, err
	} else if ok && NormalizeTurn(escalation.EffectiveAudience()) == TurnOwner {
		out = append(out, decisionAwaiting(ticket.Key, escalation))
	}
	if ticket.UsesDefaultWorkflow() && ticket.Status == StatusDone && ticket.AcknowledgedAt == nil {
		since := ticket.UpdatedAt
		if events, err := s.ListTicketEvents(ctx, id); err != nil {
			return nil, err
		} else if at := lastStatusReachedAt(events, StatusDone); at != nil {
			since = *at
		}
		out = append(out, acknowledgementAwaiting(ticket.Key, since))
	}
	return out, nil
}

func lastStatusReachedAt(events []TicketEvent, status string) *time.Time {
	var at *time.Time
	for i := range events {
		if events[i].Kind == EventStatus && events[i].To == status {
			t := events[i].CreatedAt
			at = &t
		}
	}
	return at
}

func decisionAwaiting(key string, escalation Escalation) AwaitingHuman {
	return AwaitingHuman{
		Kind: AwaitDecision, Since: escalation.CreatedAt, By: escalation.RaisedBy,
		Detail:  escalation.Question,
		Commits: fmt.Sprintf("Answering replies to %s and closes the question on %s.", escalation.RaisedBy, key),
		Action:  fmt.Sprintf("bitwing ticket escalation resolve -i %s -m <answer>", key),
	}
}

func acknowledgementAwaiting(key string, since time.Time) AwaitingHuman {
	return AwaitingHuman{
		Kind: AwaitAck, Since: since,
		Commits: fmt.Sprintf("Acknowledging marks %s seen. Nothing merges or changes.", key),
		Action:  fmt.Sprintf("bitwing ticket ack -i %s", key),
	}
}
