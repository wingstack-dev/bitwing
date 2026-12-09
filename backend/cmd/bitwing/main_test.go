package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"

	"gopkg.in/yaml.v3"
)

func TestConfigShowHonorsLocalRoutingOverrides(t *testing.T) {
	for _, override := range []string{"BITWING_REMOTE", "BITWING_DB"} {
		t.Run(override, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("BITWING_DB", "")
			t.Setenv("BITWING_REMOTE", "")
			path := filepath.Join(home, ".bitwing", "bitwing.db")
			if override == "BITWING_DB" {
				path = filepath.Join(home, "recovery.db")
				t.Setenv(override, path)
			} else {
				t.Setenv(override, "off")
			}
			cfg := bitwingconfig.Config{Profile: "desktop"}
			cfg.UpsertHTTPProfile("desktop", "http://desktop:3201", "private-token")
			if err := bitwingconfig.Save(cfg); err != nil {
				t.Fatal(err)
			}
			var config bytes.Buffer
			root := newRootCmd()
			root.SetOut(&config)
			root.SetArgs([]string{"config", "show", "-o", "pretty"})
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(config.String(), "data: "+path) || !strings.Contains(config.String(), "profile: local") {
				t.Fatalf("local override did not report %s: %s", path, config.String())
			}
			if strings.Contains(config.String(), "remote:") || strings.Contains(config.String(), "private-token") {
				t.Fatalf("local override reported a remote or credential: %s", config.String())
			}
		})
	}
}

func TestConfigShowReportsRemoteWithoutOpeningLocalLedger(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := bitwingconfig.Config{}
	cfg.UpsertHTTPProfile("desktop", "http://desktop:3201", "private-token")
	cfg.Profile = "desktop"
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	root := newRootCmd()
	root.SetOut(&out)
	root.SetArgs([]string{"config", "show", "-o", "pretty"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"profile: desktop", "remote: http://desktop:3201", "Local backup:"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "private-token") || strings.Contains(out.String(), "Tracker:") {
		t.Fatalf("remote configuration leaked credentials or reported a local tracker: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".bitwing", "bitwing.db")); !os.IsNotExist(err) {
		t.Fatalf("remote config show opened a local ledger: %v", err)
	}
}

func TestMain(m *testing.M) {
	runServeHelperProcess()
	for _, name := range []string{"BITWING_AGENT", "BITWING_HOLDER"} {
		_ = os.Unsetenv(name)
	}
	os.Exit(m.Run())
}

func TestSuiteDoesNotInheritLiveCycleEnv(t *testing.T) {
	for _, name := range []string{"BITWING_AGENT", "BITWING_HOLDER"} {
		if value, ok := os.LookupEnv(name); ok && value != "" {
			t.Errorf("%s = %q at suite start", name, value)
		}
	}
}

func TestHolderIgnoresRemovedSessionEnv(t *testing.T) {
	t.Setenv("BITWING_HOLDER", "")
	t.Setenv("BITWING_SESSION", "retired-session")
	if got := holderFromEnv("actor"); got != "actor" {
		t.Fatalf("holder = %q, want actor fallback", got)
	}
}

func TestConfigCommandMigratesRemovedUserConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".bitwing")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"agent_backend":"gone","default_owner":"gone","github_token":"gone","future":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	modelPath := filepath.Join(home, ".config", "bitwing", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(modelPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modelPath, []byte("models: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	specDir := filepath.Join(home, ".bitwing", "repos", "bitwing", "specs")
	if err := os.MkdirAll(specDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(specDir, "old.yaml"), []byte("id: old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := newRootCmd()
	root.SetArgs([]string{"config", "show", "-o", "pretty"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("legacy config.json was not converted on startup")
	}
	raw, err := os.ReadFile(filepath.Join(dir, bitwingconfig.ConfigFileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "agent_backend") || strings.Contains(string(raw), "default_owner") || strings.Contains(string(raw), "github_token") {
		t.Fatalf("removed config keys survived command startup: %s", raw)
	}
	var fields map[string]any
	if err := yaml.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["future"] != true {
		t.Fatalf("unrelated config key was lost: %s", raw)
	}
	for _, removed := range []string{modelPath, specDir} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Fatalf("removed state remains after command startup: %s", removed)
		}
	}
}

func TestInitForceRepairsMalformedUserConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".bitwing")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"broken"`), 0o600); err != nil {
		t.Fatal(err)
	}
	root := newRootCmd()
	root.SetArgs([]string{"init", "--force"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("init --force left the malformed config.json in place")
	}
	raw, err := os.ReadFile(filepath.Join(dir, bitwingconfig.ConfigFileName))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := yaml.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("init --force left malformed config: %v: %s", err, raw)
	}
}

func TestInitRecordsCheckoutOnlyWhenItEnclosesTheCaller(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(home)
	root := filepath.Join(home, "checkout")
	cmdDir := filepath.Join(root, "backend", "cmd", "bitwing")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := mustRunCLI(t, initCmd(), "-o", "pretty")
	if !strings.Contains(out, "source_dir is unset") {
		t.Fatalf("init outside checkout: %s", out)
	}
	t.Chdir(cmdDir)
	mustRunCLI(t, initCmd(), "-o", "pretty")
	cfg, err := bitwingconfig.Load()
	if err != nil || cfg.SourceDir != root {
		t.Fatalf("source_dir = %q, want %q: %v", cfg.SourceDir, root, err)
	}
}
