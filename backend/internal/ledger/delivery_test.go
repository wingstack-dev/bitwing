package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func publishDeliveryProfile(t *testing.T, l *Local, key, repo string, stages ...work.DeliveryStageDefinition) work.DeliveryProfileDefinition {
	t.Helper()
	if len(stages) == 0 {
		stages = []work.DeliveryStageDefinition{{Key: work.StageDeliveryDecision, Title: "decide", Required: true}}
	}
	resp, err := l.PutDeliveryProfile(context.Background(), PutDeliveryProfileRequest{Profile: work.DeliveryProfileDefinition{
		Key:      key,
		Title:    key,
		Selector: work.DeliveryProfileSelector{Repository: repo},
		Stages:   stages,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Profile
}

func newDeliveryTicket(t *testing.T, l *Local, title, repo string) work.Ticket {
	t.Helper()
	ticket, err := l.Store().CreateTicket(context.Background(), work.Ticket{Title: title, Repo: repo, Body: "## Summary\nA ticket.\n"})
	if err != nil {
		t.Fatal(err)
	}
	return ticket
}

// deliveryWireJSON is what a caller renders, so two responses that marshal alike are
// indistinguishable to every verb.
func deliveryWireJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestPutDeliveryProfileAllocatesTheNextVersion(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	if first := publishDeliveryProfile(t, local, "cli", "bitwing"); first.Version != 1 {
		t.Fatalf("first version = %d, want 1", first.Version)
	}
	if second := publishDeliveryProfile(t, local, "cli", "bitwing"); second.Version != 2 {
		t.Fatalf("second version = %d, want 2", second.Version)
	}

	listed, err := local.ListDeliveryProfiles(ctx, ListDeliveryProfilesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Profiles) != 2 {
		t.Fatalf("listed %d profiles, want both versions: %+v", len(listed.Profiles), listed.Profiles)
	}

	latest, err := local.ShowDeliveryProfile(ctx, ShowDeliveryProfileRequest{Key: "cli"})
	if err != nil {
		t.Fatal(err)
	}
	if latest.Profile.Version != 2 {
		t.Fatalf("latest = %d, want 2", latest.Profile.Version)
	}
	pinned, err := local.ShowDeliveryProfile(ctx, ShowDeliveryProfileRequest{Key: "cli", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	if pinned.Profile.Version != 1 {
		t.Fatalf("pinned = %d, want 1", pinned.Profile.Version)
	}
}

func TestPutDeliveryProfileRejectsADefinitionWithoutStages(t *testing.T) {
	local := openLocal(t)
	_, err := local.PutDeliveryProfile(context.Background(), PutDeliveryProfileRequest{Profile: work.DeliveryProfileDefinition{
		Key:      "empty",
		Selector: work.DeliveryProfileSelector{Repository: "bitwing"},
	}})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestShowDeliveryProfileIsNotFoundForAnUnpublishedKey(t *testing.T) {
	local := openLocal(t)
	_, err := local.ShowDeliveryProfile(context.Background(), ShowDeliveryProfileRequest{Key: "absent"})
	if KindOf(err) != KindNotFound {
		t.Fatalf("got %v (%s), want not found", err, KindOf(err))
	}
}

func TestPinDeliveryProfilesCoversEveryRepositoryTheTicketStillOwes(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	publishDeliveryProfile(t, local, "cli", "bitwing")
	publishDeliveryProfile(t, local, "vault", "vault")
	ticket := newDeliveryTicket(t, local, "spans repositories", "bitwing")
	for _, repo := range []string{"vault", "abandoned"} {
		if _, err := local.DeclareDelivery(ctx, DeclareDeliveryRequest{Ticket: ticket.Key, Repo: repo}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := local.WithdrawDelivery(ctx, WithdrawDeliveryRequest{Ticket: ticket.Key, Repo: "abandoned", Reason: "folded in"}); err != nil {
		t.Fatal(err)
	}

	pinned, err := local.PinDeliveryProfiles(ctx, PinDeliveryProfilesRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	var repos []string
	for _, pin := range pinned.Pins {
		repos = append(repos, pin.Repository)
	}
	if strings.Join(repos, ",") != "bitwing,vault" {
		t.Fatalf("pinned %v, want the ticket repository then the still-owed delivery", repos)
	}
}

func TestPinDeliveryProfilesTakesOneRepositoryWhenNamed(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	publishDeliveryProfile(t, local, "vault", "vault")
	ticket := newDeliveryTicket(t, local, "one repository", "bitwing")

	pinned, err := local.PinDeliveryProfiles(ctx, PinDeliveryProfilesRequest{Ticket: ticket.Key, Repo: "vault"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pinned.Pins) != 1 || pinned.Pins[0].Repository != "vault" {
		t.Fatalf("pins = %+v, want only vault", pinned.Pins)
	}
}

func TestPinDeliveryProfilesRefusesATicketWithNoRepository(t *testing.T) {
	local := openLocal(t)
	ticket := newDeliveryTicket(t, local, "no repository", "")
	_, err := local.PinDeliveryProfiles(context.Background(), PinDeliveryProfilesRequest{Ticket: ticket.Key})
	if KindOf(err) != KindInvalid || !strings.Contains(err.Error(), "pass --repo") {
		t.Fatalf("got %v (%s), want an invalid request naming --repo", err, KindOf(err))
	}
}

func TestPinDeliveryProfilesKeepsTheNoProfileSentinelOverTheWire(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := newDeliveryTicket(t, local, "unprofiled repository", "bitwing")
	client := clientFor(t, local, ServerOptions{}, "test")

	localErr := deliveryOpErr(local.PinDeliveryProfiles(ctx, PinDeliveryProfilesRequest{Ticket: ticket.Key}))
	remoteErr := deliveryOpErr(client.PinDeliveryProfiles(ctx, PinDeliveryProfilesRequest{Ticket: ticket.Key}))
	if !errors.Is(localErr, work.ErrNoMatchingDeliveryProfile) {
		t.Fatalf("local error %v does not carry the sentinel", localErr)
	}
	if !errors.Is(remoteErr, work.ErrNoMatchingDeliveryProfile) {
		t.Fatalf("remote error %v does not carry the sentinel", remoteErr)
	}
	if KindOf(remoteErr) != KindNoDeliveryProfile {
		t.Fatalf("remote kind = %s, want %s", KindOf(remoteErr), KindNoDeliveryProfile)
	}
}

func deliveryOpErr[T any](_ T, err error) error { return err }

func TestOptOutDeliveryProfileDropsTheObligationsButKeepsThePin(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	publishDeliveryProfile(t, local, "cli", "bitwing")
	ticket := newDeliveryTicket(t, local, "opts out", "bitwing")
	if _, err := local.PinDeliveryProfiles(ctx, PinDeliveryProfilesRequest{Ticket: ticket.Key}); err != nil {
		t.Fatal(err)
	}

	decided, err := local.OptOutDeliveryProfile(ctx, OptOutDeliveryProfileRequest{
		Ticket: ticket.Key, Repo: "bitwing", Reason: "documentation-only", Actor: "tester",
	})
	if err != nil {
		t.Fatal(err)
	}
	if decided.OptOut.Reason != "documentation-only" || decided.OptOut.Actor != "tester" {
		t.Fatalf("opt-out = %+v", decided.OptOut)
	}

	shown, err := local.TicketDeliveryContract(ctx, TicketDeliveryContractRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if len(shown.Contract.Pins) != 1 || len(shown.Contract.OptOuts) != 1 || len(shown.Contract.Obligations) != 0 {
		t.Fatalf("contract = %+v, want the pin kept and the obligations dropped", shown.Contract)
	}
}

func TestOptOutDeliveryProfileRequiresAReason(t *testing.T) {
	local := openLocal(t)
	ticket := newDeliveryTicket(t, local, "needs a reason", "bitwing")
	_, err := local.OptOutDeliveryProfile(context.Background(), OptOutDeliveryProfileRequest{Ticket: ticket.Key, Repo: "bitwing"})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestTicketDeliveryContractIsNotFoundForAnAbsentTicket(t *testing.T) {
	local := openLocal(t)
	_, err := local.TicketDeliveryContract(context.Background(), TicketDeliveryContractRequest{Ticket: "BW-424242"})
	if KindOf(err) != KindTicketNotFound {
		t.Fatalf("got %v (%s), want not found", err, KindOf(err))
	}
}

func TestStartDeliveryStageFallsBackToTheTicketRepository(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	publishDeliveryProfile(t, local, "cli", "bitwing")
	ticket := newDeliveryTicket(t, local, "starts a stage", "bitwing")

	started, err := local.StartDeliveryStage(ctx, StartDeliveryStageRequest{
		Ticket: ticket.Key, Stage: work.StageDeliveryDecision, Holder: "opaque-docs",
	})
	if err != nil {
		t.Fatal(err)
	}
	if started.Run.Repository != "bitwing" || started.Run.Attempt != 1 {
		t.Fatalf("run = %+v, want attempt 1 against the ticket repository", started.Run)
	}

	completed, err := local.CompleteDeliveryStage(ctx, CompleteDeliveryStageRequest{
		Ticket: ticket.Key, RunID: started.Run.ID, Holder: "opaque-docs",
		Outcome: work.StageOutcomeNotApplicable, Reason: "no public behavior",
	})
	if err != nil {
		t.Fatal(err)
	}
	if completed.Run.CompletedAt == nil || completed.Run.Outcome != work.StageOutcomeNotApplicable {
		t.Fatalf("completed run = %+v", completed.Run)
	}

	listed, err := local.ListDeliveryStageRuns(ctx, ListDeliveryStageRunsRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Runs) != 1 || listed.Runs[0].ID != started.Run.ID {
		t.Fatalf("runs = %+v, want the one attempt", listed.Runs)
	}
}

func TestStartDeliveryStageRefusesATicketWithNoRepository(t *testing.T) {
	local := openLocal(t)
	ticket := newDeliveryTicket(t, local, "no repository", "")
	_, err := local.StartDeliveryStage(context.Background(), StartDeliveryStageRequest{
		Ticket: ticket.Key, Stage: work.StageDeliveryDecision, Holder: "opaque",
	})
	if KindOf(err) != KindInvalid || !strings.Contains(err.Error(), "pass --repo") {
		t.Fatalf("got %v (%s), want an invalid request naming --repo", err, KindOf(err))
	}
}

func TestCompleteDeliveryStageRefusesAnotherHolder(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	publishDeliveryProfile(t, local, "cli", "bitwing")
	ticket := newDeliveryTicket(t, local, "held elsewhere", "bitwing")
	started, err := local.StartDeliveryStage(ctx, StartDeliveryStageRequest{
		Ticket: ticket.Key, Stage: work.StageDeliveryDecision, Holder: "first",
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = local.CompleteDeliveryStage(ctx, CompleteDeliveryStageRequest{
		Ticket: ticket.Key, RunID: started.Run.ID, Holder: "second",
		Outcome: work.StageOutcomeWaived, Reason: "not mine",
	})
	if KindOf(err) != KindInvalid || !strings.Contains(err.Error(), "held by") {
		t.Fatalf("got %v (%s), want a refusal naming the holder", err, KindOf(err))
	}
}

func TestCompleteDeliveryStageRejectsAnUnknownOutcome(t *testing.T) {
	local := openLocal(t)
	ticket := newDeliveryTicket(t, local, "bad outcome", "bitwing")
	_, err := local.CompleteDeliveryStage(context.Background(), CompleteDeliveryStageRequest{
		Ticket: ticket.Key, RunID: 1, Holder: "first", Outcome: "maybe",
	})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestWithdrawDeliveryRecordsTheReasonAsAComment(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := newDeliveryTicket(t, local, "withdraws", "bitwing")
	if _, err := local.DeclareDelivery(ctx, DeclareDeliveryRequest{
		Ticket: ticket.Key, Repo: "vault", Actor: "declarer", Note: "the design note",
	}); err != nil {
		t.Fatal(err)
	}

	withdrawn, err := local.WithdrawDelivery(ctx, WithdrawDeliveryRequest{
		Ticket: ticket.Key, Repo: "vault", Reason: "committed directly", Actor: "withdrawer",
	})
	if err != nil {
		t.Fatal(err)
	}
	if withdrawn.Delivery.Status != work.DeliveryWithdrawn || withdrawn.Delivery.WithdrawnReason != "committed directly" {
		t.Fatalf("delivery = %+v", withdrawn.Delivery)
	}

	comments, err := local.Store().ListComments(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := comments[len(comments)-1]
	if last.Body != "withdrew the delivery to vault: committed directly" || last.Author != "withdrawer" {
		t.Fatalf("comment = %+v, want the withdrawal recorded", last)
	}
}

// A repeated withdrawal keeps the first reason, and the audit comment has to
// repeat that stored reason rather than the one the caller passed.
func TestWithdrawDeliveryCommentsThePersistedReasonOnARepeat(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := newDeliveryTicket(t, local, "withdraws twice", "bitwing")
	if _, err := local.DeclareDelivery(ctx, DeclareDeliveryRequest{Ticket: ticket.Key, Repo: "vault"}); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"first reason", "second reason"} {
		if _, err := local.WithdrawDelivery(ctx, WithdrawDeliveryRequest{
			Ticket: ticket.Key, Repo: "vault", Reason: reason, Actor: "withdrawer",
		}); err != nil {
			t.Fatal(err)
		}
	}

	comments, err := local.Store().ListComments(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 {
		t.Fatalf("comments = %+v, want one per withdrawal", comments)
	}
	for _, comment := range comments {
		if comment.Body != "withdrew the delivery to vault: first reason" {
			t.Fatalf("comment = %q, want the persisted reason", comment.Body)
		}
	}
}

func TestWithdrawDeliveryIsNotFoundWithoutADeclaration(t *testing.T) {
	local := openLocal(t)
	ticket := newDeliveryTicket(t, local, "nothing declared", "bitwing")
	_, err := local.WithdrawDelivery(context.Background(), WithdrawDeliveryRequest{
		Ticket: ticket.Key, Repo: "vault", Reason: "never owed",
	})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want a classified refusal", err, KindOf(err))
	}
}

func TestListDeliveriesNamesTheTicketItAnswersFor(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := newDeliveryTicket(t, local, "lists deliveries", "bitwing")

	empty, err := local.ListDeliveries(ctx, ListDeliveriesRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Ticket != ticket.Key || len(empty.Deliveries) != 0 {
		t.Fatalf("empty listing = %+v, want the ticket key and no rows", empty)
	}

	if _, err := local.DeclareDelivery(ctx, DeclareDeliveryRequest{Ticket: ticket.Key, Repo: "vault"}); err != nil {
		t.Fatal(err)
	}
	listed, err := local.ListDeliveries(ctx, ListDeliveriesRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Deliveries) != 1 || listed.Deliveries[0].Status != work.DeliveryPending {
		t.Fatalf("listing = %+v, want one pending delivery", listed)
	}
}

func TestDeliveryOperationsRejectAnUnparseableTicketKey(t *testing.T) {
	local := openLocal(t)
	ctx := context.Background()
	for name, err := range map[string]error{
		"pin":      deliveryOpErr(local.PinDeliveryProfiles(ctx, PinDeliveryProfilesRequest{Ticket: "nonsense"})),
		"opt-out":  deliveryOpErr(local.OptOutDeliveryProfile(ctx, OptOutDeliveryProfileRequest{Ticket: "nonsense", Repo: "r", Reason: "r"})),
		"contract": deliveryOpErr(local.TicketDeliveryContract(ctx, TicketDeliveryContractRequest{Ticket: "nonsense"})),
		"start":    deliveryOpErr(local.StartDeliveryStage(ctx, StartDeliveryStageRequest{Ticket: "nonsense", Stage: "s", Holder: "h"})),
		"complete": deliveryOpErr(local.CompleteDeliveryStage(ctx, CompleteDeliveryStageRequest{Ticket: "nonsense", RunID: 1, Holder: "h", Outcome: work.StageOutcomeSuccess})),
		"runs":     deliveryOpErr(local.ListDeliveryStageRuns(ctx, ListDeliveryStageRunsRequest{Ticket: "nonsense"})),
		"declare":  deliveryOpErr(local.DeclareDelivery(ctx, DeclareDeliveryRequest{Ticket: "nonsense", Repo: "r"})),
		"withdraw": deliveryOpErr(local.WithdrawDelivery(ctx, WithdrawDeliveryRequest{Ticket: "nonsense", Repo: "r", Reason: "r"})),
		"list":     deliveryOpErr(local.ListDeliveries(ctx, ListDeliveriesRequest{Ticket: "nonsense"})),
	} {
		if KindOf(err) != KindInvalid {
			t.Errorf("%s: got %v (%s), want invalid", name, err, KindOf(err))
		}
	}
}

// The contract carries every hazard at once: an optional completion time, an
// opaque evidence payload, and times that have to survive JSON.
func TestDeliveryContractAnswersTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	publishDeliveryProfile(t, local, "cli", "bitwing",
		work.DeliveryStageDefinition{Key: "verification", Title: "verify", Required: true, EvidenceKinds: []string{"check"}},
		work.DeliveryStageDefinition{Key: work.StageDeliveryDecision, Title: "decide", Required: true},
	)
	ticket := newDeliveryTicket(t, local, "round trips", "bitwing")
	evidence, err := local.Store().RecordWorkflowEvidence(ctx, ticket.ID, work.WorkflowEvidence{
		Kind:    "check",
		Actor:   "tester",
		Payload: json.RawMessage("{\n  \"suite\": \"unit\",\n  \"passed\": true\n}"),
	})
	if err != nil {
		t.Fatal(err)
	}
	settleDeliveryStage(t, local, ticket.Key, "verification", "runner", evidence.ID)
	settleDeliveryStage(t, local, ticket.Key, work.StageDeliveryDecision, "lead")

	client := clientFor(t, local, ServerOptions{}, "test")
	want, err := local.TicketDeliveryContract(ctx, TicketDeliveryContractRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.TicketDeliveryContract(ctx, TicketDeliveryContractRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if deliveryWireJSON(t, got) != deliveryWireJSON(t, want) {
		t.Fatalf("client answered\n%s\nlocal\n%s", deliveryWireJSON(t, got), deliveryWireJSON(t, want))
	}
	if len(want.Contract.Runs) != 2 || len(want.Contract.Runs[0].Evidence) != 1 {
		t.Fatalf("runs = %+v, want both attempts and the opaque evidence payload", want.Contract.Runs)
	}
	if len(want.Contract.Missing) != 0 {
		t.Fatalf("missing = %v, want every required stage settled", want.Contract.Missing)
	}
}

// settleDeliveryStage starts and completes one attempt, so a comparison is not
// racing the clock an open attempt's duration is measured against.
func settleDeliveryStage(t *testing.T, l *Local, ticketKey, stage, holder string, evidenceIDs ...int64) {
	t.Helper()
	ctx := context.Background()
	started, err := l.StartDeliveryStage(ctx, StartDeliveryStageRequest{
		Ticket: ticketKey, Stage: stage, Holder: holder, Revision: "abc123",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.CompleteDeliveryStage(ctx, CompleteDeliveryStageRequest{
		Ticket: ticketKey, RunID: started.Run.ID, Holder: holder,
		Outcome: work.StageOutcomeSuccess, EvidenceIDs: evidenceIDs,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDeliveryStageRunsAndProfilesAnswerTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	publishDeliveryProfile(t, local, "cli", "bitwing", work.DeliveryStageDefinition{
		Key:           work.StageDeliveryDecision,
		Title:         "decide",
		Required:      true,
		ActorProfile:  "lead",
		Prompt:        "why is this owed?",
		PolicyRefs:    []work.PolicyReference{{Ref: "vault://policy/delivery", Visibility: "private"}},
		EvidenceKinds: []string{"check"},
	})
	ticket := newDeliveryTicket(t, local, "round trips", "bitwing")
	if _, err := local.StartDeliveryStage(ctx, StartDeliveryStageRequest{
		Ticket: ticket.Key, Stage: work.StageDeliveryDecision, Holder: "lead", ReleaseID: "v1.2.3",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := local.DeclareDelivery(ctx, DeclareDeliveryRequest{Ticket: ticket.Key, Repo: "vault", Note: "the note"}); err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	runsLocal, err := local.ListDeliveryStageRuns(ctx, ListDeliveryStageRunsRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	runsRemote, err := client.ListDeliveryStageRuns(ctx, ListDeliveryStageRunsRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if len(runsLocal.Runs) != 1 || runsLocal.Runs[0].CompletedAt != nil {
		t.Fatalf("runs = %+v, want the one open attempt", runsLocal.Runs)
	}
	if deliveryWireJSON(t, dropOpenRunDurations(runsRemote)) != deliveryWireJSON(t, dropOpenRunDurations(runsLocal)) {
		t.Fatalf("runs: client\n%s\nlocal\n%s", deliveryWireJSON(t, runsRemote), deliveryWireJSON(t, runsLocal))
	}

	profilesLocal, err := local.ListDeliveryProfiles(ctx, ListDeliveryProfilesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	profilesRemote, err := client.ListDeliveryProfiles(ctx, ListDeliveryProfilesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if deliveryWireJSON(t, profilesRemote) != deliveryWireJSON(t, profilesLocal) {
		t.Fatalf("profiles: client\n%s\nlocal\n%s", deliveryWireJSON(t, profilesRemote), deliveryWireJSON(t, profilesLocal))
	}

	deliveriesLocal, err := local.ListDeliveries(ctx, ListDeliveriesRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	deliveriesRemote, err := client.ListDeliveries(ctx, ListDeliveriesRequest{Ticket: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if deliveryWireJSON(t, deliveriesRemote) != deliveryWireJSON(t, deliveriesLocal) {
		t.Fatalf("deliveries: client\n%s\nlocal\n%s", deliveryWireJSON(t, deliveriesRemote), deliveryWireJSON(t, deliveriesLocal))
	}
}

// An open attempt's duration is measured against the clock at read time, so the
// two reads a round trip needs never agree on it.
func dropOpenRunDurations(resp ListDeliveryStageRunsResponse) ListDeliveryStageRunsResponse {
	runs := make([]work.DeliveryStageRun, len(resp.Runs))
	copy(runs, resp.Runs)
	for i := range runs {
		if runs[i].CompletedAt == nil {
			runs[i].DurationMS = 0
		}
	}
	return ListDeliveryStageRunsResponse{Runs: runs}
}
