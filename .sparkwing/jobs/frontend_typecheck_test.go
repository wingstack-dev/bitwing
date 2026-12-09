package jobs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sparkwing-dev/sparkwing/sparkwingtest"
)

func TestFrontendTypecheckIsWiredInBothGates(t *testing.T) {
	host := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = host.Close() })
	for _, gate := range []string{"PreCommit", "PrePush"} {
		doc, err := host.Plan(context.Background(), gate, nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, job := range doc.Jobs {
			for _, step := range job.Steps {
				if step.ID == "frontend-typecheck" {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("%s does not typecheck the dashboard", gate)
		}
	}
}

func TestFrontendTypecheckFailsWithoutDependencies(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	workDir(t, t.TempDir())
	err := runFrontendTypecheck(commandCtx)
	if err == nil || !strings.Contains(err.Error(), "pnpm --dir frontend install") {
		t.Fatalf("missing dependencies should name the cure: %v", err)
	}
}

func TestFrontendTestsDoNotPassWithoutNode(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "frontend", "lib", "sample.test.ts"), "export const sample = 1\n")
	workDir(t, root)
	t.Setenv("PATH", t.TempDir())
	if err := runFrontendTests(commandCtx); err == nil {
		t.Fatal("frontend tests passed without a Node runtime")
	}
}

func TestFrontendTypecheckRejectsBrokenTSX(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	deps, err := filepath.Abs(filepath.Join("..", "..", "frontend", "node_modules"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(deps, "typescript", "bin", "tsc")); err != nil {
		t.Fatalf("typecheck regression needs locked dependencies; run pnpm --dir frontend install: %v", err)
	}
	toolPath := filepath.Join(filepath.Dir(filepath.Dir(deps)), frontendToolRelativeDir(), "node", "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
	root := t.TempDir()
	frontend := filepath.Join(root, "frontend")
	if err := os.Mkdir(frontend, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(deps, filepath.Join(frontend, "node_modules")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(frontend, "tsconfig.json"), `{"compilerOptions":{"strict":true,"noEmit":true,"jsx":"preserve","skipLibCheck":true},"include":["app/**/*.tsx"]}`)
	page := filepath.Join(frontend, "app", "page.tsx")
	clean := `export default function Page() { const count: number = 1; return <div>{count}</div>; }`
	writeFile(t, page, clean)
	workDir(t, root)
	t.Setenv("PATH", toolPath)
	if err := runFrontendTypecheck(commandCtx); err != nil {
		t.Fatalf("clean TSX failed: %v", err)
	}
	writeFile(t, page, strings.Replace(clean, "= 1;", "= \"broken\";", 1))
	if err := runFrontendTypecheck(commandCtx); err == nil {
		t.Fatal("dashboard gate accepted invalid TSX")
	} else {
		t.Logf("negative control: %v", err)
	}
	writeFile(t, page, clean)
	if err := runFrontendTypecheck(commandCtx); err != nil {
		t.Fatalf("repaired TSX failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(frontend, "tsconfig.tsbuildinfo")); !os.IsNotExist(err) {
		t.Errorf("typecheck should not write incremental artifacts: %v", err)
	}
}
