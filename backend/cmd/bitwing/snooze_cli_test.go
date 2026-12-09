package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/docs"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestSnoozeCLISeparatesWakeDateFromDueAndPreservesGroupDetails(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, groupCmd(), "create", "-t", "Review work", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "Later work", "-g", "G-1", "--due", "2999-10-15", "-s", "ready", "-o", "plain")
	out := mustRunCLI(t, ticketCmd(), "snooze", "-i", "BW-1", "--until", "2999-09-30", "-o", "json")
	assertNDJSON(t, "ticket snooze", out)
	var ticket work.Ticket
	if err := json.Unmarshal([]byte(out), &ticket); err != nil {
		t.Fatal(err)
	}
	if ticket.Status != "triage" || ticket.SnoozedUntil == nil || ticket.EffectiveSnoozedUntil == nil || ticket.DueAt == nil || ticket.DueAt.Format(work.DateLayout) != "2999-10-15" {
		t.Fatalf("wrong snooze result: %+v", ticket)
	}
	if ticket.SnoozedUntil.In(time.Local).Format(work.DateLayout) != "2999-09-30" {
		t.Fatal(ticket.SnoozedUntil)
	}
	if out := mustRunCLI(t, ticketCmd(), "list", "--all", "-o", "json"); out != "" {
		t.Fatalf("active listing leaked snoozed ticket: %s", out)
	}
	out = mustRunCLI(t, ticketCmd(), "list", "--snooze", "snoozed", "-o", "json")
	if !strings.Contains(out, "BW-1") {
		t.Fatal(out)
	}
	tree := mustRunCLI(t, groupCmd(), "show", "-g", "G-1", "-o", "pretty")
	if !strings.Contains(tree, "BW-1") || !strings.Contains(tree, "⏰ 2999-09-30") {
		t.Fatal(tree)
	}
	export := mustRunCLI(t, ticketCmd(), "export", "--format", "yaml")
	if !strings.Contains(export, "BW-1") || !strings.Contains(export, "snoozed_until") {
		t.Fatal(export)
	}
	mustRunCLI(t, ticketCmd(), "wake", "-i", "BW-1")
	if out := mustRunCLI(t, ticketCmd(), "list", "-s", "triage", "-o", "plain"); strings.TrimSpace(out) != "BW-1" {
		t.Fatal(out)
	}
}

func TestGroupSnoozeCLIQuietsDescendantsUntilAncestorWakes(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, groupCmd(), "create", "-t", "Parent")
	mustRunCLI(t, groupCmd(), "create", "-t", "Child", "-p", "G-1")
	mustRunCLI(t, ticketCmd(), "create", "-t", "Child work", "-g", "G-2", "-s", "ready")
	mustRunCLI(t, groupCmd(), "snooze", "-g", "G-1", "--until", "2999-09-30")
	if out := mustRunCLI(t, ticketCmd(), "list", "-o", "json"); out != "" {
		t.Fatal(out)
	}
	if out := mustRunCLI(t, groupCmd(), "tree", "-o", "json"); out != "" {
		t.Fatal(out)
	}
	wake := mustRunCLI(t, ticketCmd(), "wake", "-i", "BW-1", "-o", "pretty")
	if !strings.Contains(wake, "snoozed by G-1") {
		t.Fatal(wake)
	}
	if _, err := runCLI(t, groupCmd(), "tree", "-g", "G-1", "--snooze", "all"); err == nil {
		t.Fatal("silently ignored root visibility on explicit subtree")
	}
	mustRunCLI(t, groupCmd(), "wake", "-g", "G-1")
	out := mustRunCLI(t, ticketCmd(), "list", "-s", "ready", "-o", "plain")
	if strings.TrimSpace(out) != "BW-1" {
		t.Fatalf("group snooze changed member status: %s", out)
	}
}

func TestSnoozeCLIRejectsInvalidInputBeforeChangingState(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "Keep ready", "-s", "ready")
	for _, args := range [][]string{
		{"snooze", "-i", "BW-1"},
		{"snooze", "-i", "BW-1", "--until", "yesterday"},
		{"snooze", "-i", "BW-1", "--until", "2000-01-01"},
		{"snooze", "-i", "BW-1", "--until", "2999-01-01", "-o", "invalid"},
	} {
		if _, err := runCLI(t, ticketCmd(), args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if out := mustRunCLI(t, ticketCmd(), "list", "-s", "ready", "-o", "plain"); strings.TrimSpace(out) != "BW-1" {
		t.Fatal(out)
	}
	if _, err := runCLI(t, ticketCmd(), "list", "--snooze", "invalid"); err == nil {
		t.Fatal("accepted invalid snooze visibility")
	}
}

func TestSnoozeDocsKeepVisibilitySeparateFromDeadlineAndCompletion(t *testing.T) {
	page, ok := docs.Find("working")
	if !ok {
		t.Fatal("missing working docs")
	}
	for _, want := range []string{"ticket snooze", "group snooze", "ticket wake", "group wake", "--snooze", "due", "ancestor", "unfinished blockers", "triage"} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("snooze docs omit %q", want)
		}
	}
}
