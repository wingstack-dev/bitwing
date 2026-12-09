package work

import (
	"context"
	"path/filepath"
	"testing"
)

func TestGroupStatusIsManualAndPreservesHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "groups.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	group, err := s.CreateGroup(ctx, Group{Title: "initiative"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateGroup(ctx, Group{Title: "child", ParentID: group.ID})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicketInGroup(ctx, Ticket{Title: "unfinished"}, child.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range GroupStatuses {
		updated, err := s.UpdateGroup(ctx, group.ID, GroupUpdate{Status: &status})
		if err != nil || updated.Status != status {
			t.Fatalf("status %s: %+v, %v", status, updated, err)
		}
		tree, err := s.GroupTree(ctx, group.ID, true)
		if err != nil || tree.Complete || len(tree.Groups) != 1 || tree.Groups[0].Tickets[0].ID != ticket.ID {
			t.Fatalf("status %s changed membership or completion: %+v, %v", status, tree, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := s.GetGroup(ctx, group.ID)
	if err != nil || persisted.Status != GroupCancelled {
		t.Fatalf("restart: %+v, %v", persisted, err)
	}
	for _, status := range GroupStatuses {
		if _, err := s.UpdateGroup(ctx, group.ID, GroupUpdate{Status: &status}); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s, err = Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.GetGroup(ctx, group.ID)
		if err != nil || got.Status != status {
			t.Fatalf("restart lost %s: %+v, %v", status, got, err)
		}
	}
	title, invalid := "must roll back", "open"
	if _, err := s.UpdateGroup(ctx, group.ID, GroupUpdate{Title: &title, Status: &invalid}); err == nil {
		t.Fatal("accepted removed status")
	}
	got, _ := s.GetGroup(ctx, group.ID)
	if got.Title != group.Title {
		t.Fatal("invalid status changed title")
	}
	if _, err := s.db.ExecContext(ctx, `DROP TRIGGER groups_status_update_guard`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE groups SET status = 'open' WHERE id = ?`, group.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	got, err = s.GetGroup(ctx, group.ID)
	if err != nil || got.Status != GroupTriage {
		t.Fatalf("legacy migration: %+v, %v", got, err)
	}
}

func TestGroupCompletionUsesWorkflowMetadataWithoutChangingStatus(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def, err := s.PutWorkflow(ctx, WorkflowDefinition{Key: "group-progress", InitialState: "done", States: []WorkflowState{
		{Name: "done", Label: "Needs packaging", Order: 10},
		{Name: "released", Label: "Released", Order: 20, Terminal: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	group, err := s.CreateGroup(ctx, Group{Title: "progress"})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicketInGroup(ctx, Ticket{Title: "custom", WorkflowKey: def.Key}, group.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	status := GroupInFlight
	if _, err := s.UpdateGroup(ctx, group.ID, GroupUpdate{Status: &status}); err != nil {
		t.Fatal(err)
	}
	tree, err := s.GroupTree(ctx, group.ID, true)
	if err != nil || tree.Complete || tree.Status != GroupInFlight {
		t.Fatalf("active done-name: %+v %v", tree, err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE tickets SET status = 'released', workflow_state = 'released' WHERE id = ?`, ticket.ID); err != nil {
		t.Fatal(err)
	}
	tree, err = s.GroupTree(ctx, group.ID, true)
	if err != nil || !tree.Complete || tree.Status != GroupInFlight {
		t.Fatalf("terminal custom state: %+v %v", tree, err)
	}
}

func TestCancelledChildDoesNotHideUnfinishedProgress(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	root, err := s.CreateGroup(ctx, Group{Title: "root"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateGroup(ctx, Group{Title: "child", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTicketInGroup(ctx, Ticket{Title: "active"}, child.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateGroup(ctx, child.ID, GroupUpdate{Status: groupStatusPointer(GroupCancelled)}); err != nil {
		t.Fatal(err)
	}
	for _, all := range []bool{false, true} {
		tree, err := s.GroupTree(ctx, root.ID, all)
		if err != nil || tree.Complete {
			t.Fatalf("tree all=%v: %+v, %v", all, tree, err)
		}
		roots, err := s.GroupRoots(ctx, GroupFilter{IncludeCancelled: all})
		if err != nil || len(roots) != 1 || roots[0].Complete {
			t.Fatalf("roots all=%v: %+v, %v", all, roots, err)
		}
	}
}
