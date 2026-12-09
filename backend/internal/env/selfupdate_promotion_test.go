package env

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromotionFailureRestoresInstalledBinaryAndFrontend(t *testing.T) {
	stages := []struct {
		name string
		fail func(paths promotionPaths, old, new string) bool
	}{
		{"backup frontend", func(p promotionPaths, old, new string) bool { return old == p.ui && new == p.uiBackup }},
		{"install frontend", func(p promotionPaths, old, new string) bool { return old == p.frontend && new == p.ui }},
		{"backup binary", func(p promotionPaths, old, new string) bool { return old == p.bin && new == p.binBackup }},
		{"install binary", func(p promotionPaths, old, new string) bool { return old == p.binary && new == p.bin }},
	}
	for _, stage := range stages {
		t.Run(stage.name, func(t *testing.T) {
			paths := newPromotionPaths(t)
			failed := false
			fs := osPromotionFS
			fs.rename = func(old, new string) error {
				if !failed && stage.fail(paths, old, new) {
					failed = true
					return errors.New("injected promotion failure")
				}
				return os.Rename(old, new)
			}
			if err := promoteBitwingCandidateFS(paths.binary, paths.bin, paths.frontend, paths.ui, fs); err == nil {
				t.Fatal("promotion unexpectedly succeeded")
			}
			assertFile(t, paths.bin, "old-binary")
			assertFile(t, filepath.Join(paths.ui, "BUILD_ID"), "old-ui")
		})
	}
}

func TestPromotionReportsFailedRollbackWithRecoveryPaths(t *testing.T) {
	paths := newPromotionPaths(t)
	fs := osPromotionFS
	fs.rename = func(old, new string) error {
		switch {
		case old == paths.binary && new == paths.bin:
			return errors.New("candidate rename failed")
		case old == paths.binBackup && new == paths.bin:
			return errors.New("binary restore failed")
		case old == paths.uiBackup && new == paths.ui:
			return errors.New("frontend restore failed")
		default:
			return os.Rename(old, new)
		}
	}
	err := promoteBitwingCandidateFS(paths.binary, paths.bin, paths.frontend, paths.ui, fs)
	if err == nil {
		t.Fatal("promotion unexpectedly succeeded")
	}
	for _, want := range []string{
		"install bitwing candidate: candidate rename failed",
		"restore installed binary from recovery backup " + paths.binBackup + ": binary restore failed",
		"restore installed frontend from recovery backup " + paths.uiBackup + ": frontend restore failed",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q:\n%v", want, err)
		}
	}
	assertFile(t, paths.binBackup, "old-binary")
	assertFile(t, filepath.Join(paths.uiBackup, "BUILD_ID"), "old-ui")
}

type promotionPaths struct {
	binary, bin, binBackup, frontend, ui, uiBackup string
}

func newPromotionPaths(t *testing.T) promotionPaths {
	t.Helper()
	root := t.TempDir()
	p := promotionPaths{
		binary:   filepath.Join(root, "candidate", "bitwing"),
		bin:      filepath.Join(root, "bin", "bitwing"),
		frontend: filepath.Join(root, "candidate-ui"),
		ui:       filepath.Join(root, "frontend", ".next"),
	}
	p.binBackup = p.bin + ".previous"
	p.uiBackup = p.ui + ".previous"
	writeTestFile(t, p.binary, "new-binary")
	writeTestFile(t, p.bin, "old-binary")
	writeTestFile(t, filepath.Join(p.frontend, "BUILD_ID"), "new-ui")
	writeTestFile(t, filepath.Join(p.ui, "BUILD_ID"), "old-ui")
	return p
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(body) != want {
		t.Fatalf("%s = %q, want %q", path, body, want)
	}
}
