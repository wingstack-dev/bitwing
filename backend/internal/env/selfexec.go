package env

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Seams so tests can drive the resolver without a real PATH or filesystem.
var (
	lookBitwingPath = exec.LookPath
	osExecutable    = os.Executable
	osTempDir       = os.TempDir
)

var ErrNoBitwingBinary = errors.New("could not locate a stable bitwing binary: not on PATH, the running binary is an ephemeral go-build artifact, and none was found in GOBIN or GOPATH/bin")

// BitwingBinary resolves a stable, existing path to the bitwing binary for
// self-exec, trying PATH, then the running binary when it is non-ephemeral,
// then a conventional Go install location. It returns ErrNoBitwingBinary when
// every source fails.
//
// os.Executable() alone is unsafe here: under `go test`/`go run` it points at a
// throwaway binary the toolchain deletes on exit, and a reinstall unlinks the
// running binary's path. A self-exec against either fails with ENOENT and
// silently stalls the self-healing layer.
func BitwingBinary() (string, error) {
	if path, err := lookBitwingPath("bitwing"); err == nil {
		if abs, aerr := filepath.Abs(path); aerr == nil {
			return abs, nil
		}
		return path, nil
	}
	if self, err := osExecutable(); err == nil && !isEphemeralBuildPath(self) {
		if fi, serr := os.Stat(self); serr == nil && !fi.IsDir() {
			return self, nil
		}
	}
	if p, ok := knownInstallPath(); ok {
		return p, nil
	}
	return "", ErrNoBitwingBinary
}

// isEphemeralBuildPath reports whether p is a throwaway `go test`/`go run`
// build artifact, which can vanish when the test or run exits.
func isEphemeralBuildPath(p string) bool {
	if p == "" {
		return true
	}
	if tmp := osTempDir(); tmp != "" {
		if rel, err := filepath.Rel(tmp, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if strings.HasPrefix(seg, "go-build") {
			return true
		}
	}
	return false
}

// knownInstallPath returns the first existing bitwing binary in $GOBIN, then
// $GOPATH/bin, then ~/go/bin.
func knownInstallPath() (string, bool) {
	var candidates []string
	if gobin := os.Getenv("GOBIN"); gobin != "" {
		candidates = append(candidates, filepath.Join(gobin, "bitwing"))
	}
	if gopath := os.Getenv("GOPATH"); gopath != "" {
		candidates = append(candidates, filepath.Join(gopath, "bin", "bitwing"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, "go", "bin", "bitwing"))
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c, true
		}
	}
	return "", false
}
