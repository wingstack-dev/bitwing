package jobs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sparkwing-dev/sparkwing/sparkwing"
	"github.com/sparkwing-dev/sparkwing/sparkwingtest"
)

func TestInstallDoesNotArmRepositoryGates(t *testing.T) {
	host := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = host.Close() })
	doc, err := host.Plan(context.Background(), "Install", nil)
	if err != nil {
		t.Fatal(err)
	}
	steps := map[string]bool{}
	for _, job := range doc.Jobs {
		for _, step := range job.Steps {
			steps[step.ID] = true
		}
	}
	if steps["git-hooks"] {
		t.Fatal("install must not arm repository gates")
	}
}

// The install pipeline runs from a post-commit hook that holds the install lock,
// and flock leaves that descriptor open across exec, so a daemon spawned here
// would hold the lock for its whole life and wedge every later install.
func TestInstallDoesNotStartOrRestartTheDaemon(t *testing.T) {
	host := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = host.Close() })
	doc, err := host.Plan(context.Background(), "Install", nil)
	if err != nil {
		t.Fatal(err)
	}
	steps := map[string]bool{}
	for _, job := range doc.Jobs {
		for _, step := range job.Steps {
			steps[step.ID] = true
		}
	}
	for _, id := range []string{"serve-restart", "serve-start"} {
		if steps[id] {
			t.Errorf("install declares %q, which would leak the install lock into the daemon", id)
		}
	}
}

func TestInstallArgsHelpAndExamples(t *testing.T) {
	host := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = host.Close() })
	args := map[string]string{"gobin": "/private/bin", "main-source-root": "/verified/main"}
	plan, err := host.Plan(context.Background(), "Install", args)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Jobs) != 1 || len(plan.Jobs[0].Steps) != 2 {
		t.Fatal("install must execute both steps on one node")
	}
	if got := plan.Jobs[0].Requires; len(got) != 1 || got[0] != "host=desktop" {
		t.Fatalf("install placement = %v", got)
	}
	bindings := map[string]bool{}
	for _, arg := range plan.Jobs[0].Arguments {
		bindings[arg.Name] = true
	}

	for _, flag := range []string{"gobin", "main-source-root"} {
		if !bindings[flag] || !strings.Contains((Install{}).Help(), "--"+flag) {
			t.Fatalf("missing binding or help for --%s", flag)
		}
		if !strings.Contains((Install{}).Examples()[1].Command, "--"+flag+" ") {
			t.Fatalf("private install example missing --%s", flag)
		}
	}
}

func TestInstallWorkKeepsFrontendPrivateAndForwardsArgs(t *testing.T) {
	root := t.TempDir()
	workDir(t, root)
	writeFile(t, filepath.Join(root, "bin", "install-bitwing.sh"), `set -eu
printf '%s\n' "$#" "$1" "$2" "${GOBIN:-}" "${BITWING_INSTALL_LOCK_DIR:-}" > go-invocation
`)
	writeFile(t, filepath.Join(root, "bin", "build-frontend.sh"), `set -eu
mkdir -p frontend/.next frontend/node_modules
printf '%s\n' "$PWD" > frontend/.next/BUILD_ID
`)
	for _, private := range []bool{false, true} {
		args := InstallArgs{}
		t.Setenv("GOBIN", filepath.Join(root, "native-bin"))
		t.Setenv("BITWING_INSTALL_LOCK_DIR", filepath.Join(root, "override.lock"))
		if private {
			args = InstallArgs{GOBIN: filepath.Join(root, "private bin's $(literal)"), MainSourceRoot: filepath.Join(root, "main source's $(literal)")}
		}
		run := sparkwing.RunContext{Pipeline: "install", Git: sparkwing.NewGit(root, strings.Repeat("a", 40), "", "main", "", "")}
		host := sparkwingtest.New(sparkwingtest.Options{Run: run})
		t.Cleanup(func() { _ = host.Close() })
		if _, err := host.Plan(context.Background(), "Install", map[string]string{"gobin": args.GOBIN, "main-source-root": args.MainSourceRoot}); err != nil {
			t.Fatal(err)
		}
		plan := sparkwing.NewPlan()
		if err := (Install{}).Plan(host.Context(context.Background()), plan, sparkwing.NoInputs{}, run); err != nil {
			t.Fatal(err)
		}
		for _, step := range []string{"go-install", "frontend-build"} {
			if _, err := host.RunStep(context.Background(), plan, "install", step); err != nil {
				t.Fatal(err)
			}
		}

		gobin, lock := os.Getenv("GOBIN"), os.Getenv("BITWING_INSTALL_LOCK_DIR")
		if private {
			gobin, lock = args.GOBIN, filepath.Join(args.GOBIN, ".bitwing-install.lock")
		}
		body, err := os.ReadFile(filepath.Join(root, "go-invocation"))
		want := strings.Join([]string{"2", args.MainSourceRoot, strings.Repeat("a", 40), gobin, lock, ""}, "\n")
		if err != nil || string(body) != want {
			t.Fatalf("installer argv/env = %q, want %q: %v", body, want, err)
		}
		body, err = os.ReadFile(filepath.Join(root, "frontend", ".next", "BUILD_ID"))
		if err != nil || strings.TrimSpace(string(body)) != root {
			t.Fatalf("frontend execution checkout = %q: %v", body, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "main source's $(literal)", "frontend")); !os.IsNotExist(err) {
		t.Fatalf("frontend touched main source: %v", err)
	}
}

func TestInstallRejectsRelativeGOBIN(t *testing.T) {
	host := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = host.Close() })
	if _, err := host.Plan(context.Background(), "Install", map[string]string{"gobin": "relative/bin"}); err != nil {
		t.Fatal(err)
	}
	plan := sparkwing.NewPlan()
	sparkwing.Job(plan, "install", &InstallJob{})
	if _, err := host.RunStep(context.Background(), plan, "install", "go-install"); err == nil || !strings.Contains(err.Error(), "must be absolute") {
		t.Fatalf("relative destination = %v", err)
	}
}
