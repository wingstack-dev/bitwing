package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddBuildCheckoutBuildsRevWithoutMovingHead(t *testing.T) {
	for _, tool := range []string{"git", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}

	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		full := append([]string{
			"-C", repo,
			"-c", "user.name=t", "-c", "user.email=t@t",
			"-c", "commit.gpgsign=false",
		}, args...)
		out, err := exec.Command("git", full...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	writeMain := func(version string) {
		t.Helper()
		p := filepath.Join(repo, "backend", "cmd", "bitwing", "main.go")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		src := "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"" + version + "\") }\n"
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	git("init", "-q")
	if err := os.MkdirAll(filepath.Join(repo, "backend"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "backend", "go.mod"), []byte("module buildtarget\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeMain("v1-old")
	git("add", "-A")
	git("commit", "-q", "-m", "v1")
	oldRev := git("rev-parse", "HEAD")

	writeMain("v2-new")
	git("add", "-A")
	git("commit", "-q", "-m", "v2")
	headBefore := git("rev-parse", "HEAD")
	if oldRev == headBefore {
		t.Fatal("test setup: the two commits share a hash")
	}

	wt, cleanup, err := addBuildCheckout(repo, oldRev)
	if err != nil {
		t.Fatalf("addBuildCheckout: %v", err)
	}

	if got := git("rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("source HEAD moved: %s != %s", got, headBefore)
	}
	if got := gitOutOrFail(t, wt, "rev-parse", "HEAD"); got != oldRev {
		t.Fatalf("worktree HEAD = %s, want the old rev %s", got, oldRev)
	}

	gobin := t.TempDir()
	install := exec.Command("go", "install", "./cmd/bitwing")
	install.Dir = filepath.Join(wt, "backend")
	install.Env = append(os.Environ(), "GOBIN="+gobin)
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("go install from worktree: %v\n%s", err, out)
	}
	out, err := exec.Command(filepath.Join(gobin, "bitwing")).Output()
	if err != nil {
		t.Fatalf("running installed binary: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "v1-old" {
		t.Fatalf("installed binary printed %q, want the built rev's %q", got, "v1-old")
	}

	cleanup()

	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree dir survived cleanup: %v", err)
	}
	if got := git("rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("source HEAD moved after cleanup: %s != %s", got, headBefore)
	}
}

func TestUpdateToRollbackFailureAndForwardAreTransactional(t *testing.T) {
	for _, tool := range []string{"git", "go", "bash"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}

	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		full := append([]string{
			"-C", repo,
			"-c", "user.name=t", "-c", "user.email=t@t",
			"-c", "commit.gpgsign=false",
		}, args...)
		out, err := exec.Command("git", full...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	writeVersion := func(version, buildBody string) string {
		t.Helper()
		mainPath := filepath.Join(repo, "backend", "cmd", "bitwing", "main.go")
		if err := os.MkdirAll(filepath.Dir(mainPath), 0o755); err != nil {
			t.Fatal(err)
		}
		source := `package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime/debug"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		revision := ""
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					revision = setting.Value
				}
			}
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"vcs_revision": revision})
		return
	}
	fmt.Println("` + version + `")
}

`
		if err := os.WriteFile(mainPath, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(repo, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		build := "#!/usr/bin/env bash\nset -euo pipefail\nmkdir -p frontend/.next\n" + buildBody + "\n"
		if err := os.WriteFile(filepath.Join(repo, "bin", "build-frontend.sh"), []byte(build), 0o755); err != nil {
			t.Fatal(err)
		}
		git("add", "backend", "bin", "frontend")
		git("commit", "-q", "-m", "feat: "+version)
		return git("rev-parse", "HEAD")
	}

	git("init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(repo, "backend"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "backend", "go.mod"), []byte("module updatefixture\n\ngo 1.25\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "frontend"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "frontend", "source.txt"), []byte("source\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldRev := writeVersion("old", "printf 'old-assets\\n' > frontend/.next/BUILD_ID")
	badRev := writeVersion("bad", "printf 'bad-assets\\n' > frontend/.next/BUILD_ID\necho deliberate frontend failure >&2\nexit 42")
	newRev := writeVersion("new", "printf 'new-assets\\n' > frontend/.next/BUILD_ID")

	gobin := t.TempDir()
	t.Setenv("BITWING_SRC", repo)
	t.Setenv("GOBIN", gobin)
	t.Setenv("BITWING_INSTALL_LOCK_DIR", filepath.Join(t.TempDir(), "install.lock"))
	t.Setenv("HOME", t.TempDir())

	runUpdate := func(rev string) error {
		t.Helper()
		cmd := updateCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"--to", rev, "--yes", "--no-restart"})
		err := cmd.Execute()
		if err != nil && !strings.Contains(out.String(), "deliberate frontend failure") {
			t.Logf("update output:\n%s", out.String())
		}
		return err
	}
	installed := filepath.Join(gobin, "bitwing")
	assets := filepath.Join(repo, "frontend", ".next", "BUILD_ID")
	assertInstalled := func(version, revision, asset string) {
		t.Helper()
		out, err := exec.Command(installed).CombinedOutput()
		if err != nil {
			t.Fatalf("run installed binary: %v\n%s", err, out)
		}
		if got := strings.TrimSpace(string(out)); got != version {
			t.Fatalf("installed binary = %q, want %q", got, version)
		}
		metadata, err := exec.Command(installed, "version", "-o", "json").CombinedOutput()
		if err != nil {
			t.Fatalf("read build identity: %v\n%s", err, metadata)
		}
		if !strings.Contains(string(metadata), revision) {
			t.Fatalf("installed binary lost exact revision %s:\n%s", revision, metadata)
		}
		body, err := os.ReadFile(assets)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(body)); got != asset {
			t.Fatalf("installed frontend = %q, want %q", got, asset)
		}
	}

	if err := runUpdate(oldRev); err != nil {
		t.Fatalf("exact rollback: %v", err)
	}
	assertInstalled("old", oldRev, "old-assets")

	if err := runUpdate(badRev); err == nil {
		t.Fatal("exact update accepted the deliberately failing frontend")
	}
	assertInstalled("old", oldRev, "old-assets")

	if err := runUpdate(newRev); err != nil {
		t.Fatalf("exact forward update: %v", err)
	}
	assertInstalled("new", newRev, "new-assets")
}

func TestInstallUpdateCandidateKeepsOrdinaryAndExactPathsSeparate(t *testing.T) {
	originalOrdinary, originalExact := installOrdinaryUpdate, installExactUpdate
	t.Cleanup(func() {
		installOrdinaryUpdate, installExactUpdate = originalOrdinary, originalExact
	})
	var ordinary, exact int
	installOrdinaryUpdate = func(repo, binDir string) error {
		ordinary++
		if repo != "working" || binDir != "/private/bin" {
			t.Fatalf("ordinary repo = %q", repo)
		}
		return nil
	}
	installExactUpdate = func(build, source, target, binDir string) error {
		exact++
		if build != "detached" || source != "source" || target != "abc" || binDir != "/private/bin" {
			t.Fatalf("exact args = %q, %q, %q", build, source, target)
		}
		return nil
	}

	if err := installUpdateCandidate("", "working", "source", "abc", "/private/bin"); err != nil {
		t.Fatal(err)
	}
	if ordinary != 1 || exact != 0 {
		t.Fatalf("ordinary calls = %d, exact calls = %d; want 1, 0", ordinary, exact)
	}
	if err := installUpdateCandidate("abc", "detached", "source", "abc", "/private/bin"); err != nil {
		t.Fatal(err)
	}
	if ordinary != 1 || exact != 1 {
		t.Fatalf("ordinary calls = %d, exact calls = %d; want 1, 1", ordinary, exact)
	}
}

func gitOutOrFail(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git -C %s %v: %v", dir, args, err)
	}
	return strings.TrimSpace(string(out))
}
