package jobs

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sparkwing-dev/sparkwing/sparkwingtest"
)

// The cache lands under the OS temp dir, which no t.TempDir reclaims.
func workDir(t *testing.T, dir string) {
	t.Helper()
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Cleanup(func() {
		for _, tool := range []string{"golangci-lint", "go-build-lint"} {
			_ = os.RemoveAll(toolCacheDir(tool))
		}
	})
}

func TestToolCacheDirDiffersBetweenWorktrees(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	workDir(t, first)
	a := toolCacheDir("golangci-lint")
	workDir(t, second)
	if b := toolCacheDir("golangci-lint"); a == b {
		t.Fatalf("worktrees %q and %q share cache dir %q", first, second, a)
	}
}

// Two checkouts land on the same branch name often enough that the leaf
// directory name alone cannot separate them.
func TestToolCacheDirDiffersWhenWorktreeNamesMatch(t *testing.T) {
	root := t.TempDir()
	workDir(t, filepath.Join(root, "bitwing", "sample-worktree"))
	a := toolCacheDir("golangci-lint")
	workDir(t, filepath.Join(root, "sample-guide", "sample-worktree"))
	if b := toolCacheDir("golangci-lint"); a == b {
		t.Fatalf("same-named worktrees share cache dir %q", a)
	}
}

// A cache that moved between runs would never be warm.
func TestToolCacheDirStableAcrossCalls(t *testing.T) {
	workDir(t, t.TempDir())
	first := toolCacheDir("golangci-lint")
	if second := toolCacheDir("golangci-lint"); first != second {
		t.Fatalf("cache dir moved between calls: %q then %q", first, second)
	}
	if info, err := os.Stat(first); err != nil || !info.IsDir() {
		t.Fatalf("stat cache dir %q: %v", first, err)
	}
}

// Direct helper calls use the process working directory outside a pipeline.
func TestToolCacheDirUsesCwdOutsidePipeline(t *testing.T) {
	workDir(t, "")
	dir := toolCacheDir("golangci-lint")
	if !filepath.IsAbs(dir) {
		t.Fatalf("cache dir is not absolute: %q", dir)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("stat cache dir: %v", err)
	}
}

// Three places derive this path; pinning the layout catches them
// drifting apart, which would quietly split one worktree's cache.
func TestToolCacheDirDerivationMatchesTheVerifyLayout(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sample-worktree")
	workDir(t, root)
	sum := sha256.Sum256([]byte(root))
	want := fmt.Sprintf("golangci-lint/sample-worktree-%x", sum[:6])
	got, err := filepath.Rel(filepath.Join(os.TempDir(), toolCacheRoot), toolCacheDir("golangci-lint"))
	if err != nil {
		t.Fatalf("rel: %v", err)
	}
	if filepath.ToSlash(got) != want {
		t.Fatalf("cache path = %q, want %q", got, want)
	}
}

func TestToolCacheDirKeepsHostileNamesInsideTheCacheRoot(t *testing.T) {
	workDir(t, t.TempDir())
	root := filepath.Join(os.TempDir(), toolCacheRoot)
	for _, tool := range []string{"../../escape", "..", "", "/etc/shadow", "."} {
		dir := toolCacheDir(tool)
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		rel, err := filepath.Rel(root, dir)
		if err != nil {
			t.Fatalf("tool %q: rel(%q, %q): %v", tool, root, dir, err)
		}
		if strings.HasPrefix(rel, "..") {
			t.Fatalf("tool %q escaped the cache root: %q", tool, dir)
		}
	}
}

// The per-module command has to see the environment the step hands it, or the
// lint step's scoped cache never reaches golangci-lint.
func TestForEachModuleDirPassesEnvToTheModuleCommand(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/wing\n\ngo 1.23\n")
	writeFile(t, filepath.Join(root, "sample.go"), "package sample\n")
	workDir(t, root)
	t.Setenv("GOLANGCI_LINT_CACHE", "inherited-cache")

	env := map[string]string{"GOLANGCI_LINT_CACHE": filepath.Join(root, "cache")}
	if err := forEachModuleDir(commandCtx, "probe",
		`test "$GOLANGCI_LINT_CACHE" = "`+env["GOLANGCI_LINT_CACHE"]+`"`, env); err != nil {
		t.Fatalf("module command did not see the environment: %v", err)
	}
	if err := forEachModuleDir(commandCtx, "probe",
		`test "$GOLANGCI_LINT_CACHE" = "inherited-cache"`, nil); err != nil {
		t.Fatalf("a nil environment must leave the command's environment alone: %v", err)
	}
}
