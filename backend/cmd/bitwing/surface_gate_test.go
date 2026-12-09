package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const baseConfigSnapshot = "# bitwingconfig.Config JSON shape (path: gotype)\n\n" +
	"backup.keep_count: int\n" +
	"source_dir: string\n"

const baseCLISnapshot = "# command paths\n\nticket\nticket create\nticket list\nupdate\nversion\n"

// TestCheckSurfaceClassification runs bin/check-surface.sh over a synthetic
// repo: an additive change needs only a CHANGELOG entry, a structural removal
// needs a (Breaking) marker and a migration doc.
func TestCheckSurfaceClassification(t *testing.T) {
	requireSurfaceTools(t)
	script := readSurfaceScript(t, "check-surface.sh")

	cases := []struct {
		name     string
		mutate   func(t *testing.T, r *surfaceRepo)
		wantFail bool
	}{
		{
			name: "added config field with changelog entry passes",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write(".apisnapshot/config.txt", baseConfigSnapshot+"backup.upload_command: string\n")
				r.appendUnreleased("- **config:** add backup.upload_command.")
			},
			wantFail: false,
		},
		{
			name: "added config field without changelog entry fails",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write(".apisnapshot/config.txt", baseConfigSnapshot+"backup.upload_command: string\n")
			},
			wantFail: true,
		},
		{
			name: "removed config field without breaking marker fails",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write(".apisnapshot/config.txt",
					"# bitwingconfig.Config JSON shape (path: gotype)\n\nbackup.keep_count: int\n")
				r.appendUnreleased("- **config:** drop source_dir.")
			},
			wantFail: true,
		},
		{
			name: "removed config field with breaking marker and migration passes",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write(".apisnapshot/config.txt",
					"# bitwingconfig.Config JSON shape (path: gotype)\n\nbackup.keep_count: int\n")
				r.appendUnreleased("- **config:** (Breaking) drop source_dir. See [migration](docs/migrations/config-source-dir.md).")
				r.write("docs/migrations/config-source-dir.md", "# config: drop source_dir\n\n## source_dir\n")
			},
			wantFail: false,
		},
		{
			name: "wrapped breaking entry can link its migration on a continuation",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write(".apisnapshot/config.txt", "backup.keep_count: int\n")
				r.appendUnreleased("- **config:** Rename the checkout setting.\n  (Breaking) See the [migration guide](docs/migrations/checkout.md#rename).")
				r.write("docs/migrations/checkout.md", "# Checkout settings\n\n## Rename\n")
			},
			wantFail: false,
		},
		{
			name: "breaking entry must link the existing migration",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write(".apisnapshot/config.txt", "backup.keep_count: int\n")
				r.appendUnreleased("- **config:** (Breaking) drop source_dir. See [migration](docs/migrations/missing.md).")
				r.write("docs/migrations/unrelated.md", "# Change another setting\n")
			},
			wantFail: true,
		},
		{
			name: "removed config field with the marker only in prose fails",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write(".apisnapshot/config.txt",
					"# bitwingconfig.Config JSON shape (path: gotype)\n\nbackup.keep_count: int\n")
				r.appendUnreleased("- **config:** drop source_dir. See [migration](docs/migrations/config-source-dir.md).")
				r.appendUnreleased("Breaking changes carry an inline (Breaking) marker; see VERSIONING.md.")
				r.write("docs/migrations/config-source-dir.md", "# config: drop source_dir\n\n## source_dir\n")
			},
			wantFail: true,
		},
		{
			name: "renamed command without breaking marker fails",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write(".apisnapshot/cli.txt",
					"# command paths\n\nticket\nticket create\nticket list\nupgrade\nversion\n")
				r.appendUnreleased("- **cli:** rename update to upgrade.")
			},
			wantFail: true,
		},
		{
			name: "removed leaf verb without breaking marker fails",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write(".apisnapshot/cli.txt",
					"# command paths\n\nticket\nticket create\nupdate\nversion\n")
				r.appendUnreleased("- **cli:** drop ticket list.")
			},
			wantFail: true,
		},
		{
			name: "added leaf verb with changelog entry passes",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write(".apisnapshot/cli.txt",
					"# command paths\n\nticket\nticket create\nticket list\nticket show\nupdate\nversion\n")
				r.appendUnreleased("- **cli:** add ticket show.")
			},
			wantFail: false,
		},
		{
			name: "unchanged surface passes with no entry",
			mutate: func(t *testing.T, r *surfaceRepo) {
				r.write("backend/cmd/bitwing/foo.go", "package main\n\nvar foo = 1\n")
			},
			wantFail: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newSurfaceRepo(t, script, false)
			tc.mutate(t, r)
			err := r.runGate()
			if tc.wantFail && err == nil {
				t.Fatal("expected the gate to fail, but it passed")
			}
			if !tc.wantFail && err != nil {
				t.Fatalf("expected the gate to pass, but it failed: %v", err)
			}
		})
	}
}

