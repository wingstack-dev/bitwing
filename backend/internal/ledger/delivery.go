package ledger

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// DeliveryOps record what a ticket owes other repositories, and the
// repository-published delivery contracts a ticket must settle before it
// closes. A verb whose sequence must not half-land - pinning every repository
// of a ticket, withdrawing a delivery and recording why - is one operation
// here rather than several store calls at the caller.
type DeliveryOps interface {
	// ListDeliveryProfiles returns every published profile version, ordered by
	// key then version.
	ListDeliveryProfiles(ctx context.Context, req ListDeliveryProfilesRequest) (ListDeliveryProfilesResponse, error)
	// ShowDeliveryProfile returns one profile version, the latest for the key
	// when Version is zero.
	ShowDeliveryProfile(ctx context.Context, req ShowDeliveryProfileRequest) (ShowDeliveryProfileResponse, error)
	// PutDeliveryProfile appends an immutable profile version and answers with
	// the version it allocated.
	PutDeliveryProfile(ctx context.Context, req PutDeliveryProfileRequest) (PutDeliveryProfileResponse, error)
	// PinDeliveryProfiles snapshots the matching profile for one repository, or
	// for every repository the ticket touches when Repo is empty. The whole set
	// pins in one call, so a dropped connection cannot leave the host holding half of it.
	PinDeliveryProfiles(ctx context.Context, req PinDeliveryProfilesRequest) (PinDeliveryProfilesResponse, error)
	// OptOutDeliveryProfile records why a repository's profile does not apply,
	// superseding any pin without deleting it.
	OptOutDeliveryProfile(ctx context.Context, req OptOutDeliveryProfileRequest) (OptOutDeliveryProfileResponse, error)
	// TicketDeliveryContract reports a ticket's pins, opt-outs, obligations,
	// stage runs and elapsed time.
	TicketDeliveryContract(ctx context.Context, req TicketDeliveryContractRequest) (TicketDeliveryContractResponse, error)
	// StartDeliveryStage opens a timed attempt against a pinned stage, pinning
	// the ticket's contract first when it has none.
	StartDeliveryStage(ctx context.Context, req StartDeliveryStageRequest) (StartDeliveryStageResponse, error)
	// CompleteDeliveryStage settles an open attempt with a disposition and any
	// workflow evidence the stage requires.
	CompleteDeliveryStage(ctx context.Context, req CompleteDeliveryStageRequest) (CompleteDeliveryStageResponse, error)
	// ListDeliveryStageRuns returns a ticket's stage attempts, oldest first.
	ListDeliveryStageRuns(ctx context.Context, req ListDeliveryStageRunsRequest) (ListDeliveryStageRunsResponse, error)
	// DeclareDelivery records that a ticket owes work to another repository.
	DeclareDelivery(ctx context.Context, req DeclareDeliveryRequest) (DeclareDeliveryResponse, error)
	// WithdrawDelivery drops a declared delivery and comments the reason on the
	// ticket, so a dropped connection cannot separate the two.
	WithdrawDelivery(ctx context.Context, req WithdrawDeliveryRequest) (WithdrawDeliveryResponse, error)
	// ListDeliveries returns a ticket's deliveries, oldest first, with the
	// canonical ticket key they belong to.
	ListDeliveries(ctx context.Context, req ListDeliveriesRequest) (ListDeliveriesResponse, error)
}

type ListDeliveryProfilesRequest struct{}

type ListDeliveryProfilesResponse struct {
	Profiles []work.DeliveryProfileDefinition `json:"profiles"`
}

type ShowDeliveryProfileRequest struct {
	Key string `json:"key"`
	// Version pins one published version; zero asks for the latest.
	Version int `json:"version,omitempty"`
}

type ShowDeliveryProfileResponse struct {
	Profile work.DeliveryProfileDefinition `json:"profile"`
}

type PutDeliveryProfileRequest struct {
	Profile work.DeliveryProfileDefinition `json:"profile"`
}

type PutDeliveryProfileResponse struct {
	Profile work.DeliveryProfileDefinition `json:"profile"`
}

type PinDeliveryProfilesRequest struct {
	Ticket string `json:"ticket"`
	// Repo pins that repository alone; empty pins every repository the ticket
	// touches.
	Repo string `json:"repo,omitempty"`
}

type PinDeliveryProfilesResponse struct {
	Pins []work.DeliveryProfilePin `json:"pins"`
}

type OptOutDeliveryProfileRequest struct {
	Ticket string `json:"ticket"`
	Repo   string `json:"repo"`
	Reason string `json:"reason"`
	Actor  string `json:"actor,omitempty"`
}

type OptOutDeliveryProfileResponse struct {
	OptOut work.DeliveryProfileOptOut `json:"opt_out"`
}

type TicketDeliveryContractRequest struct {
	Ticket string `json:"ticket"`
}

type TicketDeliveryContractResponse struct {
	Contract work.TicketDeliveryContract `json:"contract"`
}

