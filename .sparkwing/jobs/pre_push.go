package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sparkwing-dev/sparkwing/sparkwing"
)

// PrePush runs release-boundary verification. Assumes golangci-lint and
// shellcheck on PATH.
type PrePush struct{ sparkwing.Base }

func (PrePush) ShortHelp() string {
	return "Release-boundary verification: Go modules, dashboard typecheck + shell scripts"
}

func (PrePush) Help() string {
	return "Explicit release-boundary verification. Each check runs as its own Work step. " +
		"Per-module Go checks (golangci-lint, `go test -race`, govulncheck, " +
		"tidy) iterate every committed go.mod. Repo-level: no `replace` " +
		"lines, no committed go.work / go.work.sum, sparkwing-ecosystem " +
		"version policy, shellcheck on tracked scripts, the frontend's " +
		"dependency-free unit tests. Dependency staleness is reported by the " +
		"version-staleness pipeline instead, not gated here. Pinned Node and pnpm " +
		"and frozen dashboard dependencies are installed before frontend checks. Bitwing's explicit " +
		"review handoff defers test-race to merge; ordinary and merge/release " +
		"pushes run it unless this exact clean revision already passed. " +
		"Lint uses origin/main's merge base when available, otherwise reports and runs full-scope lint."
}

func (PrePush) Examples() []sparkwing.Example {
	return []sparkwing.Example{
		{Comment: "Manually invoke the pre-push gate", Command: "sparkwing run pre-push"},
	}
}

func (p *PrePush) Plan(_ context.Context, plan *sparkwing.Plan, _ sparkwing.NoInputs, rc sparkwing.RunContext) error {
	sparkwing.Job(plan, rc.Pipeline, p).Cache(
		sparkwing.Dir(frontendToolRelativeDir(), sparkwing.KeyFromFile("frontend/pnpm-lock.yaml")),
	)
	return nil
}

// Every step is ContinueOnError so a fast failure cannot SIGKILL the expensive
// steps still running; the gate still fails if any step did.
func (p *PrePush) Work(w *sparkwing.Work) (*sparkwing.WorkStep, error) {
	sparkwing.Step(w, "no-replace", checkNoReplaceDirectivesInCommittedGoMods).ContinueOnError()
	sparkwing.Step(w, "no-go-work", checkNoCommittedGoWorkFiles).ContinueOnError()
	sparkwing.Step(w, "tidy", tidyAllModules).ContinueOnError()
	sparkwing.Step(w, "version-policy", checkVersionPolicy).ContinueOnError()
	sparkwing.Step(w, "golangci-lint", lintAllModules).ContinueOnError()
	frontendStep := sparkwing.Step(w, "frontend-install", prepareFrontend).ContinueOnError()
	sparkwing.Step(w, "test-race", testRaceAllModules).Needs(frontendStep).ContinueOnError().SkipIf(skipRaceForGate)
	sparkwing.Step(w, "govulncheck", govulncheckAllModules).ContinueOnError()
	sparkwing.Step(w, "shellcheck", runShellcheck).ContinueOnError()
	sparkwing.Step(w, "frontend-test", runFrontendTests).Needs(frontendStep).ContinueOnError()
	sparkwing.Step(w, "frontend-typecheck", runFrontendTypecheck).Needs(frontendStep).ContinueOnError()
	return nil, nil
}

func allModuleDirs(ctx context.Context) ([]string, error) {
	mods, err := findGoModFiles(ctx, sparkwing.WorkDir())
	if err != nil {
		return nil, err
	}
	dirs := make([]string, 0, len(mods))
	for _, m := range mods {
		dirs = append(dirs, filepath.Dir(m))
	}
	return dirs, nil
}

func tidyAllModules(ctx context.Context) error {
	dirs, err := allModuleDirs(ctx)
	if err != nil {
		return err
	}
	var dirty []string
	for _, dir := range dirs {
		rel, _ := filepath.Rel(sparkwing.WorkDir(), dir)
		if rel == "" {
			rel = "."
		}
		// hack: diff output rather than `git diff --quiet`: under sparkwing.Bash
		// that exit code has come back non-zero on a clean tree.
		cmd := fmt.Sprintf(
			`go -C %q mod tidy 2>/dev/null || true; git diff --no-color -- %q %q`,
			rel, filepath.Join(rel, "go.mod"), filepath.Join(rel, "go.sum"),
		)
		out, _ := sparkwing.Bash(ctx, cmd).String()
		if strings.TrimSpace(out) != "" {
			dirty = append(dirty, rel)
		}
	}
	if len(dirty) > 0 {
		return fmt.Errorf("`go mod tidy` produced a diff in %d module(s); run it locally and commit:\n    %s",
			len(dirty), strings.Join(dirty, "\n    "))
	}
	return nil
}

