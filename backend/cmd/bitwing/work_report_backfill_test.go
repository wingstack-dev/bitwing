package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

// Returns the comment id so a test can name it to --from-comment.
func addComment(t *testing.T, ticketKey, body string) int64 {
	t.Helper()
	out := mustRunCLI(t, ticketCmd(), "comment", "-i", ticketKey, "-m", body, "-o", "json")
	var c work.Comment
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatalf("comment output is not JSON: %v\n%s", err, out)
	}
	return c.ID
}

func TestTicketReportBackfillLiftsCommentIntoSlot(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "work", "-o", "plain")

	id := addComment(t, "BW-1", validReport)
	mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "--from-comment", itoa(id), "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "-o", "json")
	var r work.TicketReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("report output is not JSON: %v\n%s", err, out)
	}
	if r.Sections[work.SecSummary] != "shipped" || r.Sections[work.SecDone] != "built it" {
		t.Errorf("backfilled report = %+v", r)
	}
}

// TestTicketReportBackfillRejectsIncompleteComment feeds a verification report
// (Unit/Manual, no Summary/Done), which is not a closing report.
func TestTicketReportBackfillRejectsIncompleteComment(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "work", "-o", "plain")

	id := addComment(t, "BW-1", "Verification report\n## Unit\nTestFoo passes.\n## Manual\nran it.")
	_, err := runCLI(t, ticketCmd(), "report", "-i", "BW-1", "--from-comment", itoa(id), "-o", "plain")
	if err == nil || !strings.Contains(err.Error(), "not a complete closing report") {
		t.Fatalf("an incomplete comment must be rejected, got: %v", err)
	}
	if _, showErr := runCLI(t, ticketCmd(), "report", "-i", "BW-1", "-o", "plain"); showErr == nil {
		t.Fatal("a rejected backfill must not record any report")
	}
}

func TestTicketReportBackfillRejectsForeignCommentID(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "work", "-o", "plain")
	_, err := runCLI(t, ticketCmd(), "report", "-i", "BW-1", "--from-comment", "99999", "-o", "plain")
	if err == nil || !strings.Contains(err.Error(), "not on BW-1") {
		t.Fatalf("a comment id absent from the ticket must be rejected, got: %v", err)
	}
}

func TestTicketReportBackfillRejectsCombinedWithBody(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "work", "-o", "plain")
	id := addComment(t, "BW-1", validReport)
	_, err := runCLI(t, ticketCmd(), "report", "-i", "BW-1", "--from-comment", itoa(id), "-b", validReport, "-o", "plain")
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("--from-comment with --body must be rejected, got: %v", err)
	}
}