type StartDeliveryStageRequest struct {
	Ticket string `json:"ticket"`
	// Repo names the pinned repository; empty uses the ticket's own.
	Repo      string `json:"repo,omitempty"`
	Stage     string `json:"stage"`
	Holder    string `json:"holder"`
	Revision  string `json:"revision,omitempty"`
	ReleaseID string `json:"release_id,omitempty"`
}

type StartDeliveryStageResponse struct {
	Run work.DeliveryStageRun `json:"run"`
}

type CompleteDeliveryStageRequest struct {
	Ticket      string  `json:"ticket"`
	RunID       int64   `json:"run_id"`
	Holder      string  `json:"holder"`
	Outcome     string  `json:"outcome"`
	Reason      string  `json:"reason,omitempty"`
	EvidenceIDs []int64 `json:"evidence_ids,omitempty"`
	Revision    string  `json:"revision,omitempty"`
	ReleaseID   string  `json:"release_id,omitempty"`
}

type CompleteDeliveryStageResponse struct {
	Run work.DeliveryStageRun `json:"run"`
}

type ListDeliveryStageRunsRequest struct {
	Ticket string `json:"ticket"`
}

type ListDeliveryStageRunsResponse struct {
	Runs []work.DeliveryStageRun `json:"runs"`
}

type DeclareDeliveryRequest struct {
	Ticket string `json:"ticket"`
	Repo   string `json:"repo"`
	Actor  string `json:"actor,omitempty"`
	Note   string `json:"note,omitempty"`
}

type DeclareDeliveryResponse struct {
	Delivery work.Delivery `json:"delivery"`
}

type WithdrawDeliveryRequest struct {
	Ticket string `json:"ticket"`
	Repo   string `json:"repo"`
	Reason string `json:"reason"`
	Actor  string `json:"actor,omitempty"`
}

type WithdrawDeliveryResponse struct {
	Delivery work.Delivery `json:"delivery"`
}

type ListDeliveriesRequest struct {
	Ticket string `json:"ticket"`
}

type ListDeliveriesResponse struct {
	// Ticket is the canonical key, so a caller can name the ticket without
	// rebuilding the key from an id under its own prefix.
	Ticket     string          `json:"ticket"`
	Deliveries []work.Delivery `json:"deliveries"`
}

func (l *Local) ListDeliveryProfiles(ctx context.Context, _ ListDeliveryProfilesRequest) (ListDeliveryProfilesResponse, error) {
	profiles, err := l.store.ListDeliveryProfiles(ctx)
	if err != nil {
		return ListDeliveryProfilesResponse{}, err
	}
	return ListDeliveryProfilesResponse{Profiles: profiles}, nil
}

func (l *Local) ShowDeliveryProfile(ctx context.Context, req ShowDeliveryProfileRequest) (ShowDeliveryProfileResponse, error) {
	profile, err := l.store.GetDeliveryProfile(ctx, req.Key, req.Version)
	if err != nil {
		return ShowDeliveryProfileResponse{}, Fail(KindNotFound, err)
	}
	return ShowDeliveryProfileResponse{Profile: profile}, nil
}

func (l *Local) PutDeliveryProfile(ctx context.Context, req PutDeliveryProfileRequest) (PutDeliveryProfileResponse, error) {
	published, err := l.store.PutDeliveryProfile(ctx, req.Profile)
	if err != nil {
		return PutDeliveryProfileResponse{}, Fail(KindInvalid, err)
	}
	return PutDeliveryProfileResponse{Profile: published}, nil
}

func (l *Local) PinDeliveryProfiles(ctx context.Context, req PinDeliveryProfilesRequest) (PinDeliveryProfilesResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return PinDeliveryProfilesResponse{}, Invalid(err)
	}
	ticket, err := l.store.GetTicket(ctx, id)
	if err != nil {
		return PinDeliveryProfilesResponse{}, Fail(KindInternal, err)
	}
	repos := []string{}
	if repo := strings.TrimSpace(req.Repo); repo != "" {
		repos = append(repos, repo)
	} else {
		if ticket.Repo != "" {
			repos = append(repos, ticket.Repo)
		}
		deliveries, err := l.store.ListDeliveries(ctx, id)
		if err != nil {
			return PinDeliveryProfilesResponse{}, err
		}
		for _, delivery := range deliveries {
			if delivery.Status != work.DeliveryWithdrawn && !slices.Contains(repos, delivery.Repo) {
				repos = append(repos, delivery.Repo)
			}
		}
	}
	if len(repos) == 0 {
		return PinDeliveryProfilesResponse{}, Invalid(fmt.Errorf("%s has no repository to pin; pass --repo", ticket.Key))
	}
	pins := []work.DeliveryProfilePin{}
	for _, name := range repos {
		pin, err := l.store.PinDeliveryProfile(ctx, id, name)
		if err != nil {
			return PinDeliveryProfilesResponse{}, Fail(KindInvalid, err)
		}
		pins = append(pins, pin)
	}
	return PinDeliveryProfilesResponse{Pins: pins}, nil
}

