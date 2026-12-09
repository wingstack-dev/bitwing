package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"
)

// ProblemKind classifies a version complaint by who can clear it. Only a
// PolicyBreach may fail a gate, because only a PolicyBreach is answerable by
// the change being pushed.
type ProblemKind int

const (
	// PolicyBreach is cleared by editing the repo: a pin above the module's
	// major-version cap, or a replace pointing at a path that does not exist.
	PolicyBreach ProblemKind = iota
	// Staleness is clocked by something outside the repo, so no push can clear it.
	Staleness
	// Unresolved means the check could not run: the proxy or git did not answer.
	Unresolved
)

func (k ProblemKind) String() string {
	switch k {
	case PolicyBreach:
		return "policy"
	case Staleness:
		return "stale"
	default:
		return "unresolved"
	}
}

// VersionProblem is one complaint about one watched dependency in one go.mod.
type VersionProblem struct {
	// ModFile is relative to the repo root.
	ModFile string
	Module  string
	Detail  string
	Kind    ProblemKind
}

func (p VersionProblem) String() string { return p.ModFile + ": " + p.Detail }

// CheckVersionPolicy fails when a committed go.mod breaches version policy in a
// way the developer can clear by editing the repo, and returns nil otherwise.
// It makes no network calls, so a slow or unreachable proxy can never turn it
// red; freshness is CheckVersionsFreshness's job.
func CheckVersionPolicy(ctx context.Context, repoRoot string) error {
	problems, err := collectVersionProblems(ctx, repoRoot, false)
	if err != nil {
		return err
	}
	var breaches []string
	for _, p := range problems {
		if p.Kind == PolicyBreach {
			breaches = append(breaches, p.String())
		}
	}
	if len(breaches) > 0 {
		return fmt.Errorf("version policy:\n  - %s", strings.Join(breaches, "\n  - "))
	}
	return nil
}

// CheckVersionsFreshness reports every version problem across every committed
// go.mod under repoRoot, including the network-clocked ones. The returned error
// is reserved for a scan that could not complete at all; a dependency merely
// being behind is a problem in the slice, not an error.
func CheckVersionsFreshness(ctx context.Context, repoRoot string) ([]VersionProblem, error) {
	return collectVersionProblems(ctx, repoRoot, true)
}

func collectVersionProblems(ctx context.Context, repoRoot string, remote bool) ([]VersionProblem, error) {
	mods, err := findGoModFiles(ctx, repoRoot)
	if err != nil {
		return nil, fmt.Errorf("scan go.mod files: %w", err)
	}
	var problems []VersionProblem
	for _, modPath := range mods {
		bs, err := os.ReadFile(modPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", modPath, err)
		}
		f, err := modfile.Parse(modPath, bs, nil)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", modPath, err)
		}
		relMod, _ := filepath.Rel(repoRoot, modPath)
		for _, req := range f.Require {
			if !isWatchedModule(req.Mod.Path) {
				continue
			}
			replace := findReplaceFor(f, req.Mod.Path)
			switch {
			case replace == nil:
				problems = append(problems, checkPin(ctx, req.Mod.Path, req.Mod.Version, relMod, modPath, remote)...)
			case !isLocalReplace(replace):
				problems = append(problems, checkPin(ctx, replace.New.Path, replace.New.Version, relMod, modPath, remote)...)
			default:
				problems = append(problems, checkLocalReplace(ctx, req.Mod.Path, replace.New.Path, relMod, modPath, remote)...)
			}
		}
	}
	return problems, nil
}

func checkPin(ctx context.Context, modulePath, pinned, relMod, modPath string, remote bool) []VersionProblem {
	if detail := pinPolicyBreach(modulePath, pinned); detail != "" {
		return []VersionProblem{{ModFile: relMod, Module: modulePath, Detail: detail, Kind: PolicyBreach}}
	}
	if !remote {
		return nil
	}
	latest, err := latestReleasedVersion(ctx, modulePath, modPath)
	kind, detail := pinFreshness(modulePath, pinned, latest, err)
	if detail == "" {
		return nil
	}
	return []VersionProblem{{ModFile: relMod, Module: modulePath, Detail: detail, Kind: kind}}
}

func checkLocalReplace(ctx context.Context, modulePath, target, relMod, modPath string, remote bool) []VersionProblem {
	localPath, err := resolveLocalReplacePath(target, modPath)
	if err != nil {
		return []VersionProblem{{
			ModFile: relMod, Module: modulePath, Kind: PolicyBreach,
			Detail: fmt.Sprintf("replace -> %s: %v", target, err),
		}}
	}
	if !remote {
		return nil
	}
	behind, behindBy, err := localBehindRemote(ctx, localPath)
	if err != nil {
		return []VersionProblem{{
			ModFile: relMod, Module: modulePath, Kind: Unresolved,
			Detail: fmt.Sprintf("replace -> %s: %v", localPath, err),
		}}
	}
	if !behind {
		return nil
	}
	return []VersionProblem{{
		ModFile: relMod, Module: modulePath, Kind: Staleness,
		Detail: fmt.Sprintf("%s replace -> %s is %d commits behind origin/main (pull or stop iterating)",
			modulePath, localPath, behindBy),
	}}
}