// The only golangci-lint exit code meaning the linters reached a verdict.
const lintIssuesExitCode = 1

const lintBaselineRef = "origin/main"

// --allow-serial-runners waits on golangci-lint's machine-wide runner lock
// instead of exiting 3, which no author could edit away.
const lintCmd = "golangci-lint run --allow-serial-runners"

// The cache is per worktree: golangci-lint keys findings on file content, so a
// sibling worktree with identical bytes wins the shared entry and the gate then
// reports a path in that worktree, or in one already deleted.
func lintAllModules(ctx context.Context) error {
	return withGateLock("golangci-lint", func() error {
		dirs, err := allModuleDirs(ctx)
		if err != nil {
			return err
		}
		baseline, err := resolveLintBaseline(ctx)
		if err != nil {
			return err
		}
		cmd := lintCmd
		if baseline == "" {
			sparkwing.Info(ctx, "golangci-lint: %s or its merge base with HEAD is unavailable; running full-scope lint", lintBaselineRef)
			cmd += " --new-from-merge-base="
		}
		env := lintEnvironment()
		var findings, unrun []string
		for _, dir := range dirs {
			rel, _ := filepath.Rel(sparkwing.WorkDir(), dir)
			if rel == "" {
				rel = "."
			}
			if empty, err := moduleHasNoPackages(ctx, rel); err == nil && empty {
				continue
			}
			_, err := sparkwing.Bash(ctx, fmt.Sprintf(`cd %q && %s ./...`, rel, cmd)).EnvMap(env).Run()
			switch {
			case err == nil:
			case lintReachedAVerdict(err):
				findings = append(findings, fmt.Sprintf("%s:\n%s", rel, lintOutput(err)))
			default:
				unrun = append(unrun, fmt.Sprintf("%s: %v", rel, err))
			}
		}
		return lintVerdict(findings, unrun)
	})
}

// Concurrent race compilation must not mutate the linter's Go build cache.
func lintEnvironment() map[string]string {
	return map[string]string{
		"GOLANGCI_LINT_CACHE": toolCacheDir("golangci-lint"),
		"GOCACHE":             toolCacheDir("go-build-lint"),
	}
}

func resolveLintBaseline(ctx context.Context) (string, error) {
	out, err := sparkwing.Bash(ctx, `git rev-parse --verify --quiet "$LINT_BASELINE_REF^{commit}" && git merge-base HEAD "$LINT_BASELINE_REF" >/dev/null`).
		Env("LINT_BASELINE_REF", lintBaselineRef).
		String()
	if err != nil {
		var ee *sparkwing.ExecError
		if errors.As(err, &ee) && ee.Terminated == "" && ee.ExitCode == 1 {
			return "", nil
		}
		return "", fmt.Errorf("resolve golangci-lint baseline: %w", err)
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		return "", errors.New("resolve golangci-lint baseline: git returned no commit")
	}
	if len(sha) > 12 {
		sha = sha[:12]
	}
	return sha, nil
}

func lintReachedAVerdict(err error) bool {
	var ee *sparkwing.ExecError
	return errors.As(err, &ee) && ee.Terminated == "" && ee.ExitCode == lintIssuesExitCode
}

// ExecError.Error() drops stdout whenever stderr is non-empty, which on a run
// that both warns and finds something names no finding at all.
func lintOutput(err error) string {
	var ee *sparkwing.ExecError
	if !errors.As(err, &ee) {
		return err.Error()
	}
	parts := make([]string, 0, 2)
	for _, s := range []string{ee.Stdout, ee.Stderr} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return err.Error()
	}
	return strings.Join(parts, "\n")
}

func lintVerdict(findings, unrun []string) error {
	if len(unrun) > 0 {
		msg := fmt.Sprintf("golangci-lint could not run in %d module(s), so it has asserted nothing about the code:\n  - %s",
			len(unrun), strings.Join(unrun, "\n  - "))
		if len(findings) > 0 {
			msg += fmt.Sprintf("\nit did report issues in %d other module(s):\n  - %s",
				len(findings), strings.Join(findings, "\n  - "))
		}
		return errors.New(msg)
	}
	if len(findings) > 0 {
		return fmt.Errorf("golangci-lint found issues in %d module(s):\n  - %s",
			len(findings), strings.Join(findings, "\n  - "))
	}
	return nil
}

