package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func versionFixture(t *testing.T) (string, string, string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		gitPath, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
		shim := filepath.Join(t.TempDir(), "git")
		script := "#!/bin/sh\nHOME=" + quote(t.TempDir()) + " GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 exec " + quote(gitPath) + " \"$@\"\n"
		if err := os.WriteFile(shim, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", filepath.Dir(shim)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "Fixture"}, {"config", "user.email", "fixture@example.invalid"}, {"config", "commit.gpgsign", "false"}, {"config", "core.hooksPath", "/dev/null"}} {
		if _, err := gitOutput(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "backend"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "backend/go.mod", "module github.com/wingstack-dev/bitwing/backend\n\ngo 1.26.0\n")
	writeFile(t, dir, "tracked", "first")
	if _, err := gitOutput(dir, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := gitOutput(dir, "commit", "-qm", "first"); err != nil {
		t.Fatal(err)
	}
	first, _ := gitOutput(dir, "rev-parse", "HEAD")
	writeFile(t, dir, "tracked", "second")
	if _, err := gitOutput(dir, "commit", "-qam", "second"); err != nil {
		t.Fatal(err)
	}
	second, _ := gitOutput(dir, "rev-parse", "HEAD")
	return dir, first, second
}

func TestLocalVersionComparisonDistinguishesHistoriesAndUnknowns(t *testing.T) {
	dir, first, second := versionFixture(t)
	check := func(revision string, dirty bool, want string) {
		t.Helper()
		r := localVersionCheck(context.Background(), dir, versionReport{VCSRevision: revision, Dirty: dirty, Binary: "/fixture/bitwing"})
		if r.Status != want {
			t.Fatalf("check = %+v; want %s", r, want)
		}
	}
	check(second, false, "current")
	check(first, false, "update_available")
	check("", false, "unknown")
	check(second, true, "unknown")
	check(strings.Repeat("f", 40), false, "unknown")
	if _, err := gitOutput(dir, "checkout", "--detach", first); err != nil {
		t.Fatal(err)
	}
	check(second, false, "ahead")
	writeFile(t, dir, "tracked", "side")
	if _, err := gitOutput(dir, "commit", "-qam", "side"); err != nil {
		t.Fatal(err)
	}
	check(second, false, "diverged")
	head, _ := gitOutput(dir, "rev-parse", "HEAD")
	writeFile(t, dir, "untracked", "uncommitted")
	check(head, false, "unknown")
	check(head, true, "unknown")
	r := localVersionCheck(context.Background(), filepath.Join(t.TempDir(), "missing"), versionReport{VCSRevision: first})
	if r.Status != "unknown" || r.Available.Revision != "" || r.Available.Dirty != nil {
		t.Fatalf("missing source = %+v", r)
	}
}

func TestLocalVersionCheckDoesNotRunFiltersOrRefreshIndex(t *testing.T) {
	dir, _, head := versionFixture(t)
	index := filepath.Join(dir, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "wrong.git"))
	r := localVersionCheck(context.Background(), dir, versionReport{VCSRevision: head})
	if r.Status != "current" {
		t.Fatalf("ambient Git binding changed selected source: %+v", r)
	}
	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || !original.ModTime().Equal(current.ModTime()) {
		t.Fatal("read-only check refreshed index")
	}
	t.Setenv("GIT_DIR", "")
	trap := filepath.Join(t.TempDir(), "filter-ran")
	if _, err := gitOutput(dir, "config", "filter.trip.clean", "touch "+trap); err != nil {
		t.Fatal(err)
	}
	r = localVersionCheck(context.Background(), dir, versionReport{VCSRevision: head})
	if r.Status != "unknown" || !strings.Contains(r.Reason, "filters") {
		t.Fatalf("filter was not refused: %+v", r)
	}
	if _, err := os.Stat(trap); !os.IsNotExist(err) {
		t.Fatal("filter executed")
	}
}

func TestHiddenIndexFlagsCannotClaimCurrent(t *testing.T) {
	for _, flag := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			dir, _, head := versionFixture(t)
			if _, err := gitOutput(dir, "update-index", flag, "tracked"); err != nil {
				t.Fatal(err)
			}
			writeFile(t, dir, "tracked", "hidden change")
			r := localVersionCheck(context.Background(), dir, versionReport{VCSRevision: head})
			if r.Status != "unknown" || !strings.Contains(r.Reason, "index flags") {
				t.Fatalf("hidden change = %+v", r)
			}
		})
	}
}

func TestReadOnlyRootVersionCommandsLeaveLegacyStateUntouched(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_SRC", filepath.Join(home, "absent"))
	paths := map[string]string{".config/bitwing/config.yaml": "synthetic old model config\n", ".bitwing/config.json": "{\"source_dir\":\"fixture\"}\n", ".bitwing/repos/fixture/specs/keep": "preserve\n"}
	for name, body := range paths {
		p := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"version", "--output=json"}, {"update", "--check", "-o", "json"}, {"update", "--check", "--pull"}, {"update", "--check", "--to", "HEAD"}, {"update", "--check", "--yes"}, {"update", "--check", "--no-restart"}, {"update", "--check", "--output", "invalid"}} {
		out, err := runCLI(t, newRootCmd(), args...)
		if args[0] == "version" && err != nil {
			t.Fatal(err)
		}
		if args[0] == "update" && err == nil {
			t.Fatalf("expected refused/unknown check: %v %s", args, out)
		}
		if args[0] == "update" && commandFailureCode(err, args) != 2 {
			t.Fatalf("check error exitcode: %v", err)
		}
	}
	for name, body := range paths {
		b, err := os.ReadFile(filepath.Join(home, name))
		if err != nil || string(b) != body {
			t.Fatalf("read-only command changed %s: %v", name, err)
		}
	}
	for _, name := range []string{".bitwing/config.yaml", ".bitwing/notices", ".bitwing/bitwing.db"} {
		if _, err := os.Stat(filepath.Join(home, name)); !os.IsNotExist(err) {
			t.Fatalf("read-only command created %s", name)
		}
	}
}

