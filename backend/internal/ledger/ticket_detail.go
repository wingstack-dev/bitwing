package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// TicketDetailOps act on one ticket beyond its own fields: its status
// transitions, its links, its revisions, its extension namespaces and its
// snooze, plus the snapshot export that reads every ticket with its comments.
// Each method's request and response types and its Local implementation live
// in this file.
type TicketDetailOps interface {
	// SetTicketStatus moves a ticket to a new status. Reason is the
	// cancellation's own words and is accepted only alongside cancelled.
	SetTicketStatus(ctx context.Context, req SetTicketStatusRequest) (SetTicketStatusResponse, error)
	// CompleteTicket runs the whole closing sequence from one report: the
	// in_flight transition that pins the delivery profiles, every required
	// stage those profiles still block completion on, the report itself, and
	// the move to done. Steps names what it did, for a caller that reports
	// progress. With Summary instead of Report it is the short close: a
	// P2 or P3 ticket that already carries evidence and owes no required
	// stage closes on one sentence.
	CompleteTicket(ctx context.Context, req CompleteTicketRequest) (CompleteTicketResponse, error)
	// LinkTickets records a typed edge between two tickets.
	LinkTickets(ctx context.Context, req LinkTicketsRequest) (LinkTicketsResponse, error)
	// UnlinkTickets removes a typed edge between two tickets.
	UnlinkTickets(ctx context.Context, req UnlinkTicketsRequest) (UnlinkTicketsResponse, error)
	// TicketRevisions lists a ticket's prior titles and descriptions, newest
	// first.
	TicketRevisions(ctx context.Context, req TicketRevisionsRequest) (TicketRevisionsResponse, error)
	// RevertTicket restores one ticket field from one of its revisions.
	RevertTicket(ctx context.Context, req RevertTicketRequest) (RevertTicketResponse, error)
	// GetTicketExt reads one namespace's payload back verbatim.
	GetTicketExt(ctx context.Context, req GetTicketExtRequest) (GetTicketExtResponse, error)
	// SetTicketExt replaces one namespace's payload; namespaces do not merge.
	SetTicketExt(ctx context.Context, req SetTicketExtRequest) (SetTicketExtResponse, error)
	// ListTicketExt lists every namespace on a ticket.
	ListTicketExt(ctx context.Context, req ListTicketExtRequest) (ListTicketExtResponse, error)
	// ClearTicketExt removes one namespace, leaving every other one intact.
	ClearTicketExt(ctx context.Context, req ClearTicketExtRequest) (ClearTicketExtResponse, error)
	// SnoozeTicket sets a ticket's own wake instant, or clears it when Until
	// is nil.
	SnoozeTicket(ctx context.Context, req SnoozeTicketRequest) (SnoozeTicketResponse, error)
	// SnoozeGroup sets a group's own wake instant, or clears it when Until is
	// nil.
	SnoozeGroup(ctx context.Context, req SnoozeGroupRequest) (SnoozeGroupResponse, error)
	// ExportTickets reads every matching ticket together with its comments, so
	// a snapshot is one call rather than one per ticket.
	ExportTickets(ctx context.Context, req ExportTicketsRequest) (ExportTicketsResponse, error)
}

// SetTicketStatusRequest names the ticket, the status it moves to, and who
// moved it.
type SetTicketStatusRequest struct {
	Key    string `json:"key"`
	Status string `json:"status"`
	Actor  string `json:"actor,omitempty"`
	// AuthorizedBy names the human behind a delegated owner move; it is
	// recorded on the transition event, never on the ticket.
	AuthorizedBy string `json:"authorized_by,omitempty"`
	// Reason is a pointer so an absent reason and a blank one stay different
	// answers: nil leaves the stored reason alone, and a blank one is refused.
	Reason *string `json:"reason,omitempty"`
}

// SetTicketStatusResponse carries the ticket as it stands after the move.
type SetTicketStatusResponse struct {
	Ticket work.Ticket `json:"ticket"`
}

