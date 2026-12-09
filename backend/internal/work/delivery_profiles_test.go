package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testDeliveryProfile(key, repo string, labels []string) DeliveryProfileDefinition {
	return DeliveryProfileDefinition{
		Key:      key,
		Title:    "Delivery for " + repo,
		Selector: DeliveryProfileSelector{Repository: repo, Labels: labels},
		Stages: []DeliveryStageDefinition{
			{Key: "planning", Required: true, ActorProfile: "lead", PolicyRefs: []PolicyReference{{Ref: "repo://AGENTS.md", Visibility: "public"}}},
			{Key: "review", Required: true, ActorProfile: "reviewer", EvidenceKinds: []string{"review-pass"}},
			{Key: "documentation", Required: false, ActorProfile: "documenter"},
		},
	}
}

func TestDeliveryReadsTreatPreMigrationSchemaAsNoDeliveryData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pre-delivery.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	profiles, err := s.ListDeliveryProfiles(ctx)
	if err != nil || len(profiles) != 0 {
		t.Fatalf("profiles = %+v, err = %v", profiles, err)
	}
	pins, err := s.ListDeliveryProfilePins(ctx, 1)
	if err != nil || len(pins) != 0 {
		t.Fatalf("pins = %+v, err = %v", pins, err)
	}
	runs, err := s.ListDeliveryStageRuns(ctx, 1)
	if err != nil || len(runs) != 0 {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
	if _, err := s.GetDeliveryProfile(ctx, "missing", 0); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("profile lookup = %v", err)
	}
	if _, err := s.DeliveryStageRun(ctx, 1, 1); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("stage lookup = %v", err)
	}
}

func TestDeliveryProfilePinsMostSpecificVersionAndDoesNotDrift(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	base, err := s.PutDeliveryProfile(ctx, testDeliveryProfile("sample-default", "sparkwing", nil))
	if err != nil {
		t.Fatal(err)
	}
	labeled := testDeliveryProfile("sample-release", "sparkwing", []string{"release"})
	labeled.Priority = 10
	labeled, err = s.PutDeliveryProfile(ctx, labeled)
	if err != nil {
		t.Fatal(err)
	}
	if base.Version != 1 || labeled.Version != 1 {
		t.Fatalf("versions = %d/%d", base.Version, labeled.Version)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "release", Repo: "sparkwing", Labels: []string{"release"}})
	if err != nil {
		t.Fatal(err)
	}
	pin, err := s.PinDeliveryProfile(ctx, ticket.ID, "sparkwing")
	if err != nil {
		t.Fatal(err)
	}
	if pin.ProfileKey != labeled.Key || pin.Version != 1 {
		t.Fatalf("pin = %s@%d", pin.ProfileKey, pin.Version)
	}
	labeled.Version = 0
	labeled.Title = "changed later"
	if _, err := s.PutDeliveryProfile(ctx, labeled); err != nil {
		t.Fatal(err)
	}
	again, err := s.PinDeliveryProfile(ctx, ticket.ID, "sparkwing")
	if err != nil {
		t.Fatal(err)
	}
	if again.Version != 1 || again.Definition.Title == "changed later" {
		t.Fatalf("pin drifted: %+v", again)
	}
}

