package ledger

import (
	"context"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// InfoOps are the board-wide reads that summarize the ledger without changing
// it: what is waiting on the human, what happened lately, and how much work
// the ledger holds.
type InfoOps interface {
	// Inbox gathers everything awaiting the human into one ranked view.
	Inbox(ctx context.Context, req InboxRequest) (InboxResponse, error)
	// Brief segments recent activity into time windows, newest first.
	Brief(ctx context.Context, req BriefRequest) (BriefResponse, error)
	// LedgerInfo counts the work the ledger holds. It reports ledger facts
	// only; the database path and the running binary are the caller's to name.
	LedgerInfo(ctx context.Context, req LedgerInfoRequest) (LedgerInfoResponse, error)
}

// InboxRequest asks for the ranked attention list. IncludeAcks adds the
// acknowledgement rows the default view hides and counts instead.
type InboxRequest struct {
	IncludeAcks bool `json:"include_acks"`
}

// InboxResponse holds the ranked list plus the count of acknowledgements the
// view hid.
type InboxResponse struct {
	Inbox work.NeedsHuman `json:"inbox"`
}

// BriefRequest narrows the accomplishment stream the briefing is built from.
// Filter.Since is a pointer so "no lower bound" and "since the zero time" stay
// distinguishable across the wire.
type BriefRequest struct {
	Filter work.ActivityFilter `json:"filter"`
}

// BriefResponse holds the briefing, already segmented into time windows.
type BriefResponse struct {
	Brief work.Brief `json:"brief"`
}

// LedgerInfoRequest asks for the whole-ledger summary and takes no arguments.
type LedgerInfoRequest struct{}

// LedgerInfoResponse counts tickets by lifecycle status, including snoozed and
// terminal ones, alongside the totals a summary line needs. TicketCounts is
// always present, empty on a ledger with no tickets. DueSoon counts the open,
// unsnoozed tickets that are overdue or due within work.DueSoonWindow days.
// StalledRuns counts in-progress workflow runs with no event for more than
// work.StalledRunDays days.
type LedgerInfoResponse struct {
	TicketCounts map[string]int `json:"ticket_counts"`
	TicketTotal  int            `json:"ticket_total"`
	Groups       int            `json:"groups"`
	DueSoon      int            `json:"due_soon"`
	StalledRuns  int            `json:"stalled_runs"`
}

func (l *Local) Inbox(ctx context.Context, req InboxRequest) (InboxResponse, error) {
	inbox, err := l.store.NeedsHumanInbox(ctx, req.IncludeAcks)
	if err != nil {
		return InboxResponse{}, err
	}
	return InboxResponse{Inbox: inbox}, nil
}

func (l *Local) Brief(ctx context.Context, req BriefRequest) (BriefResponse, error) {
	b, err := l.store.Brief(ctx, req.Filter)
	if err != nil {
		return BriefResponse{}, err
	}
	return BriefResponse{Brief: b}, nil
}

func (l *Local) LedgerInfo(ctx context.Context, _ LedgerInfoRequest) (LedgerInfoResponse, error) {
	tickets, err := l.store.ListTickets(ctx, work.TicketFilter{All: true, Snooze: work.SnoozeAll})
	if err != nil {
		return LedgerInfoResponse{}, err
	}
	counts := map[string]int{}
	for _, t := range tickets {
		counts[t.Status]++
	}
	groups, err := l.store.ListGroups(ctx)
	if err != nil {
		return LedgerInfoResponse{}, err
	}
	due, err := l.store.DueSoonTickets(ctx)
	if err != nil {
		return LedgerInfoResponse{}, err
	}
	stalled, err := l.store.StalledRunItems(ctx)
	if err != nil {
		return LedgerInfoResponse{}, err
	}
	return LedgerInfoResponse{TicketCounts: counts, TicketTotal: len(tickets), Groups: len(groups), DueSoon: len(due), StalledRuns: len(stalled)}, nil
}

var _ InfoOps = (*Local)(nil)