// internal/work under -race exceeds go test's default 10-minute ceiling on a
// loaded host, panicking the whole gate mid-test.
const goTestRaceTimeout = 30 * time.Minute

// -race skips cmd/bitwing, whose ~1,850 serial DB- and subprocess-bound tests
// dominate the gate while wiring concurrency internal/ already covers.
var raceModuleCmd = fmt.Sprintf(
	`pkgs=$(go list ./... | grep -vE '/cmd/bitwing($|/)'); if [ -n "$pkgs" ]; then go test -race -p 2 -timeout %s $pkgs; fi`,
	goTestRaceTimeout,
)

func testRaceAllModules(ctx context.Context) error {
	sha, clean := headSHAIfClean(ctx)
	err := withGateLock("test-race", func() error {
		const plainCmd = `pkgs=$(go list ./... | grep -E '/cmd/bitwing($|/)'); if [ -n "$pkgs" ]; then go test $pkgs; fi`
		if err := forEachModuleDir(ctx, "go test -race", raceModuleCmd, nil); err != nil {
			return err
		}
		return forEachModuleDir(ctx, "go test cmd (plain)", plainCmd, nil)
	})
	if err == nil && clean {
		// safety: re-read HEAD so a commit landed mid-run cannot claim this pass.
		if after, stillClean := headSHAIfClean(ctx); stillClean && after == sha {
			recordRacePassed(sha)
		}
	}
	return err
}

// Guards toolchain/host drift; the skip only ever fires for an identical tree.
const raceMarkerTTL = 7 * 24 * time.Hour

// Per-machine: a race pass proves nothing about another host.
func raceMarkerPath(sha string) string {
	return filepath.Join(os.TempDir(), "bitwing-race-passed-"+sha)
}

func recordRacePassed(sha string) {
	if sha == "" {
		return
	}
	_ = os.WriteFile(raceMarkerPath(sha), nil, 0o644)
}

func racePassedRecently(sha string) bool {
	if sha == "" {
		return false
	}
	fi, err := os.Stat(raceMarkerPath(sha))
	return err == nil && time.Since(fi.ModTime()) < raceMarkerTTL
}

// SHA equality is the fast-forward proof: a squash merge, or a replay after
// origin advanced, mints a new SHA and re-runs -race.
func raceAlreadyPassedForHead(ctx context.Context) bool {
	sha, clean := headSHAIfClean(ctx)
	return clean && racePassedRecently(sha)
}

const reviewHandoffBoundary = "review-handoff"

func skipRaceForGate(ctx context.Context) bool {
	deferToMerge, reason := raceSkipDecision(
		os.Getenv("BITWING_GATE_BOUNDARY"),
		raceAlreadyPassedForHead(ctx),
	)
	if deferToMerge {
		sparkwing.Info(ctx, "%s", reason)
	}
	return deferToMerge
}

func raceSkipDecision(boundary string, exactRevisionPassed bool) (bool, string) {
	if boundary == reviewHandoffBoundary {
		return true, "test-race deferred at review handoff; the full race suite remains required at merge"
	}
	if exactRevisionPassed {
		return true, "test-race reused from a recent pass of this exact clean revision"
	}
	return false, ""
}

// False on a dirty tree: the gate validated content that is not the commit, so
// no pass may be recorded for that SHA.
func headSHAIfClean(ctx context.Context) (string, bool) {
	sha, err := sparkwing.Bash(ctx, "git rev-parse HEAD").String()
	if err != nil {
		return "", false
	}
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return "", false
	}
	status, err := sparkwing.Bash(ctx, "git status --porcelain").String()
	if err != nil || strings.TrimSpace(status) != "" {
		return "", false
	}
	return sha, true
}

// Multiple slots, because one global lock let a slow gate freeze all shipping.
func withGateLock(step string, fn func() error) error {
	return withGateSlots(step, gateConcurrency(), fn)
}

