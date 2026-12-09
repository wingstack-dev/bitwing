package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTicketAckAllCLI(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "first done", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "second done", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "still open", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "done", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-2", "-s", "done", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "ack", "--all", "-o", "json")
	var got map[string]int
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("ack --all output is not JSON: %v\n%s", err, out)
	}
	if got["acknowledged"] != 2 {
		t.Fatalf("acknowledged = %d, want 2: %s", got["acknowledged"], out)
	}

	list := mustRunCLI(t, ticketCmd(), "list", "--status", "done", "--unacknowledged", "-o", "plain")
	if strings.TrimSpace(list) != "" {
		t.Errorf("done-but-unacknowledged backlog not empty after --all:\n%s", list)
	}

	out = mustRunCLI(t, ticketCmd(), "ack", "--all", "-o", "json")
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("second ack --all output is not JSON: %v\n%s", err, out)
	}
	if got["acknowledged"] != 0 {
		t.Errorf("second sweep acknowledged = %d, want 0", got["acknowledged"])
	}
}

func TestTicketAckFlagExclusivity(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "work", "-o", "plain")

	if _, err := runCLI(t, ticketCmd(), "ack", "-i", "BW-1", "--all", "-o", "plain"); err == nil ||
		!strings.Contains(err.Error(), "mutually exclusive") {
		t.Errorf("--all with -i should be refused, got: %v", err)
	}
	if _, err := runCLI(t, ticketCmd(), "ack", "-o", "plain"); err == nil {
		t.Error("ack with neither -i nor --all should be refused")
	}
	if _, err := runCLI(t, ticketCmd(), "ack", "--all", "--clear", "-o", "plain"); err == nil {
		t.Error("--all with --clear should be refused")
	}
}
