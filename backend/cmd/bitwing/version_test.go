package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVersionJSON(t *testing.T) {
	out := mustRunCLI(t, versionCmd(), "-o", "json")
	var r versionReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("version output not JSON: %v\n%s", err, out)
	}
	if r.Installed == "" || r.GoVersion == "" {
		t.Errorf("report = %+v, want installed and go_version populated", r)
	}
}

func TestVersionPlainIsSingleLine(t *testing.T) {
	out := mustRunCLI(t, versionCmd(), "-o", "plain")
	if strings.Count(out, "\n") != 1 {
		t.Errorf("plain output = %q, want exactly one line", out)
	}
}

func TestShortRev(t *testing.T) {
	if got := shortRev("0123456789abcdef"); got != "0123456789ab" {
		t.Errorf("shortRev = %q", got)
	}
	if got := shortRev("abc"); got != "abc" {
		t.Errorf("shortRev short input = %q", got)
	}
}

func TestUpdateCheckReportsUnknownWithoutInstalledRevision(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	src, _, _ := versionFixture(t)
	t.Setenv("BITWING_SRC", src)
	cmd := updateCmdWithTarget(func() updateTarget { return updateTarget{} })
	out, err := runCLI(t, cmd, "--check", "-o", "json")
	if err == nil {
		t.Fatalf("unstamped installed target claimed current: %s", out)
	}
	var report updateCheckReport
	if e := json.Unmarshal([]byte(out), &report); e != nil {
		t.Fatal(e)
	}
	if report.Status != "unknown" || report.Available.Revision == "" || report.Installed.Revision != "" || commandFailureCode(err, []string{"update", "--check"}) != 2 {
		t.Fatalf("unstamped target: %+v", report)
	}
}

func TestSourceTreeDirty(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if _, err := gitOutput(dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	git("init")
	git("config", "user.email", "test@test")
	git("config", "user.name", "test")
	// hack: inheriting commit.gpgsign makes the fixture fail wherever no key
	// agent is reachable.
	git("config", "commit.gpgsign", "false")
	writeFile(t, dir, "a.txt", "one")
	git("add", "a.txt")
	git("commit", "-m", "init")

	if dirty, err := sourceTreeDirty(dir); err != nil {
		t.Fatal(err)
	} else if dirty {
		t.Error("clean tree reported dirty")
	}

	writeFile(t, dir, "untracked.txt", "two")
	if dirty, err := sourceTreeDirty(dir); err != nil {
		t.Fatal(err)
	} else if !dirty {
		t.Error("untracked file did not mark tree dirty")
	}
}

func TestSourceDirMissing(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("BITWING_SRC", "")
	t.Setenv("HOME", t.TempDir())
	if _, err := sourceDir(); err == nil {
		t.Error("expected error when source checkout is absent")
	}
}
