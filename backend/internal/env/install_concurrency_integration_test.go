package env

import (
	"debug/buildinfo"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSimultaneousShellWaitersRecoverDeadOwnerAndInstallOnlyMain(t *testing.T) {
	for _, tool := range []string{"git", "go", "bash"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}

	repo := initRepo(t)
	copyInstallScripts(t, repo)
	writeFixtureBinary(t, repo, "old")
	gitIn(t, repo, "add", "bin", "backend")
	gitIn(t, repo, "commit", "-q", "-m", "chore: install harness")
	oldRev := revParse(t, repo, "HEAD")
	gitIn(t, repo, "update-ref", "refs/remotes/origin/main", oldRev)

	gitIn(t, repo, "branch", "old", oldRev)
	gitIn(t, repo, "branch", "divergent", oldRev)
	oldWorktree := filepath.Join(t.TempDir(), "old")
	divergentWorktree := filepath.Join(t.TempDir(), "divergent")
	gitIn(t, repo, "worktree", "add", "-q", oldWorktree, "old")
	gitIn(t, repo, "worktree", "add", "-q", divergentWorktree, "divergent")
	if err := os.WriteFile(filepath.Join(divergentWorktree, "diverged.txt"), []byte("branch only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, divergentWorktree, "add", "diverged.txt")
	gitIn(t, divergentWorktree, "commit", "-q", "-m", "feat: diverge")

	writeFixtureBinary(t, repo, "main")
	gitIn(t, repo, "add", "backend/cmd/bitwing/main.go")
	gitIn(t, repo, "commit", "-q", "-m", "fix: settled main")
	mainRev := revParse(t, repo, "HEAD")
	if mainRev == oldRev || mainRev == revParse(t, divergentWorktree, "HEAD") {
		t.Fatal("fixture revisions are not older, divergent, and main")
	}

	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	critical := filepath.Join(root, "critical")
	overlap := filepath.Join(root, "overlap")
	ownerReleased := filepath.Join(root, "owner-released")
	goWrapper := `#!/usr/bin/env bash
set -euo pipefail
if [[ " $* " == *" install ./cmd/bitwing "* ]]; then
  if [ ! -e "$INSTALL_OWNER_RELEASED" ]; then
    printf 'entered before dead owner released\n' >> "$INSTALL_OVERLAP"
  fi
  if ! mkdir "$INSTALL_CRITICAL" 2>/dev/null; then
    printf 'overlap\n' >> "$INSTALL_OVERLAP"
  fi
  sleep 0.35
  "$REAL_GO" "$@"
  rmdir "$INSTALL_CRITICAL"
  exit 0
fi
exec "$REAL_GO" "$@"
`
	writeExecutable(t, filepath.Join(binDir, "go"), goWrapper)
	sparkwingWrapper := `#!/usr/bin/env bash
set -euo pipefail
test "$1" = run
test "$2" = install
printf '%s\n' "$PWD" >> "$SPARKWING_CWDS"
exec bash bin/install.sh
`
	writeExecutable(t, filepath.Join(binDir, "sparkwing"), sparkwingWrapper)

	gobin := filepath.Join(root, "gobin")
	if err := os.MkdirAll(gobin, 0o755); err != nil {
		t.Fatal(err)
	}
	cwds := filepath.Join(root, "sparkwing-cwds")
	baseEnv := CleanGitEnviron(
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"REAL_GO="+realGo,
		"GOBIN="+gobin,
		// safety: blanked so the fixture runs post-commit installers even under a parent
		// that defers the real repository's hook.
		"BITWING_DEFER_POST_COMMIT_INSTALL=",
		"BITWING_INSTALL_LOCK_DIR="+filepath.Join(root, "install.lock"),
		"INSTALL_CRITICAL="+critical,
		"INSTALL_OVERLAP="+overlap,
		"INSTALL_OWNER_RELEASED="+ownerReleased,
		"SPARKWING_CWDS="+cwds,
	)

	commands := []*exec.Cmd{
		exec.Command("bash", filepath.Join(oldWorktree, "bin", "post-commit-install.sh")),
		exec.Command("bash", filepath.Join(divergentWorktree, "bin", "post-commit-install.sh")),
		exec.Command("bash", filepath.Join(oldWorktree, "bin", "install-bitwing.sh")),
		exec.Command("bash", filepath.Join(divergentWorktree, "bin", "install-bitwing.sh")),
	}
	for _, cmd := range commands {
		cmd.Env = baseEnv
	}
	ownerReady := filepath.Join(root, "dead-owner-ready")
	ownerInput, releaseOwner, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ownerInput.Close(); _ = releaseOwner.Close() })
	deadOwner := exec.Command("bash", filepath.Join(repo, "bin", "with-install-lock.sh"), filepath.Join(root, "install.lock"),
		"bash", "-c", `touch "$1"; read -r _`, "dead-owner", ownerReady)
	deadOwner.Env = baseEnv
	deadOwner.Stdin = ownerInput
	if err := deadOwner.Start(); err != nil {
		t.Fatal(err)
	}
	waitForPath(t, ownerReady)
	var wg sync.WaitGroup
	errs := make(chan error, len(commands))
	for _, cmd := range commands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if out, err := cmd.CombinedOutput(); err != nil {
				errs <- &commandOutputError{err: err, output: string(out)}
			}
		}()
	}
	time.Sleep(250 * time.Millisecond)
	if _, err := os.Stat(overlap); !os.IsNotExist(err) {
		t.Fatalf("an installer bypassed the live shell owner: %v", err)
	}
	if err := os.WriteFile(ownerReleased, []byte("released\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deadOwner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = releaseOwner.Close()
	_ = deadOwner.Wait()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	if _, err := os.Stat(overlap); !os.IsNotExist(err) {
		t.Fatalf("global install critical sections overlapped: %v", err)
	}
	installed, err := exec.Command(filepath.Join(gobin, "bitwing")).CombinedOutput()
	if err != nil {
		t.Fatalf("run installed binary: %v\n%s", err, installed)
	}
	if got := strings.TrimSpace(string(installed)); got != "main" {
		t.Fatalf("installed binary = %q, want settled main", got)
	}
	data, err := os.ReadFile(cwds)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(data))
	if len(lines) != 2 {
		t.Fatalf("install pipeline directories = %q, want main worktree twice", lines)
	}
	mainInfo, err := os.Stat(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range lines {
		gotInfo, statErr := os.Stat(line)
		if statErr != nil || !os.SameFile(mainInfo, gotInfo) {
			t.Fatalf("install pipeline directory = %q, want main worktree %q (stat: %v)", line, repo, statErr)
		}
	}
}

func TestExplicitMainInstallerValidation(t *testing.T) {
	for _, kind := range []string{"relative", "missing", "non-repository", "nested-path", "dirty", "untracked", "branch", "detached", "missing-sha", "mismatched-sha", "missing-origin", "mismatched-origin", "git-error"} {
		t.Run(kind, func(t *testing.T) {
			repo := initRepo(t)
			copyInstallScripts(t, repo)
			writeFixtureBinary(t, repo, "main")
			gitIn(t, repo, "add", "bin", "backend")
			gitIn(t, repo, "commit", "-q", "-m", "chore: fixture")
			sha := revParse(t, repo, "HEAD")
			gitIn(t, repo, "update-ref", "refs/remotes/origin/main", sha)
			source, expected := repo, sha
			bin := filepath.Join(t.TempDir(), "bin")
			extra := []string{"GOBIN=" + bin, "BITWING_INSTALL_LOCK_DIR=" + filepath.Join(bin, ".bitwing-install.lock"), "BITWING_INSTALL_LOCK_HELD="}
			switch kind {
			case "relative":
				source = "relative"
			case "missing":
				source = filepath.Join(repo, "missing")
			case "non-repository":
				source = t.TempDir()
			case "nested-path":
				source = filepath.Join(repo, "backend")
			case "dirty":
				writeExecutable(t, filepath.Join(repo, "README.md"), "dirty\n")
			case "untracked":
				writeExecutable(t, filepath.Join(repo, "untracked"), "dirty\n")
			case "branch":
				gitIn(t, repo, "checkout", "-q", "-b", "other")
			case "detached":
				gitIn(t, repo, "checkout", "-q", "--detach")
			case "missing-sha":
				expected = ""
			case "mismatched-sha":
				expected = strings.Repeat("a", 40)
			case "missing-origin":
				gitIn(t, repo, "update-ref", "-d", "refs/remotes/origin/main")
			case "mismatched-origin":
				gitIn(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD~1")
			case "git-error":
				gitPath, err := exec.LookPath("git")
				if err != nil {
					t.Fatal(err)
				}
				tools := t.TempDir()
				writeExecutable(t, filepath.Join(tools, "git"), "#!/usr/bin/env bash\nif [[ $* == *status* ]]; then exit 73; fi\nexec \"$REAL_GIT\" \"$@\"\n")
				extra = append(extra, "REAL_GIT="+gitPath, "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			cmd := exec.Command("bash", filepath.Join(repo, "bin", "install-bitwing.sh"), source, expected)
			cmd.Env = CleanGitEnviron(extra...)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("accepted %s source: %s", kind, out)
			}
			if _, err := os.Stat(filepath.Join(bin, "bitwing")); !os.IsNotExist(err) {
				t.Fatalf("invalid source installed a binary: %v", err)
			}
		})
	}
}

func TestExplicitMainInstallerReentryAndReadOnlySource(t *testing.T) {
	repo := initRepo(t)
	quotedRoot := filepath.Join(t.TempDir(), "main source's $(literal)")
	if err := os.Rename(repo, quotedRoot); err != nil {
		t.Fatal(err)
	}
	repo = quotedRoot
	writeFixtureBinary(t, repo, "verified main")
	writeExecutable(t, filepath.Join(repo, ".gitignore"), "frontend/\n")
	gitIn(t, repo, "add", "backend", ".gitignore")
	gitIn(t, repo, "commit", "-q", "-m", "chore: fixture")
	sha := revParse(t, repo, "HEAD")
	gitIn(t, repo, "update-ref", "refs/remotes/origin/main", sha)
	if err := os.MkdirAll(filepath.Join(repo, "frontend", ".next"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(repo, "frontend", ".next", "BUILD_ID"), "source assets\n")
	execution := filepath.Join(t.TempDir(), "execution checkout's $(literal)")
	copyInstallScripts(t, execution)
	bin := filepath.Join(t.TempDir(), "private bin's $(literal)")
	lock := filepath.Join(bin, ".bitwing-install.lock")
	ready := filepath.Join(t.TempDir(), "lock-ready")
	input, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = release.Close() })
	owner := exec.Command("bash", filepath.Join(execution, "bin", "with-install-lock.sh"), lock,
		"bash", "-c", `touch "$1"; read -r _ || true`, "lock-owner", ready)
	owner.Stdin = input
	owner.Env = CleanGitEnviron()
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = release.Close(); _ = owner.Wait() })
	waitForPath(t, ready)
	cmd := exec.Command("bash", filepath.Join(execution, "bin", "install-bitwing.sh"), repo, sha)
	cmd.Env = CleanGitEnviron("GOBIN="+bin, "BITWING_INSTALL_LOCK_DIR="+lock, "BITWING_INSTALL_LOCK_HELD=", "BITWING_INSTALL_LOCK_TIMEOUT_TICKS=0")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("explicit destination bypassed contention: %s", out)
	}
	invalid := exec.Command("bash", filepath.Join(execution, "bin", "install-bitwing.sh"), repo, "")
	invalid.Env = cmd.Env
	if out, err := invalid.CombinedOutput(); err == nil || strings.Contains(string(out), "explicit main source needs") {
		t.Fatalf("source validation ran before acquiring the contended lock: %v\n%s", err, out)
	}
	_ = release.Close()
	if err := owner.Wait(); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("bash", filepath.Join(execution, "bin", "install-bitwing.sh"), repo, sha)
	cmd.Env = CleanGitEnviron("GOBIN="+bin, "BITWING_INSTALL_LOCK_DIR="+lock, "BITWING_INSTALL_LOCK_HELD=", "GOFLAGS=-buildvcs=true")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("explicit install after lock reentry: %v\n%s", err, out)
	}
	info, err := buildinfo.ReadFile(filepath.Join(bin, "bitwing"))
	if err != nil {
		t.Fatal(err)
	}
	revision, modified := "", ""
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			revision = setting.Value
		}
		if setting.Key == "vcs.modified" {
			modified = setting.Value
		}
	}
	if revision != sha || modified != "false" {
		t.Fatalf("installed VCS = %s modified=%s, want %s false", revision, modified, sha)
	}
	if revParse(t, repo, "HEAD") != sha {
		t.Fatal("install changed the source HEAD")
	}
	body, err := os.ReadFile(filepath.Join(repo, "frontend", ".next", "BUILD_ID"))
	if err != nil || string(body) != "source assets\n" {
		t.Fatalf("source frontend changed: %q %v", body, err)
	}
	status := exec.Command("git", "-C", repo, "status", "--porcelain")
	status.Env = CleanGitEnviron()
	if out, err := status.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("source dirtied: %s %v", out, err)
	}
}

