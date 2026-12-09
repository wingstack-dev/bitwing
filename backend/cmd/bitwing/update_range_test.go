package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateGate(t *testing.T) {
	cases := []struct {
		name                  string
		hasBreaking, yes, tty bool
		want                  updateAction
	}{
		{"clean range proceeds", false, false, false, actionProceed},
		{"clean range proceeds even on tty", false, false, true, actionProceed},
		{"breaking with --yes proceeds", true, true, false, actionProceed},
		{"breaking on tty prompts", true, false, true, actionPrompt},
		{"breaking unattended refuses", true, false, false, actionRefuse},
		{"breaking --yes wins over no tty", true, true, false, actionProceed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := updateGate(tc.hasBreaking, tc.yes, tc.tty); got != tc.want {
				t.Fatalf("updateGate(%v,%v,%v) = %d, want %d",
					tc.hasBreaking, tc.yes, tc.tty, got, tc.want)
			}
		})
	}
}

func TestChangelogBreakingLines(t *testing.T) {
	dir := t.TempDir()
	changelog := `# Changelog

## [Unreleased]
### Changed
- **config (Breaking):** renamed source_dir to checkout_dir. See migrations.
- **cli:** a non-breaking line.

## [older]
- **cli (Breaking):** an old break that must not be reported.
`
	if err := os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), []byte(changelog), 0o644); err != nil {
		t.Fatal(err)
	}
	lines := changelogBreakingLines(dir)
	if len(lines) != 1 {
		t.Fatalf("expected 1 breaking line from [Unreleased], got %d: %v", len(lines), lines)
	}
	if want := "- **config (Breaking):** renamed source_dir to checkout_dir. See migrations."; lines[0] != want {
		t.Fatalf("breaking line = %q, want %q", lines[0], want)
	}
}

func TestChangelogBreakingLinesIgnoresNonBullets(t *testing.T) {
	dir := t.TempDir()
	changelog := "# Changelog\n\n" +
		"## [Unreleased]\n" +
		"Breaking changes carry an inline (Breaking) marker; see VERSIONING.md.\n" +
		"\n" +
		"```\n" +
		"- **cli (Breaking):** a code sample, not an entry.\n" +
		"```\n" +
		"\n" +
		"- **cli:** a non-breaking entry.\n"
	if err := os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), []byte(changelog), 0o644); err != nil {
		t.Fatal(err)
	}
	if lines := changelogBreakingLines(dir); len(lines) != 0 {
		t.Fatalf("prose and fenced code must not count as entries, got %v", lines)
	}
}

func TestChangelogBreakingLinesMissingFile(t *testing.T) {
	if lines := changelogBreakingLines(t.TempDir()); lines != nil {
		t.Fatalf("expected nil for missing CHANGELOG, got %v", lines)
	}
}

// TestReviewRangeCleanVsBreaking drives the real reviewRange against a temp
// repo, never the live checkout.
func TestReviewRangeCleanVsBreaking(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		base := []string{
			"-C", dir,
			"-c", "user.name=t", "-c", "user.email=t@t",
			"-c", "commit.gpgsign=false",
		}
		out, err := exec.Command("git", append(base, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(name, msg string) string {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(msg), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("commit", "-q", "-m", msg)
		return git("rev-parse", "HEAD")
	}

	git("init", "-q")
	git("remote", "add", "origin", "git@github.com:wingstack-dev/bitwing.git")
	if err := os.MkdirAll(filepath.Join(dir, "docs", "migrations"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "migrations", "config-source-dir.md"), []byte("# Configure a checkout\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changelog := "# Changelog\n\n## [Unreleased]\n" +
		"- **config (Breaking):** drop source_dir; see docs/migrations/config-source-dir.md.\n"
	if err := os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), []byte(changelog), 0o644); err != nil {
		t.Fatal(err)
	}

	installed := commit("a", "chore: seed")
	commit("b", "feat(update): smart update range")
	cleanTarget := commit("c", "fix: parse compare URL")

	var clean bytes.Buffer
	proceed, err := reviewRange(&clean, dir, installed, cleanTarget, false, false)
	if err != nil {
		t.Fatalf("clean range errored: %v", err)
	}
	if !proceed {
		t.Fatal("clean range should proceed")
	}
	t.Logf("CLEAN RANGE OUTPUT:\n%s", clean.String())
	if !strings.Contains(clean.String(), "updating 2 commits: 1 features, 1 fixes") {
		t.Errorf("clean summary unexpected:\n%s", clean.String())
	}

	breakingTarget := commit("d", "feat(config)!: drop source_dir")
	var brk bytes.Buffer
	proceed, err = reviewRange(&brk, dir, installed, breakingTarget, false, false)
	if err == nil {
		t.Fatal("breaking range with no TTY/--yes should refuse with an error")
	}
	if proceed {
		t.Fatal("breaking range should not proceed unattended")
	}
	t.Logf("BREAKING RANGE OUTPUT:\n%s\nrefused: %v", brk.String(), err)
	for _, want := range []string{
		"1 breaking change",
		"feat(config)!: drop source_dir",
		"(Breaking)",
		"Migration guides: docs/migrations/",
		"Compare: https://github.com/wingstack-dev/bitwing/compare/",
	} {
		if !strings.Contains(brk.String(), want) {
			t.Errorf("breaking summary missing %q:\n%s", want, brk.String())
		}
	}
}
