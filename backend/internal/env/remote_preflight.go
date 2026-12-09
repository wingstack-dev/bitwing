package env

import (
	"context"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/sandboxproxy"
)

// OriginURL returns repoPath's origin remote URL, or "" when there is no origin.
func OriginURL(repoPath string) string {
	out, err := git(repoPath, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// PreflightRemote refuses op, by name, when this session provably cannot reach repoPath's
// origin over ssh -- before a lock, rebase, or gate turns it into a credentials error.
func PreflightRemote(ctx context.Context, repoPath, op string) error {
	return sandboxproxy.PreflightRemote(ctx, op, OriginURL(repoPath))
}
