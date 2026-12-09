package jobs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sparkwing-dev/sparkwing/sparkwingtest"
)

// A two-module repo shaped like bitwing's: product in backend/, pipeline in
// .sparkwing/. The gate is pointed at it for the test's duration.
func gateFixtureRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, filepath.Join(root, "backend", "go.mod"), "module fixture/backend\n\ngo 1.25\n")
	writeFile(t, filepath.Join(root, "backend", "internal", "sound.go"),
		"package internal\n\nfunc Sound() int { return 1 }\n")
	writeFile(t, filepath.Join(root, ".sparkwing", "go.mod"), "module fixture-pipelines\n\ngo 1.25\n")
	writeFile(t, filepath.Join(root, ".sparkwing", "jobs.go"),
		"package pipelines\n\nfunc Jobs() int { return 1 }\n")
	workDir(t, root)
	return root
}

// Narrowing the Go steps back to .sparkwing/ passes this broken tree.
func TestGoStepsRefuseAnUnparseableFileInTheProductModule(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := gateFixtureRepo(t)
	ctx := commandCtx

	if err := runVet(ctx); err != nil {
		t.Fatalf("clean fixture must pass vet: %v", err)
	}
	if err := runBuild(ctx); err != nil {
		t.Fatalf("clean fixture must pass build: %v", err)
	}
	if err := runTest(ctx); err != nil {
		t.Fatalf("clean fixture must pass test: %v", err)
	}

	broken := filepath.Join(root, "backend", "internal", "negative_control.go")
	writeFile(t, broken, "package internal\n\nfunc Broken( { this is not go\n")

	if err := runVet(ctx); err == nil {
		t.Error("vet accepted an unparseable file in the product module")
	}
	if err := runBuild(ctx); err == nil {
		t.Error("build accepted an unparseable file in the product module")
	}
	if err := runTest(ctx); err == nil {
		t.Error("test accepted an unparseable file in the product module")
	}

	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if err := runBuild(ctx); err != nil {
		t.Fatalf("removing the broken file must clear the gate: %v", err)
	}
}

// A tree that compiles but fails its tests proves the test step does work the
// build step cannot.
func TestTestStepRefusesAFailingProductTest(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := gateFixtureRepo(t)
	ctx := commandCtx

	writeFile(t, filepath.Join(root, "backend", "internal", "sound_test.go"),
		"package internal\n\nimport \"testing\"\n\nfunc TestSound(t *testing.T) { t.Fatal(\"deliberate\") }\n")

	if err := runBuild(ctx); err != nil {
		t.Fatalf("a failing test must still build: %v", err)
	}
	if err := runTest(ctx); err == nil {
		t.Fatal("test accepted a failing test in the product module")
	}
}

// A module git ignores stays uncovered: a generated or vendored tree would
// otherwise red a step no change of the author's can clear.
func TestGoStepsCoverEveryModuleGitDoesNotIgnore(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := gateFixtureRepo(t)
	ctx := commandCtx

	writeFile(t, filepath.Join(root, ".gitignore"), "generated/\n")
	writeFile(t, filepath.Join(root, "generated", "go.mod"), "module fixture/generated\n\ngo 1.25\n")
	writeFile(t, filepath.Join(root, "generated", "broken.go"), "package generated\n\nfunc Broken( {\n")

	if err := runBuild(ctx); err != nil {
		t.Fatalf("build walked into a module git ignores: %v", err)
	}

	writeFile(t, filepath.Join(root, "tools", "go.mod"), "module fixture/tools\n\ngo 1.25\n")
	writeFile(t, filepath.Join(root, "tools", "broken.go"), "package tools\n\nfunc Broken( {\n")

	if err := runBuild(ctx); err == nil {
		t.Fatal("build skipped a module outside backend/ and .sparkwing/")
	}
}

// Ordered cheapest first, so a broken tree fails on the cheapest verdict.
func TestEachMandatoryStepWaitsOnTheOneBeforeIt(t *testing.T) {
	host := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = host.Close() })
	doc, err := host.Plan(context.Background(), "PreCommit", nil)
	if err != nil {
		t.Fatal(err)
	}
	deps := map[string][]string{}
	for _, job := range doc.Jobs {
		for _, step := range job.Steps {
			deps[step.ID] = step.Needs
		}
	}
	chain := []string{"gofmt", "comments", "changelog", "surface", "ledger-gen", "frontend-typecheck", "vet", "build", "test", "lint"}
	for i := 1; i < len(chain); i++ {
		if _, ok := deps[chain[i]]; !ok {
			t.Errorf("the gate must run step %q", chain[i])
			continue
		}
		if !stepWaitsOn(deps, chain[i], chain[i-1]) {
			t.Errorf("step %q does not wait on %q", chain[i], chain[i-1])
		}
	}
}

func stepWaitsOn(deps map[string][]string, step, dep string) bool {
	for _, id := range deps[step] {
		if id == dep || stepWaitsOn(deps, id, dep) {
			return true
		}
	}
	return false
}
