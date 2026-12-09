package main

import (
	"encoding/json"
	"testing"
)

func TestTicketLinkCLI(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "prepare database", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "ship dashboard", "-o", "plain")

	mustRunCLI(t, ticketCmd(), "link", "-i", "BW-1", "--blocks", "BW-2", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-2", "-o", "json")
	var show struct {
		Blockers []struct {
			Key string `json:"id"`
		} `json:"blockers"`
	}
	if err := json.Unmarshal([]byte(out), &show); err != nil {
		t.Fatalf("show output not JSON: %v\n%s", err, out)
	}
	if len(show.Blockers) != 1 || show.Blockers[0].Key != "BW-1" {
		t.Errorf("BW-2 blockers = %v, want [BW-1]", show.Blockers)
	}

	if _, err := runCLI(t, ticketCmd(), "link", "-i", "BW-1", "--blocks", "BW-2", "-o", "plain"); err == nil {
		t.Error("expected duplicate link to error")
	}
	if _, err := runCLI(t, ticketCmd(), "link", "-i", "BW-1", "--blocks", "BW-1", "-o", "plain"); err == nil {
		t.Error("expected self-link to error")
	}

	mustRunCLI(t, ticketCmd(), "unlink", "-i", "BW-1", "--blocks", "BW-2", "-o", "plain")
	out = mustRunCLI(t, ticketCmd(), "show", "-i", "BW-2", "-o", "json")
	var afterUnlink struct {
		Blockers []struct {
			Key string `json:"id"`
		} `json:"blockers"`
	}
	if err := json.Unmarshal([]byte(out), &afterUnlink); err != nil {
		t.Fatalf("show output not JSON after unlink: %v\n%s", err, out)
	}
	if len(afterUnlink.Blockers) != 0 {
		t.Errorf("BW-2 blockers after unlink = %v, want []", afterUnlink.Blockers)
	}
}
