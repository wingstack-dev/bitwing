package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckChangelogGate runs bin/check-changelog.sh against a synthetic repo in
// several shapes: a covered change without a CHANGELOG entry fails; the same
// with an [Unreleased] entry passes; docs-only and test-only changes pass.
func TestCheckChangelogGate(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not on PATH")
	}
	repoRoot := filepath.Join("..", "..", "..")
	script, err := os.ReadFile(filepath.Join(repoRoot, "bin", "check-changelog.sh"))
	if err != nil {
		t.Skipf("check-changelog.sh not found: %v", err)
	}

	cases := []struct {
		name     string
		mutate   func(t *testing.T, repo *gateRepo)
		wantFail bool
	}{
		{
			name: "covered CLI change without entry fails",
			mutate: func(t *testing.T, repo *gateRepo) {
				repo.write("backend/cmd/bitwing/foo.go", "package main\n\nvar foo = 2\n")
			},
			wantFail: true,
		},
		{
			name: "covered CLI change with entry passes",
			mutate: func(t *testing.T, repo *gateRepo) {
				repo.write("backend/cmd/bitwing/foo.go", "package main\n\nvar foo = 2\n")
				repo.appendUnreleased("- **cli:** foo now defaults to 2.")
			},
			wantFail: false,
		},
		{
			name: "covered config change without entry fails",
			mutate: func(t *testing.T, repo *gateRepo) {
				repo.write("backend/internal/bitwingconfig/config.go", "package bitwingconfig\n\nvar x = 2\n")
			},
			wantFail: true,
		},
		{
			name: "brand-new untracked covered file fails",
			mutate: func(t *testing.T, repo *gateRepo) {
				repo.write("backend/cmd/bitwing/brandnew.go", "package main\n\nvar brandNew = 1\n")
			},
			wantFail: true,
		},
		{
			name: "brand-new untracked covered file with entry passes",
			mutate: func(t *testing.T, repo *gateRepo) {
				repo.write("backend/cmd/bitwing/brandnew.go", "package main\n\nvar brandNew = 1\n")
				repo.appendUnreleased("- **cli:** added brandnew.")
			},
			wantFail: false,
		},
		{
			name: "entry outside Unreleased fails",
			mutate: func(t *testing.T, repo *gateRepo) {
				repo.write("backend/cmd/bitwing/foo.go", "package main\n\nvar foo = 2\n")
				repo.appendUnreleased("## Earlier\n\n- An earlier change.")
			},
			wantFail: true,
		},
		{
			name: "docs-only change passes",
			mutate: func(t *testing.T, repo *gateRepo) {
				repo.write("docs/notes.md", "some docs\n")
			},
			wantFail: false,
		},
		{
			name: "test-file change passes",
			mutate: func(t *testing.T, repo *gateRepo) {
				repo.write("backend/cmd/bitwing/foo_test.go", "package main\n")
			},
			wantFail: false,
		},
		{
			name: "uncovered internal package passes",
			mutate: func(t *testing.T, repo *gateRepo) {
				repo.write("backend/internal/work/store.go", "package work\n\nvar x = 2\n")
			},
			wantFail: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newGateRepo(t, script)
			tc.mutate(t, repo)
			err := repo.runGate("check-changelog.sh")
			if tc.wantFail && err == nil {
				t.Fatal("expected the gate to fail, but it passed")
			}
			if !tc.wantFail && err != nil {
				t.Fatalf("expected the gate to pass, but it failed: %v", err)
			}
		})
	}
}

type gateRepo struct {
	t    *testing.T
	dir  string
	base string
}

// newGateRepo builds a temp git repo with the script under bin/, a baseline
// CHANGELOG and a covered file committed as the comparison base. Every fixture
// file is tracked, because git diff HEAD does not report untracked files.
func newGateRepo(t *testing.T, script []byte) *gateRepo {
	t.Helper()
	r := &gateRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q")
	r.write("bin/check-changelog.sh", string(script))
	if err := os.Chmod(filepath.Join(r.dir, "bin", "check-changelog.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.write("CHANGELOG.md", "# Changelog\n\n## [Unreleased]\n")
	r.write("backend/cmd/bitwing/foo.go", "package main\n\nvar foo = 1\n")
	r.write("backend/internal/bitwingconfig/config.go", "package bitwingconfig\n\nvar x = 1\n")
	r.write("backend/internal/work/store.go", "package work\n\nvar x = 1\n")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "base")
	r.base = trimGateNL(r.git("rev-parse", "HEAD"))
	return r
}

func (r *gateRepo) git(args ...string) string {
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

func (r *gateRepo) write(rel, content string) {
	r.t.Helper()
	p := filepath.Join(r.dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *gateRepo) appendUnreleased(line string) {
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

// runGate compares the uncommitted working tree against the base commit, which
// is the pre-commit shape.
func (r *gateRepo) runGate(name string) error {
	cmd := exec.Command("bash", filepath.Join(r.dir, "bin", name))
	cmd.Dir = r.dir
	cmd.Env = gateEnv(r.dir, r.base)
	return cmd.Run()
}

// gateEnv points TMPDIR at the writable test dir so the scripts' `mktemp -d`
// lands where both the OS and any sandbox permit writing. Any inherited
// TMPDIR/BASE_REF is dropped first, because the child's getenv returns the
// first match and a stale earlier entry would otherwise win.
func gateEnv(dir, base string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TMPDIR=") || strings.HasPrefix(kv, "BASE_REF=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "BASE_REF="+base, "TMPDIR="+dir)
}

func trimGateNL(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