func TestInstallChangesRequireChangelog(t *testing.T) {
	source := repositoryScript(t, "check-changelog.sh")
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(".sparkwing", "jobs", "install.go"), filepath.Join("bin", "install-bitwing.sh")} {
		t.Run(path, func(t *testing.T) {
			repo := initRepo(t)
			if err := os.MkdirAll(filepath.Join(repo, filepath.Dir(path)), 0o755); err != nil {
				t.Fatal(err)
			}
			writeExecutable(t, filepath.Join(repo, path), "before\n")
			writeExecutable(t, filepath.Join(repo, "CHANGELOG.md"), "## [Unreleased]\n")
			gitIn(t, repo, "add", ".")
			gitIn(t, repo, "commit", "-q", "-m", "chore: fixture")
			writeExecutable(t, filepath.Join(repo, path), "after\n")
			if err := os.MkdirAll(filepath.Join(repo, "bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeExecutable(t, filepath.Join(repo, "bin", "check-changelog.sh"), string(body))
			cmd := exec.Command("bash", filepath.Join(repo, "bin", "check-changelog.sh"))
			cmd.Env = CleanGitEnviron("BASE_REF=HEAD")
			if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "[Unreleased] entry required") {
				t.Fatalf("missing install changelog passed: %v\n%s", err, out)
			}
			writeExecutable(t, filepath.Join(repo, "CHANGELOG.md"), "## [Unreleased]\n\n- Changed install.\n")
			cmd = exec.Command("bash", filepath.Join(repo, "bin", "check-changelog.sh"))
			cmd.Env = CleanGitEnviron("BASE_REF=HEAD")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("documented install failed: %v\n%s", err, out)
			}
		})
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "README.md")
	gitIn(t, dir, "commit", "-q", "-m", "chore: init")
	return dir
}

