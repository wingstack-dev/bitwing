package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func requireRg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("ripgrep (rg) not installed")
	}
}

func TestRiplaceRejectsAbsolutePathGlob(t *testing.T) {
	requireRg(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	o := &riplaceOptions{search: "old", replace: "new", glob: filepath.Join(dir, "a.go")}
	err := o.execute(riplaceCmd(), true)
	if err == nil {
		t.Fatal("expected error for absolute-path glob, got nil")
	}
	if !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("error should point at the cwd-relative contract, got: %v", err)
	}
}

func TestRiplaceGlobMatchingNoFilesFailsLoudly(t *testing.T) {
	requireRg(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("old value"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	o := &riplaceOptions{search: "old", replace: "new", glob: "*.nomatch"}
	err := o.execute(riplaceCmd(), true)
	if err == nil {
		t.Fatal("expected nonzero-exit error when glob matches no files, got nil")
	}
	if !strings.Contains(err.Error(), "matched no files") {
		t.Fatalf("error should say the glob matched no files, got: %v", err)
	}
	if !strings.Contains(err.Error(), "*.nomatch") {
		t.Fatalf("error should name the glob, got: %v", err)
	}
}

func TestRiplaceMatchedFilesZeroReplacementsIsBenign(t *testing.T) {
	requireRg(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte("present"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	o := &riplaceOptions{search: "absent", replace: "new", glob: "*.go"}
	if err := o.execute(riplaceCmd(), true); err != nil {
		t.Fatalf("glob selected files but search was absent; expected benign no-op, got: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "present" {
		t.Fatalf("file should be unchanged, got %q", string(data))
	}
}

func TestRiplaceReplacesAcrossGlobSelectedFiles(t *testing.T) {
	requireRg(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte("old old"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	o := &riplaceOptions{search: "old", replace: "new", glob: "*.go"}
	if err := o.execute(riplaceCmd(), true); err != nil {
		t.Fatalf("expected replacement to succeed, got: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new new" {
		t.Fatalf("expected replacement to land, got %q", string(data))
	}
}
