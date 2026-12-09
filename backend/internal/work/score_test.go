package work

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestScoreTicketTermBreakdown(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	blocked, _ := s.CreateTicket(ctx, Ticket{Title: "keystone", Status: StatusReady, Priority: "P0"})
	blocker, _ := s.CreateTicket(ctx, Ticket{Title: "cheap fix", Status: StatusReady, Priority: "P1", Effort: "XS"})
	if _, err := s.LinkTickets(ctx, blocker.ID, blocked.ID, LinkBlocks); err != nil {
		t.Fatalf("link: %v", err)
	}

	blocks, err := s.Blocks(ctx, blocker.ID)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	sc := ScoreTicket(blocker, blocks, time.Now())

	if sc.Total != 14 {
		t.Fatalf("total = %d, want 14 (P1 6 + XS 3 + blocks P0 5)", sc.Total)
	}
	wantLabels := []string{"priority P1", "XS", "blocks " + blocked.Key + " P0"}
	wantPoints := []int{6, 3, 5}
	if len(sc.Terms) != len(wantLabels) {
		t.Fatalf("terms = %+v, want %d terms", sc.Terms, len(wantLabels))
	}
	for i, term := range sc.Terms {
		if term.Label != wantLabels[i] || term.Points != wantPoints[i] {
			t.Errorf("term %d = %+v, want {%s %d}", i, term, wantLabels[i], wantPoints[i])
		}
	}
}

func TestScoreTicketPriorityAndEffortScale(t *testing.T) {
	cases := []struct {
		priority, effort string
		want             int
	}{
		{"P0", "", 8},
		{"P1", "", 6},
		{"P2", "", 4},
		{"P3", "", 2},
		{"P1", "XS", 9},
		{"P1", "S", 8},
		{"P1", "M", 7},
		{"P1", "L", 6},
		{"P1", "XL", 6},
	}
	for _, c := range cases {
		sc := ScoreTicket(Ticket{Priority: c.priority, Effort: c.effort}, nil, time.Now())
		if sc.Total != c.want {
			t.Errorf("score(%s,%q) = %d, want %d", c.priority, c.effort, sc.Total, c.want)
		}
	}
}

func TestScoreTicketDueSoonRamp(t *testing.T) {
	now := time.Date(2026, 6, 12, 9, 0, 0, 0, time.UTC)
	day := func(d int) *time.Time {
		v := now.AddDate(0, 0, d)
		return &v
	}
	cases := []struct {
		name  string
		due   *time.Time
		pts   int
		label string
	}{
		{"no due date", nil, 0, ""},
		{"far future", day(30), 0, ""},
		{"window edge", day(7), 1, "due in 7d"},
		{"two days out", day(2), 6, "due in 2d"},
		{"one day out", day(1), 7, "due in 1d"},
		{"due today", day(0), 8, "due today"},
		{"overdue", day(-3), 9, "overdue 3d"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pts, label := dueSoonTerm(c.due, now)
			if pts != c.pts || label != c.label {
				t.Fatalf("dueSoonTerm = (%d, %q), want (%d, %q)", pts, label, c.pts, c.label)
			}
		})
	}
}

func TestScoreTicketDueSoonAddsToTotal(t *testing.T) {
	now := time.Date(2026, 6, 12, 9, 0, 0, 0, time.UTC)
	overdue := now.AddDate(0, 0, -1)
	sc := ScoreTicket(Ticket{Priority: "P2", DueAt: &overdue}, nil, now)
	if sc.Total != 13 {
		t.Fatalf("total = %d, want 13 (P2 4 + overdue 9)", sc.Total)
	}
	found := false
	for _, term := range sc.Terms {
		if term.Label == "overdue 1d" && term.Points == 9 {
			found = true
		}
	}
	if !found {
		t.Errorf("terms %+v missing the named overdue term", sc.Terms)
	}
}

func TestScoreTicketLandedBlockedExcluded(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	done, _ := s.CreateTicket(ctx, Ticket{Title: "already shipped", Status: StatusReady, Priority: "P0"})
	open, _ := s.CreateTicket(ctx, Ticket{Title: "still open", Status: StatusReady, Priority: "P2"})
	blocker, _ := s.CreateTicket(ctx, Ticket{Title: "blocks two", Status: StatusReady, Priority: "P3"})
	if _, err := s.LinkTickets(ctx, blocker.ID, done.ID, LinkBlocks); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkTickets(ctx, blocker.ID, open.ID, LinkBlocks); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTicket(ctx, done.ID, TicketUpdate{Status: strp(StatusDone)}, "agent-maple"); err != nil {
		t.Fatal(err)
	}

	blocks, err := s.Blocks(ctx, blocker.ID)
	if err != nil {
		t.Fatal(err)
	}
	sc := ScoreTicket(blocker, blocks, time.Now())
	if sc.Total != 5 {
		t.Fatalf("total = %d, want 5 (P3 2 + blocks P2 3); landed blocked ticket must not count", sc.Total)
	}
	for _, term := range sc.Terms {
		if strings.Contains(term.Label, done.Key) {
			t.Errorf("term %+v references the landed blocked ticket, should be excluded", term)
		}
	}
}

func TestQueueOrdersUnrankedTodoByScore(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	keystone, _ := s.CreateTicket(ctx, Ticket{Title: "keystone P0", Status: StatusReady, Priority: "P0"})
	cheapBlocker, _ := s.CreateTicket(ctx, Ticket{Title: "humble XS strangling a P0", Status: StatusReady, Priority: "P2", Effort: "XS"})
	bigP2, _ := s.CreateTicket(ctx, Ticket{Title: "big P2", Status: StatusReady, Priority: "P2", Effort: "L"})
	if _, err := s.LinkTickets(ctx, cheapBlocker.ID, keystone.ID, LinkBlocks); err != nil {
		t.Fatal(err)
	}

	q, err := s.Queue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pos := map[string]int{}
	for i, tk := range q {
		pos[tk.Key] = i
	}
	if pos[cheapBlocker.Key] > pos[bigP2.Key] {
		t.Fatalf("cheap blocker (higher score) should precede big P2 in its priority band; order %v", keys(q))
	}
	if pos[keystone.Key] < pos[bigP2.Key] {
		t.Fatalf("blocked keystone should sink below workable work despite its higher priority; order %v", keys(q))
	}
}

func TestQueueRankOverridesScore(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	highScore, _ := s.CreateTicket(ctx, Ticket{Title: "unranked P0 XS", Status: StatusReady, Priority: "P0", Effort: "XS"})
	lowScore, _ := s.CreateTicket(ctx, Ticket{Title: "ranked P3", Status: StatusReady, Priority: "P3"})
	if _, err := s.UpdateTicket(ctx, lowScore.ID, TicketUpdate{Rank: intp(1)}, "agent-cedar"); err != nil {
		t.Fatal(err)
	}

	q, err := s.Queue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if q[0].Key != lowScore.Key {
		t.Fatalf("queue[0] = %s, want ranked %s; manual rank must beat a higher score", q[0].Key, lowScore.Key)
	}
	if q[1].Key != highScore.Key {
		t.Fatalf("queue[1] = %s, want unranked %s below the ranked ticket", q[1].Key, highScore.Key)
	}
}
