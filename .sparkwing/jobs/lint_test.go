package jobs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sparkwing-dev/sparkwing/sparkwingtest"

	"github.com/sparkwing-dev/sparkwing/sparkwing"
)

// The explicit linter config keeps the negative control off golangci-lint's shifting defaults.
func lintFixtureRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		// safety: a skipped test is visible in the run output; a gate that passed without its linter is not.
		t.Skip("golangci-lint not available")
	}
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, filepath.Join(root, "go.mod"), "module fixture/lint\n\ngo 1.25\n")
	writeFile(t, filepath.Join(root, ".golangci.yml"),
		"version: \"2\"\nissues:\n  new-from-merge-base: origin/main\nlinters:\n  default: none\n  enable:\n    - errcheck\n")
	writeFile(t, filepath.Join(root, "clean.go"),
		"package lintfixture\n\nfunc Clean() int { return 1 }\n")
	lintGit(t, root, "add", "-A")
	lintGit(t, root, "commit", "-q", "-m", "base")
	lintGit(t, root, "branch", "-M", "main")
	upstream := t.TempDir()
	lintGit(t, root, "clone", "--bare", root, upstream)
	clone := t.TempDir()
	lintGit(t, root, "clone", "--no-hardlinks", upstream, clone)
	root = clone
	workDir(t, root)
	return root
}

func lintGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	base := []string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}
	out, err := exec.Command("git", append(base, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestLintStepRefusesANewViolation(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := lintFixtureRepo(t)
	ctx := commandCtx

	if err := lintAllModules(ctx); err != nil {
		t.Fatalf("clean fixture must pass lint: %v", err)
	}

	violation := filepath.Join(root, "negative_control.go")
	writeFile(t, violation, "package lintfixture\n\nimport \"os\"\n\nfunc Unchecked() {\n\tos.Remove(\"/nonexistent\")\n}\n")

	err := lintAllModules(ctx)
	if err == nil {
		t.Fatal("lint accepted an unchecked error return")
	}
	if !strings.Contains(err.Error(), "found issues") {
		t.Errorf("lint failed, but not as a finding: %v", err)
	}
	if !strings.Contains(err.Error(), "negative_control.go") {
		t.Errorf("lint did not name the offending file: %v", err)
	}

	if err := os.Remove(violation); err != nil {
		t.Fatal(err)
	}
	if err := lintAllModules(ctx); err != nil {
		t.Fatalf("removing the violation must clear the gate: %v", err)
	}
}

func TestLintStepDoesNotUseTheConcurrentTestCache(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := lintFixtureRepo(t)
	poisoned := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(poisoned, []byte("not a Go build cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOCACHE", poisoned)
	first := lintEnvironment()["GOCACHE"]
	second := lintEnvironment()["GOCACHE"]
	if first == "" || first == poisoned {
		t.Fatalf("lint GOCACHE = %q, want a private cache instead of inherited %q", first, poisoned)
	}
	if first != second {
		t.Fatalf("lint GOCACHE moved between calls: %q then %q", first, second)
	}
	if err := lintAllModules(commandCtx); err != nil {
		t.Fatalf("clean fixture failed through an unusable inherited GOCACHE: %v", err)
	}
	if got := sparkwing.WorkDir(); got != root {
		t.Fatalf("lint moved work dir to %q, want %q", got, root)
	}
}

// A linter that never ran must fail the gate without being reported as a finding.
func TestLintSeparatesCouldNotRunFromFoundIssues(t *testing.T) {
	issues := &sparkwing.ExecError{Command: "golangci-lint", ExitCode: lintIssuesExitCode}
	if !lintReachedAVerdict(issues) {
		t.Error("exit 1 is golangci-lint reporting issues, not a failure to run")
	}

	for _, unrun := range []*sparkwing.ExecError{
		{Command: "golangci-lint", ExitCode: 3},
		{Command: "golangci-lint", ExitCode: sparkwing.ExitNotStarted},
		{Command: "golangci-lint", ExitCode: -1, Terminated: "signal"},
		{Command: "golangci-lint", ExitCode: lintIssuesExitCode, Terminated: "cancellation"},
	} {
		if lintReachedAVerdict(unrun) {
			t.Errorf("exit %d (terminated %q) is not a verdict on the code", unrun.ExitCode, unrun.Terminated)
		}
	}

	verdict := lintVerdict(nil, []string{"backend: crashed"})
	if verdict == nil {
		t.Fatal("a linter that could not run must still fail the gate")
	}
	if !strings.Contains(verdict.Error(), "could not run") {
		t.Errorf("could-not-run must say so: %v", verdict)
	}
	if strings.Contains(verdict.Error(), "found issues") {
		t.Errorf("could-not-run must not read as a finding: %v", verdict)
	}

	both := lintVerdict([]string{"backend: issues"}, []string{".sparkwing: crashed"})
	if !strings.Contains(both.Error(), "could not run") || !strings.Contains(both.Error(), ".sparkwing") {
		t.Errorf("mixed verdict lost the could-not-run module: %v", both)
	}
	if !strings.Contains(both.Error(), "backend") {
		t.Errorf("mixed verdict lost the module with findings: %v", both)
	}

	if err := lintVerdict(nil, nil); err != nil {
		t.Errorf("no findings and no failures must pass: %v", err)
	}
}

// Pinned: the flag is the whole reason a second gate on this machine does not red the first.
func TestLintWaitsForTheParallelRunnerLockInsteadOfFailing(t *testing.T) {
	if !strings.Contains(lintCmd, "--allow-serial-runners") {
		t.Fatalf("lint must wait for the machine-wide runner lock: %q", lintCmd)
	}
}

func TestLintFallsBackWithoutARef(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := lintFixtureRepo(t)
	lintGit(t, root, "remote", "remove", "origin")
	lintGit(t, root, "checkout", "--detach")
	if err := lintAllModules(commandCtx); err != nil {
		t.Fatalf("clean checkout without origin must pass full-scope lint: %v", err)
	}
	writeFile(t, filepath.Join(root, "standing.go"), "package lintfixture\nimport \"os\"\nfunc Standing() { os.Remove(\"/nonexistent\") }\n")
	lintGit(t, root, "add", "-A")
	lintGit(t, root, "commit", "-q", "-m", "standing violation")
	writeFile(t, filepath.Join(root, "new.go"), "package lintfixture\nimport \"os\"\nfunc New() { os.Remove(\"/nonexistent\") }\n")
	err := lintAllModules(commandCtx)
	if err == nil || !strings.Contains(err.Error(), "found issues") || !strings.Contains(err.Error(), "standing.go") || !strings.Contains(err.Error(), "new.go") {
		t.Fatalf("full-scope lint must fail on both standing and new findings: %v", err)
	}
	t.Logf("full-scope verdict: %v", err)
}

func TestLintFiltersWithAncestryAndFallsBackWhenShallow(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := lintFixtureRepo(t)
	writeFile(t, filepath.Join(root, "standing.go"), "package lintfixture\nimport \"os\"\nfunc Standing() { os.Remove(\"/nonexistent\") }\n")
	lintGit(t, root, "add", "-A")
	lintGit(t, root, "commit", "-q", "-m", "standing violation")
	lintGit(t, root, "push", "origin", "main")
	lintGit(t, root, "fetch", "origin")
	lintGit(t, root, "checkout", "-b", "feature")
	writeFile(t, filepath.Join(root, "clean.go"), "package lintfixture\nfunc Clean() int { return 2 }\n")
	lintGit(t, root, "commit", "-qam", "clean change")
	if err := lintAllModules(commandCtx); err != nil {
		t.Fatalf("available merge base must filter standing debt: %v", err)
	}
	shallow := t.TempDir()
	lintGit(t, root, "clone", "--branch", "feature", "--depth=1", "file://"+root, shallow)
	lintGit(t, shallow, "fetch", "--depth=1", "origin", "main:refs/remotes/origin/main")
	lintGit(t, shallow, "checkout", "--detach")
	workDir(t, shallow)
	if got := lintGit(t, shallow, "rev-parse", "--is-shallow-repository"); got != "true" {
		t.Fatalf("fixture is not shallow: %s", got)
	}
	lintGit(t, shallow, "rev-parse", "--verify", "origin/main^{commit}")
	if out, err := exec.Command("git", "-C", shallow, "merge-base", "HEAD", "origin/main").CombinedOutput(); err == nil {
		t.Fatalf("fixture unexpectedly has a merge base: %s", out)
	} else {
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 1 {
			t.Fatalf("missing ancestry must return Git exit 1: %v: %s", err, out)
		}
	}
	if baseline, err := resolveLintBaseline(commandCtx); err != nil || baseline != "" {
		t.Fatalf("missing ancestry must select full-scope lint: baseline %q, error %v", baseline, err)
	}
	err := lintAllModules(commandCtx)
	if err == nil || !strings.Contains(err.Error(), "found issues") || !strings.Contains(err.Error(), "standing.go") {
		t.Fatalf("shallow checkout must fail full-scope lint on standing debt: %v", err)
	}
	t.Logf("full-scope verdict: %v", err)
}

func TestLintBaselinePreservesExecutionFailures(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := lintFixtureRepo(t)
	cancelled, cancel := context.WithCancel(commandCtx)
	cancel()
	expired, cancel := context.WithDeadline(commandCtx, time.Unix(0, 0))
	defer cancel()
	for _, ctx := range []context.Context{cancelled, expired, commandCtx} {
		if ctx.Err() == nil {
			workDir(t, t.TempDir())
		}
		_, err := resolveLintBaseline(ctx)
		if err == nil {
			t.Fatalf("cancellation or non-repository must fail, workdir %s: %v", root, ctx.Err())
		}
		var ee *sparkwing.ExecError
		if !errors.As(err, &ee) || ee.ExitCode == 1 {
			t.Fatalf("unexpected execution error must be preserved: %v", err)
		}
	}
}

func TestLintConfigJudgesTheChangeAndNotTheWholeTree(t *testing.T) {
	cfg, err := os.ReadFile(filepath.Join("..", "..", ".golangci.yml"))
	if err != nil {
		t.Fatalf("read .golangci.yml: %v", err)
	}
	if !strings.Contains(string(cfg), "new-from-merge-base: origin/main") {
		t.Error(".golangci.yml must baseline findings to the merge base with origin/main")
	}
	for _, help := range []string{(PreCommit{}).Help(), (PrePush{}).Help()} {
		if !strings.Contains(help, "origin/main's merge base") || !strings.Contains(help, "full-scope lint") {
			t.Errorf("gate help must describe both lint scopes: %s", help)
		}
	}
}
