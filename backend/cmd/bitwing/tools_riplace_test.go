package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/env"
)

func gitForTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = env.CleanGitEnviron("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

// A repo-root .gitignore entry like "backend/bitwing" mis-anchors when the walk
// starts in a subdirectory, silently hiding the backend/cmd/bitwing source tree.
func TestRiplaceReachesSourceDirHiddenByParentGitignore(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("ripgrep (rg) not installed")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	repo := t.TempDir()
	gitForTest(t, repo, "init", "-q", "-b", "main")

	// bug: a two-segment ignore aimed at the compiled binary; walking from
	// backend/, it used to also match the cmd/bitwing directory.
	writeFileAt(t, filepath.Join(repo, ".gitignore"), "backend/bitwing\n*.out\n")

	cmdFile := filepath.Join(repo, "backend", "cmd", "bitwing", "main.go")
	workFile := filepath.Join(repo, "backend", "internal", "work", "w.go")
	ignoredFile := filepath.Join(repo, "backend", "coverage.out")
	outsideFile := filepath.Join(repo, "frontend", "app.ts")
	for _, f := range []string{cmdFile, workFile, ignoredFile, outsideFile} {
		writeFileAt(t, f, "value: TARGET\n")
	}

	chdir(t, filepath.Join(repo, "backend"))

	c := riplaceCmd()
	c.SetArgs([]string{"-s", "TARGET", "-r", "REPLACED"})
	if err := c.Execute(); err != nil {
		t.Fatalf("riplace: %v", err)
	}

	assertContains(t, cmdFile, "REPLACED")
	assertContains(t, workFile, "REPLACED")
	assertContains(t, ignoredFile, "TARGET")
	assertContains(t, outsideFile, "TARGET")
}

func TestRiplaceOutsideGitRepoStillReplaces(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("ripgrep (rg) not installed")
	}

	dir := t.TempDir()
	// safety: so the tree is not a repository even if a parent is.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	f := filepath.Join(dir, "note.txt")
	writeFileAt(t, f, "value: TARGET\n")

	chdir(t, dir)

	c := riplaceCmd()
	c.SetArgs([]string{"-s", "TARGET", "-r", "REPLACED"})
	if err := c.Execute(); err != nil {
		t.Fatalf("riplace: %v", err)
	}
	assertContains(t, f, "REPLACED")
}

func writeFileAt(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(prev) })
}

func assertContains(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); !contains(got, want) {
		t.Fatalf("%s: want to contain %q, got %q", path, want, got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
