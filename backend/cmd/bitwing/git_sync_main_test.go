package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/env"
)

func TestSyncMainFastForwardsBehindCheckedOut(t *testing.T) {
	requireGit(t)
	local, seed := repoPair(t)
	advanceOrigin(t, seed, "second")

	var buf bytes.Buffer
	if err := syncMain(gitCmdIn(local), &buf); err != nil {
		t.Fatalf("syncMain: %v", err)
	}
	if !strings.Contains(buf.String(), "fast-forwarded") {
		t.Errorf("expected fast-forward message, got: %q", buf.String())
	}
	if localSHA(t, local, "refs/heads/main") != originSHA(t, seed, "main") {
		t.Errorf("local main did not advance to origin main")
	}
}

func TestSyncMainFastForwardsBehindNotCheckedOut(t *testing.T) {
	requireGit(t)
	local, seed := repoPair(t)
	checkoutBranch(t, local, "bw-1")
	advanceOrigin(t, seed, "second")

	var buf bytes.Buffer
	if err := syncMain(gitCmdIn(local), &buf); err != nil {
		t.Fatalf("syncMain: %v", err)
	}
	if localSHA(t, local, "refs/heads/main") != originSHA(t, seed, "main") {
		t.Errorf("local main ref did not advance while on a feature branch")
	}
	if current := currentBranch(gitCmdIn(local)); current != "bw-1" {
		t.Errorf("expected to remain on bw-1, got %q", current)
	}
}

func TestSyncMainUpToDate(t *testing.T) {
	requireGit(t)
	local, _ := repoPair(t)

	before := localSHA(t, local, "refs/heads/main")
	var buf bytes.Buffer
	if err := syncMain(gitCmdIn(local), &buf); err != nil {
		t.Fatalf("syncMain: %v", err)
	}
	if !strings.Contains(buf.String(), "already matches") {
		t.Errorf("expected up-to-date message, got: %q", buf.String())
	}
	if localSHA(t, local, "refs/heads/main") != before {
		t.Errorf("up-to-date sync moved local main")
	}
}

func TestSyncMainRefusesDiverged(t *testing.T) {
	requireGit(t)
	local, seed := repoPair(t)
	commitLocal(t, local, "local-only")
	advanceOrigin(t, seed, "origin-only")

	before := localSHA(t, local, "refs/heads/main")
	var buf bytes.Buffer
	err := syncMain(gitCmdIn(local), &buf)
	if err == nil {
		t.Fatalf("expected refusal on diverged main, got success")
	}
	if !strings.Contains(err.Error(), "un-pushed") || !strings.Contains(err.Error(), "escalation") {
		t.Errorf("refusal should name un-pushed commits and the escalation path, got: %v", err)
	}
	if localSHA(t, local, "refs/heads/main") != before {
		t.Errorf("refused sync must not move local main")
	}
}

func TestSyncMainRefusesAhead(t *testing.T) {
	requireGit(t)
	local, _ := repoPair(t)
	commitLocal(t, local, "local-only")

	if err := syncMain(gitCmdIn(local), &bytes.Buffer{}); err == nil {
		t.Fatalf("expected refusal on ahead-only main, got success")
	}
}

func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
}

func gitCmdIn(dir string) func(...string) *exec.Cmd {
	return func(a ...string) *exec.Cmd {
		c := exec.Command("git", a...)
		c.Dir = dir
		c.Env = cleanGitEnv()
		return c
	}
}

func cleanGitEnv() []string {
	return env.CleanGitEnviron(
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	)
}

func runGitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = cleanGitEnv()
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %s (in %s): %v\n%s", strings.Join(args, " "), dir, err, out)
	}
}

// repoPair returns (local, seed): a local clone tracking a bare origin, and the
// seed clone that pushed origin's first commit.
func repoPair(t *testing.T) (local, seed string) {
	t.Helper()
	bare := t.TempDir()
	runGitIn(t, bare, "init", "-q", "--bare", "-b", "main")

	seed = t.TempDir()
	runGitIn(t, seed, "clone", "-q", bare, ".")
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("one\n"), 0o644); err != nil {
		t.Fatalf("write readme: %v", err)
	}
	runGitIn(t, seed, "add", "README.md")
	runGitIn(t, seed, "commit", "-q", "-m", "first")
	runGitIn(t, seed, "push", "-q", "origin", "main")

	local = t.TempDir()
	runGitIn(t, local, "clone", "-q", bare, ".")
	return local, seed
}

func advanceOrigin(t *testing.T, seed, subject string) {
	t.Helper()
	commitLocal(t, seed, subject)
	runGitIn(t, seed, "push", "-q", "origin", "main")
}

func commitLocal(t *testing.T, dir, subject string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, subject+".txt"), []byte(subject+"\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	runGitIn(t, dir, "add", "-A")
	runGitIn(t, dir, "commit", "-q", "-m", subject)
}

func localSHA(t *testing.T, dir, ref string) string {
	t.Helper()
	out, err := gitCmdIn(dir)("rev-parse", ref).Output()
	if err != nil {
		t.Fatalf("rev-parse %s: %v", ref, err)
	}
	return strings.TrimSpace(string(out))
}

func originSHA(t *testing.T, seed, branch string) string {
	t.Helper()
	return localSHA(t, seed, "refs/heads/"+branch)
}
