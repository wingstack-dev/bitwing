package ledger

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

const ticketClosingReport = "## Summary\nshipped\n## Done\nbuilt it\n## Unit\nTestFoo passes.\n## Manual\nran the binary.\n## Not done\nnone\n" +
	"## Follow-ups\nnone\n## Decisions and tradeoffs\nnone\n## Outbound Communications\nnone"

func newTicket(t *testing.T, l *Local, title string) work.Ticket {
	t.Helper()
	created, err := l.CreateTicket(context.Background(), CreateTicketRequest{
		Draft: work.Ticket{Title: title, Body: "## Summary\nwork\n## What\nwork\n## Why\nvalue"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return created.Ticket
}

func ticketJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCreateTicketFilesTheDraftIntoItsGroupAsItInserts(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group, err := local.Store().CreateGroup(ctx, work.Group{Title: "cli audit"})
	if err != nil {
		t.Fatal(err)
	}

	created, err := local.CreateTicket(ctx, CreateTicketRequest{
		Draft: work.Ticket{Title: "audit the flags", Repo: "bitwing"},
		Group: group.Key,
		Actor: "filer",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Ticket.Group != group.Key || created.Ticket.Repo != "bitwing" {
		t.Fatalf("created %+v, want it filed into %s keeping its own repo", created.Ticket, group.Key)
	}
	events, err := local.Store().ListTicketEvents(ctx, created.Ticket.ID)
	if err != nil || len(events) != 1 || events[0].Actor != "filer" {
		t.Fatalf("group event = %+v, err = %v", events, err)
	}
}

func TestCreateTicketLeavesNoTicketWhenTheGroupIsMissing(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)

	_, err := local.CreateTicket(ctx, CreateTicketRequest{
		Draft: work.Ticket{Title: "orphan"},
		Group: "G-9",
	})
	if KindOf(err) != KindGroupNotFound {
		t.Fatalf("got %v (%s), want a not-found naming the group", err, KindOf(err))
	}
	listed, err := local.ListTickets(ctx, ListTicketsRequest{Filter: work.TicketFilter{All: true}})
	if err != nil || len(listed.Tickets) != 0 {
		t.Fatalf("tickets = %+v, err = %v; a refused create must leave none", listed.Tickets, err)
	}
}

func TestCreateTicketRejectsAnUnparseableGroupKey(t *testing.T) {
	local := openLocal(t)
	_, err := local.CreateTicket(context.Background(), CreateTicketRequest{
		Draft: work.Ticket{Title: "x"},
		Group: "bogus",
	})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestListTicketsHidesDoneWorkUntilTheFilterAsksForIt(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	open := newTicket(t, local, "open")
	done := newTicket(t, local, "done")
	status := work.StatusDone
	if _, err := local.Store().UpdateTicket(ctx, done.ID, work.TicketUpdate{Status: &status}, "closer"); err != nil {
		t.Fatal(err)
	}

	visible, err := local.ListTickets(ctx, ListTicketsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(visible.Tickets) != 1 || visible.Tickets[0].Key != open.Key {
		t.Fatalf("default listing = %+v, want only %s", visible.Tickets, open.Key)
	}
	all, err := local.ListTickets(ctx, ListTicketsRequest{Filter: work.TicketFilter{All: true}})
	if err != nil || len(all.Tickets) != 2 {
		t.Fatalf("--all listing = %+v, err = %v", all.Tickets, err)
	}
}

func TestListTicketsRejectsAnUnparseableGroupFilter(t *testing.T) {
	local := openLocal(t)
	_, err := local.ListTickets(context.Background(), ListTicketsRequest{Filter: work.TicketFilter{Group: "bogus"}})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestShowTicketGathersCommentsLinksScoreAndExtensionsAtOnce(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")
	blocked := newTicket(t, local, "blocked by the subject")
	related := newTicket(t, local, "related")
	if _, err := local.CommentTicket(ctx, CommentTicketRequest{Ticket: subject.Key, Body: "a note", Actor: "author"}); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Store().LinkTickets(ctx, subject.ID, blocked.ID, work.LinkBlocks); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Store().LinkTickets(ctx, subject.ID, related.ID, work.LinkRelates); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Store().SetExt(ctx, subject.ID, "runner", []byte(`{"url":"https://example.test","label":"run"}`)); err != nil {
		t.Fatal(err)
	}

	shown, err := local.ShowTicket(ctx, ShowTicketRequest{Ticket: subject.Key})
	if err != nil {
		t.Fatal(err)
	}
	if len(shown.Comments) != 1 || shown.Comments[0].Author != "author" {
		t.Errorf("comments = %+v", shown.Comments)
	}
	if len(shown.Blocks) != 1 || shown.Blocks[0].Key != blocked.Key {
		t.Errorf("blocks = %+v", shown.Blocks)
	}
	if len(shown.Relates) != 1 || shown.Relates[0].Key != related.Key {
		t.Errorf("relates = %+v", shown.Relates)
	}
	if shown.Ticket.Score == nil {
		t.Error("show must carry the computed score")
	}
	if string(shown.Ext["runner"]) == "" || len(shown.ExtFields) != 1 {
		t.Errorf("ext = %v, fields = %+v", shown.Ext, shown.ExtFields)
	}
}

func TestShowTicketNamesTheSurvivorAndItsDuplicates(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	survivor := newTicket(t, local, "survivor")
	duplicate := newTicket(t, local, "duplicate")

	closed, err := local.CloseTicket(ctx, CloseTicketRequest{
		Ticket: duplicate.Key, DuplicateOf: survivor.Key, Actor: "triager",
	})
	if err != nil {
		t.Fatal(err)
	}
	if closed.Ticket.Status != work.StatusCancelled || closed.Ticket.DuplicateOf != survivor.Key {
		t.Fatalf("closed = %+v", closed.Ticket)
	}
	shown, err := local.ShowTicket(ctx, ShowTicketRequest{Ticket: survivor.Key})
	if err != nil {
		t.Fatal(err)
	}
	if len(shown.Ticket.Duplicates) != 1 || shown.Ticket.Duplicates[0] != duplicate.Key {
		t.Fatalf("duplicates = %v, want [%s]", shown.Ticket.Duplicates, duplicate.Key)
	}
}

func TestCloseTicketRefusesATicketAsItsOwnDuplicate(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	only := newTicket(t, local, "only")

	_, err := local.CloseTicket(ctx, CloseTicketRequest{Ticket: only.Key, DuplicateOf: only.Key})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestShowTicketSeparatesAnUnparseableKeyFromAMissingTicket(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)

	if _, err := local.ShowTicket(ctx, ShowTicketRequest{Ticket: "nonsense"}); KindOf(err) != KindInvalid {
		t.Errorf("unparseable key gave %v (%s), want invalid", err, KindOf(err))
	}
	if _, err := local.ShowTicket(ctx, ShowTicketRequest{Ticket: "BW-424242"}); KindOf(err) != KindTicketNotFound {
		t.Errorf("missing ticket gave %v (%s), want not found", err, KindOf(err))
	}
}

func TestEditTicketAppliesTheFieldsAndTheRerankAsOneEdit(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	first := newTicket(t, local, "first")
	second := newTicket(t, local, "second")
	ready := work.StatusReady
	for _, id := range []int64{first.ID, second.ID} {
		if _, err := local.Store().UpdateTicket(ctx, id, work.TicketUpdate{Status: &ready}, "planner"); err != nil {
			t.Fatal(err)
		}
	}
	priority := "P0"

	edited, err := local.EditTicket(ctx, EditTicketRequest{
		Ticket: second.Key,
		Update: work.TicketUpdate{Priority: &priority},
		Rerank: &TicketRerank{Top: true},
		Actor:  "planner",
	})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Ticket.Priority != "P0" {
		t.Errorf("priority = %q, want the field update applied", edited.Ticket.Priority)
	}
	if edited.Ticket.Rank == nil || *edited.Ticket.Rank != 1 {
		t.Fatalf("rank = %v, want the rerank applied in the same call", edited.Ticket.Rank)
	}
	queued, err := local.TicketQueue(ctx, TicketQueueRequest{})
	if err != nil || len(queued.Tickets) != 2 || queued.Tickets[0].Key != second.Key {
		t.Fatalf("queue = %+v, err = %v; want %s first", queued.Tickets, err, second.Key)
	}
}

func TestEditTicketResolvesTheTicketTheRerankSitsBeside(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	anchor := newTicket(t, local, "anchor")
	mover := newTicket(t, local, "mover")
	ready := work.StatusReady
	for _, id := range []int64{anchor.ID, mover.ID} {
		if _, err := local.Store().UpdateTicket(ctx, id, work.TicketUpdate{Status: &ready}, "planner"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := local.EditTicket(ctx, EditTicketRequest{Ticket: anchor.Key, Rerank: &TicketRerank{At: 1}}); err != nil {
		t.Fatal(err)
	}

	edited, err := local.EditTicket(ctx, EditTicketRequest{
		Ticket: mover.Key,
		Rerank: &TicketRerank{Before: true, Ref: anchor.Key},
	})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Ticket.Rank == nil || *edited.Ticket.Rank != 1 {
		t.Fatalf("rank = %v, want %s ahead of %s", edited.Ticket.Rank, mover.Key, anchor.Key)
	}

	_, err = local.EditTicket(ctx, EditTicketRequest{
		Ticket: mover.Key,
		Rerank: &TicketRerank{After: true, Ref: "nonsense"},
	})
	if KindOf(err) != KindInvalid {
		t.Fatalf("unresolvable rerank reference gave %v (%s), want invalid", err, KindOf(err))
	}
}

func TestEditTicketOverHTTPKeepsAnUnsetFieldApartFromAClearedOne(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")
	subject := newTicket(t, local, "subject")
	due := "2030-01-31"
	repo := "bitwing"
	if _, err := local.EditTicket(ctx, EditTicketRequest{
		Ticket: subject.Key,
		Update: work.TicketUpdate{Due: &due, Repo: &repo},
	}); err != nil {
		t.Fatal(err)
	}

	untouched, err := client.EditTicket(ctx, EditTicketRequest{
		Ticket: subject.Key,
		Update: work.TicketUpdate{Repo: &repo},
	})
	if err != nil {
		t.Fatal(err)
	}
	if untouched.Ticket.DueAt == nil {
		t.Fatal("an unset Due must leave the due date in place across the wire")
	}
	cleared := ""
	emptied, err := client.EditTicket(ctx, EditTicketRequest{
		Ticket: subject.Key,
		Update: work.TicketUpdate{Due: &cleared},
	})
	if err != nil {
		t.Fatal(err)
	}
	if emptied.Ticket.DueAt != nil {
		t.Fatalf("a Due of \"\" must clear the date, got %v", emptied.Ticket.DueAt)
	}
	if emptied.Ticket.Repo != repo {
		t.Fatalf("repo = %q, want the untouched field kept", emptied.Ticket.Repo)
	}
}

func TestEditTicketRerankFlagSurvivesTheWireAsARerankNotAField(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")
	subject := newTicket(t, local, "subject")
	ready := work.StatusReady
	if _, err := local.Store().UpdateTicket(ctx, subject.ID, work.TicketUpdate{Status: &ready}, "planner"); err != nil {
		t.Fatal(err)
	}

	remote, err := client.EditTicket(ctx, EditTicketRequest{Ticket: subject.Key, Rerank: &TicketRerank{Bottom: true}})
	if err != nil {
		t.Fatal(err)
	}
	if remote.Ticket.Rank == nil {
		t.Fatal("a rerank sent over HTTP must still rank the ticket")
	}
}

func TestLabelTicketAddsThenRemovesAndAnswersWithWhatRemains(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")

	added, err := local.LabelTicket(ctx, LabelTicketRequest{Ticket: subject.Key, Labels: []string{"one", "two"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(added.Ticket.Labels) != 2 {
		t.Fatalf("labels after add = %v", added.Ticket.Labels)
	}
	removed, err := local.LabelTicket(ctx, LabelTicketRequest{Ticket: subject.Key, Labels: []string{"one"}, Remove: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(removed.Ticket.Labels) != 1 || removed.Ticket.Labels[0] != "two" {
		t.Fatalf("labels after rm = %v, want [two]", removed.Ticket.Labels)
	}
}

func TestLabelTicketReportsAMissingTicketAsNotFound(t *testing.T) {
	local := openLocal(t)
	_, err := local.LabelTicket(context.Background(), LabelTicketRequest{Ticket: "BW-424242", Labels: []string{"cli"}})
	if KindOf(err) != KindTicketNotFound {
		t.Fatalf("got %v (%s), want not found", err, KindOf(err))
	}
}

func TestCommentTicketRefusesAnEmptyBodyAndAMissingTicket(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")

	if _, err := local.CommentTicket(ctx, CommentTicketRequest{Ticket: subject.Key, Body: "   "}); KindOf(err) != KindInvalid {
		t.Errorf("blank body gave %v (%s), want invalid", err, KindOf(err))
	}
	if _, err := local.CommentTicket(ctx, CommentTicketRequest{Ticket: "BW-424242", Body: "note"}); KindOf(err) != KindTicketNotFound {
		t.Errorf("missing ticket gave %v (%s), want not found", err, KindOf(err))
	}
}

func TestDeferTicketRecordsTheReasonAndClearsIt(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")

	set, err := local.DeferTicket(ctx, DeferTicketRequest{Ticket: subject.Key, Reason: "waiting on the API redesign"})
	if err != nil {
		t.Fatal(err)
	}
	if set.Ticket.DeferReason != "waiting on the API redesign" {
		t.Fatalf("defer reason = %q", set.Ticket.DeferReason)
	}
	cleared, err := local.DeferTicket(ctx, DeferTicketRequest{Ticket: subject.Key, Reason: "ignored", Clear: true})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Ticket.DeferReason != "" {
		t.Fatalf("defer reason after --clear = %q", cleared.Ticket.DeferReason)
	}
}

func TestAcknowledgeTicketMarksTheTicketAndClearsTheMark(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")

	marked, err := local.AcknowledgeTicket(ctx, AcknowledgeTicketRequest{Ticket: subject.Key})
	if err != nil {
		t.Fatal(err)
	}
	if marked.Ticket.AcknowledgedAt == nil {
		t.Fatal("acknowledge must stamp acknowledged_at")
	}
	cleared, err := local.AcknowledgeTicket(ctx, AcknowledgeTicketRequest{Ticket: subject.Key, Clear: true})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Ticket.AcknowledgedAt != nil {
		t.Fatalf("acknowledged_at after --clear = %v", cleared.Ticket.AcknowledgedAt)
	}
}

func TestAcknowledgeTicketsSweepsEveryDoneButUnacknowledgedTicket(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	done := work.StatusDone
	for _, title := range []string{"first", "second"} {
		ticket := newTicket(t, local, title)
		if _, err := local.Store().UpdateTicket(ctx, ticket.ID, work.TicketUpdate{Status: &done}, "closer"); err != nil {
			t.Fatal(err)
		}
	}
	newTicket(t, local, "still open")

	swept, err := local.AcknowledgeTickets(ctx, AcknowledgeTicketsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if swept.Acknowledged != 2 {
		t.Fatalf("acknowledged = %d, want the two done tickets", swept.Acknowledged)
	}
	again, err := local.AcknowledgeTickets(ctx, AcknowledgeTicketsRequest{})
	if err != nil || again.Acknowledged != 0 {
		t.Fatalf("second sweep = %d, err = %v; want nothing left", again.Acknowledged, err)
	}
}

func TestReportTicketStoresOnlyAReportThePassingGateAccepts(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")

	if _, err := local.ReportTicket(ctx, ReportTicketRequest{
		Ticket: subject.Key, Body: "## Summary\ns\n## Done\nd", Actor: "builder",
	}); KindOf(err) != KindInvalid {
		t.Fatalf("incomplete report gave %v (%s), want invalid", err, KindOf(err))
	}
	comments, err := local.Store().ListComments(ctx, subject.ID)
	if err != nil || len(comments) != 0 {
		t.Fatalf("comments = %+v, err = %v; a refused report must store nothing", comments, err)
	}
	stored, err := local.ReportTicket(ctx, ReportTicketRequest{
		Ticket: subject.Key, Body: ticketClosingReport, Actor: "builder",
	})
	if err != nil {
		t.Fatal(err)
	}
	if stored.Report.Author != "builder" || stored.Report.Sections[work.SecSummary] != "shipped" {
		t.Fatalf("stored report = %+v", stored.Report)
	}
}

func TestReportTicketCheckReportsTheVerdictWithoutStoringAnything(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")

	verdict, err := local.ReportTicket(ctx, ReportTicketRequest{Ticket: subject.Key, Body: ticketClosingReport, Check: true})
	if err != nil {
		t.Fatal(err)
	}
	if !verdict.Checked || verdict.Key != subject.Key {
		t.Fatalf("verdict = %+v", verdict)
	}
	comments, err := local.Store().ListComments(ctx, subject.ID)
	if err != nil || len(comments) != 0 {
		t.Fatalf("comments = %+v, err = %v; --check must store nothing", comments, err)
	}
	if _, err := local.ReportTicket(ctx, ReportTicketRequest{Ticket: subject.Key, Check: true}); KindOf(err) != KindInvalid {
		t.Fatalf("--check without a body gave %v (%s), want invalid", err, KindOf(err))
	}
}

func TestReportTicketLiftsACompleteCommentIntoTheSlot(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")
	added, err := local.CommentTicket(ctx, CommentTicketRequest{Ticket: subject.Key, Body: ticketClosingReport, Actor: "commenter"})
	if err != nil {
		t.Fatal(err)
	}

	backfilled, err := local.ReportTicket(ctx, ReportTicketRequest{
		Ticket: subject.Key, FromComment: added.Comment.ID, Actor: "backfiller",
	})
	if err != nil {
		t.Fatal(err)
	}
	if backfilled.Report.Author != "backfiller" || backfilled.Report.Sections[work.SecDone] != "built it" {
		t.Fatalf("backfilled report = %+v", backfilled.Report)
	}
}

func TestReportTicketRefusesToLaunderAnIncompleteOrForeignComment(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")
	partial, err := local.CommentTicket(ctx, CommentTicketRequest{
		Ticket: subject.Key, Body: "Verification report\n## Unit\nTestFoo passes.\n## Manual\nran it.", Actor: "commenter",
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := local.ReportTicket(ctx, ReportTicketRequest{Ticket: subject.Key, FromComment: partial.Comment.ID}); KindOf(err) != KindInvalid {
		t.Fatalf("incomplete comment gave %v (%s), want invalid", err, KindOf(err))
	}
	if _, err := local.ReportTicket(ctx, ReportTicketRequest{Ticket: subject.Key, FromComment: 99999}); KindOf(err) != KindInvalid {
		t.Fatalf("foreign comment id gave %v (%s), want invalid", err, KindOf(err))
	}
	comments, err := local.Store().ListComments(ctx, subject.ID)
	if err != nil || len(comments) != 1 {
		t.Fatalf("comments = %+v, err = %v; a refused backfill must record nothing", comments, err)
	}
}

func TestReportTicketOnATicketWithoutOneIsNotFound(t *testing.T) {
	local := openLocal(t)
	subject := newTicket(t, local, "subject")
	_, err := local.ReportTicket(context.Background(), ReportTicketRequest{Ticket: subject.Key})
	if KindOf(err) != KindNotFound {
		t.Fatalf("got %v (%s), want not found", err, KindOf(err))
	}
}

func TestTicketQueueLeavesTriageWorkOutOfTheLine(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	newTicket(t, local, "untriaged")
	ready := newTicket(t, local, "ready")
	status := work.StatusReady
	if _, err := local.Store().UpdateTicket(ctx, ready.ID, work.TicketUpdate{Status: &status}, "planner"); err != nil {
		t.Fatal(err)
	}

	queued, err := local.TicketQueue(ctx, TicketQueueRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(queued.Tickets) != 1 || queued.Tickets[0].Key != ready.Key {
		t.Fatalf("queue = %+v, want only %s", queued.Tickets, ready.Key)
	}
}

func TestTicketEventsRecordsEveryStatusMoveOldestFirst(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")
	for _, status := range []string{work.StatusReady, work.StatusInFlight} {
		s := status
		if _, err := local.Store().UpdateTicket(ctx, subject.ID, work.TicketUpdate{Status: &s}, "mover"); err != nil {
			t.Fatal(err)
		}
	}

	listed, err := local.TicketEvents(ctx, TicketEventsRequest{Ticket: subject.Key})
	if err != nil {
		t.Fatal(err)
	}
	if listed.Key != subject.Key || len(listed.Events) != 2 {
		t.Fatalf("events = %+v (key %q)", listed.Events, listed.Key)
	}
	if listed.Events[0].To != work.StatusReady || listed.Events[1].To != work.StatusInFlight {
		t.Fatalf("events out of order: %+v", listed.Events)
	}
}

func TestTicketEventsReportsAMissingTicketAsNotFound(t *testing.T) {
	local := openLocal(t)
	_, err := local.TicketEvents(context.Background(), TicketEventsRequest{Ticket: "BW-424242"})
	if KindOf(err) != KindTicketNotFound {
		t.Fatalf("got %v (%s), want not found", err, KindOf(err))
	}
}

func TestTicketTimelineInterleavesEventsAndComments(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	subject := newTicket(t, local, "subject")
	status := work.StatusReady
	if _, err := local.Store().UpdateTicket(ctx, subject.ID, work.TicketUpdate{Status: &status}, "mover"); err != nil {
		t.Fatal(err)
	}
	if _, err := local.CommentTicket(ctx, CommentTicketRequest{Ticket: subject.Key, Body: "a note", Actor: "author"}); err != nil {
		t.Fatal(err)
	}

	assembled, err := local.TicketTimeline(ctx, TicketTimelineRequest{Ticket: subject.Key})
	if err != nil {
		t.Fatal(err)
	}
	if assembled.Key != subject.Key {
		t.Errorf("key = %q, want %s", assembled.Key, subject.Key)
	}
	kinds := map[string]int{}
	for _, entry := range assembled.Entries {
		kinds[entry.Kind]++
	}
	if kinds[work.TimelineEvent] == 0 || kinds[work.TimelineComment] == 0 {
		t.Fatalf("timeline = %+v, want both an event and a comment", assembled.Entries)
	}
}

func TestTicketTimelineReportsAMissingTicketAsNotFound(t *testing.T) {
	local := openLocal(t)
	_, err := local.TicketTimeline(context.Background(), TicketTimelineRequest{Ticket: "BW-424242"})
	if KindOf(err) != KindTicketNotFound {
		t.Fatalf("got %v (%s), want not found", err, KindOf(err))
	}
}

func TestShowTicketAnswersTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")
	subject := newTicket(t, local, "subject")
	blocked := newTicket(t, local, "blocked")
	if _, err := local.CommentTicket(ctx, CommentTicketRequest{Ticket: subject.Key, Body: "a note", Actor: "author"}); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Store().LinkTickets(ctx, subject.ID, blocked.ID, work.LinkBlocks); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Store().SetExt(ctx, subject.ID, "runner", []byte(`{"nested":{"n":1},"list":[1,2,3]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Store().RaiseEscalation(ctx, subject.ID, "agent", "which way?", work.TurnOwner); err != nil {
		t.Fatal(err)
	}

	want, err := local.ShowTicket(ctx, ShowTicketRequest{Ticket: subject.Key})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ShowTicket(ctx, ShowTicketRequest{Ticket: subject.Key})
	if err != nil {
		t.Fatal(err)
	}
	if ticketJSON(t, got) != ticketJSON(t, want) {
		t.Fatalf("client answered\n%s\nlocal\n%s", ticketJSON(t, got), ticketJSON(t, want))
	}
	if string(got.Ext["runner"]) != string(want.Ext["runner"]) {
		t.Fatalf("extension payload was re-encoded: %s", got.Ext["runner"])
	}
}

func TestListTicketsPointerFiltersSurviveTheWire(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")
	done := work.StatusDone
	acknowledged := newTicket(t, local, "acknowledged")
	unacknowledged := newTicket(t, local, "unacknowledged")
	for _, id := range []int64{acknowledged.ID, unacknowledged.ID} {
		if _, err := local.Store().UpdateTicket(ctx, id, work.TicketUpdate{Status: &done}, "closer"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := local.AcknowledgeTicket(ctx, AcknowledgeTicketRequest{Ticket: acknowledged.Key}); err != nil {
		t.Fatal(err)
	}

	yes := true
	filter := work.TicketFilter{All: true, Acknowledged: &yes}
	want, err := local.ListTickets(ctx, ListTicketsRequest{Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ListTickets(ctx, ListTicketsRequest{Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	if len(want.Tickets) != 1 || ticketJSON(t, got) != ticketJSON(t, want) {
		t.Fatalf("client answered\n%s\nlocal\n%s", ticketJSON(t, got), ticketJSON(t, want))
	}

	unfiltered, err := client.ListTickets(ctx, ListTicketsRequest{Filter: work.TicketFilter{All: true}})
	if err != nil || len(unfiltered.Tickets) != 2 {
		t.Fatalf("a nil Acknowledged must filter nothing; listing = %+v, err = %v", unfiltered.Tickets, err)
	}
}

func TestReportTicketAnswersTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")
	subject := newTicket(t, local, "subject")
	if _, err := local.ReportTicket(ctx, ReportTicketRequest{Ticket: subject.Key, Body: ticketClosingReport, Actor: "builder"}); err != nil {
		t.Fatal(err)
	}

	want, err := local.ReportTicket(ctx, ReportTicketRequest{Ticket: subject.Key})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ReportTicket(ctx, ReportTicketRequest{Ticket: subject.Key})
	if err != nil {
		t.Fatal(err)
	}
	if ticketJSON(t, got) != ticketJSON(t, want) {
		t.Fatalf("client answered\n%s\nlocal\n%s", ticketJSON(t, got), ticketJSON(t, want))
	}
}

func TestCreateTicketCarriesEveryDraftFieldOverTheWire(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")
	due, err := work.ParseDueDate("2030-01-31")
	if err != nil {
		t.Fatal(err)
	}

	created, err := client.CreateTicket(ctx, CreateTicketRequest{
		Draft: work.Ticket{
			Title: "remote draft", Body: "## Summary\nwork\n## What\nwork\n## Why\nvalue",
			Priority: "P1", Effort: "S", Repo: "bitwing", Labels: []string{"cli"}, DueAt: &due,
		},
		Actor: "remote",
	})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := local.ShowTicket(ctx, ShowTicketRequest{Ticket: created.Ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if ticketJSON(t, created.Ticket.DueAt) != ticketJSON(t, stored.Ticket.DueAt) {
		t.Errorf("due date = %v, stored %v", created.Ticket.DueAt, stored.Ticket.DueAt)
	}
	if created.Ticket.Priority != "P1" || created.Ticket.Effort != "S" || len(created.Ticket.Labels) != 1 {
		t.Fatalf("created = %+v", created.Ticket)
	}
}
