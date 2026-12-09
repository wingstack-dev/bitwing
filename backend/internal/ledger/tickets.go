package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// TicketOps are the ticket verbs: filing work, reading it, and recording what
// happened to it. Each operation is one atomic unit on the ledger host, so a
// verb that reads a ticket, writes it and reads it back cannot interleave with
// another writer and costs one round trip from a remote caller.
type TicketOps interface {
	// CreateTicket files a draft ticket. A non-empty Group files it into that
	// group in the same transaction that inserts it, so a missing or closed
	// group refuses before any ticket exists.
	CreateTicket(ctx context.Context, req CreateTicketRequest) (CreateTicketResponse, error)
	// ListTickets answers every ticket matching a filter, newest first.
	ListTickets(ctx context.Context, req ListTicketsRequest) (ListTicketsResponse, error)
	// ShowTicket reads a ticket and everything hung off it -- comments, typed
	// links, an open escalation, duplicates, what it awaits, extension fields --
	// and scores it, as one consistent snapshot.
	ShowTicket(ctx context.Context, req ShowTicketRequest) (ShowTicketResponse, error)
	// EditTicket applies a field update and an optional queue rerank as one
	// edit, so the queue never observes the ticket half-moved.
	EditTicket(ctx context.Context, req EditTicketRequest) (EditTicketResponse, error)
	// DeferTicket marks a triage ticket deliberately set aside with a reason,
	// or clears the mark.
	DeferTicket(ctx context.Context, req DeferTicketRequest) (DeferTicketResponse, error)
	// AcknowledgeTicket records or clears the human acknowledgement on one
	// ticket.
	AcknowledgeTicket(ctx context.Context, req AcknowledgeTicketRequest) (AcknowledgeTicketResponse, error)
	// AcknowledgeTickets acknowledges every done-but-unacknowledged ticket and
	// answers with how many it marked.
	AcknowledgeTickets(ctx context.Context, req AcknowledgeTicketsRequest) (AcknowledgeTicketsResponse, error)
	// LabelTicket adds or removes labels and answers with the ticket as it
	// stands afterwards.
	LabelTicket(ctx context.Context, req LabelTicketRequest) (LabelTicketResponse, error)
	// CommentTicket appends one comment to a ticket's append-only stream.
	CommentTicket(ctx context.Context, req CommentTicketRequest) (CommentTicketResponse, error)
	// ReportTicket submits, backfills, checks or reads a ticket's closing
	// report. A submission validates and stores in one unit, so a report that
	// the handoff gate would refuse never reaches the comment stream.
	ReportTicket(ctx context.Context, req ReportTicketRequest) (ReportTicketResponse, error)
	// CloseTicket cancels a ticket as a duplicate of another, recording the
	// redirect to the survivor.
	CloseTicket(ctx context.Context, req CloseTicketRequest) (CloseTicketResponse, error)
	// TicketQueue answers the ordered upcoming work line across the pending
	// statuses.
	TicketQueue(ctx context.Context, req TicketQueueRequest) (TicketQueueResponse, error)
	// TicketEvents lists a ticket's lifecycle events oldest first.
	TicketEvents(ctx context.Context, req TicketEventsRequest) (TicketEventsResponse, error)
	// TicketTimeline interleaves a ticket's events, comments and findings into
	// one chronological stream.
	TicketTimeline(ctx context.Context, req TicketTimelineRequest) (TicketTimelineResponse, error)
}

// CreateTicketRequest is a draft ticket and, optionally, the group key to file
// it into and the actor to attribute the filing to.
type CreateTicketRequest struct {
	Draft work.Ticket `json:"draft"`
	Group string      `json:"group,omitempty"`
	Actor string      `json:"actor,omitempty"`
}

// CreateTicketResponse is the ticket as stored, with its assigned key.
type CreateTicketResponse struct {
	Ticket work.Ticket `json:"ticket"`
}

