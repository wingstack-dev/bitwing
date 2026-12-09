package work

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var testStoreTemplate struct {
	sync.Once
	data []byte
	err  error
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	template, err := migratedTestStoreTemplate()
	if err != nil {
		t.Fatalf("prepare store template: %v", err)
	}
	if err := os.WriteFile(path, template, 0o600); err != nil {
		t.Fatalf("copy store template: %v", err)
	}
	s, err := openWritableStore(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := s.activateKeyPrefix(context.Background()); err != nil {
		_ = s.Close()
		t.Fatalf("activate key prefix: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func migratedTestStoreTemplate() ([]byte, error) {
	testStoreTemplate.Do(func() {
		dir, err := os.MkdirTemp("", "bitwing-test-store-")
		if err != nil {
			testStoreTemplate.err = err
			return
		}
		defer func() { _ = os.RemoveAll(dir) }()

		path := filepath.Join(dir, "template.db")
		s, err := Open(context.Background(), path)
		if err != nil {
			testStoreTemplate.err = err
			return
		}
		if _, err := s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			_ = s.Close()
			testStoreTemplate.err = err
			return
		}
		if err := s.Close(); err != nil {
			testStoreTemplate.err = err
			return
		}
		testStoreTemplate.data, testStoreTemplate.err = os.ReadFile(path)
	})
	return testStoreTemplate.data, testStoreTemplate.err
}

func TestOpenTestStoreCopiesAnIndependentMigratedDatabase(t *testing.T) {
	first := openTestStore(t)
	second := openTestStore(t)
	ctx := context.Background()

	if _, err := first.CreateTicket(ctx, Ticket{Title: "only in first"}); err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	tickets, err := second.ListTickets(ctx, TicketFilter{})
	if err != nil {
		t.Fatalf("list second store: %v", err)
	}
	if len(tickets) != 0 {
		t.Fatalf("second store has %d tickets, want an independent empty database", len(tickets))
	}
	var tableCount int
	if err := second.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table'`).Scan(&tableCount); err != nil {
		t.Fatalf("count migrated tables: %v", err)
	}
	if tableCount < 2 {
		t.Fatalf("migrated table count = %d, want more than the SQLite sequence table", tableCount)
	}
}

func TestOpenSerializesConnections(t *testing.T) {
	s := openTestStore(t)
	if got := s.db.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("MaxOpenConnections = %d, want 1 (single connection serializes writers)", got)
	}
}