func gateConcurrency() int {
	if v := os.Getenv("BITWING_GATE_SLOTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	n := runtime.NumCPU() / 4
	if n < 2 {
		n = 2
	}
	if n > 4 {
		n = 4
	}
	return n
}

func withGateSlots(step string, slots int, fn func() error) error {
	if slots < 1 {
		slots = 1
	}
	for i := 0; i < slots; i++ {
		f, err := openGateSlot(step, i)
		if err != nil {
			continue
		}
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			defer f.Close()
			defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()
			return fn()
		}
		_ = f.Close()
	}
	f, err := openGateSlot(step, os.Getpid()%slots)
	if err != nil {
		return fn()
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fn()
	}
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()
	return fn()
}

func openGateSlot(step string, i int) (*os.File, error) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("bitwing-pre-push-%s.%d.lock", step, i))
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
}

func forEachModuleDir(ctx context.Context, label, cmd string, env map[string]string) error {
	dirs, err := allModuleDirs(ctx)
	if err != nil {
		return err
	}
	var failures []string
	for _, dir := range dirs {
		rel, _ := filepath.Rel(sparkwing.WorkDir(), dir)
		if rel == "" {
			rel = "."
		}
		if empty, err := moduleHasNoPackages(ctx, rel); err == nil && empty {
			continue
		}
		if _, err := sparkwing.Bash(ctx, fmt.Sprintf(`cd %q && %s`, rel, cmd)).EnvMap(env).Run(); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", rel, err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s failed in %d module(s):\n  - %s",
			label, len(failures), strings.Join(failures, "\n  - "))
	}
	return nil
}

func moduleHasNoPackages(ctx context.Context, dir string) (bool, error) {
	return moduleHasNoPackagesWithEnv(ctx, dir, nil)
}

func moduleHasNoPackagesWithEnv(ctx context.Context, dir string, env map[string]string) (bool, error) {
	command := sparkwing.Bash(ctx, fmt.Sprintf(`cd %q && go list ./... 2>&1 || true`, dir))
	if len(env) > 0 {
		command = command.EnvMap(env)
	}
	out, err := command.String()
	if err != nil {
		return false, err
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return true, nil
	}
	if strings.Contains(out, "matched no packages") {
		return true, nil
	}
	return false, nil
}

func checkVersionPolicy(ctx context.Context) error {
	return CheckVersionPolicy(ctx, sparkwing.WorkDir())
}

func runFrontendTests(ctx context.Context) error {
	root := sparkwing.WorkDir()
	if root == "" {
		var err error
		root, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	tests, err := filepath.Glob(filepath.Join(root, "frontend", "lib", "*.test.ts"))
	if err != nil {
		return err
	}
	if len(tests) == 0 {
		return nil
	}
	_, err = sparkwing.Bash(ctx, `cd frontend && node --test lib/*.test.ts`).Env("PATH", frontendPath()).Run()
	return err
}

func runShellcheck(ctx context.Context) error {
	if _, err := sparkwing.Bash(ctx, "test -x bin/check-shell.sh").Run(); err == nil {
		_, err := sparkwing.Bash(ctx, "bash bin/check-shell.sh").Run()
		return err
	}
	_, err := sparkwing.Bash(
		ctx,
		`files=$(git ls-files '*.sh'); [ -z "$files" ] && exit 0; shellcheck --severity=warning --shell=bash $files`,
	).Run()
	return err
}

func checkNoReplaceDirectivesInCommittedGoMods(ctx context.Context) error {
	out, err := sparkwing.Bash(
		ctx,
		`git ls-files '*go.mod' | xargs -I {} grep -lE '^replace ' {} 2>/dev/null || true`,
	).String()
	if err != nil {
		return fmt.Errorf("scan go.mod files: %w", err)
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return nil
	}
	files := strings.Split(out, "\n")
	return fmt.Errorf(
		"refusing to push: %d committed go.mod file(s) contain `replace` lines (remove the replace and pin a released tag):\n    %s",
		len(files), strings.Join(files, "\n    "),
	)
}

func checkNoCommittedGoWorkFiles(ctx context.Context) error {
	out, err := sparkwing.Bash(
		ctx,
		`git ls-files | grep -E '(^|/)go\.work(\.sum)?$' || true`,
	).String()
	if err != nil {
		return fmt.Errorf("scan go.work files: %w", err)
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return nil
	}
	files := strings.Split(out, "\n")
	return fmt.Errorf(
		"refusing to push: %d committed go.work file(s) (remove + add to .gitignore):\n    %s",
		len(files), strings.Join(files, "\n    "),
	)
}

func init() {
	sparkwing.Register("PrePush", func() sparkwing.Pipeline[sparkwing.NoInputs] { return &PrePush{} })
}
