package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

const ticketDetailClosingReport = `## Summary
Closed from one file.

## Done
The sequence ran.

## Not done
none

## Follow-ups
none

## Decisions and tradeoffs
Settled only the blocking stage.

## Outbound Communications
none
`

func ticketDetailFixture(t *testing.T, title string) (*Local, work.Ticket) {
	t.Helper()
	local := openLocal(t)
	ticket, err := local.Store().CreateTicket(context.Background(), work.Ticket{Title: title, Body: "## Summary\nA ticket.\n"})
	if err != nil {
		t.Fatal(err)
	}
	return local, ticket
}

// closableTicketFixture pins a required delivery-decision stage, which is the
// only obligation the closing sequence may settle on its own.
func closableTicketFixture(t *testing.T) (*Local, work.Ticket) {
	t.Helper()
	ctx := context.Background()
	local := openLocal(t)
	profile := work.DeliveryProfileDefinition{
		Key:      "demo",
		Selector: work.DeliveryProfileSelector{Repository: "bitwing"},
		Stages: []work.DeliveryStageDefinition{
			{Key: work.StageDeliveryDecision, Required: true, EvidenceKinds: []string{"delivery-decision"}},
			{Key: "independent-review", EvidenceKinds: []string{"review-pass"}},
		},
	}
	if _, err := local.Store().PutDeliveryProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	ticket, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "close me", Repo: "bitwing"})
	if err != nil {
		t.Fatal(err)
	}
	return local, ticket
}

func TestSetTicketStatusMovesTheTicketAndRecordsACancellationReason(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Move me")

	moved, err := local.SetTicketStatus(ctx, SetTicketStatusRequest{Key: ticket.Key, Status: work.StatusReady, Actor: "tester"})
	if err != nil || moved.Ticket.Status != work.StatusReady {
		t.Fatalf("ready move = %+v, %v", moved.Ticket, err)
	}

	reason := "superseded by BW-9"
	cancelled, err := local.SetTicketStatus(ctx, SetTicketStatusRequest{
		Key: ticket.Key, Status: work.StatusCancelled, Actor: "tester", Reason: &reason,
	})
	if err != nil || cancelled.Ticket.CancelReason != reason {
		t.Fatalf("cancelled = %+v, %v", cancelled.Ticket, err)
	}
}

func TestSetTicketStatusRefusesAnUnknownTicketAndAnUnknownStatus(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Guarded")

	if _, err := local.SetTicketStatus(ctx, SetTicketStatusRequest{Key: "nonsense", Status: work.StatusReady}); KindOf(err) != KindInvalid {
		t.Fatalf("unknown key = %v", err)
	}
	if _, err := local.SetTicketStatus(ctx, SetTicketStatusRequest{Key: ticket.Key, Status: "shipped"}); KindOf(err) != KindInvalid {
		t.Fatalf("unknown status = %v", err)
	}
}

func TestSetTicketStatusPointsABlockedCloseAtTheClosingReportFlag(t *testing.T) {
	ctx := context.Background()
	local, ticket := closableTicketFixture(t)

	if _, err := local.SetTicketStatus(ctx, SetTicketStatusRequest{Key: ticket.Key, Status: work.StatusInFlight}); err != nil {
		t.Fatal(err)
	}
	_, err := local.SetTicketStatus(ctx, SetTicketStatusRequest{Key: ticket.Key, Status: work.StatusDone})
	if err == nil || !strings.Contains(err.Error(), "--report-file") {
		t.Fatalf("blocked close = %v, want a hint naming --report-file", err)
	}
	if !errors.Is(err, work.ErrDeliveryDispositions) {
		t.Fatalf("blocked close lost its sentinel: %v", err)
	}
}