func (l *Local) SetTicketStatus(ctx context.Context, req SetTicketStatusRequest) (SetTicketStatusResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Key)
	if err != nil {
		return SetTicketStatusResponse{}, Invalid(err)
	}
	// safety: the move into cancelled must say why; a ticket already cancelled
	// keeps its recorded reason when none is given, and the store refuses a
	// blank one on either path.
	if req.Status == work.StatusCancelled && (req.Reason == nil || strings.TrimSpace(*req.Reason) == "") {
		current, err := l.store.GetTicket(ctx, id)
		if err != nil {
			return SetTicketStatusResponse{}, Fail(KindInternal, err)
		}
		if current.Status != work.StatusCancelled {
			return SetTicketStatusResponse{}, Invalid(errors.New("--reason is required when cancelling, so the ledger records why\n  example: bitwing ticket status -i BW-3 -s cancelled --reason \"superseded by BW-9\""))
		}
	}
	update := work.TicketUpdate{Status: &req.Status, AuthorizedBy: req.AuthorizedBy, Cancel: req.Reason}
	ticket, err := l.store.UpdateTicket(ctx, id, update, req.Actor)
	if err != nil {
		return SetTicketStatusResponse{}, Fail(KindInvalid, closingReportHint(err, req.Status, work.TicketKey(id)))
	}
	return SetTicketStatusResponse{Ticket: ticket}, nil
}

// CompleteTicketRequest carries the closing report the whole sequence is
// driven from, or for a short close the one-sentence Summary in its place.
type CompleteTicketRequest struct {
	Key     string `json:"key"`
	Report  string `json:"report"`
	Summary string `json:"summary,omitempty"`
	Actor   string `json:"actor,omitempty"`
}

// CompleteTicketResponse carries the closed ticket and, in order, what the
// sequence did on the way there.
type CompleteTicketResponse struct {
	Ticket work.Ticket `json:"ticket"`
	Steps  []string    `json:"steps,omitempty"`
}

func (l *Local) CompleteTicket(ctx context.Context, req CompleteTicketRequest) (CompleteTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Key)
	if err != nil {
		return CompleteTicketResponse{}, Invalid(err)
	}
	if req.Summary != "" {
		if req.Report != "" {
			return CompleteTicketResponse{}, Invalid(errors.New("pass a closing report or a short-close summary, not both"))
		}
		return l.closeShort(ctx, id, req)
	}
	// safety: validated before anything is written, so an incomplete report
	// leaves the ticket where it was.
	if err := work.ValidateFinishReport(req.Report); err != nil {
		return CompleteTicketResponse{}, Invalid(fmt.Errorf("%w\n  see the template: bitwing ticket report --scaffold -i %s", err, work.TicketKey(id)))
	}
	ticket, err := l.store.GetTicket(ctx, id)
	if err != nil {
		return CompleteTicketResponse{}, Fail(KindInternal, err)
	}
	if ticket.Status == work.StatusDone {
		return CompleteTicketResponse{}, Conflict(fmt.Errorf("%s is already done", ticket.Key))
	}
	var steps []string
	// safety: the in_flight transition pins the delivery profiles the stage
	// attempts then settle, and the terminal transition refuses until they
	// carry a disposition.
	if ticket.Status != work.StatusInFlight {
		inFlight := work.StatusInFlight
		if ticket, err = l.store.UpdateTicket(ctx, id, work.TicketUpdate{Status: &inFlight}, req.Actor); err != nil {
			return CompleteTicketResponse{}, Fail(KindInvalid, err)
		}
		steps = append(steps, ticket.Key+" is in_flight")
	}
	settled, err := l.settleBlockingStages(ctx, id, req.Report, req.Actor)
	if err != nil {
		return CompleteTicketResponse{}, Fail(KindInvalid, afterSteps(err, steps))
	}
	steps = append(steps, settled...)
	if _, err := l.store.AddComment(ctx, id, req.Actor, req.Report); err != nil {
		return CompleteTicketResponse{}, Fail(KindInvalid, afterSteps(err, steps))
	}
	steps = append(steps, "closing report recorded")
	done := work.StatusDone
	ticket, err = l.store.UpdateTicket(ctx, id, work.TicketUpdate{Status: &done}, req.Actor)
	if err != nil {
		return CompleteTicketResponse{}, Fail(KindInvalid, afterSteps(err, steps))
	}
	return CompleteTicketResponse{Ticket: ticket, Steps: steps}, nil
}

