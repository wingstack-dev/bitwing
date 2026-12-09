package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestGroupEditCLI(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, groupCmd(), "create", "-t", "feature x", "-r", "bitwing", "-l", "old")

	out := mustRunCLI(t, groupCmd(), "edit", "-g", "G-1",
		"-t", "feature y", "-d", "collects y", "-l", "a", "-l", "b", "-o", "json")
	var g work.Group
	if err := json.Unmarshal([]byte(out), &g); err != nil {
		t.Fatalf("edit output is not JSON: %v\n%s", err, out)
	}
	if g.Title != "feature y" || g.Description != "collects y" {
		t.Errorf("edited = %+v", g)
	}
	if len(g.Labels) != 2 || g.Labels[0] != "a" || g.Labels[1] != "b" {
		t.Errorf("labels = %v, want [a b] replacing [old]", g.Labels)
	}
	if g.Repo != "bitwing" {
		t.Errorf("repo = %q, want the unset flag to leave it unchanged", g.Repo)
	}

	out = mustRunCLI(t, groupCmd(), "edit", "-g", "G-1", "-d", "only the description", "-o", "plain")
	if strings.TrimSpace(out) != "G-1" {
		t.Errorf("plain output = %q, want G-1", out)
	}
	out = mustRunCLI(t, groupCmd(), "show", "-g", "G-1", "-o", "json")
	var node work.GroupNode
	if err := json.Unmarshal([]byte(out), &node); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	if node.Title != "feature y" || node.Description != "only the description" {
		t.Errorf("shown = %+v, want the title edit preserved", node.Group)
	}

	if _, err := runCLI(t, groupCmd(), "edit", "-g", "G-1", "-o", "plain"); err == nil {
		t.Error("expected error when no field flag is set")
	}
	if _, err := runCLI(t, groupCmd(), "edit", "-t", "x", "-o", "plain"); err == nil {
		t.Error("expected error for missing --group")
	}
	if _, err := runCLI(t, groupCmd(), "edit", "-g", "G-9", "-t", "x", "-o", "plain"); err == nil {
		t.Error("expected error for unknown group")
	}
}

func TestGroupAddOutputFormats(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "first", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "second", "-o", "plain")
	mustRunCLI(t, groupCmd(), "create", "-t", "feature x", "-o", "plain")

	out := mustRunCLI(t, groupCmd(), "add", "-g", "G-1", "-t", "BW-1", "-t", "BW-2", "-o", "json")
	var added groupMembership
	if err := json.Unmarshal([]byte(out), &added); err != nil {
		t.Fatalf("add output is not JSON: %v\n%s", err, out)
	}
	if added.Group != "G-1" {
		t.Errorf("group = %q, want G-1", added.Group)
	}
	if len(added.Tickets) != 2 || added.Tickets[0] != "BW-1" || added.Tickets[1] != "BW-2" {
		t.Errorf("tickets = %v, want [BW-1 BW-2]", added.Tickets)
	}

	out = mustRunCLI(t, groupCmd(), "add", "-g", "G-1", "-t", "1", "-o", "plain")
	if strings.TrimSpace(out) != "BW-1" {
		t.Errorf("plain output = %q, want BW-1", out)
	}

	out = mustRunCLI(t, groupCmd(), "add", "-g", "G-1", "-t", "BW-1", "-o", "pretty")
	if !strings.Contains(out, "G-1") {
		t.Errorf("pretty output = %q, want the group key", out)
	}

	out = mustRunCLI(t, groupCmd(), "rm-ticket", "-t", "BW-2", "-o", "json")
	var removed groupMembership
	if err := json.Unmarshal([]byte(out), &removed); err != nil {
		t.Fatalf("rm-ticket output is not JSON: %v\n%s", err, out)
	}
	if len(removed.Tickets) != 1 || removed.Tickets[0] != "BW-2" {
		t.Errorf("tickets = %v, want [BW-2]", removed.Tickets)
	}

	out = mustRunCLI(t, groupCmd(), "rm-ticket", "-t", "BW-1", "-o", "plain")
	if strings.TrimSpace(out) != "BW-1" {
		t.Errorf("plain output = %q, want BW-1", out)
	}

	if _, err := runCLI(t, groupCmd(), "add", "-g", "G-1", "-t", "BW-1", "-o", "bogus"); err == nil {
		t.Error("expected error for an invalid --output value")
	}
}

func TestGroupStatusCLI(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, groupCmd(), "create", "-t", "group")
	for _, status := range work.GroupStatuses {
		out := mustRunCLI(t, groupCmd(), "status", "-g", "G-1", "-s", status, "-o", "json")
		var group work.Group
		if err := json.Unmarshal([]byte(out), &group); err != nil {
			t.Fatal(err)
		}
		if group.Status != status {
			t.Fatalf("status = %q, want %q", group.Status, status)
		}
	}
	for _, args := range [][]string{{"status", "-g", "G-1"}, {"status", "-g", "G-1", "-s", "open"}, {"cancel", "-g", "G-1"}} {
		if _, err := runCLI(t, groupCmd(), args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
