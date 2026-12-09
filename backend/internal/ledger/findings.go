package ledger

import (
	"context"
	"errors"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// FindingOps are the finding-ledger verbs: the observations a check run or a
// person records, and the two doors out of the ledger, promotion and dismissal.
type FindingOps interface {
	// ListFindings returns the findings a filter matches, most severe first,
	// and reports whether the filter's limit cut the listing short.
	ListFindings(ctx context.Context, req ListFindingsRequest) (ListFindingsResponse, error)
	// ShowFinding returns one finding, labels attached.
	ShowFinding(ctx context.Context, req ShowFindingRequest) (ShowFindingResponse, error)
	// AddFinding records one observation entered by hand rather than reported
	// by a check, refreshing the existing row when the fingerprint repeats.
	AddFinding(ctx context.Context, req AddFindingRequest) (AddFindingResponse, error)
	// RecordCheckRun applies one run of a check: what it reported is upserted,
	// and the source's open findings it no longer reports are resolved.
	RecordCheckRun(ctx context.Context, req RecordCheckRunRequest) (RecordCheckRunResponse, error)
	// ListCheckSources returns the current health of every check that has ever
	// recorded a run, so one that stopped running is visible.
	ListCheckSources(ctx context.Context, req ListCheckSourcesRequest) (ListCheckSourcesResponse, error)
	// PromoteFinding mints a ticket from an open finding and links the two,
	// answering with both sides of the link.
	PromoteFinding(ctx context.Context, req PromoteFindingRequest) (PromoteFindingResponse, error)
	// DismissFinding marks an open or resolved finding wont_fix, with the
	// durable reason it is never re-litigated on.
	DismissFinding(ctx context.Context, req DismissFindingRequest) (DismissFindingResponse, error)
}

// ListFindingsRequest carries the filter whole, including its limit.
type ListFindingsRequest struct {
	Filter work.FindingFilter `json:"filter"`
}

// ListFindingsResponse holds the page and whether the limit hid further matches.
type ListFindingsResponse struct {
	Findings  []work.Finding `json:"findings"`
	Truncated bool           `json:"truncated"`
}

// ShowFindingRequest names the finding by its ledger id.
type ShowFindingRequest struct {
	ID int64 `json:"id"`
}

// ShowFindingResponse holds the finding.
type ShowFindingResponse struct {
	Finding work.Finding `json:"finding"`
}

// AddFindingRequest carries the observation as entered, actor included.
type AddFindingRequest struct {
	Finding work.ManualFinding `json:"finding"`
}

// AddFindingResponse holds the finding as the ledger now records it.
type AddFindingResponse struct {
	Finding work.Finding `json:"finding"`
}

// RecordCheckRunRequest carries one run: its source, its outcome and whatever
// it reported.
type RecordCheckRunRequest struct {
	Report work.RunReport `json:"report"`
}

// RecordCheckRunResponse summarizes what the run changed in the ledger.
type RecordCheckRunResponse struct {
	Result work.RecordResult `json:"result"`
}

// ListCheckSourcesRequest takes no arguments; the view is the whole board.
type ListCheckSourcesRequest struct{}

// ListCheckSourcesResponse holds one entry per check that has recorded a run.
type ListCheckSourcesResponse struct {
	Sources []work.CheckSource `json:"sources"`
}

// PromoteFindingRequest names the finding and overrides the ticket it mints.
// Empty Priority and Repo default from the finding; Force files one that has
// not sustained yet.
type PromoteFindingRequest struct {
	ID       int64  `json:"id"`
	Priority string `json:"priority,omitempty"`
	Repo     string `json:"repo,omitempty"`
	Force    bool   `json:"force,omitempty"`
}

// PromoteFindingResponse holds both sides of the link promotion made.
type PromoteFindingResponse struct {
	Finding work.Finding `json:"finding"`
	Ticket  work.Ticket  `json:"ticket"`
}

// DismissFindingRequest names the finding and why it is wont_fix.
type DismissFindingRequest struct {
	ID     int64  `json:"id"`
	Reason string `json:"reason"`
}

// DismissFindingResponse holds the dismissed finding.
type DismissFindingResponse struct {
	Finding work.Finding `json:"finding"`
}

func (l *Local) ListFindings(ctx context.Context, req ListFindingsRequest) (ListFindingsResponse, error) {
	page := req.Filter
	// safety: one extra row answers "is there more" without a second count query.
	if page.Limit > 0 {
		page.Limit++
	}
	findings, err := l.store.ListFindings(ctx, page)
	if err != nil {
		return ListFindingsResponse{}, err
	}
	truncated := req.Filter.Limit > 0 && len(findings) > req.Filter.Limit
	if truncated {
		findings = findings[:req.Filter.Limit]
	}
	return ListFindingsResponse{Findings: findings, Truncated: truncated}, nil
}

func (l *Local) ShowFinding(ctx context.Context, req ShowFindingRequest) (ShowFindingResponse, error) {
	fnd, err := l.store.GetFinding(ctx, req.ID)
	if err != nil {
		return ShowFindingResponse{}, NotFound(err)
	}
	return ShowFindingResponse{Finding: fnd}, nil
}

func (l *Local) AddFinding(ctx context.Context, req AddFindingRequest) (AddFindingResponse, error) {
	fnd, err := l.store.AddFinding(ctx, req.Finding)
	if err != nil {
		return AddFindingResponse{}, Invalid(err)
	}
	return AddFindingResponse{Finding: fnd}, nil
}

func (l *Local) RecordCheckRun(ctx context.Context, req RecordCheckRunRequest) (RecordCheckRunResponse, error) {
	res, err := l.store.RecordRun(ctx, req.Report)
	if err != nil {
		return RecordCheckRunResponse{}, Invalid(err)
	}
	return RecordCheckRunResponse{Result: res}, nil
}

func (l *Local) ListCheckSources(ctx context.Context, _ ListCheckSourcesRequest) (ListCheckSourcesResponse, error) {
	sources, err := l.store.ListCheckSources(ctx)
	if err != nil {
		return ListCheckSourcesResponse{}, err
	}
	return ListCheckSourcesResponse{Sources: sources}, nil
}

func (l *Local) PromoteFinding(ctx context.Context, req PromoteFindingRequest) (PromoteFindingResponse, error) {
	// safety: promotion reports a missing finding and an unpromotable one the
	// same way, so the read ahead of it is what keeps the two kinds apart.
	if _, err := l.store.GetFinding(ctx, req.ID); err != nil {
		return PromoteFindingResponse{}, NotFound(err)
	}
	fnd, t, err := l.store.PromoteFindingToTicket(ctx, req.ID, req.Priority, req.Repo, req.Force)
	if err != nil {
		return PromoteFindingResponse{}, Conflict(err)
	}
	return PromoteFindingResponse{Finding: fnd, Ticket: t}, nil
}

func (l *Local) DismissFinding(ctx context.Context, req DismissFindingRequest) (DismissFindingResponse, error) {
	if strings.TrimSpace(req.Reason) == "" {
		return DismissFindingResponse{}, Invalid(errors.New("a reason for dismissing is required"))
	}
	// safety: dismissal reports a missing finding and a terminal one the same
	// way, so the read ahead of it is what keeps the two kinds apart.
	if _, err := l.store.GetFinding(ctx, req.ID); err != nil {
		return DismissFindingResponse{}, NotFound(err)
	}
	fnd, err := l.store.DismissFinding(ctx, req.ID, req.Reason)
	if err != nil {
		return DismissFindingResponse{}, Conflict(err)
	}
	return DismissFindingResponse{Finding: fnd}, nil
}

var _ FindingOps = (*Local)(nil)
