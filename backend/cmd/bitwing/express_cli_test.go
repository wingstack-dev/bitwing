package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestExpressLandsSmallChangeAndLogsIt(t *testing.T) {
	useTempWorkDB(t)
	dir := initGitRepoOnBranch(t, "main")
	t.Chdir(dir)
	gitRepoDir = ""
	t.Cleanup(func() { gitRepoDir = "" })

	writeFile(t, dir, "favicon.txt", "new icon\n")
	out, err := runCLI(t, expressCmd(), "-s", "chore: swap favicon", "-f", "favicon.txt", "-k", "config", "-o", "json")
	if err != nil {
		t.Fatalf("express: %v\n%s", err, out)
	}

	var rec work.Activity
	if err := json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatalf("express output is not an activity JSON: %v\n%s", err, out)
	}
	if rec.Key == "" || rec.Kind != "config" {
		t.Errorf("unexpected activity recorded: %+v", rec)
	}
	if rec.Commit == "" {
		t.Errorf("activity should carry the commit SHA, got none: %+v", rec)
	}
	if rec.Ticket != "" {
		t.Errorf("express change should be ticketless, got ticket %q", rec.Ticket)
	}

	if msg := gitMessage(t, dir); strings.Contains(msg, "Tickets:") {
		t.Errorf("ticketless express commit should carry no Tickets trailer:\n%s", msg)
	}
	if body := showFile(t, dir, "favicon.txt"); body != "new icon\n" {
		t.Errorf("express did not commit the change, got %q", body)
	}
}

func TestExpressRefusesOversizedChange(t *testing.T) {
	useTempWorkDB(t)
	dir := initGitRepoOnBranch(t, "main")
	t.Chdir(dir)
	gitRepoDir = ""
	t.Cleanup(func() { gitRepoDir = "" })

	writeFile(t, dir, "big.txt", "a\nb\nc\nd\ne\n")
	before := headShort(t, dir)
	_, err := runCLI(t, expressCmd(), "-s", "chore: big change", "-f", "big.txt", "--max-lines", "2")
	if err == nil {
		t.Fatal("expected express to refuse an oversized change, got nil")
	}
	if !strings.Contains(err.Error(), "track it as a ticket") {
		t.Errorf("refusal should route to tracked work, got: %v", err)
	}
	if after := headShort(t, dir); after != before {
		t.Errorf("express committed despite refusal: %s -> %s", before, after)
	}

	ctx := context.Background()
	s, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	entries, err := s.ActivityLog(ctx, work.ActivityFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("a refused express should log nothing, got %d entries", len(entries))
	}
}

func TestExpressLinksTicketWithoutCycle(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, work.Ticket{Title: "tied"})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	dir := initGitRepoOnBranch(t, "main")
	t.Chdir(dir)
	gitRepoDir = ""
	t.Cleanup(func() { gitRepoDir = "" })
	writeFile(t, dir, "note.txt", "tweak\n")
	out := mustRunCLI(t, expressCmd(), "-s", "fix: tweak note", "-f", "note.txt", "-i", ticket.Key, "-o", "json")

	var rec work.Activity
	if err := json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatalf("express output is not JSON: %v\n%s", err, out)
	}
	if rec.Ticket != ticket.Key {
		t.Errorf("activity should link ticket %s, got %q", ticket.Key, rec.Ticket)
	}
	if msg := gitMessage(t, dir); !strings.Contains(msg, ticket.Key) {
		t.Errorf("commit should carry the ticket trailer for %s:\n%s", ticket.Key, msg)
	}

	s2, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	got, err := s2.GetTicket(ctx, mustParseTicket(t, ticket.Key))
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != work.StatusTriage {
		t.Errorf("express must not move the ticket into a cycle, status is %q", got.Status)
	}
}

func mustParseTicket(t *testing.T, key string) int64 {
	t.Helper()
	id, err := work.ParseTicketKey(key)
	if err != nil {
		t.Fatalf("parse ticket key %q: %v", key, err)
	}
	return id
}