func TestDeliveryStageRunsRepeatAndReuseWorkflowEvidence(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.PutDeliveryProfile(ctx, testDeliveryProfile("sparkwing", "sparkwing", nil)); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "stages", Repo: "sparkwing"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PinDeliveryProfile(ctx, ticket.ID, "sparkwing"); err != nil {
		t.Fatal(err)
	}

	planning, err := s.StartDeliveryStage(ctx, ticket.ID, "sparkwing", "planning", "lead/session-opaque", "abc", "")
	if err != nil {
		t.Fatal(err)
	}
	planning, err = s.CompleteDeliveryStage(ctx, ticket.ID, planning.ID, planning.Holder, StageOutcomeSuccess, "", nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if planning.DurationMS < 0 || planning.Outcome != StageOutcomeSuccess {
		t.Fatalf("planning run = %+v", planning)
	}

	review, err := s.StartDeliveryStage(ctx, ticket.ID, "sparkwing", "review", "reviewer/opaque", "abc", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteDeliveryStage(ctx, ticket.ID, review.ID, review.Holder, StageOutcomeSuccess, "", nil, "", ""); err == nil || !strings.Contains(err.Error(), "review-pass") {
		t.Fatalf("success without existing evidence = %v", err)
	}
	evidence, err := s.RecordWorkflowEvidence(ctx, ticket.ID, WorkflowEvidence{Kind: "review-pass", Revision: "abc", Payload: json.RawMessage(`{"receipt":"opaque://run/4"}`), Actor: "reviewer/opaque"})
	if err != nil {
		t.Fatal(err)
	}
	review, err = s.CompleteDeliveryStage(ctx, ticket.ID, review.ID, review.Holder, StageOutcomeSuccess, "", []int64{evidence.ID}, "abc", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(review.Evidence) != 1 || review.Evidence[0].ID != evidence.ID {
		t.Fatalf("evidence = %+v", review.Evidence)
	}

	retry, err := s.StartDeliveryStage(ctx, ticket.ID, "sparkwing", "review", "second-reviewer", "def", "")
	if err != nil {
		t.Fatal(err)
	}
	if retry.Attempt != 2 {
		t.Fatalf("retry attempt = %d", retry.Attempt)
	}
	if _, err := s.CompleteDeliveryStage(ctx, ticket.ID, retry.ID, retry.Holder, StageOutcomeFailed, "new revision is red", nil, "", ""); err != nil {
		t.Fatal(err)
	}

	contract, err := s.TicketDeliveryContract(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(contract.Missing) != 0 {
		t.Fatalf("missing = %v; a later failed repeat must not erase an earlier disposition", contract.Missing)
	}
	if len(contract.Runs) != 3 || len(contract.ActorDurations) != 3 {
		t.Fatalf("runs/actors = %d/%d", len(contract.Runs), len(contract.ActorDurations))
	}
}

func TestDeliveryStageCompletionRejectsInvalidOwnershipAndEvidence(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.PutDeliveryProfile(ctx, testDeliveryProfile("sparkwing", "sparkwing", nil)); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "stage errors", Repo: "sparkwing"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateTicket(ctx, Ticket{Title: "other evidence", Repo: "sparkwing"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PinDeliveryProfile(ctx, ticket.ID, "sparkwing"); err != nil {
		t.Fatal(err)
	}
	run, err := s.StartDeliveryStage(ctx, ticket.ID, "sparkwing", "review", "reviewer", "abc", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteDeliveryStage(ctx, ticket.ID, run.ID, run.Holder, "passed", "", nil, "", ""); err == nil || !strings.Contains(err.Error(), "invalid stage outcome") {
		t.Fatalf("invalid outcome = %v", err)
	}
	if _, err := s.CompleteDeliveryStage(ctx, ticket.ID, run.ID, "another-reviewer", StageOutcomeWaived, "owner decision", nil, "", ""); err == nil || !strings.Contains(err.Error(), "held by") {
		t.Fatalf("holder mismatch = %v", err)
	}
	foreign, err := s.RecordWorkflowEvidence(ctx, other.ID, WorkflowEvidence{Kind: "review-pass", Revision: "abc", Payload: json.RawMessage(`{}`), Actor: "reviewer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteDeliveryStage(ctx, ticket.ID, run.ID, run.Holder, StageOutcomeSuccess, "", []int64{foreign.ID}, "", ""); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Fatalf("foreign evidence = %v", err)
	}
	completed, err := s.CompleteDeliveryStage(ctx, ticket.ID, run.ID, run.Holder, StageOutcomeWaived, "owner decision", nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := s.CompleteDeliveryStage(ctx, ticket.ID, run.ID, run.Holder, StageOutcomeWaived, "different retry text", nil, "", "")
	if err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if replayed.Reason != completed.Reason {
		t.Fatalf("replay changed receipt: %+v", replayed)
	}
	if _, err := s.CompleteDeliveryStage(ctx, ticket.ID, run.ID, run.Holder, StageOutcomeFailed, "changed outcome", nil, "", ""); err == nil || !strings.Contains(err.Error(), "already complete") {
		t.Fatalf("changed completion = %v", err)
	}
}

func TestDeliveryStagesRemainVisibleWithoutBlindlyBlockingCompletion(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def := testDeliveryProfile("sparkwing", "sparkwing", nil)
	if _, err := s.PutDeliveryProfile(ctx, def); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "obligations", Repo: "sparkwing"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PinDeliveryProfile(ctx, ticket.ID, "sparkwing"); err != nil {
		t.Fatal(err)
	}

	contract, err := s.TicketDeliveryContract(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(contract.Missing, ","); got != "" {
		t.Fatalf("missing = %s", got)
	}
	blockers, err := deliveryCompletionBlockersWith(ctx, s.db, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(blockers) != 0 {
		t.Fatalf("non-decision stages became completion blockers: %v", blockers)
	}

	for _, stage := range []string{"planning", "review"} {
		run, err := s.StartDeliveryStage(ctx, ticket.ID, "sparkwing", stage, "manager", "", "")
		if err != nil {
			t.Fatal(err)
		}
		outcome := StageOutcomeWaived
		if stage == "review" {
			outcome = StageOutcomeNotApplicable
		}
		if _, err := s.CompleteDeliveryStage(ctx, ticket.ID, run.ID, run.Holder, outcome, "low-risk policy decision", nil, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	blockers, err = deliveryCompletionBlockersWith(ctx, s.db, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(blockers) != 0 {
		t.Fatalf("blockers = %v", blockers)
	}
}

func TestDeliveryProfileMatchAmbiguityIsExplicit(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, key := range []string{"a", "b"} {
		if _, err := s.PutDeliveryProfile(ctx, testDeliveryProfile(key, "sparkwing", nil)); err != nil {
			t.Fatal(err)
		}
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "ambiguous", Repo: "sparkwing"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PinDeliveryProfile(ctx, ticket.ID, "sparkwing"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("pin ambiguity = %v", err)
	}
}

func TestDeliveryProfileExactRepositoryBeatsWildcardAtEqualPriority(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.PutDeliveryProfile(ctx, testDeliveryProfile("default", "*", nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutDeliveryProfile(ctx, testDeliveryProfile("sparkwing", "sparkwing", nil)); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "exact", Repo: "sparkwing"})
	if err != nil {
		t.Fatal(err)
	}
	pin, err := s.PinDeliveryProfile(ctx, ticket.ID, "sparkwing")
	if err != nil {
		t.Fatal(err)
	}
	if pin.ProfileKey != "sparkwing" {
		t.Fatalf("profile = %q, want exact repository match", pin.ProfileKey)
	}
}

func TestInFlightStatusSnapshotsEveryAssociatedRepositoryContract(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, repo := range []string{"bitwing", "sample-guide"} {
		def := testDeliveryProfile(repo+"-delivery", repo, nil)
		def.Stages = append(def.Stages, DeliveryStageDefinition{Key: StageDeliveryDecision, Required: true})
		if _, err := s.PutDeliveryProfile(ctx, def); err != nil {
			t.Fatal(err)
		}
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "multi repo", Repo: "bitwing", Status: StatusReady})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeclareDelivery(ctx, ticket.ID, "sample-guide", "lead", "private guidance"); err != nil {
		t.Fatal(err)
	}
	inFlight := StatusInFlight
	if _, err := s.UpdateTicket(ctx, ticket.ID, TicketUpdate{Status: &inFlight}, "lead"); err != nil {
		t.Fatal(err)
	}
	pins, err := s.ListDeliveryProfilePins(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 2 || pins[0].Repository != "bitwing" || pins[1].Repository != "sample-guide" {
		t.Fatalf("pins = %+v", pins)
	}
	blockers, err := deliveryCompletionBlockersWith(ctx, s.db, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(blockers, ","); got != "bitwing/delivery-decision,sample-guide/delivery-decision" {
		t.Fatalf("blockers = %q", got)
	}

	// safety: a repository with no published profile is an ordinary uncontracted ticket.
	unprofiled, err := s.CreateTicket(ctx, Ticket{Title: "unprofiled", Repo: "unknown", Status: StatusReady})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTicket(ctx, unprofiled.ID, TicketUpdate{Status: &inFlight}, "lead"); err != nil {
		t.Fatalf("unprofiled transition: %v", err)
	}
}

func TestCustomTransitionIntoInFlightSnapshotsContract(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def := testDeliveryProfile("bitwing-delivery", "bitwing", nil)
	def.Stages = append(def.Stages, DeliveryStageDefinition{Key: StageDeliveryDecision, Required: true})
	if _, err := s.PutDeliveryProfile(ctx, def); err != nil {
		t.Fatal(err)
	}
	workflow, err := s.PutWorkflow(ctx, WorkflowDefinition{
		Key: "custom-contract", InitialState: "planned",
		States: []WorkflowState{
			{Name: "planned", Label: "planned", Order: 10, Queue: "next", Turn: TurnAgent},
			{Name: StatusInFlight, Label: "in flight", Order: 20, Queue: "now", Turn: TurnAgent},
			{Name: StatusDone, Label: "done", Order: 30, Terminal: true},
		},
		Transitions: []WorkflowTransition{
			{Name: "begin", From: []string{"planned"}, To: StatusInFlight},
			{Name: "finish", From: []string{StatusInFlight}, To: StatusDone},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "custom", Repo: "bitwing", WorkflowKey: workflow.Key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.TransitionTicket(ctx, ticket.ID, "begin", "", "lead", "begin-once"); err != nil {
		t.Fatal(err)
	}
	pins, err := s.ListDeliveryProfilePins(ctx, ticket.ID)
	if err != nil || len(pins) != 1 || pins[0].Repository != "bitwing" {
		t.Fatalf("custom transition pins = %+v, err = %v", pins, err)
	}
	if _, err := s.TransitionTicket(ctx, ticket.ID, "finish", "", "lead", "finish-blocked"); err == nil || !strings.Contains(err.Error(), StageDeliveryDecision) {
		t.Fatalf("custom terminal transition without decision = %v", err)
	}
}

func TestInFlightActivationAndLaterDeliveryAreAtomic(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, key := range []string{"ambiguous-a", "ambiguous-b"} {
		if _, err := s.PutDeliveryProfile(ctx, testDeliveryProfile(key, "bitwing", nil)); err != nil {
			t.Fatal(err)
		}
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "atomic status", Repo: "unprofiled", Status: StatusReady})
	if err != nil {
		t.Fatal(err)
	}
	inFlight := StatusInFlight
	bitwing := "bitwing"
	if _, err := s.UpdateTicket(ctx, ticket.ID, TicketUpdate{Status: &inFlight, Repo: &bitwing}, "lead"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous activation = %v", err)
	}
	unchanged, err := s.GetTicket(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Status != StatusReady || unchanged.Repo != "unprofiled" {
		t.Fatalf("failed activation changed ticket to status=%s repo=%s", unchanged.Status, unchanged.Repo)
	}
	pins, err := s.ListDeliveryProfilePins(ctx, ticket.ID)
	if err != nil || len(pins) != 0 {
		t.Fatalf("failed activation pins = %+v, err = %v", pins, err)
	}

	active, err := s.CreateTicket(ctx, Ticket{Title: "later repo", Repo: "unprofiled", Status: StatusInFlight})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeclareDelivery(ctx, active.ID, "bitwing", "lead", "later association"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous delivery activation = %v", err)
	}
	deliveries, err := s.ListDeliveries(ctx, active.ID)
	if err != nil || len(deliveries) != 0 {
		t.Fatalf("failed association deliveries = %+v, err = %v", deliveries, err)
	}

	clearRepo, err := s.CreateTicket(ctx, Ticket{Title: "clear repo atomically", Repo: "temporary", Status: StatusReady})
	if err != nil {
		t.Fatal(err)
	}
	// safety: a pre-activation ledger may already hold an unpinned delivery; preserve
	// that shape so clearing the primary repository cannot let activation miss it.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ticket_deliveries (ticket_id, repo, status, note, declared_by, created_at) VALUES (?, ?, ?, ?, ?, ?)`, clearRepo.ID, "bitwing", DeliveryPending, "previous association", "lead", now()); err != nil {
		t.Fatal(err)
	}
	empty := ""
	if _, err := s.UpdateTicket(ctx, clearRepo.ID, TicketUpdate{Status: &inFlight, Repo: &empty}, "lead"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("empty-repo combined activation = %v", err)
	}
	unchanged, err = s.GetTicket(ctx, clearRepo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Status != StatusReady || unchanged.Repo != "temporary" {
		t.Fatalf("failed empty-repo activation changed ticket to status=%s repo=%s", unchanged.Status, unchanged.Repo)
	}

	sparkwingProfile := testDeliveryProfile("sample-decision", "sparkwing", nil)
	sparkwingProfile.Stages = []DeliveryStageDefinition{{Key: StageDeliveryDecision, Required: true}}
	if _, err := s.PutDeliveryProfile(ctx, sparkwingProfile); err != nil {
		t.Fatal(err)
	}
	combinedDone, err := s.CreateTicket(ctx, Ticket{Title: "repo and done", Repo: "original", Status: StatusInFlight})
	if err != nil {
		t.Fatal(err)
	}
	sparkwing, done := "sparkwing", StatusDone
	if _, err := s.UpdateTicket(ctx, combinedDone.ID, TicketUpdate{Repo: &sparkwing, Status: &done}, "lead"); err == nil || !strings.Contains(err.Error(), StageDeliveryDecision) {
		t.Fatalf("combined repo and done = %v", err)
	}
	unchanged, err = s.GetTicket(ctx, combinedDone.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Status != StatusInFlight || unchanged.Repo != "original" {
		t.Fatalf("blocked combined done changed ticket to status=%s repo=%s", unchanged.Status, unchanged.Repo)
	}
	pins, err = s.ListDeliveryProfilePins(ctx, combinedDone.ID)
	if err != nil || len(pins) != 0 {
		t.Fatalf("blocked combined done left pins = %+v, err = %v", pins, err)
	}
}

func TestDeliveryProfileOptOutOverridesPinAndRequiresReason(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def := testDeliveryProfile("bitwing-delivery", "bitwing", nil)
	def.Stages = []DeliveryStageDefinition{{Key: StageDeliveryDecision, Required: true}}
	if _, err := s.PutDeliveryProfile(ctx, def); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "opt out", Repo: "bitwing", Status: StatusReady})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.OptOutDeliveryProfile(ctx, ticket.ID, "bitwing", "", "lead"); err == nil || !strings.Contains(err.Error(), "requires a reason") {
		t.Fatalf("empty reason = %v", err)
	}
	decision, err := s.OptOutDeliveryProfile(ctx, ticket.ID, "bitwing", "non-code ticket", "lead")
	if err != nil {
		t.Fatal(err)
	}
	inFlight := StatusInFlight
	if _, err := s.UpdateTicket(ctx, ticket.ID, TicketUpdate{Status: &inFlight}, "lead"); err != nil {
		t.Fatal(err)
	}
	contract, err := s.TicketDeliveryContract(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(contract.Pins) != 0 || len(contract.OptOuts) != 1 || contract.OptOuts[0].Reason != decision.Reason {
		t.Fatalf("opted-out contract = %+v", contract)
	}

	// safety: manual pin is an explicit repair: it clears the opt-out.
	if _, err := s.PinDeliveryProfile(ctx, ticket.ID, "bitwing"); err != nil {
		t.Fatal(err)
	}
	contract, err = s.TicketDeliveryContract(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(contract.Pins) != 1 || len(contract.OptOuts) != 0 {
		t.Fatalf("repaired contract = %+v", contract)
	}
}

func TestRepositoryAssociationsActivateDuringActiveWork(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, repo := range []string{"sparkwing", "sample-guide"} {
		profile := testDeliveryProfile(repo+"-decision", repo, nil)
		profile.Stages = []DeliveryStageDefinition{{Key: StageDeliveryDecision, Required: true}}
		if _, err := s.PutDeliveryProfile(ctx, profile); err != nil {
			t.Fatal(err)
		}
	}

	combined, err := s.CreateTicket(ctx, Ticket{Title: "associate while in flight", Repo: "original", Status: StatusTriage})
	if err != nil {
		t.Fatal(err)
	}
	sparkwing, inFlight := "sparkwing", StatusInFlight
	if _, err := s.UpdateTicket(ctx, combined.ID, TicketUpdate{Repo: &sparkwing, Status: &inFlight}, "lead"); err != nil {
		t.Fatal(err)
	}
	pins, err := s.ListDeliveryProfilePins(ctx, combined.ID)
	if err != nil || len(pins) != 1 || pins[0].Repository != "sparkwing" {
		t.Fatalf("combined in-flight pins = %+v, err = %v", pins, err)
	}
	done := StatusDone
	if _, err := s.UpdateTicket(ctx, combined.ID, TicketUpdate{Status: &done}, "lead"); err == nil || !strings.Contains(err.Error(), "sparkwing/"+StageDeliveryDecision) {
		t.Fatalf("done after in-flight association = %v", err)
	}

	deliveryTicket, err := s.CreateTicket(ctx, Ticket{Title: "delivery while in flight", Repo: "original", Status: StatusInFlight})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeclareDelivery(ctx, deliveryTicket.ID, "sample-guide", "lead", "late documentation"); err != nil {
		t.Fatal(err)
	}
	pins, err = s.ListDeliveryProfilePins(ctx, deliveryTicket.ID)
	if err != nil || len(pins) != 1 || pins[0].Repository != "sample-guide" {
		t.Fatalf("late delivery pins = %+v, err = %v", pins, err)
	}
	if _, err := s.UpdateTicket(ctx, deliveryTicket.ID, TicketUpdate{Status: &done}, "lead"); err == nil || !strings.Contains(err.Error(), "sample-guide/"+StageDeliveryDecision) {
		t.Fatalf("done after late delivery = %v", err)
	}
}

func TestTransitionSnapshotsProfileInputsAfterWriterLock(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "transition-race.db")
	writer, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	transitioner, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transitioner.Close() }()
	profile := testDeliveryProfile("labeled", "bitwing", []string{"release"})
	if _, err := writer.PutDeliveryProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	ticket, err := writer.CreateTicket(ctx, Ticket{Title: "label race", Repo: "bitwing", Status: StatusReady})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := writer.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		result <- transitioner.commitLedgerTransition(ctx, ticket.ID, StatusReady, StatusInFlight, EventStatus, "lead", "")
	}()
	// safety: the transitioner can read the old ticket while the reserved writer waits,
	// so the label commit must be included by the snapshot taken after the lock.
	time.Sleep(20 * time.Millisecond)
	if _, err := conn.ExecContext(ctx, `INSERT INTO ticket_labels (ticket_id, label) VALUES (?, ?)`, ticket.ID, "release"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	pins, err := writer.ListDeliveryProfilePins(ctx, ticket.ID)
	if err != nil || len(pins) != 1 || pins[0].ProfileKey != profile.Key {
		t.Fatalf("pins after concurrent label = %+v, err = %v", pins, err)
	}
}

func TestDoneReadsNewPinAfterWriterLock(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "done-race.db")
	writer, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	finisher, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = finisher.Close() }()
	profile := testDeliveryProfile("decision", "bitwing", nil)
	profile.Stages = []DeliveryStageDefinition{{Key: StageDeliveryDecision, Required: true}}
	if _, err := writer.PutDeliveryProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	ticket, err := writer.CreateTicket(ctx, Ticket{Title: "done race", Repo: "bitwing", Status: StatusInFlight})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := writer.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		result <- finisher.commitLedgerTransition(ctx, ticket.ID, StatusInFlight, StatusDone, EventStatus, "lead", "")
	}()
	time.Sleep(20 * time.Millisecond)
	lockedTicket, err := deliveryTicketSnapshotWith(ctx, conn, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pinDeliveryProfileWith(ctx, conn, lockedTicket, "bitwing"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	err = <-result
	if err == nil || !strings.Contains(err.Error(), StageDeliveryDecision) {
		t.Fatalf("done after concurrent pin = %v", err)
	}
	current, err := writer.GetTicket(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != StatusInFlight {
		t.Fatalf("blocked done changed status to %s", current.Status)
	}
}

func TestRepoEditRacingInFlightTransitionActivatesNewRepository(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "repo-transition-race.db")
	transitioner, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transitioner.Close() }()
	editor, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = editor.Close() }()
	for _, repo := range []string{"bitwing", "sparkwing"} {
		if _, err := transitioner.PutDeliveryProfile(ctx, testDeliveryProfile(repo, repo, nil)); err != nil {
			t.Fatal(err)
		}
	}
	ticket, err := transitioner.CreateTicket(ctx, Ticket{Title: "repo transition race", Repo: "bitwing", Status: StatusReady})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := transitioner.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	sparkwing := "sparkwing"
	result := make(chan error, 1)
	go func() {
		_, err := editor.UpdateTicket(ctx, ticket.ID, TicketUpdate{Repo: &sparkwing}, "lead")
		result <- err
	}()
	// safety: let the editor observe ready before the locked transition commits: its
	// mutation must decide activation from the status re-read under the lock.
	time.Sleep(20 * time.Millisecond)
	lockedTicket, err := deliveryTicketSnapshotWith(ctx, conn, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transitioner.writeLedgerTransition(ctx, conn, ticket.ID, StatusReady, StatusInFlight, EventStatus, "lead", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := activateDeliveryContractsWith(ctx, conn, lockedTicket); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	pins, err := transitioner.ListDeliveryProfilePins(ctx, ticket.ID)
	if err != nil || len(pins) != 2 || pins[0].Repository != "bitwing" || pins[1].Repository != "sparkwing" {
		t.Fatalf("pins after racing repo edit = %+v, err = %v", pins, err)
	}
}

func TestDeliveryProfileCanonicalizesStageKeysAndRejectsExistingVersion(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def := testDeliveryProfile("sparkwing", "sparkwing", nil)
	def.Version = 7
	def.Stages[0].Key = "  planning  "
	published, err := s.PutDeliveryProfile(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	if published.Stages[0].Key != "planning" {
		t.Fatalf("stage key = %q", published.Stages[0].Key)
	}
	if _, err := s.PutDeliveryProfile(ctx, def); err == nil || !strings.Contains(err.Error(), "publish delivery profile") {
		t.Fatalf("republish immutable version = %v", err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "trimmed stage", Repo: "sparkwing"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PinDeliveryProfile(ctx, ticket.ID, "sparkwing"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartDeliveryStage(ctx, ticket.ID, "sparkwing", "planning", "builder", "", ""); err != nil {
		t.Fatalf("start canonical stage: %v", err)
	}
}

func TestDeliveryObligationsGateCompletionButNotCancellation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def := testDeliveryProfile("sparkwing", "sparkwing", nil)
	def.Stages = []DeliveryStageDefinition{{Key: StageDeliveryDecision, Required: true}}
	if _, err := s.PutDeliveryProfile(ctx, def); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "gated", Repo: "sparkwing", Status: StatusInFlight})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PinDeliveryProfile(ctx, ticket.ID, "sparkwing"); err != nil {
		t.Fatal(err)
	}
	done := StatusDone
	if _, err := s.UpdateTicket(ctx, ticket.ID, TicketUpdate{Status: &done}, "manager"); err == nil || !strings.Contains(err.Error(), "sparkwing/"+StageDeliveryDecision) {
		t.Fatalf("finish without disposition = %v", err)
	}
	run, err := s.StartDeliveryStage(ctx, ticket.ID, "sparkwing", StageDeliveryDecision, "verifier", "abc", "release-7")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteDeliveryStage(ctx, ticket.ID, run.ID, run.Holder, StageOutcomeWaived, "owner accepted the risk", nil, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTicket(ctx, ticket.ID, TicketUpdate{Status: &done}, "manager"); err != nil {
		t.Fatalf("finish with disposition: %v", err)
	}

	cancelled, err := s.CreateTicket(ctx, Ticket{Title: "cancelled", Repo: "sparkwing", Status: StatusInFlight})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PinDeliveryProfile(ctx, cancelled.ID, "sparkwing"); err != nil {
		t.Fatal(err)
	}
	cancelledStatus := StatusCancelled
	if _, err := s.UpdateTicket(ctx, cancelled.ID, TicketUpdate{Status: &cancelledStatus}, "manager"); err != nil {
		t.Fatalf("cancellation must not demand delivery: %v", err)
	}
}

func TestSparkwingProfilePinsReleaseAndPrivateIndependentVerificationRefs(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	profile := DeliveryProfileDefinition{
		Key:      "sample-delivery",
		Selector: DeliveryProfileSelector{Repository: "sparkwing", Labels: []string{"sparkwing"}},
		Stages: []DeliveryStageDefinition{
			{Key: "release", Required: true, PolicyRefs: []PolicyReference{{Ref: "repo://sparkwing/docs/release.md", Visibility: "public"}}},
			{Key: "independent-verification", Required: true, PolicyRefs: []PolicyReference{{Ref: "private://sample-api/sample-verification", Visibility: "private"}}},
		},
	}
	if _, err := s.PutDeliveryProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "sparkwing example", Repo: "sparkwing", Labels: []string{"sparkwing"}})
	if err != nil {
		t.Fatal(err)
	}
	pin, err := s.PinDeliveryProfile(ctx, ticket.ID, "sparkwing")
	if err != nil {
		t.Fatal(err)
	}
	if got := pin.Definition.Stages[0].PolicyRefs[0].Ref; got != "repo://sparkwing/docs/release.md" {
		t.Fatalf("release ref = %q", got)
	}
	if got := pin.Definition.Stages[1].PolicyRefs[0]; got.Visibility != "private" || got.Ref != "private://sample-api/sample-verification" {
		t.Fatalf("verification ref = %+v", got)
	}
	if strings.Contains(string(mustJSON(t, pin)), "verification instructions") {
		t.Fatal("pin stored policy contents instead of a reference")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestStageAndEvidencePinTheProfileOnDemand(t *testing.T) {
	ctx := context.Background()

	t.Run("stage start", func(t *testing.T) {
		s := openTestStore(t)
		if _, err := s.PutDeliveryProfile(ctx, testDeliveryProfile("sparkwing", "sparkwing", nil)); err != nil {
			t.Fatal(err)
		}
		ticket, err := s.CreateTicket(ctx, Ticket{Title: "triage stage", Repo: "sparkwing"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.StartDeliveryStage(ctx, ticket.ID, "sparkwing", "planning", "lead/opaque", "", ""); err != nil {
			t.Fatalf("stage start on an unpinned ticket: %v", err)
		}
		pins, err := s.ListDeliveryProfilePins(ctx, ticket.ID)
		if err != nil || len(pins) != 1 {
			t.Fatalf("pins = %+v, %v", pins, err)
		}
	})

	t.Run("evidence", func(t *testing.T) {
		s := openTestStore(t)
		if _, err := s.PutDeliveryProfile(ctx, testDeliveryProfile("sparkwing", "sparkwing", nil)); err != nil {
			t.Fatal(err)
		}
		ticket, err := s.CreateTicket(ctx, Ticket{Title: "triage evidence", Repo: "sparkwing"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.RecordWorkflowEvidence(ctx, ticket.ID, WorkflowEvidence{Kind: "review-pass"}); err != nil {
			t.Fatal(err)
		}
		pins, err := s.ListDeliveryProfilePins(ctx, ticket.ID)
		if err != nil || len(pins) != 1 {
			t.Fatalf("pins = %+v, %v", pins, err)
		}
	})

	t.Run("an opted-out repository stays unpinned", func(t *testing.T) {
		s := openTestStore(t)
		if _, err := s.PutDeliveryProfile(ctx, testDeliveryProfile("sparkwing", "sparkwing", nil)); err != nil {
			t.Fatal(err)
		}
		ticket, err := s.CreateTicket(ctx, Ticket{Title: "opted out", Repo: "sparkwing"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.OptOutDeliveryProfile(ctx, ticket.ID, "sparkwing", "no contract fits", "tester"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RecordWorkflowEvidence(ctx, ticket.ID, WorkflowEvidence{Kind: "review-pass"}); err != nil {
			t.Fatal(err)
		}
		pins, err := s.ListDeliveryProfilePins(ctx, ticket.ID)
		if err != nil || len(pins) != 0 {
			t.Fatalf("pins = %+v, %v; an opt-out must survive an on-demand pin", pins, err)
		}
	})
}