func (l *Local) CreateTicket(ctx context.Context, req CreateTicketRequest) (CreateTicketResponse, error) {
	if req.Group == "" {
		t, err := l.store.CreateTicket(ctx, req.Draft)
		if err != nil {
			return CreateTicketResponse{}, Invalid(err)
		}
		return CreateTicketResponse{Ticket: t}, nil
	}
	groupID, err := work.ParseGroupKey(req.Group)
	if err != nil {
		return CreateTicketResponse{}, Invalid(err)
	}
	t, err := l.store.CreateTicketInGroup(ctx, req.Draft, groupID, req.Actor)
	if err != nil {
		return CreateTicketResponse{}, Invalid(err)
	}
	return CreateTicketResponse{Ticket: t}, nil
}

// ListTicketsRequest carries the filter narrowing the listing; its zero value
// lists every open ticket.
type ListTicketsRequest struct {
	Filter work.TicketFilter `json:"filter"`
}

// ListTicketsResponse is the matching tickets, newest first.
type ListTicketsResponse struct {
	Tickets []work.Ticket `json:"tickets"`
}

func (l *Local) ListTickets(ctx context.Context, req ListTicketsRequest) (ListTicketsResponse, error) {
	tickets, err := l.store.ListTickets(ctx, req.Filter)
	if err != nil {
		return ListTicketsResponse{}, Invalid(err)
	}
	return ListTicketsResponse{Tickets: tickets}, nil
}

// ShowTicketRequest names the ticket by any accepted spelling of its key.
type ShowTicketRequest struct {
	Ticket string `json:"ticket"`
}

// ShowTicketResponse is everything the ticket page renders. Ticket already
// carries the derived duplicates, awaiting list and score, and the three link
// sets are whole tickets so a caller can render either a key or a title.
type ShowTicketResponse struct {
	Ticket     work.Ticket      `json:"ticket"`
	Comments   []work.Comment   `json:"comments,omitempty"`
	Blocks     []work.Ticket    `json:"blocks,omitempty"`
	BlockedBy  []work.Ticket    `json:"blocked_by,omitempty"`
	Relates    []work.Ticket    `json:"relates,omitempty"`
	Escalation *work.Escalation `json:"escalation,omitempty"`
	// Ext is served verbatim and never interpreted; see internal/work/ext.go.
	Ext       map[string]json.RawMessage `json:"ext,omitempty"`
	ExtFields []work.ExtField            `json:"ext_fields,omitempty"`
}

func (l *Local) ShowTicket(ctx context.Context, req ShowTicketRequest) (ShowTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return ShowTicketResponse{}, Invalid(err)
	}
	t, err := l.store.GetTicket(ctx, id)
	if err != nil {
		return ShowTicketResponse{}, Fail(KindInternal, err)
	}
	comments, err := l.store.ListComments(ctx, id)
	if err != nil {
		return ShowTicketResponse{}, err
	}
	blocks, err := l.store.Blocks(ctx, id)
	if err != nil {
		return ShowTicketResponse{}, err
	}
	blockedBy, err := l.store.BlockedBy(ctx, id)
	if err != nil {
		return ShowTicketResponse{}, err
	}
	relates, err := l.store.Relates(ctx, id)
	if err != nil {
		return ShowTicketResponse{}, err
	}
	var escalation *work.Escalation
	if esc, ok, err := l.store.OpenEscalation(ctx, id); err != nil {
		return ShowTicketResponse{}, err
	} else if ok {
		escalation = &esc
	}
	duplicates, err := l.store.DuplicatesOf(ctx, id)
	if err != nil {
		return ShowTicketResponse{}, err
	}
	t.Duplicates = duplicates
	awaiting, err := l.store.TicketAwaiting(ctx, id)
	if err != nil {
		return ShowTicketResponse{}, err
	}
	t.Awaiting = awaiting
	ext, err := l.store.ExtMap(ctx, id)
	if err != nil {
		return ShowTicketResponse{}, err
	}
	extFields, err := l.store.ListExt(ctx, id)
	if err != nil {
		return ShowTicketResponse{}, err
	}
	score := work.ScoreTicket(t, blocks, time.Now())
	t.Score = &score
	return ShowTicketResponse{
		Ticket: t, Comments: comments,
		Blocks: blocks, BlockedBy: blockedBy, Relates: relates,
		Escalation: escalation, Ext: ext, ExtFields: extFields,
	}, nil
}

