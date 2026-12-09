package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/env"
)

// Guards the regression where -C was wired up only on `commit` and other
// subcommands errored with "unknown shorthand flag: 'C'".
func TestGitChdirSearchMessages(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	cwdRepo := initRepoWithCommit(t, "cwd: alpha message")
	otherRepo := initRepoWithCommit(t, "other: beta message")

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(cwdRepo); err != nil {
		t.Fatalf("chdir cwd repo: %v", err)
	}

	t.Cleanup(func() { gitRepoDir = "" })

	out := captureStdoutStderr(t, func() {
		root := buildTestRoot()
		root.SetArgs([]string{"g", "search-messages", "-q", "beta", "-C", otherRepo, "-o", "plain"})
		if err := root.Execute(); err != nil {
			t.Fatalf("execute: %v", err)
		}
	})

	if !strings.Contains(out, "beta message") {
		t.Errorf("expected commit from other repo (%q) in output, got:\n%s", "beta message", out)
	}
	if strings.Contains(out, "alpha message") {
		t.Errorf("did not expect commit from cwd repo (%q) in output, got:\n%s", "alpha message", out)
	}
}

// Guards the regression where the push read github.CurrentBranch() (cwd), so a
// -C commit to another worktree pushed the cwd's branch.
func TestResolvePushBranchUsesTargetRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	cwdRepo := initRepoWithCommit(t, "cwd commit")
	targetRepo := initRepoWithCommit(t, "target commit")
	checkoutBranch(t, targetRepo, "target-branch")

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(cwdRepo); err != nil {
		t.Fatalf("chdir cwd repo: %v", err)
	}

	gitCmd := func(a ...string) *exec.Cmd {
		c := exec.Command("git", a...)
		c.Dir = targetRepo
		return c
	}

	branch, err := resolvePushBranch(gitCmd)
	if err != nil {
		t.Fatalf("resolvePushBranch: %v", err)
	}
	if branch != "target-branch" {
		t.Errorf("expected target repo branch %q, got %q", "target-branch", branch)
	}
}

func checkoutBranch(t *testing.T, dir, branch string) {
	t.Helper()
	c := exec.Command("git", "checkout", "-q", "-b", branch)
	c.Dir = dir
	c.Env = env.CleanGitEnviron()
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git checkout -b %s: %v\n%s", branch, err, out)
	}
}

// Mirrors the registration in main().
func buildTestRoot() *cli.Command {
	root := &cli.Command{
		Use: "bitwing",
	}
	root.AddCommand(gitCmd2())
	return root
}

func initRepoWithCommit(t *testing.T, subject string) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = env.CleanGitEnviron(
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@example.com",
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_CONFIG_SYSTEM=/dev/null",
		)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatalf("write readme: %v", err)
	}
	run("add", "README.md")
	run("commit", "-q", "-m", subject)
	return dir
}

func captureStdoutStderr(t *testing.T, fn func()) string {
	t.Helper()
	origOut, origErr := os.Stdout, os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	os.Stderr = w
	done := make(chan []byte, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.Bytes()
	}()
	fn()
	_ = w.Close()
	os.Stdout = origOut
	os.Stderr = origErr
	return string(<-done)
}
