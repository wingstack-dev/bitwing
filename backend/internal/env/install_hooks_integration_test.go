package env

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitsPreserveReleaseBoundaryAndRefreshOldHook(t *testing.T) {
	repo := initRepo(t)
	copyInstallScripts(t, repo)
	generator, err := os.ReadFile(repositoryScript(t, "install-hooks.sh"))
	if err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(repo, "bin", "install-hooks.sh"), string(generator))
	gitIn(t, repo, "add", "bin")
	gitIn(t, repo, "commit", "-q", "-m", "chore: hook fixture")
	branch := filepath.Join(t.TempDir(), "branch")
	gitIn(t, repo, "worktree", "add", "-q", "-b", "sdk-pins", branch)
	hooks := filepath.Join(repo, ".git", "hooks")
	gitIn(t, repo, "config", "core.hooksPath", hooks)
	writeExecutable(t, filepath.Join(hooks, "pre-commit"), "#!/bin/sh\n# Installed by sparkwing\n# sparkwing run pre-commit\nexit 0\n")
	trace := filepath.Join(t.TempDir(), "installs")
	// bug: both main-only and branch-blind installers used this marker.
	writeExecutable(t, filepath.Join(hooks, "post-commit"), "#!/bin/sh\n# Installed by sparkwing\n# Bitwing main-only serialized install\n\"$INSTALL_MAIN/bin/post-commit-install.sh\"\n")
	bin := t.TempDir()
	writeExecutable(t, filepath.Join(bin, "sparkwing"), "#!/bin/sh\nprintf '%s|%s|%s\\n' \"$PWD\" \"$*\" \"${BITWING_INSTALL_LOCK_HELD:-}\" >>\"$INSTALL_TRACE\"\n")
	lock := filepath.Join(t.TempDir(), "install.lock")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("INSTALL_TRACE", trace)
	t.Setenv("INSTALL_MAIN", repo)
	t.Setenv("BITWING_INSTALL_LOCK_DIR", lock)
	t.Setenv("BITWING_DEFER_POST_COMMIT_INSTALL", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SPARKWING_HOME", t.TempDir())
	cmd := exec.Command("bash", filepath.Join(repo, "bin", "install-hooks.sh"))
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install hooks: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(hooks, "pre-commit")); err != nil {
		t.Fatalf("pre-commit gate removed: %v", err)
	}
	gitIn(t, branch, "commit", "--allow-empty", "-q", "-m", "chore: SDK pins")
	if data, err := os.ReadFile(trace); !os.IsNotExist(err) {
		t.Fatalf("branch launched install: %s (error %v)", data, err)
	}
	gitIn(t, branch, "checkout", "-q", "--detach")
	gitIn(t, branch, "commit", "--allow-empty", "-q", "-m", "chore: detached fixture")
	if data, err := os.ReadFile(trace); !os.IsNotExist(err) {
		t.Fatalf("detached commit launched install: %s (error %v)", data, err)
	}
	gitIn(t, repo, "commit", "--allow-empty", "-q", "-m", "fix: main delivery")
	if data, err := os.ReadFile(trace); !os.IsNotExist(err) {
		t.Fatalf("main commit launched install: %s (error %v)", data, err)
	}
	canonicalRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	expected := canonicalRepo + "|run install|" + lock + "\n"
	t.Setenv("BITWING_DEFER_POST_COMMIT_INSTALL", "1")
	gitIn(t, repo, "commit", "--allow-empty", "-q", "-m", "chore: deferred main")
	cmd = exec.Command("bash", filepath.Join(branch, "bin", "post-commit-install.sh"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("deferred explicit installer: %v: %s", err, out)
	}
	if data, err := os.ReadFile(trace); !os.IsNotExist(err) {
		t.Fatalf("deferral launched install: %s (error %v)", data, err)
	}
	t.Setenv("BITWING_DEFER_POST_COMMIT_INSTALL", "")
	cmd = exec.Command("bash", filepath.Join(branch, "bin", "post-commit-install.sh"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("explicit installer: %v: %s", err, out)
	}
	if data, err := os.ReadFile(trace); err != nil || strings.Count(string(data), expected) != 1 {
		t.Fatalf("explicit install = %s, error %v", data, err)
	}
	custom := "#!/bin/sh\nexit 0\n"
	writeExecutable(t, filepath.Join(hooks, "post-commit"), custom)
	cmd = exec.Command("bash", filepath.Join(repo, "bin", "install-hooks.sh"))
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("refresh hooks: %v: %s", err, out)
	}
	if data, err := os.ReadFile(filepath.Join(hooks, "post-commit")); err != nil || string(data) != custom {
		t.Fatalf("custom hook changed: %s (error %v)", data, err)
	}
	writeExecutable(t, filepath.Join(hooks, "pre-commit"), "#!/bin/sh\nexit 1\n")
	cmd = exec.Command("git", "-C", repo, "commit", "--allow-empty", "-q", "-m", "blocked by gate")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("commit bypassed failing pre-commit gate: %s", out)
	}
}
