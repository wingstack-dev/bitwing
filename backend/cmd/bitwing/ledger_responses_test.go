package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestLedgerUnknownGroupSubcommands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	useTempWorkDB(t)
	for _, path := range [][]string{{"group"}, {"ticket"}, {"ticket", "delivery"}, {"ticket", "escalation"}, {"config"}, {"tools", "git"}} {
		t.Run(strings.Join(path, "/"), func(t *testing.T) {
			args := append(append([]string{}, path...), "bogus")
			out, err := runCLI(t, newRootCmd(), args...)
			if err == nil || !strings.Contains(err.Error(), "bogus") || !strings.Contains(err.Error(), "--help") || out != "" {
				t.Fatalf("unknown command: output=%q error=%v", out, err)
			}
			mustRunCLI(t, newRootCmd(), append(path, "--help")...)
			mustRunCLI(t, newRootCmd(), path...)
		})
	}
}

func TestLedgerReportPreservesNestedAndFencedHeadings(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "report fixture", "-o", "plain")
	manual := "### CLI\nran the binary.\n\n```markdown\n## Summary\nexample, not the report\n```\n\n### API\nchecked stored state."
	body := strings.Replace(validReport, "ran the binary.", manual, 1)
	out := mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "--body-file", writeReport(t, body), "-o", "json")
	var emitted work.TicketReport
	if err := json.Unmarshal([]byte(out), &emitted); err != nil {
		t.Fatal(err)
	}
	stored, ok, err := openTestDBStore(t).LatestReport(t.Context(), 1)
	if err != nil || !ok || stored.Sections[work.SecManual] != manual || emitted.Sections[work.SecManual] != manual {
		t.Fatalf("emitted=%+v stored=%+v ok=%v err=%v", emitted, stored, ok, err)
	}
}

func TestLedgerReportRejectsAmbiguousAndEmptyWrites(t *testing.T) {
	for name, body := range map[string]string{"empty": "", "duplicate": validReport + "\n## Summary\nsecond", "annotated": validReport + "\n## Summary (again)\nsecond"} {
		t.Run(name, func(t *testing.T) {
			useTempWorkDB(t)
			mustRunCLI(t, ticketCmd(), "create", "-t", "report fixture", "-o", "plain")
			mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "-b", validReport, "-o", "plain")
			out, err := runCLI(t, ticketCmd(), "report", "-i", "BW-1", "--body-file", writeReport(t, body), "-o", "json")
			if err == nil || out != "" {
				t.Fatalf("invalid write output=%q err=%v", out, err)
			}
			comments, err := openTestDBStore(t).ListComments(t.Context(), 1)
			if err != nil || len(comments) != 1 {
				t.Fatalf("comments=%+v err=%v", comments, err)
			}
		})
	}
}

func TestLedgerReportAuthorAndReplacement(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "report fixture", "--author", "creator", "-o", "plain")
	for _, author := range []string{"first-agent", "corrected-agent"} {
		out := mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "-b", validReport, "--author", author, "-o", "json")
		var emitted work.TicketReport
		if err := json.Unmarshal([]byte(out), &emitted); err != nil {
			t.Fatal(err)
		}
		stored, ok, err := openTestDBStore(t).LatestReport(t.Context(), 1)
		if err != nil || !ok || stored.Author != author || emitted.Author != author {
			t.Fatalf("emitted=%+v stored=%+v err=%v", emitted, stored, err)
		}
	}
}

func TestLedgerAuthorFlagAcrossAttributedCommands(t *testing.T) {
	root := newRootCmd()
	paths := []string{
		"ticket create", "ticket comment", "ticket report", "ticket status", "ticket edit", "ticket close", "ticket defer", "ticket revert",
		"ticket transition", "ticket evidence", "ticket record-landings", "ticket contract opt-out",
		"ticket escalation raise", "ticket escalation handoff", "ticket escalation resolve",
		"ticket delivery declare", "ticket delivery drop", "group add", "group rm-ticket",
	}
	for _, path := range paths {
		cmd, rest, err := root.Find(strings.Fields(path))
		if err != nil || len(rest) != 0 {
			t.Fatalf("find %s: %v %v", path, rest, err)
		}
		flag := cmd.Flags().Lookup("author")
		if flag == nil || flag.Value.Type() != "string" || flag.DefValue != "" {
			t.Errorf("%s lacks the common optional --author flag", path)
		}
	}
}