// closeShort closes a low-stakes ticket on one sentence. Everything that would
// refuse it is checked before the report is written, so a refused short close
// leaves the ticket where it was.
func (l *Local) closeShort(ctx context.Context, id int64, req CompleteTicketRequest) (CompleteTicketResponse, error) {
	summary := strings.TrimSpace(req.Summary)
	key := work.TicketKey(id)
	fullReport := fmt.Sprintf("\n  close it with the full report: bitwing ticket report --scaffold -i %s", key)
	if summary == "" || strings.ContainsAny(summary, "\r\n") {
		return CompleteTicketResponse{}, Invalid(errors.New("--summary is one sentence on one line" + fullReport))
	}
	ticket, err := l.store.GetTicket(ctx, id)
	if err != nil {
		return CompleteTicketResponse{}, Fail(KindInternal, err)
	}
	if !ticket.UsesDefaultWorkflow() {
		return CompleteTicketResponse{}, Invalid(fmt.Errorf("%s uses workflow %s@%d; use an explicit workflow transition", ticket.Key, ticket.WorkflowKey, ticket.WorkflowVersion))
	}
	if ticket.Status == work.StatusDone {
		return CompleteTicketResponse{}, Conflict(fmt.Errorf("%s is already done", key))
	}
	if ticket.Priority != "P2" && ticket.Priority != "P3" {
		return CompleteTicketResponse{}, Invalid(fmt.Errorf("%s is %s; a short close is only for P2 and P3 tickets%s", key, ticket.Priority, fullReport))
	}
	contract, err := l.store.TicketDeliveryContract(ctx, id)
	if err != nil {
		return CompleteTicketResponse{}, Fail(KindInternal, err)
	}
	var owed []string
	for _, ob := range contract.Obligations {
		if ob.Stage.Required && !ob.Satisfied {
			owed = append(owed, ob.Repository+"/"+ob.Stage.Key)
		}
	}
	if len(owed) > 0 {
		return CompleteTicketResponse{}, Invalid(fmt.Errorf("%s owes required delivery stages (%s), which a short close does not settle%s", key, strings.Join(owed, ", "), fullReport))
	}
	evidence, err := l.store.ListWorkflowEvidence(ctx, id)
	if err != nil {
		return CompleteTicketResponse{}, Fail(KindInternal, err)
	}
	if len(evidence) == 0 {
		return CompleteTicketResponse{}, Invalid(fmt.Errorf("%s has no recorded evidence; a short close needs at least one\n  record a landed commit: bitwing ticket record-landings --repo <path>\n  or record evidence: bitwing ticket evidence -i %s --kind <kind>", key, key))
	}
	if _, err := l.store.AddComment(ctx, id, req.Actor, shortCloseReport(summary, evidence)); err != nil {
		return CompleteTicketResponse{}, Fail(KindInvalid, err)
	}
	steps := []string{"short closing report recorded"}
	done := work.StatusDone
	ticket, err = l.store.UpdateTicket(ctx, id, work.TicketUpdate{Status: &done}, req.Actor)
	if err != nil {
		return CompleteTicketResponse{}, Fail(KindInvalid, afterSteps(err, steps))
	}
	return CompleteTicketResponse{Ticket: ticket, Steps: steps}, nil
}