func TestCompleteTicketRunsTheWholeClosingSequenceAndNamesItsSteps(t *testing.T) {
	ctx := context.Background()
	local, ticket := closableTicketFixture(t)

	closed, err := local.CompleteTicket(ctx, CompleteTicketRequest{
		Key: ticket.Key, Report: ticketDetailClosingReport, Actor: "tester",
	})
	if err != nil {
		t.Fatal(err)
	}
	if closed.Ticket.Status != work.StatusDone {
		t.Fatalf("status = %q, want done", closed.Ticket.Status)
	}
	want := []string{ticket.Key + " is in_flight", "bitwing/" + work.StageDeliveryDecision + " settled", "closing report recorded"}
	if len(closed.Steps) != len(want) {
		t.Fatalf("steps = %q, want %q", closed.Steps, want)
	}
	for i, step := range want {
		if closed.Steps[i] != step {
			t.Fatalf("steps = %q, want %q", closed.Steps, want)
		}
	}
	contract, err := local.Store().TicketDeliveryContract(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ob := range contract.Obligations {
		satisfied := ob.Stage.Key == work.StageDeliveryDecision
		if ob.Satisfied != satisfied {
			t.Errorf("stage %q satisfied = %v, want %v", ob.Stage.Key, ob.Satisfied, satisfied)
		}
	}
}

func TestCompleteTicketRefusesAnIncompleteReportBeforeWritingAnything(t *testing.T) {
	ctx := context.Background()
	local, ticket := closableTicketFixture(t)

	body := strings.ReplaceAll(ticketDetailClosingReport, "## Decisions and tradeoffs\nSettled only the blocking stage.\n", "")
	if _, err := local.CompleteTicket(ctx, CompleteTicketRequest{Key: ticket.Key, Report: body}); KindOf(err) != KindInvalid {
		t.Fatalf("incomplete report = %v", err)
	}
	got, err := local.Store().GetTicket(ctx, ticket.ID)
	if err != nil || got.Status != work.StatusTriage {
		t.Fatalf("ticket = %+v, %v; want it untouched in triage", got, err)
	}
}

func TestCompleteTicketRefusesATicketAlreadyDone(t *testing.T) {
	ctx := context.Background()
	local, ticket := closableTicketFixture(t)
	req := CompleteTicketRequest{Key: ticket.Key, Report: ticketDetailClosingReport, Actor: "tester"}

	if _, err := local.CompleteTicket(ctx, req); err != nil {
		t.Fatal(err)
	}
	_, err := local.CompleteTicket(ctx, req)
	if KindOf(err) != KindConflict || !strings.Contains(err.Error(), "already done") {
		t.Fatalf("second close = %v, want a conflict naming the done status", err)
	}
}

func TestLinkTicketsRecordsAnEdgeAndUnlinkTicketsRemovesIt(t *testing.T) {
	ctx := context.Background()
	local, blocker := ticketDetailFixture(t, "Blocker")
	blocked, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "Blocked"})
	if err != nil {
		t.Fatal(err)
	}

	linked, err := local.LinkTickets(ctx, LinkTicketsRequest{From: blocker.Key, To: blocked.Key, Type: work.LinkBlocks})
	if err != nil {
		t.Fatal(err)
	}
	if linked.Link.From != blocker.Key || linked.Link.To != blocked.Key || linked.Link.CreatedAt.IsZero() {
		t.Fatalf("link = %+v", linked.Link)
	}
	if _, err := local.LinkTickets(ctx, LinkTicketsRequest{From: blocker.Key, To: blocked.Key, Type: work.LinkBlocks}); KindOf(err) != KindConflict {
		t.Fatalf("duplicate edge = %v", err)
	}
	if _, err := local.LinkTickets(ctx, LinkTicketsRequest{From: blocker.Key, To: blocker.Key, Type: work.LinkBlocks}); err == nil {
		t.Fatal("self link was accepted")
	}

	unlinked, err := local.UnlinkTickets(ctx, UnlinkTicketsRequest{From: blocker.Key, To: blocked.Key, Type: work.LinkBlocks})
	if err != nil {
		t.Fatal(err)
	}
	if unlinked.From != blocker.Key || unlinked.To != blocked.Key || unlinked.Type != work.LinkBlocks {
		t.Fatalf("unlinked = %+v", unlinked)
	}
	if _, err := local.UnlinkTickets(ctx, UnlinkTicketsRequest{From: blocker.Key, To: blocked.Key, Type: work.LinkBlocks}); KindOf(err) != KindNotFound {
		t.Fatalf("removing an absent edge = %v", err)
	}
}

