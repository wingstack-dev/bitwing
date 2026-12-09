package env

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func stubResolver(t *testing.T, look func(string) (string, error), executable func() (string, error), tempDir func() string) {
	t.Helper()
	origLook, origExec, origTemp := lookBitwingPath, osExecutable, osTempDir
	if look != nil {
		lookBitwingPath = look
	}
	if executable != nil {
		osExecutable = executable
	}
	if tempDir != nil {
		osTempDir = tempDir
	}
	t.Cleanup(func() {
		lookBitwingPath, osExecutable, osTempDir = origLook, origExec, origTemp
	})
}

func TestBitwingBinaryPrefersPathInstalledOverEphemeralExecutable(t *testing.T) {
	installed := "/usr/local/bin/bitwing"
	stubResolver(t,
		func(string) (string, error) { return installed, nil },
		func() (string, error) { return "/var/folders/x/T/go-build123/b001/exe/bitwing", nil },
		nil,
	)

	got, err := BitwingBinary()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != installed {
		t.Fatalf("got %q, want the PATH-installed binary %q", got, installed)
	}
}

func TestBitwingBinaryFallsBackToRunningBinaryWhenNotOnPath(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "bitwing")
	if err := os.WriteFile(self, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// safety: point the temp-dir check elsewhere so the real binary is not seen as ephemeral.
	stubResolver(t,
		func(string) (string, error) { return "", exec.ErrNotFound },
		func() (string, error) { return self, nil },
		func() string { return filepath.Join(dir, "nonexistent-tmp") },
	)

	got, err := BitwingBinary()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != self {
		t.Fatalf("got %q, want the running binary %q", got, self)
	}
}

func TestBitwingBinarySkipsEphemeralExecutableAndUsesInstallLocation(t *testing.T) {
	gobin := t.TempDir()
	installed := filepath.Join(gobin, "bitwing")
	if err := os.WriteFile(installed, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOBIN", gobin)
	stubResolver(t,
		func(string) (string, error) { return "", exec.ErrNotFound },
		func() (string, error) { return "/var/folders/x/T/go-build999/b001/exe/bitwing", nil },
		nil,
	)

	got, err := BitwingBinary()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != installed {
		t.Fatalf("got %q, want the GOBIN install %q", got, installed)
	}
}

func TestBitwingBinaryErrorsWhenNoStableBinary(t *testing.T) {
	empty := t.TempDir()
	t.Setenv("GOBIN", "")
	t.Setenv("GOPATH", "")
	t.Setenv("HOME", empty)
	stubResolver(t,
		func(string) (string, error) { return "", exec.ErrNotFound },
		func() (string, error) { return "/var/folders/x/T/go-build999/b001/exe/bitwing", nil },
		nil,
	)

	_, err := BitwingBinary()
	if !errors.Is(err, ErrNoBitwingBinary) {
		t.Fatalf("got %v, want ErrNoBitwingBinary", err)
	}
}

func TestBitwingBinaryResolvedPathIsExecutableWhenExecutableIsEphemeral(t *testing.T) {
	stable, err := exec.LookPath("true")
	if err != nil {
		t.Skipf("no 'true' binary available: %v", err)
	}
	stubResolver(t,
		func(string) (string, error) { return stable, nil },
		func() (string, error) { return "/var/folders/x/T/go-build555/b001/exe/bitwing", nil },
		nil,
	)

	bin, err := BitwingBinary()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := exec.Command(bin).Run(); err != nil {
		t.Fatalf("resolved binary %q is not runnable: %v", bin, err)
	}
}

func TestIsEphemeralBuildPath(t *testing.T) {
	stubResolver(t, nil, nil, func() string { return "/var/folders/abc/T" })
	cases := []struct {
		path string
		want bool
	}{
		{"", true},
		{"/var/folders/abc/T/go-build1811193846/b001/exe/bitwing", true},
		{"/tmp/go-build42/b001/exe/bitwing", true},
		{"/var/folders/abc/T/some/nested/file", true},
		{"/usr/local/bin/bitwing", false},
		{"/Users/dev/go/bin/bitwing", false},
	}
	for _, c := range cases {
		if got := isEphemeralBuildPath(c.path); got != c.want {
			t.Errorf("isEphemeralBuildPath(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}