// shortCloseReport carries the Summary and Done headings a closing report is
// found by, so readers of the latest report see a short close too.
func shortCloseReport(summary string, evidence []work.WorkflowEvidence) string {
	var b strings.Builder
	b.WriteString("## Summary\n" + summary + "\n\n## Done\nEvidence:\n")
	for _, e := range evidence {
		line := "- " + e.Kind
		if e.Revision != "" {
			line += " " + e.Revision
		}
		var landing work.Landing
		if e.Kind == work.EvidenceLandedCommit && json.Unmarshal(e.Payload, &landing) == nil && landing.Subject != "" {
			line += fmt.Sprintf(" %q", landing.Subject)
			if landing.Repository != "" {
				line += " (" + landing.Repository + ")"
			}
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// afterSteps names what a failed sequence had already committed, since the
// caller sees no step lines when the operation errors.
func afterSteps(err error, steps []string) error {
	if len(steps) == 0 {
		return err
	}
	return fmt.Errorf("%w (already done: %s)", err, strings.Join(steps, "; "))
}

// settleBlockingStages disposes of every pinned obligation that would refuse
// the move to done, and only those: an optional stage stays open rather than
// being marked success by an operation that ran no check. It answers with one
// line per settled obligation.
func (l *Local) settleBlockingStages(ctx context.Context, id int64, body, actor string) ([]string, error) {
	contract, err := l.store.TicketDeliveryContract(ctx, id)
	if err != nil {
		return nil, err
	}
	decisions, _ := work.ParseDocSections(body).Get(work.SecDecisions)
	payload, err := json.Marshal(map[string]string{"decisions": decisions})
	if err != nil {
		return nil, err
	}
	var settled []string
	for _, ob := range contract.Obligations {
		if ob.Satisfied || !ob.Stage.Required || ob.Stage.Key != work.StageDeliveryDecision {
			continue
		}
		var evidenceIDs []int64
		for _, kind := range ob.Stage.EvidenceKinds {
			evidence, err := l.store.RecordWorkflowEvidence(ctx, id, work.WorkflowEvidence{
				Kind: kind, Payload: payload, Actor: actor,
			})
			if err != nil {
				return nil, err
			}
			evidenceIDs = append(evidenceIDs, evidence.ID)
		}
		run, err := l.store.StartDeliveryStage(ctx, id, ob.Repository, ob.Stage.Key, actor, "", "")
		if err != nil {
			return nil, err
		}
		if _, err := l.store.CompleteDeliveryStage(ctx, id, run.ID, actor, work.StageOutcomeSuccess, "", evidenceIDs, "", ""); err != nil {
			return nil, err
		}
		settled = append(settled, ob.Repository+"/"+ob.Stage.Key+" settled")
	}
	return settled, nil
}

// closingReportHint points a close blocked by open obligations at the flag that
// settles them in the same call.
func closingReportHint(err error, status, key string) error {
	if status != work.StatusDone || !errors.Is(err, work.ErrDeliveryDispositions) {
		return err
	}
	return fmt.Errorf("%w\n  settle them from the closing report: bitwing ticket status -i %s -s done --report-file report.md", err, key)
}

// LinkTicketsRequest names both ends by the keys a caller typed and the edge
// between them.
type LinkTicketsRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

// LinkTicketsResponse carries the recorded edge.
type LinkTicketsResponse struct {
	Link work.TicketLink `json:"link"`
}

func (l *Local) LinkTickets(ctx context.Context, req LinkTicketsRequest) (LinkTicketsResponse, error) {
	from, to, err := l.resolveLinkEnds(ctx, req.From, req.To)
	if err != nil {
		return LinkTicketsResponse{}, err
	}
	link, err := l.store.LinkTickets(ctx, from, to, req.Type)
	if err != nil {
		return LinkTicketsResponse{}, Fail(KindConflict, err)
	}
	return LinkTicketsResponse{Link: link}, nil
}

// UnlinkTicketsRequest names both ends by the keys a caller typed and the edge
// to remove.
type UnlinkTicketsRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

// UnlinkTicketsResponse names the removed edge in canonical keys. It carries no
// timestamp: the edge is gone.
type UnlinkTicketsResponse struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

func (l *Local) UnlinkTickets(ctx context.Context, req UnlinkTicketsRequest) (UnlinkTicketsResponse, error) {
	from, to, err := l.resolveLinkEnds(ctx, req.From, req.To)
	if err != nil {
		return UnlinkTicketsResponse{}, err
	}
	if err := l.store.UnlinkTickets(ctx, from, to, req.Type); err != nil {
		return UnlinkTicketsResponse{}, Fail(KindNotFound, err)
	}
	return UnlinkTicketsResponse{From: work.TicketKey(from), To: work.TicketKey(to), Type: req.Type}, nil
}

func (l *Local) resolveLinkEnds(ctx context.Context, fromKey, toKey string) (int64, int64, error) {
	from, err := l.store.ResolveTicketKey(ctx, fromKey)
	if err != nil {
		return 0, 0, Invalid(err)
	}
	to, err := l.store.ResolveTicketKey(ctx, toKey)
	if err != nil {
		return 0, 0, Invalid(err)
	}
	return from, to, nil
}

// TicketRevisionsRequest names the ticket whose history is read.
type TicketRevisionsRequest struct {
	Key string `json:"key"`
}

// TicketRevisionsResponse carries the ticket's revisions, newest first.
type TicketRevisionsResponse struct {
	Revisions []work.Revision `json:"revisions"`
}

func (l *Local) TicketRevisions(ctx context.Context, req TicketRevisionsRequest) (TicketRevisionsResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Key)
	if err != nil {
		return TicketRevisionsResponse{}, Invalid(err)
	}
	if _, err := l.store.GetTicket(ctx, id); err != nil {
		return TicketRevisionsResponse{}, Fail(KindInternal, err)
	}
	revisions, err := l.store.ListRevisions(ctx, "ticket", work.TicketKey(id))
	if err != nil {
		return TicketRevisionsResponse{}, err
	}
	return TicketRevisionsResponse{Revisions: revisions}, nil
}

// RevertTicketRequest names the ticket and the revision to restore it from.
type RevertTicketRequest struct {
	Key      string `json:"key"`
	Revision int64  `json:"revision"`
	Actor    string `json:"actor,omitempty"`
}

// RevertTicketResponse carries the restored ticket and names what was restored
// from where.
type RevertTicketResponse struct {
	Ticket   work.Ticket `json:"ticket"`
	Field    string      `json:"field"`
	Revision int64       `json:"revision"`
}

func (l *Local) RevertTicket(ctx context.Context, req RevertTicketRequest) (RevertTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Key)
	if err != nil {
		return RevertTicketResponse{}, Invalid(err)
	}
	rev, err := l.store.GetRevision(ctx, req.Revision)
	if err != nil {
		return RevertTicketResponse{}, NotFound(err)
	}
	if rev.Entity != "ticket" || rev.EntityKey != work.TicketKey(id) {
		return RevertTicketResponse{}, Invalid(fmt.Errorf("revision %d belongs to %s %s, not %s", rev.ID, rev.Entity, rev.EntityKey, work.TicketKey(id)))
	}
	var update work.TicketUpdate
	switch rev.Field {
	case "title":
		update.Title = &rev.Value
	case "body":
		update.Body = &rev.Value
	default:
		return RevertTicketResponse{}, Invalid(fmt.Errorf("revision field %q is not revertible", rev.Field))
	}
	ticket, err := l.store.UpdateTicket(ctx, id, update, req.Actor)
	if err != nil {
		return RevertTicketResponse{}, Fail(KindInvalid, err)
	}
	return RevertTicketResponse{Ticket: ticket, Field: rev.Field, Revision: rev.ID}, nil
}

// GetTicketExtRequest names the ticket and the namespace to read.
type GetTicketExtRequest struct {
	Key       string `json:"key"`
	Namespace string `json:"namespace"`
}

// GetTicketExtResponse carries the stored payload verbatim.
type GetTicketExtResponse struct {
	Field work.ExtField `json:"field"`
}

func (l *Local) GetTicketExt(ctx context.Context, req GetTicketExtRequest) (GetTicketExtResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Key)
	if err != nil {
		return GetTicketExtResponse{}, Invalid(err)
	}
	field, err := l.store.GetExt(ctx, id, req.Namespace)
	if err != nil {
		return GetTicketExtResponse{}, Fail(KindInvalid, err)
	}
	return GetTicketExtResponse{Field: field}, nil
}

