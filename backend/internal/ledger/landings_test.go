package ledger

import (
	"context"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestRecordLandingsDoesNotClobberCursorOnStaleExpected(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "parallel pushes"})
	if err != nil {
		t.Fatal(err)
	}

	empty := ""
	if _, err := local.RecordLandings(ctx, RecordLandingsRequest{
		Repository:     "weavewing",
		Tip:            "commit-2",
		ExpectedCursor: &empty,
		Commits:        []LandedCommit{{Commit: "commit-2", Subject: "newer", Tickets: []string{ticket.Key}}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := local.RecordLandings(ctx, RecordLandingsRequest{
		Repository:     "weavewing",
		Tip:            "commit-1",
		ExpectedCursor: &empty,
		Commits:        []LandedCommit{{Commit: "commit-1", Subject: "older", Tickets: []string{ticket.Key}}},
	}); err != nil {
		t.Fatal(err)
	}
	cursor, err := local.LandingCursor(ctx, LandingCursorRequest{Repository: "weavewing"})
	if err != nil || cursor.Commit != "commit-2" {
		t.Fatalf("cursor = %q (%v), want commit-2 preserved", cursor.Commit, err)
	}
	evidence, err := local.Store().ListWorkflowEvidence(ctx, ticket.ID)
	if err != nil || len(evidence) != 2 {
		t.Fatalf("evidence = %d (%v), want both commits recorded", len(evidence), err)
	}

	stale := "commit-1"
	if _, err := local.RecordLandings(ctx, RecordLandingsRequest{
		Repository:     "weavewing",
		Tip:            "commit-1b",
		ExpectedCursor: &stale,
	}); err != nil {
		t.Fatal(err)
	}
	cursor, _ = local.LandingCursor(ctx, LandingCursorRequest{Repository: "weavewing"})
	if cursor.Commit != "commit-2" {
		t.Fatalf("cursor after stale expected = %q, want commit-2", cursor.Commit)
	}
}

func TestRecordLandingsLeavesCursorUnmovedWhenBatchFailsMidway(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "first commit"})
	if err != nil {
		t.Fatal(err)
	}

	_, err = local.RecordLandings(ctx, RecordLandingsRequest{
		Repository: "weavewing",
		Tip:        "commit-2",
		Commits: []LandedCommit{
			{Commit: "commit-1", Subject: "valid", Tickets: []string{ticket.Key}},
			{Commit: "commit-2", Subject: "bad key", Tickets: []string{"not-a-ticket"}},
		},
	})
	if err == nil {
		t.Fatal("expected an error on invalid ticket key")
	}
	cursor, err := local.LandingCursor(ctx, LandingCursorRequest{Repository: "weavewing"})
	if err != nil || cursor.Commit != "" {
		t.Fatalf("cursor = %q (%v), want empty after mid-batch failure", cursor.Commit, err)
	}
}
