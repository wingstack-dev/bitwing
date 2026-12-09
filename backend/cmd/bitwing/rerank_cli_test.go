package main

import (
	"encoding/json"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func rankedTicket(t *testing.T, title string) work.Ticket {
	t.Helper()
	out := mustRunCLI(t, ticketCmd(), "create", "-t", title, "-o", "json")
	var tk work.Ticket
	if err := json.Unmarshal([]byte(out), &tk); err != nil {
		t.Fatalf("create output is not JSON: %v\n%s", err, out)
	}
	mustRunCLI(t, ticketCmd(), "status", "-i", tk.Key, "-s", "ready", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "edit", "-i", tk.Key, "--rank-bottom", "-o", "plain")
	return tk
}

func editRank(t *testing.T, key string, args ...string) work.Ticket {
	t.Helper()
	full := append([]string{"edit", "-i", key}, args...)
	full = append(full, "-o", "json")
	out := mustRunCLI(t, ticketCmd(), full...)
	var tk work.Ticket
	if err := json.Unmarshal([]byte(out), &tk); err != nil {
		t.Fatalf("edit output is not JSON: %v\n%s", err, out)
	}
	return tk
}

func showTicket(t *testing.T, key string) work.Ticket {
	t.Helper()
	out := mustRunCLI(t, ticketCmd(), "show", "-i", key, "-o", "json")
	var tk work.Ticket
	if err := json.Unmarshal([]byte(out), &tk); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	return tk
}

func rankValue(t *testing.T, key string) int {
	t.Helper()
	tk := showTicket(t, key)
	if tk.Rank == nil {
		t.Fatalf("%s has no rank", key)
	}
	return *tk.Rank
}

// TestTicketEditRerankFlagsCLI creates a, b and c in that order, so they start
// at ranks 1, 2 and 3, and then moves them with the rank flags.
func TestTicketEditRerankFlagsCLI(t *testing.T) {
	useTempWorkDB(t)
	a := rankedTicket(t, "a")
	b := rankedTicket(t, "b")
	c := rankedTicket(t, "c")

	if tk := editRank(t, c.Key, "--rank-top"); tk.Rank == nil || *tk.Rank != 1 {
		t.Fatalf("c rank after --rank-top = %v, want 1", tk.Rank)
	}
	if got := rankValue(t, a.Key); got != 2 {
		t.Fatalf("a rank after c jumped the queue = %d, want 2", got)
	}

	editRank(t, b.Key, "--rank-before", a.Key)
	if bRank, aRank := rankValue(t, b.Key), rankValue(t, a.Key); bRank != aRank-1 {
		t.Fatalf("b rank %d is not immediately before a rank %d", bRank, aRank)
	}

	editRank(t, c.Key, "--rank-after", a.Key)
	if cRank, aRank := rankValue(t, c.Key), rankValue(t, a.Key); cRank != aRank+1 {
		t.Fatalf("c rank %d is not immediately after a rank %d", cRank, aRank)
	}
}

func TestTicketEditRerankFlagsAreMutuallyExclusive(t *testing.T) {
	useTempWorkDB(t)
	rankedTicket(t, "a")
	if _, err := runCLI(t, ticketCmd(), "edit", "-i", "BW-1", "--rank-top", "--rank-bottom", "-o", "plain"); err == nil {
		t.Fatal("combining two rerank flags should error")
	}
}
