package jobs

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sparkwing-dev/sparkwing/sparkwingtest"
)

// A throwaway module under a gitignored path must not enter the gate.
func TestFindGoModFilesSkipsGitIgnored(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, filepath.Join(root, ".gitignore"), ".claude-scratch/\n")
	writeFile(t, filepath.Join(root, "go.mod"), "module root\n\ngo 1.25\n")
	writeFile(t, filepath.Join(root, "backend", "go.mod"), "module root/backend\n\ngo 1.25\n")
	writeFile(t, filepath.Join(root, ".claude-scratch", "fakeclaude", "go.mod"), "module junk\n\ngo 1.25\n")

	got, err := findGoModFiles(commandCtx, root)
	if err != nil {
		t.Fatalf("findGoModFiles: %v", err)
	}
	rels := relTo(t, root, got)
	sort.Strings(rels)
	want := []string{"backend/go.mod", "go.mod"}
	if len(rels) != len(want) {
		t.Fatalf("got %v, want %v", rels, want)
	}
	for i := range want {
		if rels[i] != want[i] {
			t.Fatalf("got %v, want %v", rels, want)
		}
	}
}

// The walk must never blow up because git could not answer.
func TestFindGoModFilesNoGitKeepsAll(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module root\n\ngo 1.25\n")
	writeFile(t, filepath.Join(root, "sub", "go.mod"), "module root/sub\n\ngo 1.25\n")

	got, err := findGoModFiles(commandCtx, root)
	if err != nil {
		t.Fatalf("findGoModFiles: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d modules, want 2 (%v)", len(got), relTo(t, root, got))
	}
}

func TestPinPolicyBreachRejectsPinAboveMajorCap(t *testing.T) {
	if got := pinPolicyBreach(sparkwingModule, "v1.6.1"); got == "" {
		t.Fatal("a pin above the module's major cap must be a policy breach")
	}
	if got := pinPolicyBreach(sparkwingModule, "v0.22.0"); got != "" {
		t.Fatalf("a pin within the cap must be clean, got %q", got)
	}
}

func TestPinPolicyBreachIgnoresModulesWithoutACap(t *testing.T) {
	if got := pinPolicyBreach(sparksCoreModule, "v3.0.0"); got != "" {
		t.Fatalf("an uncapped module has no policy ceiling, got %q", got)
	}
}

func TestPinPolicyBreachIgnoresUnparseableVersion(t *testing.T) {
	if got := pinPolicyBreach(sparkwingModule, "not-a-version"); got != "" {
		t.Fatalf("an unparseable pin is not a cap breach, got %q", got)
	}
}

func TestPinFreshnessReportsABehindPinAsStaleness(t *testing.T) {
	kind, detail := pinFreshness(sparkwingModule, "v0.19.0", "v0.22.0", nil)
	if kind != Staleness {
		t.Fatalf("kind = %v, want Staleness", kind)
	}
	if !strings.Contains(detail, "v0.22.0") {
		t.Fatalf("detail must name the version to bump to, got %q", detail)
	}
}

func TestPinFreshnessSaysNothingWhenCurrentOrAhead(t *testing.T) {
	for _, pinned := range []string{"v0.22.0", "v0.23.0"} {
		if _, detail := pinFreshness(sparkwingModule, pinned, "v0.22.0", nil); detail != "" {
			t.Fatalf("pinned %s: want no complaint, got %q", pinned, detail)
		}
	}
}

// A proxy that could not answer is evidence about the environment, so it must
// not be classified as a stale dependency.
func TestPinFreshnessTreatsAResolveFailureAsUnresolved(t *testing.T) {
	kind, detail := pinFreshness(sparkwingModule, "v0.19.0", "", errors.New("dial tcp: timeout"))
	if kind != Unresolved {
		t.Fatalf("kind = %v, want Unresolved", kind)
	}
	if detail == "" {
		t.Fatal("an unresolved lookup must still say what happened")
	}
}

// The blocking gate must survive an unreachable module proxy: a pin that has
// merely fallen behind is not something the push can clear.
func TestCheckVersionPolicyPassesOnAStalePinWithTheProxyOff(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	t.Setenv("GOPROXY", "off")
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, filepath.Join(root, "go.mod"), modWithSparkwingPin("v0.19.0"))

	if err := CheckVersionPolicy(commandCtx, root); err != nil {
		t.Fatalf("a stale pin must not fail the gate: %v", err)
	}
}

func TestCheckVersionPolicyFailsOnAPinAboveTheMajorCap(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	t.Setenv("GOPROXY", "off")
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, filepath.Join(root, "go.mod"), modWithSparkwingPin("v1.6.1"))

	err := CheckVersionPolicy(commandCtx, root)
	if err == nil {
		t.Fatal("a pin above the cap must fail the gate")
	}
	if !strings.Contains(err.Error(), "v1.6.1") {
		t.Fatalf("the failure must name the offending pin, got %q", err)
	}
}

func TestCheckVersionPolicyFailsOnAReplaceToAMissingPath(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	t.Setenv("GOPROXY", "off")
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, filepath.Join(root, "go.mod"), modWithSparkwingPin("v0.22.0")+
		"\nreplace "+sparkwingModule+" => ./missing-sparkwing\n")

	err := CheckVersionPolicy(commandCtx, root)
	if err == nil {
		t.Fatal("a replace pointing nowhere is the repo's own defect and must fail the gate")
	}
	if !strings.Contains(err.Error(), "missing-sparkwing") {
		t.Fatalf("the failure must name the unresolvable target, got %q", err)
	}
}

// The advisory scan reports problems in its result; the error return is
// reserved for a scan that could not complete.
func TestCheckVersionsFreshnessReportsProblemsWithoutFailing(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	t.Setenv("GOPROXY", "off")
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, filepath.Join(root, "go.mod"), modWithSparkwingPin("v0.19.0"))

	problems, err := CheckVersionsFreshness(commandCtx, root)
	if err != nil {
		t.Fatalf("a dependency verdict must not be returned as a scan error: %v", err)
	}
	if len(problems) != 1 {
		t.Fatalf("got %d problems, want 1: %v", len(problems), problems)
	}
	if problems[0].Kind != Unresolved {
		t.Fatalf("with the proxy off the verdict is Unresolved, got %v", problems[0].Kind)
	}
	if problems[0].ModFile != "go.mod" {
		t.Fatalf("ModFile must be repo-relative, got %q", problems[0].ModFile)
	}
}

const (
	sparkwingModule  = "github.com/sparkwing-dev/sparkwing"
	sparksCoreModule = "github.com/sparkwing-dev/sparks-core"
)

func modWithSparkwingPin(version string) string {
	return "module example\n\ngo 1.25\n\nrequire " + sparkwingModule + " " + version + "\n"
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	if out, err := exec.Command("git", "-C", dir, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func relTo(t *testing.T, root string, paths []string) []string {
	t.Helper()
	out := make([]string, len(paths))
	for i, p := range paths {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = filepath.ToSlash(rel)
	}
	return out
}
