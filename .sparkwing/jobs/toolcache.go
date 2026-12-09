package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/sparkwing-dev/sparkwing/sparkwing"
)

const toolCacheRoot = "sparkwing-toolcache"

// toolCacheDir returns a per-worktree cache directory for an external tool, and creates it.
// A tool that keys its cache on file content alone -- golangci-lint among them -- would
// otherwise serve one worktree a sibling's finding, naming a path in a deleted worktree.
func toolCacheDir(tool string) string {
	scope := sparkwing.WorkDir()
	if scope == "" {
		if cwd, err := os.Getwd(); err == nil {
			scope = cwd
		}
	}
	sum := sha256.Sum256([]byte(scope))
	dir := filepath.Join(
		os.TempDir(),
		toolCacheRoot,
		cacheSegment(tool, "tool"),
		cacheSegment(filepath.Base(scope), "workdir")+"-"+hex.EncodeToString(sum[:6]),
	)
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

// cacheSegment reduces s to one path segment, so a name with separators cannot escape toolCacheRoot.
func cacheSegment(s, fallback string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '-', r == '_':
			return r
		default:
			return '-'
		}
	}, s)
	if safe = strings.Trim(safe, "-"); safe == "" {
		return fallback
	}
	return safe
}