// TicketRerank moves a ticket within the ranked queue. Exactly one destination
// applies; Before and After read Ref, the key of the ticket to sit beside,
// which the ledger resolves.
type TicketRerank struct {
	Top    bool   `json:"top,omitempty"`
	Bottom bool   `json:"bottom,omitempty"`
	Before bool   `json:"before,omitempty"`
	After  bool   `json:"after,omitempty"`
	Ref    string `json:"ref,omitempty"`
	At     int    `json:"at,omitempty"`
}

// EditTicketRequest carries the field update, an optional rerank, or both. The
// update's pointer fields distinguish an unset field from one cleared to empty.
type EditTicketRequest struct {
	Ticket string            `json:"ticket"`
	Update work.TicketUpdate `json:"update"`
	Rerank *TicketRerank     `json:"rerank,omitempty"`
	Actor  string            `json:"actor,omitempty"`
}

// EditTicketResponse is the ticket after the edit.
type EditTicketResponse struct {
	Ticket work.Ticket `json:"ticket"`
}

func (l *Local) EditTicket(ctx context.Context, req EditTicketRequest) (EditTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return EditTicketResponse{}, Invalid(err)
	}
	var t work.Ticket
	fieldChanged := req.Update != (work.TicketUpdate{})
	if fieldChanged {
		if t, err = l.store.UpdateTicket(ctx, id, req.Update, req.Actor); err != nil {
			return EditTicketResponse{}, Invalid(err)
		}
	}
	if req.Rerank != nil {
		spec, err := l.rerankSpec(ctx, *req.Rerank)
		if err != nil {
			return EditTicketResponse{}, err
		}
		if t, err = l.store.RerankTicket(ctx, id, spec, req.Actor); err != nil {
			return EditTicketResponse{}, Invalid(err)
		}
	} else if !fieldChanged {
		if t, err = l.store.GetTicket(ctx, id); err != nil {
			return EditTicketResponse{}, Fail(KindInternal, err)
		}
	}
	return EditTicketResponse{Ticket: t}, nil
}

func (l *Local) rerankSpec(ctx context.Context, r TicketRerank) (work.RerankSpec, error) {
	switch {
	case r.Top:
		return work.RerankSpec{Top: true}, nil
	case r.Bottom:
		return work.RerankSpec{Bottom: true}, nil
	case r.Before, r.After:
		ref, err := l.store.ResolveTicketKey(ctx, r.Ref)
		if err != nil {
			return work.RerankSpec{}, Invalid(err)
		}
		return work.RerankSpec{Before: r.Before, After: r.After, Ref: ref}, nil
	default:
		return work.RerankSpec{At: r.At}, nil
	}
}

// DeferTicketRequest sets or clears a triage ticket's defer mark. Clear wins
// over Reason.
type DeferTicketRequest struct {
	Ticket string `json:"ticket"`
	Reason string `json:"reason,omitempty"`
	Clear  bool   `json:"clear,omitempty"`
	Actor  string `json:"actor,omitempty"`
}

// DeferTicketResponse is the ticket after the mark moved.
type DeferTicketResponse struct {
	Ticket work.Ticket `json:"ticket"`
}

