package work

import (
	"context"
	"strings"
	"testing"
)

func TestRecordActivityAssignsKeyAndDefaults(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	a, err := s.RecordActivity(ctx, Activity{Message: "flipped agent-alder to sonnet for mechanical work"})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if a.Key != "A-1" {
		t.Errorf("key = %q, want A-1", a.Key)
	}
	if a.Kind != ActivityOther {
		t.Errorf("kind = %q, want %s", a.Kind, ActivityOther)
	}
	if a.CreatedAt.IsZero() {
		t.Error("created_at not set")
	}
}

func TestRecordActivityRequiresMessage(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.RecordActivity(ctx, Activity{Message: "  "}); err == nil {
		t.Error("blank message should fail")
	}
}

func TestRecordActivityRejectsBadKind(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.RecordActivity(ctx, Activity{Message: "x", Kind: "nope"}); err == nil {
		t.Error("invalid kind should fail")
	}
}

func TestRecordActivityValidatesAndCanonicalizesTicket(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.RecordActivity(ctx, Activity{Message: "x", Ticket: "BW-999"}); err == nil {
		t.Error("unknown ticket should fail")
	}
	tk, _ := s.CreateTicket(ctx, Ticket{Title: "work"})
	a, err := s.RecordActivity(ctx, Activity{Message: "patched the symlink", Kind: ActivityFix, Ticket: strings.ToLower(TicketKey(tk.ID))})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if a.Ticket != TicketKey(tk.ID) {
		t.Errorf("ticket = %q, want %s", a.Ticket, TicketKey(tk.ID))
	}
}

func TestGetActivityNotFound(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.GetActivity(ctx, 42); err == nil {
		t.Error("missing activity should error")
	}
}

func TestActivityLogFiltersByKindAndActorAndLimit(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.RecordActivity(ctx, Activity{Message: "a config change", Kind: ActivityConfig, Actor: "agent-birch"}); err != nil {
		t.Fatalf("record: %v", err)
	}
	if _, err := s.RecordActivity(ctx, Activity{Message: "a quick fix", Kind: ActivityFix, Actor: "agent-alder"}); err != nil {
		t.Fatalf("record: %v", err)
	}

	byKind, err := s.ActivityLog(ctx, ActivityFilter{Kind: ActivityConfig})
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	if len(byKind) != 1 || byKind[0].Kind != ActivityConfig {
		t.Errorf("kind filter = %+v", byKind)
	}

	byActor, err := s.ActivityLog(ctx, ActivityFilter{Actor: "agent-alder"})
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	if len(byActor) != 1 || byActor[0].Actor != "agent-alder" {
		t.Errorf("actor filter = %+v", byActor)
	}

	limited, err := s.ActivityLog(ctx, ActivityFilter{Limit: 1})
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	if len(limited) != 1 {
		t.Errorf("limit = %d, want 1", len(limited))
	}
}

func TestActivityLogNewestFirst(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.RecordActivity(ctx, Activity{Message: "first"}); err != nil {
		t.Fatalf("record: %v", err)
	}
	if _, err := s.RecordActivity(ctx, Activity{Message: "second"}); err != nil {
		t.Fatalf("record: %v", err)
	}
	entries, err := s.ActivityLog(ctx, ActivityFilter{})
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	if len(entries) < 2 {
		t.Fatalf("entries = %d", len(entries))
	}
	if !strings.Contains(entries[0].Activity.Message, "second") {
		t.Errorf("newest first violated: %q before %q", entries[0].Activity.Message, entries[1].Activity.Message)
	}
}

func TestActivitiesSurfaceOnTicketTimeline(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	tk, _ := s.CreateTicket(ctx, Ticket{Title: "work"})
	if _, err := s.RecordActivity(ctx, Activity{Message: "logged a quick fix", Kind: ActivityFix, Ticket: TicketKey(tk.ID)}); err != nil {
		t.Fatalf("record: %v", err)
	}

	timeline, err := s.TicketTimeline(ctx, tk.ID)
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	var found bool
	for _, e := range timeline {
		if e.Kind == TimelineActivity && e.Activity != nil && strings.Contains(e.Activity.Message, "quick fix") {
			found = true
		}
	}
	if !found {
		t.Error("ticket-scoped activity did not surface on the timeline")
	}
}
