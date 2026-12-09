package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sparkwing-dev/sparkwing/sparkwingtest"
)

func TestCurrentFrontendInstallWithoutMarkerIsReused(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := t.TempDir()
	frontend := filepath.Join(root, "frontend")
	for _, name := range []string{"pnpm-lock.yaml", "package.json", "pnpm-workspace.yaml"} {
		writeFile(t, filepath.Join(frontend, name), "current\n")
	}
	writeFile(t, filepath.Join(frontend, "node_modules", "typescript", "bin", "tsc"), "compiler\n")
	workDir(t, root)
	t.Setenv("PATH", t.TempDir())
	if err := ensureFrontendDependencies(commandCtx, t.TempDir()); err != nil {
		t.Fatalf("current install should be reused: %v", err)
	}
	if _, err := os.Stat(filepath.Join(frontend, "node_modules", ".sparkwing-lock-hash")); err != nil {
		t.Fatalf("current install should be stamped: %v", err)
	}
}