// SetTicketExtRequest names the ticket, the namespace that owns the payload,
// and the payload itself.
type SetTicketExtRequest struct {
	Key       string `json:"key"`
	Namespace string `json:"namespace"`
	// Data is bytes rather than json.RawMessage on purpose: a payload that is
	// not well-formed JSON must reach the store's validator with the same
	// message it would get locally, and only base64 carries those bytes.
	Data []byte `json:"data"`
}

// SetTicketExtResponse carries the namespace as it now stands.
type SetTicketExtResponse struct {
	Field work.ExtField `json:"field"`
}

func (l *Local) SetTicketExt(ctx context.Context, req SetTicketExtRequest) (SetTicketExtResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Key)
	if err != nil {
		return SetTicketExtResponse{}, Invalid(err)
	}
	field, err := l.store.SetExt(ctx, id, req.Namespace, bytes.TrimSpace(req.Data))
	if err != nil {
		return SetTicketExtResponse{}, Fail(KindInvalid, err)
	}
	return SetTicketExtResponse{Field: field}, nil
}

// ListTicketExtRequest names the ticket whose namespaces are listed.
type ListTicketExtRequest struct {
	Key string `json:"key"`
}

// ListTicketExtResponse carries every namespace on the ticket, and the
// canonical key so a caller can name the ticket in an empty answer.
type ListTicketExtResponse struct {
	Ticket string          `json:"ticket"`
	Fields []work.ExtField `json:"fields"`
}

func (l *Local) ListTicketExt(ctx context.Context, req ListTicketExtRequest) (ListTicketExtResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Key)
	if err != nil {
		return ListTicketExtResponse{}, Invalid(err)
	}
	fields, err := l.store.ListExt(ctx, id)
	if err != nil {
		return ListTicketExtResponse{}, err
	}
	return ListTicketExtResponse{Ticket: work.TicketKey(id), Fields: fields}, nil
}

// ClearTicketExtRequest names the ticket and the namespace to remove.
type ClearTicketExtRequest struct {
	Key       string `json:"key"`
	Namespace string `json:"namespace"`
}

