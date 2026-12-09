package ledger

import (
	"context"
	"errors"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// ChoreOps are the standing-obligation verbs: the definitions, the runs they
// arbitrate one at a time, and the immutable outcome each run delivers.
//
// The chore scheduler is not here. It drives host-side liveness from a
// caller-supplied clock, so it stays on the machine that holds the ledger.
type ChoreOps interface {
	// AddChore registers a chore or edits an existing one, preserving its run
	// clock and history, and answers with the stored definition.
	AddChore(ctx context.Context, req AddChoreRequest) (AddChoreResponse, error)
	// ListChores lists every definition by name, optionally narrowed to one
	// executor profile.
	ListChores(ctx context.Context, req ListChoresRequest) (ListChoresResponse, error)
	// DueChores lists the enabled definitions whose cadence has elapsed and
	// that have no live run.
	DueChores(ctx context.Context, req DueChoresRequest) (DueChoresResponse, error)
	// ShowChore reads one definition by name.
	ShowChore(ctx context.Context, req ShowChoreRequest) (ShowChoreResponse, error)
	// ClaimChore creates the one live run a due chore may have. The same
	// holder claiming again resumes that run; a different holder is refused.
	ClaimChore(ctx context.Context, req ClaimChoreRequest) (ClaimChoreResponse, error)
	// ListChoreRuns reads one numbered page of run summaries, newest first.
	ListChoreRuns(ctx context.Context, req ListChoreRunsRequest) (ListChoreRunsResponse, error)
	// DescribeChoreOutcome reports the envelope one run expects, prefilled from
	// the contract the run snapshotted at claim time.
	DescribeChoreOutcome(ctx context.Context, req DescribeChoreOutcomeRequest) (DescribeChoreOutcomeResponse, error)
	// DeliverChoreOutcome commits one versioned envelope and the run's terminal
	// state together. An exact replay answers with the accepted receipt; any
	// rewrite is refused.
	DeliverChoreOutcome(ctx context.Context, req DeliverChoreOutcomeRequest) (DeliverChoreOutcomeResponse, error)
	// ListChoreOutcomes reads accepted receipts: one run's when RunID is set,
	// otherwise the whole history, optionally narrowed to one chore.
	ListChoreOutcomes(ctx context.Context, req ListChoreOutcomesRequest) (ListChoreOutcomesResponse, error)
}

// AddChoreRequest carries the definition to store. The caller assembles the
// contract; the store normalizes and validates it.
type AddChoreRequest struct {
	Chore work.Chore `json:"chore"`
}

// AddChoreResponse is the definition as the store now holds it.
type AddChoreResponse struct {
	Chore work.Chore `json:"chore"`
}

// ListChoresRequest optionally narrows the listing to one executor profile.
type ListChoresRequest struct {
	Executor string `json:"executor,omitempty"`
}

// ListChoresResponse holds every matching definition, ordered by name.
type ListChoresResponse struct {
	Chores []work.Chore `json:"chores"`
}

// DueChoresRequest optionally narrows the discovery to one executor profile.
type DueChoresRequest struct {
	Executor string `json:"executor,omitempty"`
}

// DueChoresResponse holds the definitions ready to be claimed.
type DueChoresResponse struct {
	Chores []work.Chore `json:"chores"`
}

// ShowChoreRequest names the definition to read.
type ShowChoreRequest struct {
	Name string `json:"name"`
}

// ShowChoreResponse is the one definition read.
type ShowChoreResponse struct {
	Chore work.Chore `json:"chore"`
}

// ClaimChoreRequest names the chore and the opaque identity taking it. Holder
// is resolved by the caller, so a routed claim is held by the machine that
// asked rather than by the ledger host.
type ClaimChoreRequest struct {
	Name   string `json:"name"`
	Holder string `json:"holder"`
}

// ClaimChoreResponse is the live run, whether freshly created or resumed.
type ClaimChoreResponse struct {
	Run work.ChoreRun `json:"run"`
}

// ListChoreRunsRequest selects the page to read.
//
// work.ChoreRunPageFilter carries no JSON tags, so its fields travel under
// their Go names; client and server share the type, so the two agree.
type ListChoreRunsRequest struct {
	Filter work.ChoreRunPageFilter `json:"filter"`
}

// ListChoreRunsResponse is one page of summaries plus its paging facts.
type ListChoreRunsResponse struct {
	Page work.ChoreRunPage `json:"page"`
}

// DescribeChoreOutcomeRequest names the run whose contract to report.
type DescribeChoreOutcomeRequest struct {
	RunID int64 `json:"run_id"`
}

// DescribeChoreOutcomeResponse is the prefilled envelope and the command that
// delivers it. Its evidence values are json.RawMessage placeholders.
type DescribeChoreOutcomeResponse struct {
	Discovery work.ChoreOutcomeDiscovery `json:"discovery"`
}

// DeliverChoreOutcomeRequest carries the envelope exactly as the caller wrote
// it, including its raw evidence values and its optional ticket.
type DeliverChoreOutcomeRequest struct {
	Envelope work.ChoreOutcomeEnvelope `json:"envelope"`
}

// DeliverChoreOutcomeResponse is the immutable receipt for the accepted
// envelope, with Replay set when the delivery had already been accepted.
type DeliverChoreOutcomeResponse struct {
	Receipt work.ChoreOutcomeReceipt `json:"receipt"`
}

// ListChoreOutcomesRequest reads one run's receipt when RunID is positive, and
// otherwise the history, narrowed to Chore when it is set.
type ListChoreOutcomesRequest struct {
	RunID int64  `json:"run_id,omitempty"`
	Chore string `json:"chore,omitempty"`
}

// ListChoreOutcomesResponse holds the matching deliveries, newest first.
type ListChoreOutcomesResponse struct {
	Deliveries []work.ChoreOutcomeDelivery `json:"deliveries"`
}

func (l *Local) AddChore(ctx context.Context, req AddChoreRequest) (AddChoreResponse, error) {
	chore, err := l.store.AddChore(ctx, req.Chore)
	if err != nil {
		return AddChoreResponse{}, Invalid(err)
	}
	return AddChoreResponse{Chore: chore}, nil
}

func (l *Local) ListChores(ctx context.Context, req ListChoresRequest) (ListChoresResponse, error) {
	chores, err := l.store.ListChores(ctx, req.Executor)
	if err != nil {
		return ListChoresResponse{}, err
	}
	return ListChoresResponse{Chores: chores}, nil
}

func (l *Local) DueChores(ctx context.Context, req DueChoresRequest) (DueChoresResponse, error) {
	chores, err := l.store.DueChores(ctx, req.Executor)
	if err != nil {
		return DueChoresResponse{}, err
	}
	return DueChoresResponse{Chores: chores}, nil
}

func (l *Local) ShowChore(ctx context.Context, req ShowChoreRequest) (ShowChoreResponse, error) {
	chore, err := l.store.GetChore(ctx, req.Name)
	if err != nil {
		return ShowChoreResponse{}, NotFound(err)
	}
	return ShowChoreResponse{Chore: chore}, nil
}

func (l *Local) ClaimChore(ctx context.Context, req ClaimChoreRequest) (ClaimChoreResponse, error) {
	run, err := l.store.ClaimChore(ctx, req.Name, req.Holder)
	if err != nil {
		if errors.Is(err, work.ErrChoreClaimed) || errors.Is(err, work.ErrChoreNotDue) {
			return ClaimChoreResponse{}, Conflict(err)
		}
		return ClaimChoreResponse{}, NotFound(err)
	}
	return ClaimChoreResponse{Run: run}, nil
}

func (l *Local) ListChoreRuns(ctx context.Context, req ListChoreRunsRequest) (ListChoreRunsResponse, error) {
	page, err := l.store.PageChoreRuns(ctx, req.Filter)
	if err != nil {
		return ListChoreRunsResponse{}, Invalid(err)
	}
	return ListChoreRunsResponse{Page: page}, nil
}

func (l *Local) DescribeChoreOutcome(ctx context.Context, req DescribeChoreOutcomeRequest) (DescribeChoreOutcomeResponse, error) {
	discovery, err := l.store.DescribeChoreOutcome(ctx, req.RunID)
	if err != nil {
		return DescribeChoreOutcomeResponse{}, NotFound(err)
	}
	return DescribeChoreOutcomeResponse{Discovery: discovery}, nil
}

// DeliverChoreOutcome classifies every rejection as invalid: each one states
// something about the envelope the caller sent, down to the run id it names.
func (l *Local) DeliverChoreOutcome(ctx context.Context, req DeliverChoreOutcomeRequest) (DeliverChoreOutcomeResponse, error) {
	receipt, err := l.store.DeliverChoreOutcome(ctx, req.Envelope)
	if err != nil {
		return DeliverChoreOutcomeResponse{}, Invalid(err)
	}
	return DeliverChoreOutcomeResponse{Receipt: receipt}, nil
}

func (l *Local) ListChoreOutcomes(ctx context.Context, req ListChoreOutcomesRequest) (ListChoreOutcomesResponse, error) {
	if req.RunID > 0 {
		delivery, err := l.store.GetChoreOutcome(ctx, req.RunID)
		if err != nil {
			// safety: an absent receipt must stay wrapped around
			// work.ErrChoreOutcomeMissing, or the kind table cannot rebuild the
			// sentinel on the far side and a live run reads as a failure.
			return ListChoreOutcomesResponse{}, err
		}
		return ListChoreOutcomesResponse{Deliveries: []work.ChoreOutcomeDelivery{delivery}}, nil
	}
	deliveries, err := l.store.ListChoreOutcomes(ctx, req.Chore, 0)
	if err != nil {
		return ListChoreOutcomesResponse{}, err
	}
	return ListChoreOutcomesResponse{Deliveries: deliveries}, nil
}

var _ ChoreOps = (*Local)(nil)
