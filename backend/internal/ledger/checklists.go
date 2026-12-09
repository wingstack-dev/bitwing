package ledger

import (
	"context"
	"errors"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// ChecklistOps covers the two surfaces that share the word "workflow":
// named checklists and their runs, and the ticket state machine with its
// transitions and evidence.
type ChecklistOps interface {
	// ListChecklists filters the latest version of every named checklist by a
	// substring of its name or title and answers with one page of the matches.
	ListChecklists(ctx context.Context, req ListChecklistsRequest) (ListChecklistsResponse, error)
	// ShowChecklist reads one published checklist version and its ordered steps.
	ShowChecklist(ctx context.Context, req ShowChecklistRequest) (ShowChecklistResponse, error)
	// PublishChecklist appends an immutable version under a checklist name.
	PublishChecklist(ctx context.Context, req PublishChecklistRequest) (PublishChecklistResponse, error)
	// StartChecklistRun snapshots a checklist version into a new run.
	StartChecklistRun(ctx context.Context, req StartChecklistRunRequest) (StartChecklistRunResponse, error)
	// ListChecklistRuns filters, counts and pages run summaries.
	ListChecklistRuns(ctx context.Context, req ListChecklistRunsRequest) (ListChecklistRunsResponse, error)
	// ShowChecklistRun reads one run's pinned checklist, progress and history.
	ShowChecklistRun(ctx context.Context, req ShowChecklistRunRequest) (ShowChecklistRunResponse, error)
	// NextChecklistStep reads the first unresolved step of a run and whether the
	// required work permits finishing.
	NextChecklistStep(ctx context.Context, req NextChecklistStepRequest) (NextChecklistStepResponse, error)
	// UpdateChecklistStep records one step's status, evidence and note, and
	// answers with the whole run as it now stands.
	UpdateChecklistStep(ctx context.Context, req UpdateChecklistStepRequest) (UpdateChecklistStepResponse, error)
	// FinishChecklistRun closes a run whose required steps all carry evidence.
	FinishChecklistRun(ctx context.Context, req FinishChecklistRunRequest) (FinishChecklistRunResponse, error)
	// CancelChecklistRun stops a run with a reason, keeping its progress.
	CancelChecklistRun(ctx context.Context, req CancelChecklistRunRequest) (CancelChecklistRunResponse, error)

	// ListTicketWorkflows reads every published ticket workflow version.
	ListTicketWorkflows(ctx context.Context, req ListTicketWorkflowsRequest) (ListTicketWorkflowsResponse, error)
	// ShowTicketWorkflow reads one ticket workflow version, latest by default.
	ShowTicketWorkflow(ctx context.Context, req ShowTicketWorkflowRequest) (ShowTicketWorkflowResponse, error)
	// PutTicketWorkflow appends an immutable ticket workflow version.
	PutTicketWorkflow(ctx context.Context, req PutTicketWorkflowRequest) (PutTicketWorkflowResponse, error)
	// TicketTransitions discovers the legal edges out of a ticket's current
	// state, each carrying the evidence it still lacks.
	TicketTransitions(ctx context.Context, req TicketTransitionsRequest) (TicketTransitionsResponse, error)
	// TransitionTicket applies one named edge from the ticket's pinned workflow.
	TransitionTicket(ctx context.Context, req TransitionTicketRequest) (TransitionTicketResponse, error)
	// TicketTransitionOccurrences reads the durable receipts a ticket's applied
	// transitions left, after a cursor.
	TicketTransitionOccurrences(ctx context.Context, req TicketTransitionOccurrencesRequest) (TicketTransitionOccurrencesResponse, error)
	// RecordWorkflowEvidence stores an opaque JSON payload against a ticket
	// under an evidence kind, which the transition gates then read.
	RecordWorkflowEvidence(ctx context.Context, req RecordWorkflowEvidenceRequest) (RecordWorkflowEvidenceResponse, error)
}

// ListChecklistsRequest selects and pages named checklists. An empty Query
// matches everything; a zero Page or Limit takes the first page of fifty.
type ListChecklistsRequest struct {
	Query string `json:"query,omitempty"`
	Page  int    `json:"page,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// ListChecklistsResponse is one page of matches. Matched counts every match,
// not just this page, and More reports that further pages exist.
type ListChecklistsResponse struct {
	Definitions []work.ChecklistDefinition `json:"definitions"`
	Matched     int                        `json:"matched"`
	More        bool                       `json:"more,omitempty"`
}

// ShowChecklistRequest names a checklist; a zero Version takes the latest.
type ShowChecklistRequest struct {
	Name    string `json:"name"`
	Version int    `json:"version,omitempty"`
}

// ShowChecklistResponse carries the published version that was read.
type ShowChecklistResponse struct {
	Definition work.ChecklistDefinition `json:"definition"`
}

// PublishChecklistRequest carries the definition to append, and optionally the
// latest version the caller believes it is appending to.
type PublishChecklistRequest struct {
	Publish work.ChecklistPublish `json:"publish"`
}

// PublishChecklistResponse carries the version as published, with the number
// the ledger allocated to it.
type PublishChecklistResponse struct {
	Definition work.ChecklistDefinition `json:"definition"`
}

// StartChecklistRunRequest names the checklist to snapshot and the context the
// run records.
type StartChecklistRunRequest struct {
	Start work.ChecklistStart `json:"start"`
}

// StartChecklistRunResponse carries the run as started.
type StartChecklistRunResponse struct {
	Run work.ChecklistRun `json:"run"`
}

// ListChecklistRunsRequest filters and pages runs.
type ListChecklistRunsRequest struct {
	Filter work.ChecklistRunFilter `json:"filter"`
}

// ListChecklistRunsResponse carries one page of run summaries with the counts
// a caller needs to offer the next page.
type ListChecklistRunsResponse struct {
	Page work.ChecklistRunPage `json:"page"`
}

// ShowChecklistRunRequest names a run by its WR-n key.
type ShowChecklistRunRequest struct {
	Run string `json:"run"`
}

// ShowChecklistRunResponse carries the run with its steps and audit history.
type ShowChecklistRunResponse struct {
	Run work.ChecklistRun `json:"run"`
}

// NextChecklistStepRequest names a run by its WR-n key.
type NextChecklistStepRequest struct {
	Run string `json:"run"`
}

// NextChecklistStepResponse carries the first unresolved step, absent when the
// run has none left, alongside the run's own heading.
type NextChecklistStepResponse struct {
	Next work.ChecklistNext `json:"next"`
}

// UpdateChecklistStepRequest names the run and step to record against, and the
// status, evidence and note that replace what the step holds.
type UpdateChecklistStepRequest struct {
	Run    string                   `json:"run"`
	Step   string                   `json:"step"`
	Update work.ChecklistStepUpdate `json:"update"`
}

// UpdateChecklistStepResponse carries the whole run after the write.
type UpdateChecklistStepResponse struct {
	Run work.ChecklistRun `json:"run"`
}

// FinishChecklistRunRequest names the run to close and who closed it.
type FinishChecklistRunRequest struct {
	Run    string               `json:"run"`
	Finish work.ChecklistFinish `json:"finish"`
}

// FinishChecklistRunResponse carries the finished run.
type FinishChecklistRunResponse struct {
	Run work.ChecklistRun `json:"run"`
}

// CancelChecklistRunRequest names the run to stop and why.
type CancelChecklistRunRequest struct {
	Run    string               `json:"run"`
	Cancel work.ChecklistCancel `json:"cancel"`
}

// CancelChecklistRunResponse carries the cancelled run.
type CancelChecklistRunResponse struct {
	Run work.ChecklistRun `json:"run"`
}

// ListTicketWorkflowsRequest takes no arguments; every version is returned.
type ListTicketWorkflowsRequest struct{}

// ListTicketWorkflowsResponse carries every published version, ordered by key
// then version.
type ListTicketWorkflowsResponse struct {
	Definitions []work.WorkflowDefinition `json:"definitions"`
}

// ShowTicketWorkflowRequest names a workflow; a zero Version takes the latest.
type ShowTicketWorkflowRequest struct {
	Key     string `json:"key"`
	Version int    `json:"version,omitempty"`
}

// ShowTicketWorkflowResponse carries the workflow version that was read.
type ShowTicketWorkflowResponse struct {
	Definition work.WorkflowDefinition `json:"definition"`
}

// PutTicketWorkflowRequest carries the definition to append; a zero Version
// asks the ledger to allocate the next one.
type PutTicketWorkflowRequest struct {
	Definition work.WorkflowDefinition `json:"definition"`
}

// PutTicketWorkflowResponse carries the version as published.
type PutTicketWorkflowResponse struct {
	Definition work.WorkflowDefinition `json:"definition"`
}

// TicketTransitionsRequest names the ticket to discover edges for. Revision
// only decides which revision-bound evidence requirements count as met.
type TicketTransitionsRequest struct {
	Ticket   string `json:"ticket"`
	Revision string `json:"revision,omitempty"`
}

// TicketTransitionsResponse carries the legal edges, each naming the evidence
// it still lacks.
type TicketTransitionsResponse struct {
	Transitions []work.TicketTransition `json:"transitions"`
}

// TransitionTicketRequest names the edge to apply. IdempotencyKey is the
// caller-stable identity a retry matches on, and is required.
type TransitionTicketRequest struct {
	Ticket         string `json:"ticket"`
	Name           string `json:"name"`
	Revision       string `json:"revision,omitempty"`
	Actor          string `json:"actor,omitempty"`
	IdempotencyKey string `json:"idempotency_key"`
}

// TransitionTicketResponse carries the moved ticket, its durable receipt, and
// whether this call replayed an earlier one rather than applying the edge.
type TransitionTicketResponse struct {
	Result work.WorkflowTransitionResult `json:"result"`
}

// TicketTransitionOccurrencesRequest names the ticket and the receipt id to
// read past; a zero After starts at the first receipt.
type TicketTransitionOccurrencesRequest struct {
	Ticket string `json:"ticket"`
	After  int64  `json:"after,omitempty"`
}

// TicketTransitionOccurrencesResponse carries the receipts in id order.
type TicketTransitionOccurrencesResponse struct {
	Occurrences []work.WorkflowTransitionOccurrence `json:"occurrences"`
}

// RecordWorkflowEvidenceRequest names the ticket and carries the evidence.
// Its Payload is opaque JSON the ledger stores and never reads.
type RecordWorkflowEvidenceRequest struct {
	Ticket   string                `json:"ticket"`
	Evidence work.WorkflowEvidence `json:"evidence"`
}

// RecordWorkflowEvidenceResponse carries the stored evidence with the identity
// and timestamp the ledger gave it.
type RecordWorkflowEvidenceResponse struct {
	Evidence work.WorkflowEvidence `json:"evidence"`
}

func (l *Local) ListChecklists(ctx context.Context, req ListChecklistsRequest) (ListChecklistsResponse, error) {
	limit, page := req.Limit, req.Page
	if limit == 0 {
		limit = 50
	}
	if page == 0 {
		page = 1
	}
	if limit < 1 || limit > 200 || page < 1 {
		return ListChecklistsResponse{}, Invalid(errors.New("limit must be 1..200 and page must be positive"))
	}
	defs, err := l.store.ListChecklists(ctx)
	if err != nil {
		return ListChecklistsResponse{}, err
	}
	needle := strings.ToLower(req.Query)
	selected := make([]work.ChecklistDefinition, 0, len(defs))
	for _, d := range defs {
		if strings.Contains(strings.ToLower(d.Name+" "+d.Title), needle) {
			selected = append(selected, d)
		}
	}
	// safety: a page far past the end would overflow (page-1)*limit, so the
	// offset is only computed for a page the matches could reach.
	start := len(selected)
	if page <= len(selected)/limit+1 {
		start = min((page-1)*limit, len(selected))
	}
	end := min(start+limit, len(selected))
	return ListChecklistsResponse{Definitions: selected[start:end], Matched: len(selected), More: end < len(selected)}, nil
}

func (l *Local) ShowChecklist(ctx context.Context, req ShowChecklistRequest) (ShowChecklistResponse, error) {
	def, err := l.store.GetChecklist(ctx, req.Name, req.Version)
	if err != nil {
		return ShowChecklistResponse{}, Invalid(err)
	}
	return ShowChecklistResponse{Definition: def}, nil
}

func (l *Local) PublishChecklist(ctx context.Context, req PublishChecklistRequest) (PublishChecklistResponse, error) {
	def, err := l.store.PublishChecklist(ctx, req.Publish)
	if err != nil {
		return PublishChecklistResponse{}, Invalid(err)
	}
	return PublishChecklistResponse{Definition: def}, nil
}

func (l *Local) StartChecklistRun(ctx context.Context, req StartChecklistRunRequest) (StartChecklistRunResponse, error) {
	run, err := l.store.StartChecklistRun(ctx, req.Start)
	if err != nil {
		return StartChecklistRunResponse{}, Invalid(err)
	}
	return StartChecklistRunResponse{Run: run}, nil
}

func (l *Local) ListChecklistRuns(ctx context.Context, req ListChecklistRunsRequest) (ListChecklistRunsResponse, error) {
	page, err := l.store.PageChecklistRuns(ctx, req.Filter)
	if err != nil {
		return ListChecklistRunsResponse{}, Invalid(err)
	}
	return ListChecklistRunsResponse{Page: page}, nil
}

func (l *Local) ShowChecklistRun(ctx context.Context, req ShowChecklistRunRequest) (ShowChecklistRunResponse, error) {
	id, err := work.ParseChecklistRunKey(req.Run)
	if err != nil {
		return ShowChecklistRunResponse{}, Invalid(err)
	}
	run, err := l.store.GetChecklistRun(ctx, id)
	if err != nil {
		return ShowChecklistRunResponse{}, Invalid(err)
	}
	return ShowChecklistRunResponse{Run: run}, nil
}

func (l *Local) NextChecklistStep(ctx context.Context, req NextChecklistStepRequest) (NextChecklistStepResponse, error) {
	id, err := work.ParseChecklistRunKey(req.Run)
	if err != nil {
		return NextChecklistStepResponse{}, Invalid(err)
	}
	next, err := l.store.NextChecklistStep(ctx, id)
	if err != nil {
		return NextChecklistStepResponse{}, Invalid(err)
	}
	return NextChecklistStepResponse{Next: next}, nil
}

func (l *Local) UpdateChecklistStep(ctx context.Context, req UpdateChecklistStepRequest) (UpdateChecklistStepResponse, error) {
	id, err := work.ParseChecklistRunKey(req.Run)
	if err != nil {
		return UpdateChecklistStepResponse{}, Invalid(err)
	}
	run, err := l.store.UpdateChecklistStep(ctx, id, req.Step, req.Update)
	if err != nil {
		return UpdateChecklistStepResponse{}, Invalid(err)
	}
	return UpdateChecklistStepResponse{Run: run}, nil
}

func (l *Local) FinishChecklistRun(ctx context.Context, req FinishChecklistRunRequest) (FinishChecklistRunResponse, error) {
	id, err := work.ParseChecklistRunKey(req.Run)
	if err != nil {
		return FinishChecklistRunResponse{}, Invalid(err)
	}
	run, err := l.store.FinishChecklistRun(ctx, id, req.Finish)
	if err != nil {
		return FinishChecklistRunResponse{}, Invalid(err)
	}
	return FinishChecklistRunResponse{Run: run}, nil
}

func (l *Local) CancelChecklistRun(ctx context.Context, req CancelChecklistRunRequest) (CancelChecklistRunResponse, error) {
	id, err := work.ParseChecklistRunKey(req.Run)
	if err != nil {
		return CancelChecklistRunResponse{}, Invalid(err)
	}
	run, err := l.store.CancelChecklistRun(ctx, id, req.Cancel)
	if err != nil {
		return CancelChecklistRunResponse{}, Invalid(err)
	}
	return CancelChecklistRunResponse{Run: run}, nil
}

func (l *Local) ListTicketWorkflows(ctx context.Context, _ ListTicketWorkflowsRequest) (ListTicketWorkflowsResponse, error) {
	defs, err := l.store.ListWorkflows(ctx)
	if err != nil {
		return ListTicketWorkflowsResponse{}, err
	}
	return ListTicketWorkflowsResponse{Definitions: defs}, nil
}

func (l *Local) ShowTicketWorkflow(ctx context.Context, req ShowTicketWorkflowRequest) (ShowTicketWorkflowResponse, error) {
	def, err := l.store.GetWorkflow(ctx, req.Key, req.Version)
	if err != nil {
		return ShowTicketWorkflowResponse{}, Fail(KindNotFound, err)
	}
	return ShowTicketWorkflowResponse{Definition: def}, nil
}

func (l *Local) PutTicketWorkflow(ctx context.Context, req PutTicketWorkflowRequest) (PutTicketWorkflowResponse, error) {
	def, err := l.store.PutWorkflow(ctx, req.Definition)
	if err != nil {
		return PutTicketWorkflowResponse{}, Fail(KindInvalid, err)
	}
	return PutTicketWorkflowResponse{Definition: def}, nil
}

func (l *Local) TicketTransitions(ctx context.Context, req TicketTransitionsRequest) (TicketTransitionsResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return TicketTransitionsResponse{}, Invalid(err)
	}
	edges, err := l.store.TicketTransitions(ctx, id, req.Revision)
	if err != nil {
		return TicketTransitionsResponse{}, Fail(KindNotFound, err)
	}
	return TicketTransitionsResponse{Transitions: edges}, nil
}

func (l *Local) TransitionTicket(ctx context.Context, req TransitionTicketRequest) (TransitionTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return TransitionTicketResponse{}, Invalid(err)
	}
	result, err := l.store.TransitionTicket(ctx, id, req.Name, req.Revision, req.Actor, req.IdempotencyKey)
	if err != nil {
		return TransitionTicketResponse{}, Fail(KindConflict, err)
	}
	return TransitionTicketResponse{Result: result}, nil
}

func (l *Local) TicketTransitionOccurrences(ctx context.Context, req TicketTransitionOccurrencesRequest) (TicketTransitionOccurrencesResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return TicketTransitionOccurrencesResponse{}, Invalid(err)
	}
	occurrences, err := l.store.ListWorkflowTransitionOccurrences(ctx, id, req.After)
	if err != nil {
		return TicketTransitionOccurrencesResponse{}, Fail(KindNotFound, err)
	}
	return TicketTransitionOccurrencesResponse{Occurrences: occurrences}, nil
}

func (l *Local) RecordWorkflowEvidence(ctx context.Context, req RecordWorkflowEvidenceRequest) (RecordWorkflowEvidenceResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return RecordWorkflowEvidenceResponse{}, Invalid(err)
	}
	evidence, err := l.store.RecordWorkflowEvidence(ctx, id, req.Evidence)
	if err != nil {
		return RecordWorkflowEvidenceResponse{}, Fail(KindInvalid, err)
	}
	return RecordWorkflowEvidenceResponse{Evidence: evidence}, nil
}

var _ ChecklistOps = (*Local)(nil)