func TestTicketRevisionsListsPriorTitlesAndRevertTicketRestoresOne(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "First title")

	edited := "Second title"
	if _, err := local.Store().UpdateTicket(ctx, ticket.ID, work.TicketUpdate{Title: &edited}, "tester"); err != nil {
		t.Fatal(err)
	}
	history, err := local.TicketRevisions(ctx, TicketRevisionsRequest{Key: ticket.Key})
	if err != nil || len(history.Revisions) != 1 || history.Revisions[0].Value != "First title" {
		t.Fatalf("revisions = %+v, %v", history.Revisions, err)
	}

	reverted, err := local.RevertTicket(ctx, RevertTicketRequest{
		Key: ticket.Key, Revision: history.Revisions[0].ID, Actor: "tester",
	})
	if err != nil || reverted.Ticket.Title != "First title" || reverted.Field != "title" {
		t.Fatalf("revert = %+v, %v", reverted, err)
	}
}

func TestRevertTicketRefusesAMissingRevisionAndOneFromAnotherTicket(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Owner")
	other, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	edited := "Owner edited"
	if _, err := local.Store().UpdateTicket(ctx, ticket.ID, work.TicketUpdate{Title: &edited}, "tester"); err != nil {
		t.Fatal(err)
	}
	history, err := local.TicketRevisions(ctx, TicketRevisionsRequest{Key: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := local.RevertTicket(ctx, RevertTicketRequest{Key: ticket.Key, Revision: 4242}); KindOf(err) != KindNotFound {
		t.Fatalf("missing revision = %v", err)
	}
	_, err = local.RevertTicket(ctx, RevertTicketRequest{Key: other.Key, Revision: history.Revisions[0].ID})
	if KindOf(err) != KindInvalid {
		t.Fatalf("revision from another ticket = %v", err)
	}
}

func TestTicketExtSetsReadsListsAndClearsOneNamespace(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Driven by a run")
	payload := `{"lane":"builder","run_url":"http://localhost:4780/runs/91"}`

	set, err := local.SetTicketExt(ctx, SetTicketExtRequest{Key: ticket.Key, Namespace: "runner", Data: []byte(payload + "\n")})
	if err != nil || string(set.Field.Data) != payload {
		t.Fatalf("set = %+v, %v", set.Field, err)
	}
	if _, err := local.SetTicketExt(ctx, SetTicketExtRequest{Key: ticket.Key, Namespace: "cursor", Data: []byte(`{"a":1}`)}); err != nil {
		t.Fatal(err)
	}

	got, err := local.GetTicketExt(ctx, GetTicketExtRequest{Key: ticket.Key, Namespace: "runner"})
	if err != nil || string(got.Field.Data) != payload {
		t.Fatalf("get = %+v, %v", got.Field, err)
	}
	listed, err := local.ListTicketExt(ctx, ListTicketExtRequest{Key: ticket.Key})
	if err != nil || len(listed.Fields) != 2 || listed.Ticket != ticket.Key {
		t.Fatalf("list = %+v, %v", listed, err)
	}

	cleared, err := local.ClearTicketExt(ctx, ClearTicketExtRequest{Key: ticket.Key, Namespace: "runner"})
	if err != nil || !cleared.Removed || cleared.Ticket != ticket.Key {
		t.Fatalf("clear = %+v, %v", cleared, err)
	}
	again, err := local.ClearTicketExt(ctx, ClearTicketExtRequest{Key: ticket.Key, Namespace: "runner"})
	if err != nil || again.Removed {
		t.Fatalf("clearing twice = %+v, %v", again, err)
	}
	if _, err := local.GetTicketExt(ctx, GetTicketExtRequest{Key: ticket.Key, Namespace: "runner"}); !errors.Is(err, work.ErrExtNotFound) {
		t.Fatalf("reading a cleared namespace = %v", err)
	}
}

func TestSnoozeTicketAndSnoozeGroupSetThenClearTheirOwnWakeInstant(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group, err := local.Store().CreateGroup(ctx, work.Group{Title: "Later work"})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "Member"})
	if err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(72 * time.Hour).UTC()

	snoozed, err := local.SnoozeTicket(ctx, SnoozeTicketRequest{Key: ticket.Key, Until: &until, Actor: "tester"})
	if err != nil || snoozed.Ticket.SnoozedUntil == nil || snoozed.Ticket.Status != work.StatusTriage {
		t.Fatalf("ticket snooze = %+v, %v", snoozed.Ticket, err)
	}
	awake, err := local.SnoozeTicket(ctx, SnoozeTicketRequest{Key: ticket.Key, Actor: "tester"})
	if err != nil || awake.Ticket.SnoozedUntil != nil {
		t.Fatalf("ticket wake = %+v, %v", awake.Ticket, err)
	}

	quiet, err := local.SnoozeGroup(ctx, SnoozeGroupRequest{Key: group.Key, Until: &until, Actor: "tester"})
	if err != nil || quiet.Group.SnoozedUntil == nil {
		t.Fatalf("group snooze = %+v, %v", quiet.Group, err)
	}
	woken, err := local.SnoozeGroup(ctx, SnoozeGroupRequest{Key: group.Key, Actor: "tester"})
	if err != nil || woken.Group.SnoozedUntil != nil {
		t.Fatalf("group wake = %+v, %v", woken.Group, err)
	}
}

