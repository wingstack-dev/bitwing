package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestGitCommitFailsWhenItCommittedNothing(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, work.Ticket{Title: "lock"})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	dir := initGitRepoOnBranch(t, "main")
	writeFile(t, dir, "a.txt", "one\n")
	gitIn(t, dir, "add", "a.txt")
	gitIn(t, dir, "commit", "-q", "-m", "chore: add a")
	holder := headShort(t, dir)

	out, err := runCLI(t, gitCmd2(), "-C", dir, "commit", "-s", "fix: take a.txt", "-f", "a.txt", "-i", ticket.Key)
	if err == nil {
		t.Fatalf("a commit that committed nothing returned success:\n%s", out)
	}
	if !strings.Contains(err.Error(), "a.txt") || !strings.Contains(err.Error(), holder) {
		t.Errorf("error = %v, want it to name a.txt and commit %s, which already holds it", err, holder)
	}
	if got := headShort(t, dir); got != holder {
		t.Errorf("HEAD = %s, want the failed commit to leave it at %s", got, holder)
	}
}

func TestGitCommitWaitsForTheWorktreeLock(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, work.Ticket{Title: "lock"})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	dir := initGitRepoOnBranch(t, "main")
	writeFile(t, dir, "a.txt", "one\n")

	held, release, released := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		released <- withCommitLock(filepath.Join(dir, ".git"), func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	committed := make(chan error, 1)
	go func() {
		_, err := runCLI(t, gitCmd2(), "-C", dir, "commit", "-s", "feat: add a", "-f", "a.txt", "-i", ticket.Key)
		committed <- err
	}()
	select {
	case err := <-committed:
		t.Fatalf("commit finished while another invocation held the worktree lock: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	close(release)
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if err := <-committed; err != nil {
		t.Fatalf("commit after the lock was released: %v", err)
	}
	if out := mustShowNames(t, dir); !strings.Contains(out, "a.txt") {
		t.Errorf("committed files = %q, want a.txt", out)
	}
}
