package env

import (
	"archive/zip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncVulnDBUsesGoInstallDirectoryOutsidePath(t *testing.T) {
	for _, tool := range []string{"bash", "unzip"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}

	root := t.TempDir()
	pathBin := filepath.Join(root, "path-bin")
	goBin := filepath.Join(root, "go-bin")
	if err := os.MkdirAll(pathBin, 0o755); err != nil {
		t.Fatal(err)
	}
	goWrapper := `#!/usr/bin/env bash
set -euo pipefail
if test "$1" = env && test "$2" = GOBIN; then
  printf '%s\n' "$GOBIN"
  exit 0
fi
if test "$1" = install && test "$2" = golang.org/x/vuln/cmd/govulncheck@v1.4.0; then
  mkdir -p "$GOBIN"
  cat > "$GOBIN/govulncheck" <<'EOF'
#!/bin/sh
echo 'Scanner: govulncheck@v1.4.0'
EOF
  chmod +x "$GOBIN/govulncheck"
  printf 'installed\n' > "$INSTALL_MARKER"
  exit 0
fi
exit 9
`
	writeExecutable(t, filepath.Join(pathBin, "go"), goWrapper)

	archive := filepath.Join(root, "vulndb.zip")
	writeVulnDBArchive(t, archive)
	dest := filepath.Join(root, "cache", "vulndb")
	script := repositoryScript(t, "sync-vulndb.sh")
	marker := filepath.Join(root, "installed")
	cmd := exec.Command("bash", script, "--archive", archive)
	cmd.Env = []string{
		"BITWING_VULNDB=" + dest,
		"GOBIN=" + goBin,
		"HOME=" + root,
		"INSTALL_MARKER=" + marker,
		"PATH=" + pathBin + string(os.PathListSeparator) + "/usr/bin:/bin",
		"TMPDIR=" + root,
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sync-vulndb: %v\n%s", err, out)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("pinned scanner was not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "index", "db.json")); err != nil {
		t.Fatalf("database was not installed: %v", err)
	}
	if strings.Contains(string(out), "outside PATH") {
		t.Fatalf("refresh still rejected GOBIN outside PATH: %s", out)
	}
}

func writeVulnDBArchive(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, name := range []string{"index/db.json", "index/modules.json"} {
		w, createErr := zw.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := w.Write([]byte("{}")); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
