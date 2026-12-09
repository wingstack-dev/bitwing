package work

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyGroupNormalizationCannotEraseManualStatus(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "guard.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	group, err := s.CreateGroup(ctx, Group{Title: "Finished collection", Description: "keep history", Labels: []string{"kept"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateGroup(ctx, Group{Title: "Child", ParentID: group.ID})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicketInGroup(ctx, Ticket{Title: "Member"}, group.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	status := GroupDone
	group, err = s.UpdateGroup(ctx, group.ID, GroupUpdate{Status: &status})
	if err != nil {
		t.Fatal(err)
	}
	_, legacyErr := s.db.ExecContext(ctx, `UPDATE groups SET status = ? WHERE status NOT IN (?, ?)`, "open", "open", "cancelled")
	after, err := s.GetGroup(ctx, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != GroupDone {
		t.Fatalf("legacy normalization erased manual status: got %q, want done (legacy error: %v)", after.Status, legacyErr)
	}
	if legacyErr == nil || !strings.Contains(legacyErr.Error(), "unsupported group status: update bitwing") {
		t.Fatalf("legacy client did not get actionable rejection: %v", legacyErr)
	}
	if after.Title != group.Title || after.Description != group.Description || !after.UpdatedAt.Equal(group.UpdatedAt) || len(after.Labels) != 1 {
		t.Fatalf("legacy write changed fields: before=%+v after=%+v", group, after)
	}
	member, err := s.GetTicket(ctx, ticket.ID)
	if err != nil || member.Group != group.Key {
		t.Fatalf("membership changed: %+v %v", member, err)
	}
	childAfter, err := s.GetGroup(ctx, child.ID)
	if err != nil || childAfter.ParentID != group.ID || childAfter.Status != GroupTriage {
		t.Fatalf("child changed: %+v %v", childAfter, err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO groups(title,status,created_at,updated_at) VALUES('legacy insert','open',?,?)`, now(), now()); err == nil || !strings.Contains(err.Error(), "unsupported group status: update bitwing") {
		t.Fatalf("legacy insert not rejected: %v", err)
	}
	for range 2 {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s, err = Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		after, err = s.GetGroup(ctx, group.ID)
		if err != nil || after.Status != GroupDone {
			t.Fatalf("reopen changed done: %+v %v", after, err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO groups(title,created_at,updated_at) VALUES('default status',?,?)`, now(), now()); err != nil {
		t.Fatalf("fresh default is not supported: %v", err)
	}
}