func (l *Local) DeferTicket(ctx context.Context, req DeferTicketRequest) (DeferTicketResponse, error) {
	reason := req.Reason
	if req.Clear {
		reason = ""
	}
	t, err := l.updateTicket(ctx, req.Ticket, work.TicketUpdate{Defer: &reason}, req.Actor)
	if err != nil {
		return DeferTicketResponse{}, err
	}
	return DeferTicketResponse{Ticket: t}, nil
}

// AcknowledgeTicketRequest records that a human inspected one ticket's result,
// or clears that mark.
type AcknowledgeTicketRequest struct {
	Ticket string `json:"ticket"`
	Clear  bool   `json:"clear,omitempty"`
	Actor  string `json:"actor,omitempty"`
}

// AcknowledgeTicketResponse is the ticket after the mark moved.
type AcknowledgeTicketResponse struct {
	Ticket work.Ticket `json:"ticket"`
}

func (l *Local) AcknowledgeTicket(ctx context.Context, req AcknowledgeTicketRequest) (AcknowledgeTicketResponse, error) {
	ack := !req.Clear
	t, err := l.updateTicket(ctx, req.Ticket, work.TicketUpdate{Ack: &ack}, req.Actor)
	if err != nil {
		return AcknowledgeTicketResponse{}, err
	}
	return AcknowledgeTicketResponse{Ticket: t}, nil
}

// AcknowledgeTicketsRequest sweeps the whole backlog and takes no arguments.
type AcknowledgeTicketsRequest struct{}

// AcknowledgeTicketsResponse counts the tickets the sweep marked.
type AcknowledgeTicketsResponse struct {
	Acknowledged int `json:"acknowledged"`
}

func (l *Local) AcknowledgeTickets(ctx context.Context, _ AcknowledgeTicketsRequest) (AcknowledgeTicketsResponse, error) {
	n, err := l.store.AcknowledgeDone(ctx, nil)
	if err != nil {
		return AcknowledgeTicketsResponse{}, err
	}
	return AcknowledgeTicketsResponse{Acknowledged: n}, nil
}

// LabelTicketRequest adds Labels to a ticket, or removes them when Remove is
// set.
type LabelTicketRequest struct {
	Ticket string   `json:"ticket"`
	Labels []string `json:"labels"`
	Remove bool     `json:"remove,omitempty"`
}

// LabelTicketResponse is the ticket with its label set as it now stands.
type LabelTicketResponse struct {
	Ticket work.Ticket `json:"ticket"`
}

func (l *Local) LabelTicket(ctx context.Context, req LabelTicketRequest) (LabelTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return LabelTicketResponse{}, Invalid(err)
	}
	if _, err := l.store.GetTicket(ctx, id); err != nil {
		return LabelTicketResponse{}, Fail(KindInternal, err)
	}
	if req.Remove {
		for _, label := range req.Labels {
			if err := l.store.RemoveLabel(ctx, id, label); err != nil {
				return LabelTicketResponse{}, err
			}
		}
	} else if err := l.store.AddLabels(ctx, id, req.Labels...); err != nil {
		return LabelTicketResponse{}, err
	}
	t, err := l.store.GetTicket(ctx, id)
	if err != nil {
		return LabelTicketResponse{}, Fail(KindInternal, err)
	}
	return LabelTicketResponse{Ticket: t}, nil
}

// CommentTicketRequest appends Body to a ticket, attributed to Actor.
type CommentTicketRequest struct {
	Ticket string `json:"ticket"`
	Body   string `json:"body"`
	Actor  string `json:"actor,omitempty"`
}

// CommentTicketResponse is the comment as stored, with its id.
type CommentTicketResponse struct {
	Comment work.Comment `json:"comment"`
}

func (l *Local) CommentTicket(ctx context.Context, req CommentTicketRequest) (CommentTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return CommentTicketResponse{}, Invalid(err)
	}
	c, err := l.store.AddComment(ctx, id, req.Actor, req.Body)
	if err != nil {
		return CommentTicketResponse{}, Invalid(err)
	}
	return CommentTicketResponse{Comment: c}, nil
}