func TestLedgerAuthorFallbackAndCompletedReport(t *testing.T) {
	useTempWorkDB(t)
	t.Setenv("BITWING_AGENT", "")
	t.Setenv("USER", "fixture-human")
	mustRunCLI(t, ticketCmd(), "create", "-t", "report fixture", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "-b", validReport, "-o", "plain")
	store := openTestDBStore(t)
	report, _, err := store.LatestReport(t.Context(), 1)
	if err != nil || report.Author != "fixture-human" {
		t.Fatalf("fallback report=%+v err=%v", report, err)
	}
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "done", "--report-file", writeReport(t, validReport), "--author", "closing-agent", "-o", "plain")
	report, _, err = store.LatestReport(t.Context(), 1)
	if err != nil || report.Author != "closing-agent" {
		t.Fatalf("closing report=%+v err=%v", report, err)
	}
	events, err := store.ListTicketEvents(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Actor != "closing-agent" {
			t.Errorf("wrong event attribution: %+v", event)
		}
	}
	mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "-b", validReport, "--author", "correcting-agent", "-o", "plain")
	report, _, err = store.LatestReport(t.Context(), 1)
	if err != nil || report.Author != "correcting-agent" {
		t.Fatalf("corrected report=%+v err=%v", report, err)
	}
}

func TestLedgerAuthorGroupedCreateCommentAndBackfill(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, groupCmd(), "create", "-t", "fixture group", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "report fixture", "-g", "G-1", "--author", "creating-agent", "-o", "plain")
	store := openTestDBStore(t)
	events, err := store.ListTicketEvents(t.Context(), 1)
	if err != nil || len(events) != 1 || events[0].Actor != "creating-agent" {
		t.Fatalf("creation events=%+v err=%v", events, err)
	}
	out := mustRunCLI(t, ticketCmd(), "comment", "-i", "BW-1", "-m", validReport, "--author", "commenting-agent", "-o", "json")
	var comment work.Comment
	if err := json.Unmarshal([]byte(out), &comment); err != nil {
		t.Fatal(err)
	}
	if comment.Author != "commenting-agent" {
		t.Fatalf("comment=%+v", comment)
	}
	mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "--from-comment", itoa(comment.ID), "--author", "backfilling-agent", "-o", "plain")
	report, _, err := store.LatestReport(t.Context(), 1)
	if err != nil || report.Author != "backfilling-agent" {
		t.Fatalf("backfilled report=%+v err=%v", report, err)
	}
}

func TestLedgerReportSourceFlagsCannotBecomeReads(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "report fixture", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "-b", validReport, "-o", "plain")
	for _, args := range [][]string{
		{"report", "-i", "BW-1", "--body", ""},
		{"report", "-i", "BW-1", "--from-comment", "0"},
		{"report", "--scaffold", "--body", validReport},
		{"status", "-i", "BW-1", "-s", "done", "--report-file", writeReport(t, "")},
	} {
		out, err := runCLI(t, ticketCmd(), args...)
		if err == nil || out != "" {
			t.Errorf("%v: output=%q err=%v", args, out, err)
		}
	}
	ticket, err := openTestDBStore(t).GetTicket(t.Context(), 1)
	if err != nil || ticket.Status != work.StatusTriage {
		t.Fatalf("ticket=%+v err=%v", ticket, err)
	}
}

func TestLedgerGroupHelpAndErrorsDoNotMigrateConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	useTempWorkDB(t)
	configPath := filepath.Join(home, ".bitwing", "config.json")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(`{"agent_backend":"old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, newRootCmd(), "group")
	if _, err := runCLI(t, newRootCmd(), "group", "bogus"); err == nil {
		t.Fatal("unknown subcommand succeeded")
	}
	body, err := os.ReadFile(configPath)
	if err != nil || string(body) != `{"agent_backend":"old"}` {
		t.Fatalf("help changed config: %q %v", body, err)
	}
}