// watchedModulePrefixes scopes the check to the sparkwing ecosystem; anything
// else, third-party deps included, is skipped.
var watchedModulePrefixes = []string{
	"github.com/sparkwing-dev/sparkwing",
	"github.com/sparkwing-dev/sparks-core",
}

// maxAllowedMajor caps a watched module's semver major; absent means uncapped.
// The SDK stays below v1.0.0, but the proxy carries v1.0.0+ tags pushed by
// mistake whose cache cannot be undone, so those must never count as "latest".
var maxAllowedMajor = map[string]int{
	"github.com/sparkwing-dev/sparkwing":           0,
	"github.com/sparkwing-dev/sparkwing/sparkwing": 0,
}

func isWatchedModule(path string) bool {
	for _, p := range watchedModulePrefixes {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// majorCapFor returns -1 when modulePath has no cap.
func majorCapFor(modulePath string) int {
	if maxMajor, ok := maxAllowedMajor[modulePath]; ok {
		return maxMajor
	}
	return -1
}

// findGoModFiles skips gitignored paths so throwaway modules, which are not
// part of what a push ships, cannot fail the gate.
func findGoModFiles(ctx context.Context, root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || name == "node_modules" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if name == "go.mod" {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return excludeGitIgnored(ctx, root, out), nil
}

// excludeGitIgnored drops the paths git considers ignored, keeping every path
// when git cannot answer at all.
func excludeGitIgnored(ctx context.Context, root string, paths []string) []string {
	if len(paths) == 0 {
		return paths
	}
	ignored := gitIgnoredPaths(ctx, root, paths)
	if ignored == nil {
		return paths
	}
	kept := make([]string, 0, len(paths))
	for _, p := range paths {
		if !ignored[p] {
			kept = append(kept, p)
		}
	}
	return kept
}

// gitIgnoredPaths returns nil, rather than an empty map, when git cannot
// answer, so callers can tell "none ignored" from "no verdict".
func gitIgnoredPaths(ctx context.Context, root string, paths []string) map[string]bool {
	rels := make([]string, len(paths))
	for i, p := range paths {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		rels[i] = rel
	}
	cmd := exec.CommandContext(ctx, "git", "-C", root, "check-ignore", "--stdin")
	cmd.Stdin = strings.NewReader(strings.Join(rels, "\n") + "\n")
	stdout, err := cmd.Output()
	if err != nil {
		// hack: check-ignore exits 1 when nothing matched, which is an answer.
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return map[string]bool{}
		}
		return nil
	}
	printed := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(stdout)), "\n") {
		if line != "" {
			printed[line] = true
		}
	}
	ignored := map[string]bool{}
	for i, rel := range rels {
		if printed[rel] {
			ignored[paths[i]] = true
		}
	}
	return ignored
}

func findReplaceFor(f *modfile.File, modulePath string) *modfile.Replace {
	for _, r := range f.Replace {
		if r.Old.Path == modulePath {
			return r
		}
	}
	return nil
}

func isLocalReplace(r *modfile.Replace) bool {
	p := r.New.Path
	return strings.HasPrefix(p, ".") || strings.HasPrefix(p, "/")
}

func resolveLocalReplacePath(target, modPath string) (string, error) {
	dir := filepath.Dir(modPath)
	abs, err := filepath.Abs(filepath.Join(dir, target))
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(abs); err != nil {
		return "", fmt.Errorf("path does not exist: %w", err)
	}
	return abs, nil
}

// A checkout without origin/main may use another remote or default branch.
func localBehindRemote(ctx context.Context, localPath string) (bool, int, error) {
	root, err := gitCheckoutRoot(ctx, localPath)
	if err != nil {
		return false, 0, err
	}
	if root == "" {
		return false, 0, nil
	}
	remotes, err := captureGit(ctx, root, "remote")
	if err != nil {
		return false, 0, fmt.Errorf("list remotes: %w", err)
	}
	hasOrigin := false
	for _, remote := range strings.Fields(remotes) {
		if remote == "origin" {
			hasOrigin = true
		}
	}
	if !hasOrigin {
		return false, 0, nil
	}
	if fetchErr := runGit(ctx, root, "fetch", "--quiet", "origin", "refs/heads/main"); fetchErr != nil {
		if heads, err := captureGit(ctx, root, "ls-remote", "--heads", "origin", "refs/heads/main"); err == nil {
			found := false
			for _, line := range strings.Split(heads, "\n") {
				fields := strings.Fields(line)
				if len(fields) == 2 && fields[1] == "refs/heads/main" {
					found = true
				}
			}
			if !found {
				return false, 0, nil
			}
		}
		return false, 0, fmt.Errorf("fetch origin main: %w", fetchErr)
	}
	if err := runGit(ctx, root, "rev-parse", "--verify", "--quiet", "origin/main"); err != nil {
		return false, 0, fmt.Errorf("fetched origin main but origin/main does not resolve: %w", err)
	}
	out, err := captureGit(ctx, root, "rev-list", "--count", "HEAD..origin/main")
	if err != nil {
		return false, 0, fmt.Errorf("rev-list HEAD..origin/main: %w", err)
	}
	n := 0
	if s := strings.TrimSpace(out); s != "" {
		_, _ = fmt.Sscanf(s, "%d", &n)
	}
	return n > 0, n, nil
}

