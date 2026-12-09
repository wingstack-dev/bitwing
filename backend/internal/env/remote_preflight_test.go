package env

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

// TestOriginURLReadsWhatGitReports runs real git against a real repository: the
// preflight keys off what git reports as the origin URL, which a stub would
// prove nothing about.
func TestOriginURLReadsWhatGitReports(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)

	if got := OriginURL(repo); got != "" {
		t.Errorf("OriginURL on a repo with no origin = %q, want empty", got)
	}

	remote := t.TempDir()
	gitRun(t, repo, "remote", "add", "origin", remote)
	if got := OriginURL(repo); got != remote {
		t.Errorf("OriginURL = %q, want %q", got, remote)
	}
}

func TestOriginURLOnANonRepoIsEmpty(t *testing.T) {
	if got := OriginURL(t.TempDir()); got != "" {
		t.Errorf("OriginURL outside a repo = %q, want empty", got)
	}
}

// Every test that pushes pushes to a remote on disk, so a session-wide proxy
// check that did not look at the remote would refuse all of them. The proxy here
// is broken the way the sandbox's is: nothing listens on the port.
func TestPreflightRemoteAllowsALocalOriginUnderABrokenProxy(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", `ssh -o ProxyCommand='nc -X 5 -x 127.0.0.1:1 %h %p'`)

	repo := t.TempDir()
	gitInit(t, repo)
	gitRun(t, repo, "remote", "add", "origin", t.TempDir())

	if err := PreflightRemote(context.Background(), repo, "bitwing tools git push"); err != nil {
		t.Fatalf("PreflightRemote refused a repo whose origin is a local path: %v", err)
	}
}

func TestPreflightRemoteAllowsARepoWithNoOrigin(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", `ssh -o ProxyCommand='nc -X 5 -x 127.0.0.1:1 %h %p'`)

	repo := t.TempDir()
	gitInit(t, repo)
	if err := PreflightRemote(context.Background(), repo, "bitwing tools git push"); err != nil {
		t.Fatalf("PreflightRemote refused a repo with no origin: %v", err)
	}
}

// With no GIT_SSH_COMMAND the check must never fire, whatever the remote is.
func TestPreflightRemoteIsInertWithoutAProxy(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "")

	repo := t.TempDir()
	gitInit(t, repo)
	gitRun(t, repo, "remote", "add", "origin", "git@github.com:wingstack-dev/bitwing.git")

	if err := PreflightRemote(context.Background(), repo, "bitwing tools git push"); err != nil {
		t.Fatalf("PreflightRemote fired in an unsandboxed session: %v", err)
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	gitRun(t, dir, "init", "-q", "-b", "main")
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = CleanGitEnviron("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}