// ReportTicketRequest names the ticket and the report source. Body submits a
// report, FromComment lifts one already in the comment stream, Check validates
// Body and stores nothing, and all three empty reads the latest report.
type ReportTicketRequest struct {
	Ticket      string `json:"ticket"`
	Body        string `json:"body,omitempty"`
	FromComment int64  `json:"from_comment,omitempty"`
	Check       bool   `json:"check,omitempty"`
	Actor       string `json:"actor,omitempty"`
}

// ReportTicketResponse carries the ticket's canonical key and the latest
// report. A Check request answers with Checked set and no report, since it
// reads the draft rather than the slot.
type ReportTicketResponse struct {
	Key     string            `json:"key"`
	Checked bool              `json:"checked,omitempty"`
	Report  work.TicketReport `json:"report"`
}

func (l *Local) ReportTicket(ctx context.Context, req ReportTicketRequest) (ReportTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return ReportTicketResponse{}, Invalid(err)
	}
	key := work.TicketKey(id)
	if req.Check {
		if strings.TrimSpace(req.Body) == "" {
			return ReportTicketResponse{}, Invalid(fmt.Errorf(
				"--check needs a report to check; pass --body/--body-file\n  example: bitwing ticket report -i %s --check --body-file report.md", key))
		}
		if err := validateFinishReport(req.Body, key); err != nil {
			return ReportTicketResponse{}, err
		}
		return ReportTicketResponse{Key: key, Checked: true}, nil
	}
	switch {
	case req.FromComment != 0:
		if err := l.backfillReport(ctx, id, key, req.FromComment, req.Actor); err != nil {
			return ReportTicketResponse{}, err
		}
	case req.Body != "":
		if err := validateFinishReport(req.Body, key); err != nil {
			return ReportTicketResponse{}, err
		}
		if _, err := l.store.AddComment(ctx, id, req.Actor, req.Body); err != nil {
			return ReportTicketResponse{}, Invalid(err)
		}
	}
	report, ok, err := l.store.LatestReport(ctx, id)
	if err != nil {
		return ReportTicketResponse{}, err
	}
	if !ok {
		return ReportTicketResponse{}, NotFound(fmt.Errorf(
			"%s has no closing report yet\n  submit one: bitwing ticket report -i %s -b \"...\"  (template: --scaffold)", key, key))
	}
	return ReportTicketResponse{Key: key, Report: report}, nil
}

// backfillReport runs the same gates a fresh handoff owes, so an incomplete
// comment is rejected rather than laundered into the report slot.
func (l *Local) backfillReport(ctx context.Context, id int64, key string, commentID int64, author string) error {
	comments, err := l.store.ListComments(ctx, id)
	if err != nil {
		return err
	}
	var source *work.Comment
	for i := range comments {
		if comments[i].ID == commentID {
			source = &comments[i]
			break
		}
	}
	if source == nil {
		return Invalid(fmt.Errorf("comment %d is not on %s; --from-comment takes the id of a comment on this ticket", commentID, key))
	}
	if err := work.ValidateFinishReport(source.Body); err != nil {
		return Invalid(fmt.Errorf("comment %d is not a complete closing report: %w\n  see the template: bitwing ticket report --scaffold", commentID, err))
	}
	recorded := fmt.Sprintf("Backfilled into the validated closing-report slot from comment %d.\n\n%s", commentID, source.Body)
	if _, err := l.store.AddComment(ctx, id, author, recorded); err != nil {
		return Invalid(err)
	}
	return nil
}

// validateFinishReport is shared by submission and checking, so a stored report
// can never be one the handoff would then refuse.
func validateFinishReport(body, key string) error {
	if err := work.ValidateFinishReport(body); err != nil {
		return Invalid(fmt.Errorf("%w\n  see the template: bitwing ticket report --scaffold -i %s", err, key))
	}
	return nil
}