func TestConcurrentWritesDoNotDeadlock(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	const writers = 50
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.CreateTicket(ctx, Ticket{Title: "concurrent"}); err != nil {
				errs <- err
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("concurrent writes did not complete within 30s; likely lock contention deadlock")
	}
	close(errs)
	for err := range errs {
		t.Errorf("concurrent write failed: %v", err)
	}

	tickets, err := s.ListTickets(ctx, TicketFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(tickets) != writers {
		t.Errorf("created %d tickets, want %d", len(tickets), writers)
	}
}

func TestTicketCreateGetDefaults(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	created, err := s.CreateTicket(ctx, Ticket{Title: "Add ticket CLI", Labels: []string{"CLI", "cli", " "}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Key != "BW-1" {
		t.Errorf("key = %q, want BW-1", created.Key)
	}
	if created.Status != StatusTriage || created.Priority != "P2" {
		t.Errorf("defaults = %s/%s, want triage/P2", created.Status, created.Priority)
	}
	if len(created.Labels) != 1 || created.Labels[0] != "cli" {
		t.Errorf("labels = %v, want [cli] (lowercased, deduped, blanks dropped)", created.Labels)
	}
}

func TestTicketValidation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.CreateTicket(ctx, Ticket{Title: "  "}); err == nil {
		t.Error("expected error for blank title")
	}
	if _, err := s.CreateTicket(ctx, Ticket{Title: "x", Status: "bogus"}); err == nil {
		t.Error("expected error for invalid status")
	}
	if _, err := s.CreateTicket(ctx, Ticket{Title: "x", Priority: "P9"}); err == nil {
		t.Error("expected error for invalid priority")
	}
	if _, err := s.CreateTicket(ctx, Ticket{Title: "x", Effort: "huge"}); err == nil {
		t.Error("expected error for invalid effort")
	}
	if _, err := s.GetTicket(ctx, 999); err == nil {
		t.Error("expected error for missing ticket")
	}
}

func TestRepoNamesCountsRepositoriesWhoseTicketsHaveAllClosed(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	for _, tk := range []Ticket{
		{Title: "still open", Repo: "bitwing"},
		{Title: "shipped", Repo: "sample-infra", Status: StatusDone},
		{Title: "abandoned", Repo: "sample-infra", Status: StatusCancelled},
		{Title: "no repo named"},
	} {
		if _, err := s.CreateTicket(ctx, tk); err != nil {
			t.Fatalf("create %q: %v", tk.Title, err)
		}
	}

	names, err := s.RepoNames(ctx)
	if err != nil {
		t.Fatalf("repo names: %v", err)
	}
	if got := strings.Join(names, ","); got != "bitwing,sample-infra" {
		t.Errorf("names = %q, want %q: a closed ticket still marks a checkout to keep fresh, "+
			"and a repo names itself once however many tickets it holds", got, "bitwing,sample-infra")
	}
}

func TestParseTicketKey(t *testing.T) {
	for _, in := range []string{"BW-7", "bw-7", "7", " BW-7 "} {
		id, err := ParseTicketKey(in)
		if err != nil || id != 7 {
			t.Errorf("ParseTicketKey(%q) = %d, %v; want 7, nil", in, id, err)
		}
	}
	for _, in := range []string{"", "BW-", "abc", "-3", "BW-0"} {
		if _, err := ParseTicketKey(in); err == nil {
			t.Errorf("ParseTicketKey(%q) succeeded, want error", in)
		}
	}
}

func TestTicketUpdateAndFilters(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	a, _ := s.CreateTicket(ctx, Ticket{Title: "a", Repo: "bitwing", Labels: []string{"cli"}})
	b, _ := s.CreateTicket(ctx, Ticket{Title: "b", Priority: "P0"})

	status := StatusInFlight
	effort := "m"
	updated, err := s.UpdateTicket(ctx, a.ID, TicketUpdate{Status: &status, Effort: &effort}, "tester")
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Status != StatusInFlight || updated.Effort != "M" {
		t.Errorf("status/effort = %q/%q, want in_progress and uppercased M", updated.Status, updated.Effort)
	}

	byEffort, _ := s.ListTickets(ctx, TicketFilter{Effort: "m"})
	if len(byEffort) != 1 || byEffort[0].ID != a.ID {
		t.Errorf("case-insensitive effort filter returned %d tickets, want 1", len(byEffort))
	}

	done := StatusDone
	if _, err := s.UpdateTicket(ctx, b.ID, TicketUpdate{Status: &done}, "tester"); err != nil {
		t.Fatalf("update b: %v", err)
	}

	open, err := s.ListTickets(ctx, TicketFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(open) != 1 || open[0].ID != a.ID {
		t.Errorf("default list = %d tickets, want only BW-1 (done hidden)", len(open))
	}

	all, _ := s.ListTickets(ctx, TicketFilter{All: true})
	if len(all) != 2 {
		t.Errorf("all list = %d tickets, want 2", len(all))
	}

	byLabel, _ := s.ListTickets(ctx, TicketFilter{Label: "cli"})
	if len(byLabel) != 1 || byLabel[0].ID != a.ID {
		t.Errorf("label filter returned %d tickets, want 1", len(byLabel))
	}

	if _, err := s.UpdateTicket(ctx, 999, TicketUpdate{Status: &done}, "tester"); err == nil {
		t.Error("expected error updating missing ticket")
	}
}

func TestTicketGroupFilter(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	g, _ := s.CreateGroup(ctx, Group{Title: "feature x", Repo: "bitwing"})
	inGroup, _ := s.CreateTicket(ctx, Ticket{Title: "grouped", Repo: "bitwing"})
	s.CreateTicket(ctx, Ticket{Title: "ungrouped", Repo: "bitwing"})
	if err := s.AddTicketToGroup(ctx, g.ID, inGroup.ID, "tester"); err != nil {
		t.Fatalf("add to group: %v", err)
	}

	for _, key := range []string{g.Key, "g-1", "1"} {
		got, err := s.ListTickets(ctx, TicketFilter{Group: key})
		if err != nil {
			t.Fatalf("group filter %q: %v", key, err)
		}
		if len(got) != 1 || got[0].ID != inGroup.ID {
			t.Errorf("group filter %q returned %d tickets, want only the grouped one", key, len(got))
		}
	}

	if _, err := s.ListTickets(ctx, TicketFilter{Group: "nope"}); err == nil {
		t.Error("expected error for malformed group key")
	}
}

func TestTicketSearchAndMultiValueFilters(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	a, _ := s.CreateTicket(ctx, Ticket{Title: "Fix login race", Body: "auth handler deadlocks", Priority: "P0"})
	b, _ := s.CreateTicket(ctx, Ticket{Title: "Add export command", Priority: "P2"})
	c, _ := s.CreateTicket(ctx, Ticket{Title: "Login page styling", Priority: "P3"})

	got, err := s.ListTickets(ctx, TicketFilter{Query: "login"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(got) != 2 {
		t.Errorf("query login = %d tickets, want 2", len(got))
	}

	got, _ = s.ListTickets(ctx, TicketFilter{Query: "login -styling"})
	if len(got) != 1 || got[0].ID != a.ID {
		t.Errorf("negated search = %+v, want only %s", got, a.Key)
	}

	got, _ = s.ListTickets(ctx, TicketFilter{Query: "deadlocks"})
	if len(got) != 1 || got[0].ID != a.ID {
		t.Errorf("body search = %+v, want %s", got, a.Key)
	}

	got, _ = s.ListTickets(ctx, TicketFilter{Query: b.Key})
	if len(got) != 1 || got[0].ID != b.ID {
		t.Errorf("key search = %+v, want %s", got, b.Key)
	}

	got, _ = s.ListTickets(ctx, TicketFilter{Query: "100%"})
	if len(got) != 0 {
		t.Errorf("LIKE metacharacters should be literal, got %+v", got)
	}

	got, _ = s.ListTickets(ctx, TicketFilter{Priority: "P0,P3"})
	if len(got) != 2 {
		t.Errorf("multi-priority = %d tickets, want 2", len(got))
	}
	_ = c
}

func TestComments(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	tk, _ := s.CreateTicket(ctx, Ticket{Title: "with comments"})
	if _, err := s.AddComment(ctx, tk.ID, "manager", "stay on task"); err != nil {
		t.Fatalf("add comment: %v", err)
	}
	if _, err := s.AddComment(ctx, tk.ID, "", "  "); err == nil {
		t.Error("expected error for blank comment body")
	}
	if _, err := s.AddComment(ctx, 999, "x", "body"); err == nil {
		t.Error("expected error commenting on missing ticket")
	}
	comments, err := s.ListComments(ctx, tk.ID)
	if err != nil {
		t.Fatalf("list comments: %v", err)
	}
	if len(comments) != 1 || comments[0].Author != "manager" {
		t.Errorf("comments = %+v, want one by manager", comments)
	}
}
