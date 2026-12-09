package work

import (
	"context"
	"strings"
	"testing"
)

func TestCloseAsDuplicateCancelsAndPoints(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	survivor := mustTicket(t, s, "survivor")
	dup := mustTicket(t, s, "dup")

	closed, err := s.CloseAsDuplicate(ctx, dup.ID, survivor.ID, "agent-birch")
	if err != nil {
		t.Fatalf("close: %v", err)
	}
	if closed.Status != StatusCancelled {
		t.Errorf("status = %q, want %q", closed.Status, StatusCancelled)
	}
	if closed.DuplicateOf != survivor.Key {
		t.Errorf("duplicate_of = %q, want %q", closed.DuplicateOf, survivor.Key)
	}

	got, err := s.GetTicket(ctx, dup.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.DuplicateOf != survivor.Key {
		t.Errorf("persisted duplicate_of = %q, want %q", got.DuplicateOf, survivor.Key)
	}

	events, err := s.ListTicketEvents(ctx, dup.ID)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	var sawCancel bool
	for _, e := range events {
		if e.Kind == EventStatus && e.To == StatusCancelled {
			sawCancel = true
		}
	}
	if !sawCancel {
		t.Errorf("expected a status event recording the cancel, got %+v", events)
	}
}

func TestCloseAsDuplicateListsFoldedIn(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	survivor := mustTicket(t, s, "survivor")
	d1 := mustTicket(t, s, "dup one")
	d2 := mustTicket(t, s, "dup two")

	if _, err := s.CloseAsDuplicate(ctx, d1.ID, survivor.ID, "agent-birch"); err != nil {
		t.Fatalf("close d1: %v", err)
	}
	if _, err := s.CloseAsDuplicate(ctx, d2.ID, survivor.ID, "agent-birch"); err != nil {
		t.Fatalf("close d2: %v", err)
	}

	dups, err := s.DuplicatesOf(ctx, survivor.ID)
	if err != nil {
		t.Fatalf("duplicatesOf: %v", err)
	}
	if len(dups) != 2 || dups[0] != d1.Key || dups[1] != d2.Key {
		t.Errorf("duplicatesOf = %v, want [%s %s]", dups, d1.Key, d2.Key)
	}
}

func TestCloseAsDuplicateClearsTriageMarks(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	survivor := mustTicket(t, s, "survivor")
	dup := mustTicket(t, s, "dup")
	rank := 3
	if _, err := s.UpdateTicket(ctx, dup.ID, TicketUpdate{Rank: &rank}, "agent-birch"); err != nil {
		t.Fatalf("rank: %v", err)
	}

	closed, err := s.CloseAsDuplicate(ctx, dup.ID, survivor.ID, "agent-birch")
	if err != nil {
		t.Fatalf("close: %v", err)
	}
	if closed.Rank != nil {
		t.Errorf("rank = %v, want nil after close", *closed.Rank)
	}
}

func TestCloseAsDuplicateRejectsSelfMissingAndChained(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	survivor := mustTicket(t, s, "survivor")
	dup := mustTicket(t, s, "dup")

	if _, err := s.CloseAsDuplicate(ctx, dup.ID, dup.ID, "agent-birch"); err == nil {
		t.Error("self-target should be rejected")
	}
	if _, err := s.CloseAsDuplicate(ctx, dup.ID, 9999, "agent-birch"); err == nil {
		t.Error("missing target should be rejected")
	}

	if _, err := s.CloseAsDuplicate(ctx, dup.ID, survivor.ID, "agent-birch"); err != nil {
		t.Fatalf("close dup: %v", err)
	}
	// safety: a redirect must never point at another redirect.
	third := mustTicket(t, s, "third")
	_, err := s.CloseAsDuplicate(ctx, third.ID, dup.ID, "agent-birch")
	if err == nil || !strings.Contains(err.Error(), "itself a duplicate") {
		t.Errorf("chained duplicate should be rejected, got %v", err)
	}
}

func TestCloseAsDuplicateRefusesSurvivor(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	survivor := mustTicket(t, s, "survivor")
	dup := mustTicket(t, s, "dup")
	other := mustTicket(t, s, "other")

	if _, err := s.CloseAsDuplicate(ctx, dup.ID, survivor.ID, "agent-birch"); err != nil {
		t.Fatalf("close dup: %v", err)
	}
	// safety: the same rule in the other direction: no dup -> survivor -> other chain.
	_, err := s.CloseAsDuplicate(ctx, survivor.ID, other.ID, "agent-birch")
	if err == nil || !strings.Contains(err.Error(), "folded into it") {
		t.Errorf("closing a survivor should be rejected, got %v", err)
	}
	got, err := s.GetTicket(ctx, survivor.ID)
	if err != nil {
		t.Fatalf("get survivor: %v", err)
	}
	if got.Status == StatusCancelled || got.DuplicateOf != "" {
		t.Errorf("survivor mutated by rejected close: %+v", got)
	}
}

func TestCloseAsDuplicateIsIdempotent(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	survivor := mustTicket(t, s, "survivor")
	dup := mustTicket(t, s, "dup")

	if _, err := s.CloseAsDuplicate(ctx, dup.ID, survivor.ID, "agent-birch"); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if _, err := s.CloseAsDuplicate(ctx, dup.ID, survivor.ID, "agent-birch"); err != nil {
		t.Fatalf("second close should be a no-op, got %v", err)
	}
	events, err := s.ListTicketEvents(ctx, dup.ID)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	var cancels int
	for _, e := range events {
		if e.Kind == EventStatus && e.To == StatusCancelled {
			cancels++
		}
	}
	if cancels != 1 {
		t.Errorf("recorded %d cancel events, want 1 (idempotent re-close)", cancels)
	}
}