func (l *Local) OptOutDeliveryProfile(ctx context.Context, req OptOutDeliveryProfileRequest) (OptOutDeliveryProfileResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return OptOutDeliveryProfileResponse{}, Invalid(err)
	}
	decision, err := l.store.OptOutDeliveryProfile(ctx, id, req.Repo, req.Reason, req.Actor)
	if err != nil {
		return OptOutDeliveryProfileResponse{}, Fail(KindInvalid, err)
	}
	return OptOutDeliveryProfileResponse{OptOut: decision}, nil
}

func (l *Local) TicketDeliveryContract(ctx context.Context, req TicketDeliveryContractRequest) (TicketDeliveryContractResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return TicketDeliveryContractResponse{}, Invalid(err)
	}
	contract, err := l.store.TicketDeliveryContract(ctx, id)
	if err != nil {
		return TicketDeliveryContractResponse{}, Fail(KindNotFound, err)
	}
	return TicketDeliveryContractResponse{Contract: contract}, nil
}

func (l *Local) StartDeliveryStage(ctx context.Context, req StartDeliveryStageRequest) (StartDeliveryStageResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return StartDeliveryStageResponse{}, Invalid(err)
	}
	repo := strings.TrimSpace(req.Repo)
	if repo == "" {
		ticket, err := l.store.GetTicket(ctx, id)
		if err != nil {
			return StartDeliveryStageResponse{}, Fail(KindInternal, err)
		}
		if ticket.Repo == "" {
			return StartDeliveryStageResponse{}, Invalid(fmt.Errorf("%s has no primary repository; pass --repo", ticket.Key))
		}
		repo = ticket.Repo
	}
	run, err := l.store.StartDeliveryStage(ctx, id, repo, req.Stage, req.Holder, req.Revision, req.ReleaseID)
	if err != nil {
		return StartDeliveryStageResponse{}, Fail(KindInvalid, err)
	}
	return StartDeliveryStageResponse{Run: run}, nil
}

func (l *Local) CompleteDeliveryStage(ctx context.Context, req CompleteDeliveryStageRequest) (CompleteDeliveryStageResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return CompleteDeliveryStageResponse{}, Invalid(err)
	}
	run, err := l.store.CompleteDeliveryStage(ctx, id, req.RunID, req.Holder, req.Outcome, req.Reason, req.EvidenceIDs, req.Revision, req.ReleaseID)
	if err != nil {
		return CompleteDeliveryStageResponse{}, Fail(KindInvalid, err)
	}
	return CompleteDeliveryStageResponse{Run: run}, nil
}

func (l *Local) ListDeliveryStageRuns(ctx context.Context, req ListDeliveryStageRunsRequest) (ListDeliveryStageRunsResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return ListDeliveryStageRunsResponse{}, Invalid(err)
	}
	runs, err := l.store.ListDeliveryStageRuns(ctx, id)
	if err != nil {
		return ListDeliveryStageRunsResponse{}, err
	}
	return ListDeliveryStageRunsResponse{Runs: runs}, nil
}

func (l *Local) DeclareDelivery(ctx context.Context, req DeclareDeliveryRequest) (DeclareDeliveryResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return DeclareDeliveryResponse{}, Invalid(err)
	}
	delivery, err := l.store.DeclareDelivery(ctx, id, req.Repo, req.Actor, req.Note)
	if err != nil {
		return DeclareDeliveryResponse{}, Fail(KindInvalid, err)
	}
	return DeclareDeliveryResponse{Delivery: delivery}, nil
}

func (l *Local) WithdrawDelivery(ctx context.Context, req WithdrawDeliveryRequest) (WithdrawDeliveryResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return WithdrawDeliveryResponse{}, Invalid(err)
	}
	delivery, err := l.store.WithdrawDelivery(ctx, id, req.Repo, req.Reason)
	if err != nil {
		return WithdrawDeliveryResponse{}, Fail(KindInvalid, err)
	}
	if _, err := l.store.AddComment(ctx, id, req.Actor, fmt.Sprintf("withdrew the delivery to %s: %s", delivery.Repo, delivery.WithdrawnReason)); err != nil {
		return WithdrawDeliveryResponse{}, err
	}
	return WithdrawDeliveryResponse{Delivery: delivery}, nil
}

func (l *Local) ListDeliveries(ctx context.Context, req ListDeliveriesRequest) (ListDeliveriesResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return ListDeliveriesResponse{}, Invalid(err)
	}
	deliveries, err := l.store.ListDeliveries(ctx, id)
	if err != nil {
		return ListDeliveriesResponse{}, err
	}
	return ListDeliveriesResponse{Ticket: work.TicketKey(id), Deliveries: deliveries}, nil
}

var _ DeliveryOps = (*Local)(nil)