func gitCheckoutRoot(ctx context.Context, dir string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel")
	// safety: classify Git diagnostics consistently across locales.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 128 {
			message := strings.TrimSpace(string(exit.Stderr))
			if message == "fatal: this operation must be run in a work tree" {
				return "", nil
			}
			if strings.HasPrefix(message, "fatal: not a git repository (or any ") {
				metadata, statErr := hasGitMetadata(dir)
				if statErr != nil {
					return "", fmt.Errorf("inspect checkout metadata for %s: %w", dir, statErr)
				}
				if !metadata {
					return "", nil
				}
			}
		}
		return "", fmt.Errorf("locate checkout for %s: %w", dir, err)
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return "", fmt.Errorf("git returned an empty checkout root for %s", dir)
	}
	return root, nil
}

func hasGitMetadata(dir string) (bool, error) {
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return false, err
	}
	for {
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			return true, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false, nil
		}
		path = parent
	}
}

// pinPolicyBreach returns "" when pinned is within modulePath's major cap.
func pinPolicyBreach(modulePath, pinned string) string {
	maxMajor := majorCapFor(modulePath)
	if pinned == "" || maxMajor < 0 {
		return ""
	}
	major, ok := semverMajor(pinned)
	if !ok || major <= maxMajor {
		return ""
	}
	return fmt.Sprintf(
		"%s pinned at %s but is capped at major v%d (the README states this module stays below v%d; v%d+ tags on the proxy were pushed by mistake)",
		modulePath, pinned, maxMajor, maxMajor+1, maxMajor+1,
	)
}

// pinFreshness compares pinned against the module's latest released tag; an
// empty detail means nothing to report.
func pinFreshness(modulePath, pinned, latest string, resolveErr error) (ProblemKind, string) {
	if pinned == "" {
		return Unresolved, ""
	}
	if resolveErr != nil {
		return Unresolved, fmt.Sprintf("%s: cannot resolve latest version (%v)", modulePath, resolveErr)
	}
	if semver.Compare(pinned, latest) >= 0 {
		return Staleness, ""
	}
	return Staleness, fmt.Sprintf("%s pinned at %s but %s is available (run `go get %s@%s`)",
		modulePath, pinned, latest, modulePath, latest)
}

func semverMajor(v string) (int, bool) {
	if !semver.IsValid(v) {
		return 0, false
	}
	maj := semver.Major(v)
	if !strings.HasPrefix(maj, "v") {
		return 0, false
	}
	n := 0
	if _, err := fmt.Sscanf(maj[1:], "%d", &n); err != nil {
		return 0, false
	}
	return n, true
}

// latestReleasedVersion returns the highest tag the consumer should pin to, not
// the highest the proxy knows. It runs from the consuming go.mod's directory so
// GOPROXY, GOPRIVATE, and replace directives are respected. `go list -m
// -versions` prints the module path followed by its versions on one line.
func latestReleasedVersion(ctx context.Context, modulePath, fromModFile string) (string, error) {
	dir := filepath.Dir(fromModFile)
	out, err := captureCmd(ctx, dir, "go", "list", "-m", "-versions", modulePath)
	if err != nil {
		return "", err
	}
	moduleAndVersions := strings.Fields(strings.TrimSpace(out))
	if len(moduleAndVersions) < 2 {
		return "", fmt.Errorf("no versions reported for %s", modulePath)
	}
	maxMajor := majorCapFor(modulePath)
	// safety: pre-releases are skipped so an -rc tag cannot shadow the stable
	// release of the same series.
	var stable []string
	for _, v := range moduleAndVersions[1:] {
		if !semver.IsValid(v) || semver.Prerelease(v) != "" {
			continue
		}
		if maxMajor >= 0 {
			if maj, ok := semverMajor(v); !ok || maj > maxMajor {
				continue
			}
		}
		stable = append(stable, v)
	}
	if len(stable) == 0 {
		return "", fmt.Errorf("no stable releases for %s within cap", modulePath)
	}
	semver.Sort(stable)
	return stable[len(stable)-1], nil
}

func runGit(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run()
}

func captureGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	return string(out), err
}

func captureCmd(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err
}