func TestSnoozeRefusesAPastInstantAndAnUnknownRecord(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Keep ready")
	past := time.Now().Add(-time.Hour).UTC()

	if _, err := local.SnoozeTicket(ctx, SnoozeTicketRequest{Key: ticket.Key, Until: &past}); KindOf(err) != KindInvalid {
		t.Fatalf("past snooze = %v", err)
	}
	if _, err := local.SnoozeGroup(ctx, SnoozeGroupRequest{Key: "not-a-group"}); KindOf(err) != KindInvalid {
		t.Fatalf("unknown group = %v", err)
	}
}

func TestExportTicketsCarriesEveryMatchingTicketWithItsComments(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Exported")
	if _, err := local.Store().AddComment(ctx, ticket.ID, "tester", "first note"); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Store().AddComment(ctx, ticket.ID, "tester", "second note"); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "Bare", Repo: "other"}); err != nil {
		t.Fatal(err)
	}

	exported, err := local.ExportTickets(ctx, ExportTicketsRequest{})
	if err != nil || len(exported.Tickets) != 2 {
		t.Fatalf("export = %+v, %v", exported.Tickets, err)
	}
	var commented int
	for _, e := range exported.Tickets {
		if e.Ticket.Key == ticket.Key {
			commented = len(e.Comments)
		}
	}
	if commented != 2 {
		t.Fatalf("exported ticket carried %d comments, want 2", commented)
	}

	filtered, err := local.ExportTickets(ctx, ExportTicketsRequest{Repo: "other"})
	if err != nil || len(filtered.Tickets) != 1 || filtered.Tickets[0].Ticket.Title != "Bare" {
		t.Fatalf("filtered export = %+v, %v", filtered.Tickets, err)
	}
}

func TestCancellationReasonKeepsAbsentApartFromBlankOverTheWire(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Cancelled once")
	client := clientFor(t, local, ServerOptions{}, "test")

	reason := "superseded by BW-9"
	if _, err := client.SetTicketStatus(ctx, SetTicketStatusRequest{Key: ticket.Key, Status: work.StatusCancelled, Reason: &reason}); err != nil {
		t.Fatal(err)
	}

	// safety: an absent reason leaves the recorded one alone and a blank one is
	// refused, so only a pointer tells the two apart.
	kept, err := client.SetTicketStatus(ctx, SetTicketStatusRequest{Key: ticket.Key, Status: work.StatusCancelled})
	if err != nil || kept.Ticket.CancelReason != reason {
		t.Fatalf("absent reason = %+v, %v", kept.Ticket, err)
	}
	blank := ""
	remoteErr := func() error {
		_, err := client.SetTicketStatus(ctx, SetTicketStatusRequest{Key: ticket.Key, Status: work.StatusCancelled, Reason: &blank})
		return err
	}()
	_, localErr := local.SetTicketStatus(ctx, SetTicketStatusRequest{Key: ticket.Key, Status: work.StatusCancelled, Reason: &blank})
	if localErr == nil || remoteErr == nil || remoteErr.Error() != localErr.Error() {
		t.Fatalf("blank reason: remote %v, local %v", remoteErr, localErr)
	}
}