func revParse(t *testing.T, dir, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "rev-parse", ref)
	cmd.Env = CleanGitEnviron()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("rev-parse %s in %s: %v\n%s", ref, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = CleanGitEnviron(
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e.c",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e.c",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

type commandOutputError struct {
	err    error
	output string
}

func (e *commandOutputError) Error() string { return e.err.Error() + "\n" + e.output }

func repositoryScript(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "bin", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func copyInstallScripts(t *testing.T, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dst, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"current-main-root.sh", "install-bitwing.sh", "install.sh", "post-commit-install.sh", "with-install-lock.sh"} {
		body, err := os.ReadFile(repositoryScript(t, name))
		if err != nil {
			t.Fatal(err)
		}
		writeExecutable(t, filepath.Join(dst, "bin", name), string(body))
	}
	for _, name := range []string{"build-frontend.sh", "sync-vulndb.sh", "install-hooks.sh"} {
		writeExecutable(t, filepath.Join(dst, "bin", name), "#!/usr/bin/env bash\nset -euo pipefail\n")
	}
}

func waitForPath(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
}

func writeFixtureBinary(t *testing.T, repo, version string) {
	t.Helper()
	dir := filepath.Join(repo, "backend", "cmd", "bitwing")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "backend", "go.mod"), []byte("module fixture\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"" + version + "\") }\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeExecutable(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}
