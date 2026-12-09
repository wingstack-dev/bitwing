package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sparkwing-dev/sparkwing/sparkwing"
)

func runFrontendTypecheck(ctx context.Context) error {
	root := sparkwing.WorkDir()
	if root == "" {
		var err error
		root, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	compiler := filepath.Join(root, "frontend", "node_modules", "typescript", "bin", "tsc")
	if _, err := os.Stat(compiler); err != nil {
		return fmt.Errorf("dashboard typecheck unavailable: %w; run pnpm --dir frontend install in this checkout", err)
	}
	_, err := sparkwing.Bash(ctx, "node frontend/node_modules/typescript/bin/tsc --project frontend/tsconfig.json --noEmit --incremental false").Env("PATH", frontendPath()).Run()
	return err
}
