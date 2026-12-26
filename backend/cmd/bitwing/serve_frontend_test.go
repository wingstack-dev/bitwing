package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFrontendCommandServesTheProductionBuild(t *testing.T) {
	got := strings.Join(frontendCommand(false, "3200"), " ")
	if got != "pnpm exec next start -H 127.0.0.1 -p 3200" {
		t.Errorf("production command = %q", got)
	}
}

func TestFrontendCommandRunsTheDevServerWhenAsked(t *testing.T) {
	got := strings.Join(frontendCommand(true, "3200"), " ")
	if got != "pnpm exec next dev -H 127.0.0.1 -p 3200" {
		t.Errorf("dev command = %q", got)
	}
}

// The build stamp is compared as a string, so the two defaults must be spelled
// identically. Drift fails nothing, it just makes each path rebuild the bundle
// the other built.
func TestTheInstallAndTheServerAgreeOnTheDefaultAPIBase(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", "..", buildFrontendScript))
	if err != nil {
		t.Fatal(err)
	}
	want := "${NEXT_PUBLIC_API_BASE_URL:-" + apiBaseURL(defaultServeAddr) + "}"
	if !strings.Contains(string(script), want) {
		t.Errorf("%s does not default to %q, which is what `bitwing serve` bakes with no --addr;\n"+
			"the two defaults must match or each rebuilds what the other built", buildFrontendScript, want)
	}
}

// fakeBuildRepo lays out a checkout whose build script records the environment
// and directory it was run with.
func fakeBuildRepo(t *testing.T, body string) (frontendDir, record string) {
	t.Helper()
	root := t.TempDir()
	frontendDir = filepath.Join(root, "frontend")
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(frontendDir, 0o755); err != nil {
		t.Fatal(err)
	}
	record = filepath.Join(root, "record")
	script := "#!/usr/bin/env bash\n" +
		"{ echo \"api=$NEXT_PUBLIC_API_BASE_URL\"; echo \"dir=$PWD\"; } >" + record + "\n" +
		body
	if err := os.WriteFile(filepath.Join(root, buildFrontendScript), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	return frontendDir, record
}

func TestEnsureFrontendBuildRunsTheScriptWithTheAPIBase(t *testing.T) {
	frontendDir, record := fakeBuildRepo(t, "echo built\n")
	var out bytes.Buffer
	if err := ensureFrontendBuild(&out, frontendDir, "http://127.0.0.1:9999"); err != nil {
		t.Fatalf("ensureFrontendBuild: %v", err)
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("script did not run: %v", err)
	}
	if !strings.Contains(string(data), "api=http://127.0.0.1:9999") {
		t.Errorf("script did not receive the API base: %s", data)
	}
	// hack: macOS hands out temp dirs under a symlinked /tmp, which the shell resolves.
	root, err := filepath.EvalSymlinks(filepath.Dir(frontendDir))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "dir="+root) {
		t.Errorf("script ran outside the repo root: %s", data)
	}
	if !strings.Contains(out.String(), "built") {
		t.Errorf("script output not streamed: %q", out.String())
	}
}

func TestEnsureFrontendBuildReportsAFailingBuild(t *testing.T) {
	frontendDir, _ := fakeBuildRepo(t, "echo boom >&2\nexit 1\n")
	var out bytes.Buffer
	err := ensureFrontendBuild(&out, frontendDir, "http://127.0.0.1:3201")
	if err == nil {
		t.Fatal("a failing build script must fail the start")
	}
	if !strings.Contains(err.Error(), buildFrontendScript) {
		t.Errorf("error should name the script: %v", err)
	}
}

func TestEnsureFrontendBuildDemandsABuildWhenNothingCanMakeOne(t *testing.T) {
	frontendDir := filepath.Join(t.TempDir(), "frontend")
	if err := os.MkdirAll(frontendDir, 0o755); err != nil {
		t.Fatal(err)
	}
	err := ensureFrontendBuild(&bytes.Buffer{}, frontendDir, "http://127.0.0.1:3201")
	if err == nil {
		t.Fatal("serving no assets at all must be an error, not a silent empty dashboard")
	}
	if !strings.Contains(err.Error(), "--dev") {
		t.Errorf("error should offer the development server: %v", err)
	}
}

func TestEnsureFrontendBuildKeepsAnExistingBuildWithoutAScript(t *testing.T) {
	frontendDir := filepath.Join(t.TempDir(), "frontend")
	if err := os.MkdirAll(filepath.Join(frontendDir, ".next"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontendDir, ".next", "BUILD_ID"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureFrontendBuild(&bytes.Buffer{}, frontendDir, "http://127.0.0.1:3201"); err != nil {
		t.Errorf("a checkout that predates the script should serve what it has: %v", err)
	}
}

func TestEnsureFrontendBuildRejectsDevelopmentAssetsWithoutAScript(t *testing.T) {
	frontendDir := filepath.Join(t.TempDir(), "frontend")
	development := filepath.Join(frontendDir, ".next", "static", "development")
	if err := os.MkdirAll(development, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontendDir, ".next", "BUILD_ID"), []byte("old-production-build"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := ensureFrontendBuild(&bytes.Buffer{}, frontendDir, "http://127.0.0.1:3201")
	if err == nil {
		t.Fatal("development assets with a leftover BUILD_ID must fail production startup")
	}
	for _, want := range []string{development, "--dev"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

func TestServeRunGivesTheFrontendTheResolvedAPIToken(t *testing.T) {
	for _, tc := range []struct {
		name, file, env string
		args            []string
	}{
		{name: "key file", file: "test-key\n"},
		{name: "flag over variable", env: "other-key", args: []string{"--token", "test-key"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths := isolateServeHome(t)
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(filepath.Dir(paths.pid), apiTokenFile), []byte(tc.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("BITWING_API_TOKEN", tc.env)
			t.Setenv("BITWING_SRC", frontendFixture(t, true))
			bin := t.TempDir()
			pnpm := "#!/bin/sh\nprintf '%s' \"$BITWING_API_TOKEN\" >" + bin + "/token\nprintf '%s' \"$*\" >" + bin + "/argv\n"
			if err := os.WriteFile(filepath.Join(bin, "pnpm"), []byte(pnpm), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			args := append([]string{
				"serve", "run", "--dev", "--no-scheduled-backups",
				"--addr", "127.0.0.1:" + freePort(t), "--ui-port", freePort(t),
				"--db", filepath.Join(t.TempDir(), "ledger.db"),
			}, tc.args...)
			_, err := runCLI(t, newRootCmd(), args...)
			if err == nil || !strings.Contains(err.Error(), "frontend exited") {
				t.Fatalf("serve run = %v, want it to end with its frontend", err)
			}
			token, err := os.ReadFile(filepath.Join(bin, "token"))
			if err != nil {
				t.Fatal(err)
			}
			if string(token) != "test-key" {
				t.Errorf("frontend got token %q, want the one the API requires", token)
			}
			argv, err := os.ReadFile(filepath.Join(bin, "argv"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(argv), "test-key") {
				t.Errorf("token leaked into the frontend's argv: %s", argv)
			}
		})
	}
}
