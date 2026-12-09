package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Bounds the production build so a wedged package manager cannot hang a daemon start
// forever. A cold build that installs dependencies is minutes.
const frontendBuildTimeout = 10 * time.Minute

// The script owns what "already built" means, so the daemon never has to guess.
var buildFrontendScript = filepath.Join("bin", "build-frontend.sh")

func frontendCommand(dev bool, port string) []string {
	mode := "start"
	if dev {
		mode = "dev"
	}
	// safety: the UI injects the API token server-side, so a UI reachable
	// beyond loopback would hand the ledger to anyone who can reach its port.
	return []string{"pnpm", "exec", "next", mode, "-H", "127.0.0.1", "-p", port}
}

func uiModeSuffix(dev bool) string {
	if dev {
		return "  (dev server)"
	}
	return ""
}

// ensureFrontendBuild makes frontendDir hold production assets built against
// apiURL. Safe to call on every production start: the build script returns
// immediately when nothing changed. A checkout predating the script keeps
// its existing production assets.
func ensureFrontendBuild(out io.Writer, frontendDir, apiURL string) error {
	root := filepath.Dir(frontendDir)
	script := filepath.Join(root, buildFrontendScript)
	if _, err := os.Stat(script); err != nil {
		if _, err := os.Stat(filepath.Join(frontendDir, ".next", "BUILD_ID")); err != nil {
			return fmt.Errorf("no production build in %s and no %s to make one; run `pnpm run build` there, or start with --dev", frontendDir, script)
		}
		development := filepath.Join(frontendDir, ".next", "static", "development")
		if _, err := os.Stat(development); err == nil {
			return fmt.Errorf("development assets in %s cannot serve a production build; run `pnpm run build` in %s, or start with --dev", development, frontendDir)
		}
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), frontendBuildTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", script)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "NEXT_PUBLIC_API_BASE_URL="+apiURL)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build dashboard assets (%s): %w", script, err)
	}
	return nil
}
