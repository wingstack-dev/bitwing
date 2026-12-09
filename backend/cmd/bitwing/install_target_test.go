package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadOnlyInstallDestinationUsesGoConfigurationWithoutRunningGo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("GOENV", "off")
	t.Setenv("GOBIN", "")
	t.Setenv("GOPATH", filepath.Join(home, "packages"))
	t.Setenv("GOROOT", filepath.Join(home, "distribution"))
	if err := os.Mkdir(filepath.Join(home, "distribution"), 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(home, "go-ran")
	stub := filepath.Join(home, "go")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\ntouch '"+marker+"'\nexit 99\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	path, reason := readOnlyInstallPath()
	if reason != "" || path != filepath.Join(home, "packages", "bin", "bitwing") {
		t.Fatalf("GOPATH resolution: %q %q", path, reason)
	}
	envfile := filepath.Join(home, "go.env")
	t.Setenv("GOENV", envfile)
	if err := os.WriteFile(envfile, []byte("GOBIN="+filepath.Join(home, "config-bin")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, reason = readOnlyInstallPath()
	if reason != "" || path != filepath.Join(home, "config-bin", "bitwing") {
		t.Fatalf("GOENV resolution: %q %q", path, reason)
	}
	t.Setenv("GOBIN", filepath.Join(home, "explicit-bin"))
	path, reason = readOnlyInstallPath()
	if reason != "" || path != filepath.Join(home, "explicit-bin", "bitwing") {
		t.Fatalf("explicit resolution: %q %q", path, reason)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("read-only resolution executed Go")
	}
	t.Setenv("GOBIN", "")
	t.Setenv("GOENV", "off")
	t.Setenv("GOPATH", home+string(os.PathListSeparator)+"relative")
	if path, reason := readOnlyInstallPath(); path != "" || reason != "native GOPATH is not absolute" {
		t.Fatalf("relative secondary GOPATH: %q %q", path, reason)
	}
}

func TestUpdateCheckMissingTargetAndOpaqueArtifact(t *testing.T) {
	dir, _, _ := versionFixture(t)
	t.Setenv("BITWING_SRC", dir)
	bin := t.TempDir()
	t.Setenv("GOBIN", bin)
	out, err := runCLI(t, newRootCmd(), "update", "--check", "-o", "json")
	var report updateCheckReport
	if e := json.Unmarshal([]byte(out), &report); e != nil {
		t.Fatal(e)
	}
	if report.Status != "update_available" || report.Reason != "install target missing" || report.Installed.Path != filepath.Join(bin, "bitwing") || commandFailureCode(err, []string{"update", "--check"}) != 1 {
		t.Fatalf("missing target: %s %v", out, err)
	}
	marker := filepath.Join(bin, "ran")
	if e := os.WriteFile(filepath.Join(bin, "bitwing"), []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o700); e != nil {
		t.Fatal(e)
	}
	out, err = runCLI(t, newRootCmd(), "update", "--check", "-o", "json")
	if e := json.Unmarshal([]byte(out), &report); e != nil {
		t.Fatal(e)
	}
	if report.Status != "unknown" || report.BlockedReason != "" || commandFailureCode(err, []string{"update", "--check"}) != 2 {
		t.Fatalf("opaque target: %s %v", out, err)
	}
	if _, e := os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("check executed installed artifact")
	}
}

func TestLeadingOutputCheckErrorsKeepExitTwo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	args := []string{"-o", "json", "update", "--check", "--pull"}
	out, err := runCLI(t, newRootCmd(), args...)
	if err == nil || out != "" || !strings.Contains(err.Error(), "--check") || commandFailureCode(err, args) != 2 {
		t.Fatalf("leading output check error: %s %v", out, err)
	}
}
