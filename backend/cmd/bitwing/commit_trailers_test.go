package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/env"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestBranchPrefixedID(t *testing.T) {
	cases := []struct {
		branch string
		prefix string
		wantID int64
		wantOK bool
	}{
		{"bw-12", "bw-", 12, true},
		{"BW-12", "bw-", 12, true},
		{"bw-12-serve-tunnel", "bw-", 12, true},
		{"g-3", "g-", 3, true},
		{"g-3-workstation", "g-", 3, true},
		{"bw--12", "bw-", 0, false},
		{"main", "bw-", 0, false},
		{"bw-", "bw-", 0, false},
		{"bw-abc", "bw-", 0, false},
		{"feature/bw-1", "bw-", 0, false},
		{"bw-0", "bw-", 0, false},
	}
	for _, c := range cases {
		id, ok := branchPrefixedID(c.branch, c.prefix)
		if id != c.wantID || ok != c.wantOK {
			t.Errorf("branchPrefixedID(%q, %q) = (%d, %v), want (%d, %v)",
				c.branch, c.prefix, id, ok, c.wantID, c.wantOK)
		}
	}
}

func TestCommitTrailers(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	t1, err := s.CreateTicket(ctx, work.Ticket{Title: "first"})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := s.CreateTicket(ctx, work.Ticket{Title: "second"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.CreateGroup(ctx, work.Group{Title: "release"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTicketToGroup(ctx, g.ID, t2.ID, "tester"); err != nil {
		t.Fatal(err)
	}

	trailers := ledgerTrailers{l: ledger.NewLocal(s)}
	t.Run("explicit tickets derive group", func(t *testing.T) {
		lines, err := commitTrailersFrom(ctx, trailers, []string{t1.Key, t2.Key}, 0)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"Tickets: BW-1, BW-2", "Group: " + g.Key}
		if strings.Join(lines, "\n") != strings.Join(want, "\n") {
			t.Errorf("got %q, want %q", lines, want)
		}
	})

	t.Run("group branch fills group without tickets", func(t *testing.T) {
		lines, err := commitTrailersFrom(ctx, trailers, nil, g.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(lines) != 1 || lines[0] != "Group: "+g.Key {
			t.Errorf("got %q, want [Group: %s]", lines, g.Key)
		}
	})

	t.Run("duplicate ticket keys collapse", func(t *testing.T) {
		lines, err := commitTrailersFrom(ctx, trailers, []string{t2.Key, "bw-2"}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if lines[0] != "Tickets: BW-2" {
			t.Errorf("got %q, want Tickets: BW-2", lines[0])
		}
	})

	t.Run("unknown ticket errors", func(t *testing.T) {
		_, err := commitTrailersFrom(ctx, trailers, []string{"BW-999"}, 0)
		if err == nil || !strings.Contains(err.Error(), "BW-999") {
			t.Errorf("got err %v, want one naming BW-999", err)
		}
	})
}

// initGitRepoOnBranch sets a local identity so commits succeed regardless of
// global git config.
func initGitRepoOnBranch(t *testing.T, branch string) string {
	t.Helper()
	dir := t.TempDir()
	gitRun := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = env.CleanGitEnviron(
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitRun("init", "-q", "-b", branch)
	gitRun("config", "user.name", "test")
	gitRun("config", "user.email", "t@e.c")
	if err := os.WriteFile(filepath.Join(dir, "seed.txt"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun("add", "seed.txt")
	gitRun("commit", "-q", "-m", "chore: init")
	return dir
}

func gitMessage(t *testing.T, dir string) string {
	t.Helper()
	c := exec.Command("git", "show", "-s", "--format=%B", "HEAD")
	c.Dir = dir
	c.Env = env.CleanGitEnviron("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.Output()
	if err != nil {
		t.Fatalf("git show: %v", err)
	}
	return string(out)
}

func TestGitCommitWritesTrailersFromFlags(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, work.Ticket{Title: "trailer me"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.CreateGroup(ctx, work.Group{Title: "rel"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTicketToGroup(ctx, g.ID, ticket.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	dir := initGitRepoOnBranch(t, "main")
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := runCLI(t, gitCmd2(), "-C", dir, "commit", "-s", "feat: thing", "-f", "x.txt", "-i", ticket.Key); err != nil {
		t.Fatalf("commit: %v", err)
	}

	msg := gitMessage(t, dir)
	if !strings.Contains(msg, "Tickets: "+ticket.Key) {
		t.Errorf("message missing Tickets trailer:\n%s", msg)
	}
	if !strings.Contains(msg, "Group: "+g.Key) {
		t.Errorf("message missing Group trailer:\n%s", msg)
	}
}

func TestGitCommitAutoDetectsTicketFromBranch(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, work.Ticket{Title: "branch detect"})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	dir := initGitRepoOnBranch(t, strings.ToLower(ticket.Key))
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, gitCmd2(), "-C", dir, "commit", "-s", "feat: thing", "-f", "x.txt"); err != nil {
		t.Fatalf("commit: %v", err)
	}
	msg := gitMessage(t, dir)
	if !strings.Contains(msg, "Tickets: "+ticket.Key) {
		t.Errorf("message missing auto-detected Tickets trailer:\n%s", msg)
	}
}

func TestGitCommitRefusesWithoutResolvableTicket(t *testing.T) {
	useTempWorkDB(t)
	dir := initGitRepoOnBranch(t, "main")
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := runCLI(t, gitCmd2(), "-C", dir, "commit", "-s", "feat: thing", "-f", "x.txt")
	if err == nil || !strings.Contains(err.Error(), "no ticket resolved") {
		t.Fatalf("got err %v, want one about no ticket resolved", err)
	}
}

func TestParseTrailers(t *testing.T) {
	lines, err := parseTrailers([]string{"Co-Authored-By=Ada <ada@example.com>", " Claude-Session = https://example.com/s/1 "})
	if err != nil {
		t.Fatal(err)
	}
	want := "Co-Authored-By: Ada <ada@example.com>\nClaude-Session: https://example.com/s/1"
	if strings.Join(lines, "\n") != want {
		t.Errorf("got %q, want %q", lines, want)
	}
	for _, bad := range []string{"novalue", "=orphan", "Key=", "Two words=x", "Key:extra=x", "Key=one\ntwo"} {
		if _, err := parseTrailers([]string{bad}); err == nil {
			t.Errorf("parseTrailers(%q) = nil error, want a rejection", bad)
		}
	}
}

func TestGitCommitAppendsExtraTrailersLast(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, work.Ticket{Title: "extra trailers"})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	dir := initGitRepoOnBranch(t, "main")
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, gitCmd2(), "-C", dir, "commit", "-s", "feat: thing", "-f", "x.txt", "-i", ticket.Key,
		"--trailer", "Co-Authored-By=Ada <ada@example.com>",
		"--trailer", "Claude-Session=https://example.com/s/1"); err != nil {
		t.Fatalf("commit: %v", err)
	}
	want := "Tickets: " + ticket.Key + "\nCo-Authored-By: Ada <ada@example.com>\nClaude-Session: https://example.com/s/1"
	if msg := gitMessage(t, dir); !strings.Contains(msg, want) {
		t.Errorf("message does not carry the extra trailers after the ticket trailer:\n%s", msg)
	}
}
