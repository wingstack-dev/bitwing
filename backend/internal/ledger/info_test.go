package ledger

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestInboxRanksAnOpenDecisionAsGating(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := escalationTicket(t, local, "Needs a call")
	if _, err := local.RaiseEscalation(ctx, RaiseEscalationRequest{
		Ticket: ticket.Key, Actor: "agent-birch", Question: "which way?",
	}); err != nil {
		t.Fatal(err)
	}

	inbox, err := local.Inbox(ctx, InboxRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox.Inbox.Items) != 1 {
		t.Fatalf("inbox items = %+v", inbox.Inbox.Items)
	}
	item := inbox.Inbox.Items[0]
	if item.Kind != work.AwaitDecision || item.Ticket != ticket.Key || item.Detail != "which way?" {
		t.Fatalf("item = %+v", item)
	}
}

func TestInboxIsEmptyOnAQuietLedger(t *testing.T) {
	local := openLocal(t)
	inbox, err := local.Inbox(context.Background(), InboxRequest{IncludeAcks: true})
	if err != nil {
		t.Fatal(err)
	}
	if !inbox.Inbox.Empty() {
		t.Fatalf("inbox = %+v", inbox.Inbox)
	}
}

func TestInboxAnswersTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket := escalationTicket(t, local, "Needs a call")
	if _, err := local.RaiseEscalation(ctx, RaiseEscalationRequest{
		Ticket: ticket.Key, Actor: "agent-birch", Question: "which way?",
	}); err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.Inbox(ctx, InboxRequest{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.Inbox(ctx, InboxRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if wantJSON, gotJSON := wireShapeJSON(t, want), wireShapeJSON(t, got); wantJSON != gotJSON {
		t.Fatalf("client answered %s, local %s", gotJSON, wantJSON)
	}
}

func TestBriefSegmentsRecentActivity(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	if _, err := local.Store().RecordActivity(ctx, work.Activity{
		Message: "flipped a flag", Kind: work.ActivityConfig, Actor: "agent-birch",
	}); err != nil {
		t.Fatal(err)
	}

	briefed, err := local.Brief(ctx, BriefRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(briefed.Brief.Segments) != 1 || len(briefed.Brief.Segments[0].Entries) != 1 {
		t.Fatalf("segments = %+v", briefed.Brief.Segments)
	}
	if entry := briefed.Brief.Segments[0].Entries[0]; entry.Kind != work.ActivityConfig {
		t.Fatalf("entry = %+v", entry)
	}
}

// Since is the request's one pointer field, so a client that dropped or
// flattened it would silently widen the window rather than fail.
func TestBriefSinceFilterSurvivesTheWire(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	if _, err := local.Store().RecordActivity(ctx, work.Activity{
		Message: "flipped a flag", Kind: work.ActivityConfig, Actor: "agent-birch",
	}); err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		label string
		since *time.Time
		want  int
	}{
		{"since the future", &future, 0},
		{"since an hour ago", &past, 1},
		{"unbounded", nil, 1},
	} {
		t.Run(tc.label, func(t *testing.T) {
			req := BriefRequest{Filter: work.ActivityFilter{Since: tc.since}}
			want, err := local.Brief(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			got, err := client.Brief(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if n := countBriefEntries(got.Brief); n != tc.want {
				t.Fatalf("client returned %d entries, want %d", n, tc.want)
			}
			if wantJSON, gotJSON := wireShapeJSON(t, want.Brief.Segments), wireShapeJSON(t, got.Brief.Segments); wantJSON != gotJSON {
				t.Fatalf("client segments %s, local %s", gotJSON, wantJSON)
			}
		})
	}
}

func countBriefEntries(b work.Brief) int {
	n := 0
	for _, seg := range b.Segments {
		n += len(seg.Entries)
	}
	return n
}

func TestBriefLimitCapsTheEntriesReported(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	for _, message := range []string{"one", "two", "three"} {
		if _, err := local.Store().RecordActivity(ctx, work.Activity{
			Message: message, Kind: work.ActivityNote, Actor: "agent-birch",
		}); err != nil {
			t.Fatal(err)
		}
	}

	briefed, err := local.Brief(ctx, BriefRequest{Filter: work.ActivityFilter{Limit: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if n := countBriefEntries(briefed.Brief); n != 2 {
		t.Fatalf("entries = %d, want the limit of 2", n)
	}
}

func TestLedgerInfoCountsTicketsByStatusAndGroups(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	escalationTicket(t, local, "One")
	escalationTicket(t, local, "Two")
	if _, err := local.Store().CreateGroup(ctx, work.Group{Title: "A group"}); err != nil {
		t.Fatal(err)
	}

	held, err := local.LedgerInfo(ctx, LedgerInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if held.TicketTotal != 2 || held.Groups != 1 {
		t.Fatalf("held %+v", held)
	}
	total := 0
	for _, n := range held.TicketCounts {
		total += n
	}
	if total != held.TicketTotal {
		t.Fatalf("counts %v sum to %d, total says %d", held.TicketCounts, total, held.TicketTotal)
	}
}

// An empty count map must stay a map on the wire; a nil one would arrive as
// JSON null and turn the info report's `tickets` object into null.
func TestLedgerInfoCountsStayAMapOnAnEmptyLedger(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.LedgerInfo(ctx, LedgerInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.LedgerInfo(ctx, LedgerInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if want.TicketCounts == nil || got.TicketCounts == nil {
		t.Fatalf("local counts %v, client counts %v", want.TicketCounts, got.TicketCounts)
	}
	if wantJSON, gotJSON := wireShapeJSON(t, want), wireShapeJSON(t, got); wantJSON != gotJSON {
		t.Fatalf("client answered %s, local %s", gotJSON, wantJSON)
	}
}

func TestLedgerInfoCountsOpenTicketsDueWithinTheWindow(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	held, err := local.LedgerInfo(ctx, LedgerInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if held.DueSoon != 0 {
		t.Fatalf("due soon on an empty ledger = %d", held.DueSoon)
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	for _, days := range []int{-1, 2, work.DueSoonWindow + 3} {
		due := today.AddDate(0, 0, days)
		if _, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "dated", DueAt: &due}); err != nil {
			t.Fatal(err)
		}
	}
	held, err = local.LedgerInfo(ctx, LedgerInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if held.DueSoon != 2 {
		t.Fatalf("due soon = %d, want the overdue and the two-day ticket", held.DueSoon)
	}
}

func TestLedgerInfoCountsInProgressWorkflowRunsIdlePastTheStalledThreshold(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.db")
	s, err := work.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	local := NewLocal(s)
	held, err := local.LedgerInfo(ctx, LedgerInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if held.StalledRuns != 0 {
		t.Fatalf("stalled runs on an empty ledger = %d", held.StalledRuns)
	}
	def := work.ChecklistDefinition{
		Name: "release", Title: "Release",
		Steps: []work.ChecklistStepDefinition{{Key: "cut", Title: "Cut", Instructions: "Cut it", Required: true}},
	}
	if _, err := s.PublishChecklist(ctx, work.ChecklistPublish{Definition: def}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := s.StartChecklistRun(ctx, work.ChecklistStart{Name: "release"}); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	old := time.Now().Add(-(work.StalledRunDays + 1) * 24 * time.Hour).UTC().Format(time.RFC3339)
	if _, err := db.ExecContext(ctx, `UPDATE checklist_runs SET updated_at=? WHERE id IN (1,2)`, old); err != nil {
		t.Fatal(err)
	}
	held, err = local.LedgerInfo(ctx, LedgerInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if held.StalledRuns != 2 {
		t.Fatalf("stalled runs = %d, want the two backdated runs", held.StalledRuns)
	}
}
