package work

import (
	"context"
	"testing"
)

func mustTicket(t *testing.T, s *Store, title string) Ticket {
	t.Helper()
	tk, err := s.CreateTicket(context.Background(), Ticket{Title: title})
	if err != nil {
		t.Fatalf("create %q: %v", title, err)
	}
	return tk
}

func keys(ts []Ticket) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Key)
	}
	return out
}

func TestLinkBlocksDirectional(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	a := mustTicket(t, s, "blocker")
	b := mustTicket(t, s, "blocked")

	if _, err := s.LinkTickets(ctx, a.ID, b.ID, LinkBlocks); err != nil {
		t.Fatalf("link: %v", err)
	}

	blocks, err := s.Blocks(ctx, a.ID)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	if got := keys(blocks); len(got) != 1 || got[0] != b.Key {
		t.Errorf("a.Blocks = %v, want [%s]", got, b.Key)
	}
	blockedBy, err := s.BlockedBy(ctx, b.ID)
	if err != nil {
		t.Fatalf("blockedBy: %v", err)
	}
	if got := keys(blockedBy); len(got) != 1 || got[0] != a.Key {
		t.Errorf("b.BlockedBy = %v, want [%s]", got, a.Key)
	}
	// safety: the inverse is derived, not stored: a is not blocked-by anything.
	if bb, _ := s.BlockedBy(ctx, a.ID); len(bb) != 0 {
		t.Errorf("a.BlockedBy = %v, want empty", keys(bb))
	}
}

func TestLinkRelatesSymmetric(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	a := mustTicket(t, s, "one")
	b := mustTicket(t, s, "two")

	if _, err := s.LinkTickets(ctx, b.ID, a.ID, LinkRelates); err != nil {
		t.Fatalf("link: %v", err)
	}
	for _, tk := range []Ticket{a, b} {
		rel, err := s.Relates(ctx, tk.ID)
		if err != nil {
			t.Fatalf("relates(%s): %v", tk.Key, err)
		}
		if len(rel) != 1 {
			t.Errorf("relates(%s) = %v, want one edge", tk.Key, keys(rel))
		}
	}
	if _, err := s.LinkTickets(ctx, a.ID, b.ID, LinkRelates); err == nil {
		t.Error("expected duplicate relates edge to be rejected")
	}
}

func TestLinkRejectsSelfAndDuplicate(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	a := mustTicket(t, s, "a")
	b := mustTicket(t, s, "b")

	if _, err := s.LinkTickets(ctx, a.ID, a.ID, LinkBlocks); err == nil {
		t.Error("expected self-link to be rejected")
	}
	if _, err := s.LinkTickets(ctx, a.ID, b.ID, LinkBlocks); err != nil {
		t.Fatalf("first link: %v", err)
	}
	if _, err := s.LinkTickets(ctx, a.ID, b.ID, LinkBlocks); err == nil {
		t.Error("expected duplicate blocks edge to be rejected")
	}
	if _, err := s.LinkTickets(ctx, a.ID, b.ID, "bogus"); err == nil {
		t.Error("expected invalid link type to be rejected")
	}
}

func TestUnlinkRemovesEdge(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	a := mustTicket(t, s, "a")
	b := mustTicket(t, s, "b")

	if _, err := s.LinkTickets(ctx, a.ID, b.ID, LinkRelates); err != nil {
		t.Fatalf("link: %v", err)
	}
	if err := s.UnlinkTickets(ctx, b.ID, a.ID, LinkRelates); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if rel, _ := s.Relates(ctx, a.ID); len(rel) != 0 {
		t.Errorf("relates after unlink = %v, want empty", keys(rel))
	}
	if err := s.UnlinkTickets(ctx, a.ID, b.ID, LinkRelates); err == nil {
		t.Error("expected error unlinking a missing edge")
	}
}

func TestOpenBlockersExcludesLanded(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	target := mustTicket(t, s, "target")
	open := mustTicket(t, s, "open blocker")
	landed := mustTicket(t, s, "landed blocker")

	for _, b := range []Ticket{open, landed} {
		if _, err := s.LinkTickets(ctx, b.ID, target.ID, LinkBlocks); err != nil {
			t.Fatalf("link: %v", err)
		}
	}
	done := StatusDone
	if _, err := s.UpdateTicket(ctx, landed.ID, TicketUpdate{Status: &done}, "test"); err != nil {
		t.Fatalf("close landed blocker: %v", err)
	}

	openBlockers, err := s.OpenBlockers(ctx, target.ID)
	if err != nil {
		t.Fatalf("open blockers: %v", err)
	}
	if got := keys(openBlockers); len(got) != 1 || got[0] != open.Key {
		t.Errorf("OpenBlockers = %v, want [%s]", got, open.Key)
	}
}

func TestQueueSinksBlockedTickets(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	blocker := mustTicket(t, s, "blocker")
	blocked := mustTicket(t, s, "blocked work")
	free := mustTicket(t, s, "free work")

	if _, err := s.LinkTickets(ctx, blocker.ID, blocked.ID, LinkBlocks); err != nil {
		t.Fatalf("link: %v", err)
	}

	q, err := s.Queue(ctx)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	pos := map[string]int{}
	for i, tk := range q {
		pos[tk.Key] = i
	}
	if pos[free.Key] > pos[blocked.Key] {
		t.Errorf("blocked ticket %s should sink below free %s: positions %v", blocked.Key, free.Key, pos)
	}
	for _, tk := range q {
		if tk.Key == blocked.Key && (len(tk.BlockedBy) != 1 || tk.BlockedBy[0] != blocker.Key) {
			t.Errorf("blocked ticket BlockedBy = %v, want [%s]", tk.BlockedBy, blocker.Key)
		}
	}
}
