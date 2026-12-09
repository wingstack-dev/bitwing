package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/env"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = env.CleanGitEnviron("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func headShort(t *testing.T, dir string) string {
	t.Helper()
	c := exec.Command("git", "rev-parse", "--short", "HEAD")
	c.Dir = dir
	c.Env = env.CleanGitEnviron("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.Output()
	if err != nil {
		t.Fatalf("rev-parse HEAD: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func TestGitCommitHonorsFilesOverStagedRename(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, work.Ticket{Title: "rename"})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	dir := initGitRepoOnBranch(t, "main")
	writeFile(t, dir, "a.txt", "one\n")
	gitIn(t, dir, "add", "a.txt")
	gitIn(t, dir, "commit", "-q", "-m", "chore: add a")

	gitIn(t, dir, "mv", "a.txt", "b.txt")
	writeFile(t, dir, "b.txt", "one\ntwo\n")

	if _, err := runCLI(t, gitCmd2(), "-C", dir, "commit", "-s", "feat: rename a to b", "-f", "a.txt", "-f", "b.txt", "-i", ticket.Key); err != nil {
		t.Fatalf("commit: %v", err)
	}

	out := mustShowNames(t, dir)
	if !strings.Contains(out, "a.txt") || !strings.Contains(out, "b.txt") {
		t.Errorf("commit did not capture both sides of the rename:\n%s", out)
	}
	if body := showFile(t, dir, "b.txt"); body != "one\ntwo\n" {
		t.Errorf("committed b.txt missing the worktree edit, got %q", body)
	}
}

func showFile(t *testing.T, dir, path string) string {
	t.Helper()
	c := exec.Command("git", "show", "HEAD:"+path)
	c.Dir = dir
	c.Env = env.CleanGitEnviron("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.Output()
	if err != nil {
		t.Fatalf("git show HEAD:%s: %v", path, err)
	}
	return string(out)
}

func TestGitCommitRefusesStagedStray(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, err := openLocalStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, work.Ticket{Title: "stray"})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	dir := initGitRepoOnBranch(t, "main")
	writeFile(t, dir, "a.txt", "a\n")
	writeFile(t, dir, "stray.txt", "s\n")
	gitIn(t, dir, "add", "a.txt", "stray.txt")
	gitIn(t, dir, "commit", "-q", "-m", "chore: seed two")

	writeFile(t, dir, "a.txt", "a changed\n")
	writeFile(t, dir, "stray.txt", "s changed\n")
	gitIn(t, dir, "add", "stray.txt")

	before := headShort(t, dir)
	_, err = runCLI(t, gitCmd2(), "-C", dir, "commit", "-s", "feat: change a", "-f", "a.txt", "-i", ticket.Key)
	if err == nil {
		t.Fatal("expected commit to fail on a staged stray, got nil")
	}
	if !strings.Contains(err.Error(), "stray.txt") {
		t.Errorf("error should name the stray path, got: %v", err)
	}
	if !strings.Contains(err.Error(), "outside -f") {
		t.Errorf("error should explain the staged-stray cause, got: %v", err)
	}
	if after := headShort(t, dir); after != before {
		t.Errorf("commit advanced HEAD despite refusal: %s -> %s", before, after)
	}
}

func mustShowNames(t *testing.T, dir string) string {
	t.Helper()
	c := exec.Command("git", "show", "--name-status", "--format=", "HEAD")
	c.Dir = dir
	c.Env = env.CleanGitEnviron("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.Output()
	if err != nil {
		t.Fatalf("git show: %v", err)
	}
	return string(out)
}