// TestCheckSurfaceFreshness pins the freshness branch: a committed snapshot the
// generator no longer reproduces fails, a matching one passes.
func TestCheckSurfaceFreshness(t *testing.T) {
	requireSurfaceTools(t)
	script := readSurfaceScript(t, "check-surface.sh")

	t.Run("matching snapshot passes", func(t *testing.T) {
		r := newSurfaceRepo(t, script, true)
		r.write(".apisnapshot/config.txt", "source_dir: string\n")
		r.write(".apisnapshot/cli.txt", "update\n")
		if err := r.runGate(); err != nil {
			t.Fatalf("expected pass, got: %v", err)
		}
	})

	t.Run("stale snapshot fails", func(t *testing.T) {
		r := newSurfaceRepo(t, script, true)
		// safety: the fake generator emits "string", so int is what reads as drift.
		r.write(".apisnapshot/config.txt", "source_dir: int\n")
		r.write(".apisnapshot/cli.txt", "update\n")
		if err := r.runGate(); err == nil {
			t.Fatal("expected a stale snapshot to fail the gate")
		}
	})
}

type surfaceRepo struct {
	t    *testing.T
	dir  string
	base string
}

// newSurfaceRepo builds a temp git repo with the script under bin/, a baseline
// CHANGELOG, and a committed .apisnapshot/ as the comparison base. withGen also
// ships a trivial backend/cmd/surface module for the freshness step.
func newSurfaceRepo(t *testing.T, script []byte, withGen bool) *surfaceRepo {
	t.Helper()
	r := &surfaceRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q")
	r.write("bin/check-surface.sh", string(script))
	if err := os.Chmod(filepath.Join(r.dir, "bin", "check-surface.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.write("CHANGELOG.md", "# Changelog\n\n## [Unreleased]\n")
	if withGen {
		// safety: the committed base must equal what the fake generator emits, or
		// every run reads as drift.
		r.write(".apisnapshot/config.txt", "source_dir: string\n")
		r.write(".apisnapshot/cli.txt", "update\n")
		r.write("backend/go.mod", "module surfacefake\n\ngo 1.21\n")
		r.write("backend/cmd/surface/main.go", fakeSurfaceGenerator)
		r.write("backend/cmd/bitwing/main.go", fakeCommandGenerator)
	} else {
		r.write(".apisnapshot/config.txt", baseConfigSnapshot)
		r.write(".apisnapshot/cli.txt", baseCLISnapshot)
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "base")
	r.base = trimSurfaceNL(r.git("rev-parse", "HEAD"))
	return r
}

// fakeSurfaceGenerator gives the freshness check a deterministic "current code"
// to diff against.
const fakeSurfaceGenerator = `package main

import (
	"os"
	"path/filepath"
)

func main() {
	d := os.Args[1]
	_ = os.WriteFile(filepath.Join(d, "config.txt"), []byte("source_dir: string\n"), 0o644)
}
`

// fakeCommandGenerator stands in for backend/cmd/bitwing. It is separate from
// fakeSurfaceGenerator because the two are separate in production: config shapes
// are reflected from source, command paths come from the dispatching binary.
const fakeCommandGenerator = `package main

import "fmt"

func main() { fmt.Println("update") }
`

func (r *surfaceRepo) git(args ...string) string {
	r.t.Helper()
	base := []string{
		"-C", r.dir,
		"-c", "user.name=t", "-c", "user.email=t@t",
		"-c", "commit.gpgsign=false",
	}
	out, err := exec.Command("git", append(base, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (r *surfaceRepo) write(rel, content string) {
	r.t.Helper()
	p := filepath.Join(r.dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *surfaceRepo) appendUnreleased(line string) {
	r.t.Helper()
	p := filepath.Join(r.dir, "CHANGELOG.md")
	data, err := os.ReadFile(p)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, append(data, []byte(line+"\n")...), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *surfaceRepo) runGate() error {
	cmd := exec.Command("bash", filepath.Join(r.dir, "bin", "check-surface.sh"))
	cmd.Dir = r.dir
	cmd.Env = gateEnv(r.dir, r.base)
	return cmd.Run()
}

func requireSurfaceTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"git", "bash", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
}

func readSurfaceScript(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "bin", name))
	if err != nil {
		t.Skipf("%s not found: %v", name, err)
	}
	return b
}

func trimSurfaceNL(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