func TestVersionAndCheckOutputAreWholeJSONRecords(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_SRC", filepath.Join(home, "absent"))
	for _, args := range [][]string{{"version", "--output=json"}, {"version", "--help", "--output=json"}, {"update", "--check", "--output=json"}, {"update", "--help", "--output=json"}} {
		out, _ := runCLI(t, newRootCmd(), args...)
		if strings.Count(out, "\n") != 1 {
			t.Fatalf("not NDJSON: %v %s", args, out)
		}
		var value map[string]any
		if err := json.Unmarshal([]byte(out), &value); err != nil {
			t.Fatal(err)
		}
	}
	plain, _ := runCLI(t, updateCmd(), "--check", "--output=plain")
	if plain != "unknown\n" {
		t.Fatalf("plain check = %q", plain)
	}
	for status, want := range map[string]int{"update_available": 1, "unknown": 2, "diverged": 2} {
		if got := (updateCheckError{status: status}).ExitCode(); got != want {
			t.Fatalf("%s exit = %d", status, got)
		}
	}
}

func TestUpdateCheckRejectsActionOptionsBeforeGit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_SRC", home)
	marker := filepath.Join(home, "git-called")
	script := "#!/bin/sh\nprintf invoked > '" + marker + "'\nexit 99\n"
	if err := os.WriteFile(filepath.Join(home, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, options := range [][]string{{"--pull"}, {"--to", "HEAD"}, {"--yes"}, {"--no-restart"}} {
		args := append([]string{"update", "--check"}, options...)
		out, err := runCLI(t, newRootCmd(), args...)
		if err == nil || !strings.Contains(err.Error(), "--check cannot be combined") || out != "" {
			t.Fatalf("incompatible options %v: %q %v", args, out, err)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("check action option reached Git")
	}
}

func TestReplacementAndGraftsCannotClaimCurrent(t *testing.T) {
	dir, first, second := versionFixture(t)
	if _, err := gitOutput(dir, "replace", second, first); err != nil {
		t.Fatal(err)
	}
	r := localVersionCheck(context.Background(), dir, versionReport{VCSRevision: second})
	if r.Status != "unknown" || !strings.Contains(r.Reason, "replacement") {
		t.Fatalf("replacement check = %+v", r)
	}
	if _, err := gitOutput(dir, "replace", "-d", second); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_GRAFT_FILE", filepath.Join(t.TempDir(), "grafts"))
	r = localVersionCheck(context.Background(), dir, versionReport{VCSRevision: second})
	if r.Status != "unknown" || !strings.Contains(r.Reason, "grafts") {
		t.Fatalf("graft check = %+v", r)
	}
}

func TestUpdateCheckCommandUsesCommonStatusesAndExitCodes(t *testing.T) {
	dir, first, second := versionFixture(t)
	t.Setenv("BITWING_SRC", dir)
	run := func(revision, status string, wantCode int) {
		t.Helper()
		cmd := updateCmdWithTarget(func() updateTarget {
			clean := false
			return updateTarget{Identity: buildIdentity{Revision: revision, Path: "/fixture/bitwing", Dirty: &clean}}
		})
		out, err := runCLI(t, cmd, "--check", "--output=json")
		code := 0
		if err != nil {
			code = commandFailureCode(err, []string{"update", "--check"})
		}
		var report updateCheckReport
		if e := json.Unmarshal([]byte(out), &report); e != nil {
			t.Fatal(e)
		}
		if report.Status != status || code != wantCode || strings.Count(out, "\n") != 1 {
			t.Fatalf("check route: %s code=%d error=%v", out, code, err)
		}
	}
	run(second, "current", 0)
	run(first, "update_available", 1)
	run("", "unknown", 2)
	if _, err := gitOutput(dir, "checkout", "--detach", first); err != nil {
		t.Fatal(err)
	}
	run(second, "ahead", 0)
	writeFile(t, dir, "tracked", "diverged")
	if _, err := gitOutput(dir, "commit", "-qam", "diverged"); err != nil {
		t.Fatal(err)
	}
	run(second, "diverged", 2)
}

func TestExplicitSourceOverridesEnvironmentWithoutChangingIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	configured, _, _ := versionFixture(t)
	chosen, _, head := versionFixture(t)
	t.Setenv("BITWING_SRC", configured)
	clean := false
	cmd := updateCmdWithTarget(func() updateTarget { return updateTarget{Identity: buildIdentity{Revision: head, Dirty: &clean}} })
	out, err := runCLI(t, cmd, "--check", "--dir", chosen, "--output=json")
	if err != nil {
		t.Fatal(err)
	}
	var report updateCheckReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if report.Status != "current" || report.Available.Path != chosen || os.Getenv("BITWING_SRC") != configured {
		t.Fatalf("source override: %s", out)
	}
	out = mustRunCLI(t, versionCmd(), "--dir", chosen, "--output=json")
	var card versionCard
	if err := json.Unmarshal([]byte(out), &card); err != nil {
		t.Fatal(err)
	}
	if card.Source.Path != chosen {
		t.Fatalf("version override = %s", out)
	}
	for _, args := range [][]string{{"version", "--dir", ""}, {"update", "--check", "--dir", ""}, {"update", "--to", ""}} {
		if _, err := runCLI(t, newRootCmd(), args...); err == nil {
			t.Fatalf("empty selector accepted: %v", args)
		}
	}
}