// ClearTicketExtResponse reports whether the namespace was there to remove.
type ClearTicketExtResponse struct {
	Ticket    string `json:"ticket"`
	Namespace string `json:"namespace"`
	Removed   bool   `json:"removed"`
}

func (l *Local) ClearTicketExt(ctx context.Context, req ClearTicketExtRequest) (ClearTicketExtResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Key)
	if err != nil {
		return ClearTicketExtResponse{}, Invalid(err)
	}
	removed, err := l.store.ClearExt(ctx, id, req.Namespace)
	if err != nil {
		return ClearTicketExtResponse{}, Fail(KindInvalid, err)
	}
	return ClearTicketExtResponse{Ticket: work.TicketKey(id), Namespace: req.Namespace, Removed: removed}, nil
}

// SnoozeTicketRequest names the ticket and when it wakes; a nil Until clears
// the ticket's own snooze.
type SnoozeTicketRequest struct {
	Key   string     `json:"key"`
	Until *time.Time `json:"until,omitempty"`
	Actor string     `json:"actor,omitempty"`
}

// SnoozeTicketResponse carries the ticket with its own and effective wake
// instants.
type SnoozeTicketResponse struct {
	Ticket work.Ticket `json:"ticket"`
}

func (l *Local) SnoozeTicket(ctx context.Context, req SnoozeTicketRequest) (SnoozeTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Key)
	if err != nil {
		return SnoozeTicketResponse{}, Invalid(err)
	}
	ticket, err := l.store.SnoozeTicket(ctx, id, work.SnoozeUpdate{Until: req.Until, Actor: req.Actor})
	if err != nil {
		return SnoozeTicketResponse{}, Fail(KindInvalid, err)
	}
	return SnoozeTicketResponse{Ticket: ticket}, nil
}

// SnoozeGroupRequest names the group and when it wakes; a nil Until clears the
// group's own snooze.
type SnoozeGroupRequest struct {
	Key   string     `json:"key"`
	Until *time.Time `json:"until,omitempty"`
	Actor string     `json:"actor,omitempty"`
}

// SnoozeGroupResponse carries the group with its own and effective wake
// instants.
type SnoozeGroupResponse struct {
	Group work.Group `json:"group"`
}

func (l *Local) SnoozeGroup(ctx context.Context, req SnoozeGroupRequest) (SnoozeGroupResponse, error) {
	id, err := work.ParseGroupKey(req.Key)
	if err != nil {
		return SnoozeGroupResponse{}, Invalid(err)
	}
	group, err := l.store.SnoozeGroup(ctx, id, work.SnoozeUpdate{Until: req.Until, Actor: req.Actor})
	if err != nil {
		return SnoozeGroupResponse{}, Fail(KindInvalid, err)
	}
	return SnoozeGroupResponse{Group: group}, nil
}

// ExportTicketsRequest filters the snapshot. Snoozed tickets are always
// included: a snapshot that hid them would read as a deletion.
type ExportTicketsRequest struct {
	Status   string `json:"status,omitempty"`
	Priority string `json:"priority,omitempty"`
	Repo     string `json:"repo,omitempty"`
	Label    string `json:"label,omitempty"`
	All      bool   `json:"all,omitempty"`
}

// ExportedTicket is one ticket of a snapshot with the comments it carries.
type ExportedTicket struct {
	Ticket   work.Ticket    `json:"ticket"`
	Comments []work.Comment `json:"comments,omitempty"`
}

// ExportTicketsResponse carries the whole snapshot, in list order.
type ExportTicketsResponse struct {
	Tickets []ExportedTicket `json:"tickets"`
}

func (l *Local) ExportTickets(ctx context.Context, req ExportTicketsRequest) (ExportTicketsResponse, error) {
	tickets, err := l.store.ListTickets(ctx, work.TicketFilter{
		Snooze:   work.SnoozeAll,
		Status:   req.Status,
		Priority: req.Priority,
		Repo:     req.Repo,
		Label:    req.Label,
		All:      req.All,
	})
	if err != nil {
		return ExportTicketsResponse{}, Invalid(err)
	}
	out := make([]ExportedTicket, 0, len(tickets))
	for _, ticket := range tickets {
		comments, err := l.store.ListComments(ctx, ticket.ID)
		if err != nil {
			return ExportTicketsResponse{}, err
		}
		out = append(out, ExportedTicket{Ticket: ticket, Comments: comments})
	}
	return ExportTicketsResponse{Tickets: out}, nil
}

var _ TicketDetailOps = (*Local)(nil)
