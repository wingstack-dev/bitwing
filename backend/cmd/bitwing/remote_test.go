package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
)

func TestRoutesRemotelySplitsLedgerVerbsFromLocalOnes(t *testing.T) {
	root := newRootCmd()
	cases := map[string]bool{
		"ticket list":   true,
		"ticket status": true,
		"finding list":  true,
		"chore due":     true,
		"info":          true,
		"group list":    true,
		"backup run":    false,
		"tools surface": false,
		"serve status":  false,
		"config show":   false,
		"update":        false,
		"version":       false,
		"remote status": false,
		"switch":        false,
		"profile list":  false,
	}
	for path, want := range cases {
		cmd, _, err := root.Find(strings.Fields(path))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if got := routesRemotely(cmd); got != want {
			t.Errorf("%s routes remotely = %v, want %v", path, got, want)
		}
	}
	if routesRemotely(root) {
		t.Error("the root command must never route")
	}
}

// Every name in the local set must be a real top-level command, so a rename
// cannot silently send a local verb over ssh.
func TestRemoteLocalCommandsNameRealCommands(t *testing.T) {
	root := newRootCmd()
	known := map[string]bool{"help": true, "completion": true}
	for _, c := range root.Commands() {
		known[c.Name()] = true
	}
	for name := range remoteLocalCommands {
		if !known[name] {
			t.Errorf("remoteLocalCommands names %q, which is not a top-level command", name)
		}
	}
}

func TestRemoteBypassedByExplicitDatabaseOrOff(t *testing.T) {
	t.Setenv("BITWING_DB", "")
	t.Setenv("BITWING_REMOTE", "")
	if remoteBypassed() {
		t.Error("bypassed with neither variable set")
	}
	t.Setenv("BITWING_DB", "/tmp/x.db")
	if !remoteBypassed() {
		t.Error("an explicit database must pin the run locally")
	}
	t.Setenv("BITWING_DB", "")
	t.Setenv("BITWING_REMOTE", "off")
	if !remoteBypassed() {
		t.Error("BITWING_REMOTE=off must pin the run locally")
	}
	t.Setenv("BITWING_REMOTE", "on")
	if remoteBypassed() {
		t.Error("only the exact value off bypasses")
	}
}

func TestRemoteClearReportsWhetherARemoteWasConfigured(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	out := mustRunCLI(t, remoteCmd(), "clear", "-o", "plain")
	if strings.TrimSpace(out) != "absent" {
		t.Errorf("plain output = %q, want absent", out)
	}

	cfg, err := bitwingconfig.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.UpsertHTTPProfile("desktop", "http://desktop:3201", "")
	if err := cfg.SetCurrent("desktop"); err != nil {
		t.Fatal(err)
	}
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}

	out = mustRunCLI(t, remoteCmd(), "clear", "-o", "json")
	var cleared struct {
		Cleared bool `json:"cleared"`
	}
	if err := json.Unmarshal([]byte(out), &cleared); err != nil {
		t.Fatalf("clear output is not JSON: %v\n%s", err, out)
	}
	if !cleared.Cleared {
		t.Error("clearing a configured remote reported cleared = false")
	}
	cfg, err = bitwingconfig.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RoutesAway() {
		t.Error("the remote survived clear")
	}
}

func TestLocalOnlyVerbsRefuseToRunOnARoutedMachine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BITWING_REMOTE", "")
	t.Setenv("BITWING_DB", "")
	cfg, err := bitwingconfig.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.UpsertHTTPProfile("desktop", "http://desktop:3201", "")
	if err := cfg.SetCurrent("desktop"); err != nil {
		t.Fatal(err)
	}
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}
	root := newRootCmd()
	root.SetArgs([]string{"chore", "scheduler", "status", "-o", "json"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	err = root.Execute()
	if err == nil || !strings.Contains(err.Error(), "routes ledger commands to http://desktop:3201") {
		t.Fatalf("scheduler on a routed machine: %v", err)
	}
}

func TestTheProxyRefusesAnythingButLoopback(t *testing.T) {
	if _, err := newProxyServer(&serveOptions{addr: "0.0.0.0:3298", proxy: "http://desktop:3201"}); err == nil {
		t.Fatal("a proxy on 0.0.0.0 would expose the token to the network")
	}
	if _, err := newProxyServer(&serveOptions{addr: "127.0.0.1:3298", proxy: "http://desktop:3201"}); err != nil {
		t.Fatalf("loopback proxy: %v", err)
	}
}