func TestExtensionPayloadsSurviveTheWireAsBytesAndAsRawJSON(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Wire payloads")
	client := clientFor(t, local, ServerOptions{}, "test")
	payload := `{"nested":{"bitwing":["has","never","heard","of"]}}`

	remote, err := client.SetTicketExt(ctx, SetTicketExtRequest{Key: ticket.Key, Namespace: "runner", Data: []byte(payload)})
	if err != nil {
		t.Fatal(err)
	}
	if string(remote.Field.Data) != payload {
		t.Fatalf("stored payload came back as %s, want it verbatim", remote.Field.Data)
	}
	if _, ok := any(remote.Field.Data).(json.RawMessage); !ok {
		t.Fatal("payload is no longer raw JSON")
	}
	got, err := local.GetTicketExt(ctx, GetTicketExtRequest{Key: ticket.Key, Namespace: "runner"})
	if err != nil || string(got.Field.Data) != string(remote.Field.Data) {
		t.Fatalf("local read %s, remote wrote %s (%v)", got.Field.Data, remote.Field.Data, err)
	}

	// safety: bytes that are not JSON must reach the store's validator, which is
	// why the request field carries bytes rather than raw JSON.
	malformed := []byte(`{"run_url": }`)
	_, remoteErr := client.SetTicketExt(ctx, SetTicketExtRequest{Key: ticket.Key, Namespace: "runner", Data: malformed})
	_, localErr := local.SetTicketExt(ctx, SetTicketExtRequest{Key: ticket.Key, Namespace: "runner", Data: malformed})
	if localErr == nil || remoteErr == nil || remoteErr.Error() != localErr.Error() {
		t.Fatalf("malformed payload: remote %v, local %v", remoteErr, localErr)
	}

	missing, err := client.GetTicketExt(ctx, GetTicketExtRequest{Key: ticket.Key, Namespace: "absent"})
	if !errors.Is(err, work.ErrExtNotFound) {
		t.Fatalf("absent namespace = %+v, %v", missing, err)
	}
}

func TestSnoozeInstantSurvivesTheWireAsAnInstantAndAsNil(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Wire snooze")
	client := clientFor(t, local, ServerOptions{}, "test")
	until := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Second)

	remote, err := client.SnoozeTicket(ctx, SnoozeTicketRequest{Key: ticket.Key, Until: &until, Actor: "tester"})
	if err != nil || remote.Ticket.SnoozedUntil == nil {
		t.Fatalf("remote snooze = %+v, %v", remote.Ticket, err)
	}
	if !remote.Ticket.SnoozedUntil.Equal(until) {
		t.Fatalf("remote snoozed until %s, want %s", remote.Ticket.SnoozedUntil, until)
	}
	woken, err := client.SnoozeTicket(ctx, SnoozeTicketRequest{Key: ticket.Key, Actor: "tester"})
	if err != nil || woken.Ticket.SnoozedUntil != nil {
		t.Fatalf("remote wake = %+v, %v", woken.Ticket, err)
	}
}

func TestExportedTicketsAnswerTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Snapshot")
	if _, err := local.Store().AddComment(ctx, ticket.ID, "tester", "a note"); err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.ExportTickets(ctx, ExportTicketsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ExportTickets(ctx, ExportTicketsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("client answered %s, local %s", gotJSON, wantJSON)
	}
}

func TestCancellingWithoutAReasonIsRefusedOnBothTransports(t *testing.T) {
	ctx := context.Background()
	local, ticket := ticketDetailFixture(t, "Needs a reason")
	client := clientFor(t, local, ServerOptions{}, "test")
	_, localErr := local.SetTicketStatus(ctx, SetTicketStatusRequest{Key: ticket.Key, Status: work.StatusCancelled})
	_, remoteErr := client.SetTicketStatus(ctx, SetTicketStatusRequest{Key: ticket.Key, Status: work.StatusCancelled})
	if KindOf(localErr) != KindInvalid || remoteErr == nil || remoteErr.Error() != localErr.Error() {
		t.Fatalf("local %v, remote %v", localErr, remoteErr)
	}
	if !strings.Contains(localErr.Error(), "--reason is required") {
		t.Fatalf("message = %q", localErr)
	}
	got, err := local.Store().GetTicket(ctx, ticket.ID)
	if err != nil || got.Status == work.StatusCancelled {
		t.Fatalf("ticket after the refused move = %s, %v", got.Status, err)
	}
}