// CloseTicketRequest cancels Ticket as a duplicate of DuplicateOf, both named
// by key.
type CloseTicketRequest struct {
	Ticket      string `json:"ticket"`
	DuplicateOf string `json:"duplicate_of"`
	Actor       string `json:"actor,omitempty"`
}

// CloseTicketResponse is the closed ticket, carrying its redirect pointer.
type CloseTicketResponse struct {
	Ticket work.Ticket `json:"ticket"`
}

func (l *Local) CloseTicket(ctx context.Context, req CloseTicketRequest) (CloseTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return CloseTicketResponse{}, Invalid(err)
	}
	targetID, err := l.store.ResolveTicketKey(ctx, req.DuplicateOf)
	if err != nil {
		return CloseTicketResponse{}, Invalid(err)
	}
	t, err := l.store.CloseAsDuplicate(ctx, id, targetID, req.Actor)
	if err != nil {
		return CloseTicketResponse{}, Invalid(err)
	}
	return CloseTicketResponse{Ticket: t}, nil
}

// TicketQueueRequest reads the whole queue and takes no arguments.
type TicketQueueRequest struct{}

// TicketQueueResponse is the queue in execution order, position by position.
type TicketQueueResponse struct {
	Tickets []work.Ticket `json:"tickets"`
}

func (l *Local) TicketQueue(ctx context.Context, _ TicketQueueRequest) (TicketQueueResponse, error) {
	tickets, err := l.store.Queue(ctx)
	if err != nil {
		return TicketQueueResponse{}, err
	}
	return TicketQueueResponse{Tickets: tickets}, nil
}

// TicketEventsRequest names the ticket whose lifecycle events to read.
type TicketEventsRequest struct {
	Ticket string `json:"ticket"`
}

// TicketEventsResponse is the events oldest first, with the ticket's canonical
// key so a caller can name it when the stream is empty.
type TicketEventsResponse struct {
	Key    string             `json:"key"`
	Events []work.TicketEvent `json:"events"`
}

func (l *Local) TicketEvents(ctx context.Context, req TicketEventsRequest) (TicketEventsResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return TicketEventsResponse{}, Invalid(err)
	}
	if _, err := l.store.GetTicket(ctx, id); err != nil {
		return TicketEventsResponse{}, Fail(KindInternal, err)
	}
	events, err := l.store.ListTicketEvents(ctx, id)
	if err != nil {
		return TicketEventsResponse{}, err
	}
	return TicketEventsResponse{Key: work.TicketKey(id), Events: events}, nil
}

// TicketTimelineRequest names the ticket whose story to assemble.
type TicketTimelineRequest struct {
	Ticket string `json:"ticket"`
}

// TicketTimelineResponse is the interleaved stream oldest first, with the
// ticket's canonical key so a caller can name it when nothing happened yet.
type TicketTimelineResponse struct {
	Key     string               `json:"key"`
	Entries []work.TimelineEntry `json:"entries"`
}

func (l *Local) TicketTimeline(ctx context.Context, req TicketTimelineRequest) (TicketTimelineResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return TicketTimelineResponse{}, Invalid(err)
	}
	entries, err := l.store.TicketTimeline(ctx, id)
	if err != nil {
		return TicketTimelineResponse{}, Invalid(err)
	}
	return TicketTimelineResponse{Key: work.TicketKey(id), Entries: entries}, nil
}

// updateTicket is the resolve-then-write every single-field ticket verb shares.
func (l *Local) updateTicket(ctx context.Context, key string, u work.TicketUpdate, actor string) (work.Ticket, error) {
	id, err := l.store.ResolveTicketKey(ctx, key)
	if err != nil {
		return work.Ticket{}, Invalid(err)
	}
	t, err := l.store.UpdateTicket(ctx, id, u, actor)
	if err != nil {
		return work.Ticket{}, Invalid(err)
	}
	return t, nil
}

var _ TicketOps = (*Local)(nil)
