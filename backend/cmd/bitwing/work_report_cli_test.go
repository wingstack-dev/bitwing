package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

const validReport = "## Summary\nshipped\n## Done\nbuilt it\n## Unit\nTestFoo passes.\n## Manual\nran the binary.\n## Not done\nnone\n" +
	"## Follow-ups\nnone\n## Decisions and tradeoffs\nnone\n## Outbound Communications\nnone"

func TestTicketCreateScaffoldCreatesNothing(t *testing.T) {
	useTempWorkDB(t)
	out := mustRunCLI(t, ticketCmd(), "create", "--scaffold")
	for _, want := range []string{"## Summary", "## What", "## Why"} {
		if !strings.Contains(out, want) {
			t.Errorf("scaffold missing %q:\n%s", want, out)
		}
	}
	if _, err := runCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "plain"); err == nil {
		t.Error("--scaffold must not create a ticket")
	}
}

func TestTicketCreateGateRejectsUnstructuredBody(t *testing.T) {
	useTempWorkDB(t)
	_, err := runCLI(t, ticketCmd(), "create", "-t", "x", "-b", "freeform prose", "-o", "plain")
	if err == nil || !strings.Contains(err.Error(), "missing required section") {
		t.Fatalf("a non-empty unstructured body must be rejected, got: %v", err)
	}
}

func TestTicketStatusDoneNamesMissingReportSections(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "work", "-o", "plain")
	path := filepath.Join(t.TempDir(), "report.md")
	if err := os.WriteFile(path, []byte("## Summary\ns\n## Done\nd\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := runCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "done", "--report-file", path)
	if err == nil {
		t.Fatal("an incomplete closing report must be rejected")
	}
	for _, want := range []string{
		work.SecNotDone, work.SecFollowUps, work.SecDecisions, work.SecOutbound,
		"a complete closing report has: " + strings.Join(work.FinishRequiredSections(), ", "),
		"bitwing ticket report --scaffold -i BW-1",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("rejection should carry %q:\n%s", want, err.Error())
		}
	}
}

func TestTicketStatusHelpNamesTheClosingReportShape(t *testing.T) {
	useTempWorkDB(t)
	out := mustRunCLI(t, ticketCmd(), "status", "--help")
	for _, want := range append(work.FinishRequiredSections(), "bitwing ticket\nreport --scaffold") {
		if !strings.Contains(out, want) {
			t.Errorf("ticket status --help should name %q:\n%s", want, out)
		}
	}
}

func TestTicketCreateAllowsTitleOnly(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "quick one", "-o", "plain")
}

func TestTicketReportScaffold(t *testing.T) {
	useTempWorkDB(t)
	out := mustRunCLI(t, ticketCmd(), "report", "--scaffold")
	for _, want := range []string{"## Summary", "## Done", "## Not done", "## Follow-ups", "## Decisions and tradeoffs", "## Outbound Communications"} {
		if !strings.Contains(out, want) {
			t.Errorf("report scaffold missing %q:\n%s", want, out)
		}
	}
}

func TestTicketReportSubmitAndShow(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "work", "-o", "plain")

	if _, err := runCLI(t, ticketCmd(), "report", "-i", "BW-1", "-b", "## Summary\ns\n## Done\nd", "-o", "plain"); err == nil {
		t.Fatal("an incomplete report must be rejected")
	}

	mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "-b", validReport, "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "-o", "json")
	var r work.TicketReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("report output is not JSON: %v\n%s", err, out)
	}
	if r.Ticket != "BW-1" || r.Sections[work.SecSummary] != "shipped" || r.Sections[work.SecDone] != "built it" {
		t.Errorf("report = %+v", r)
	}
	if _, ok := r.Sections[work.SecOutbound]; !ok {
		t.Errorf("report should carry every section: %+v", r.Sections)
	}
}

func TestTicketReportShowWithoutReport(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "work", "-o", "plain")
	if _, err := runCLI(t, ticketCmd(), "report", "-i", "BW-1", "-o", "plain"); err == nil {
		t.Fatal("showing a report before one exists should error")
	}
}
