package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// runResolve drives the full root tree, since resolution walks cmd.Root().Find and needs
// every registered command present.
func runResolve(t *testing.T, args ...string) (string, error) {
	t.Helper()
	t.Setenv("BITWING_NO_ONCOMMAND_RECONCILE", "1")
	return runCLI(t, newRootCmd(), append([]string{"tools", "resolve"}, args...)...)
}

func TestResolveReportsCanonicalPathForRealCommand(t *testing.T) {
	out, err := runResolve(t, "--path", "ticket status", "-o", "json")
	if err != nil {
		t.Fatalf("resolve real command errored: %v\n%s", err, out)
	}
	var r struct {
		Path     string `json:"path"`
		Resolved bool   `json:"resolved"`
		Command  string `json:"command"`
	}
	if jerr := json.Unmarshal([]byte(out), &r); jerr != nil {
		t.Fatalf("output not JSON: %v\n%s", jerr, out)
	}
	if !r.Resolved || r.Command != "bitwing ticket status" {
		t.Errorf("report = %+v, want resolved=true command=\"bitwing ticket status\"", r)
	}
}

func TestResolveErrorsOnUnknownSubcommand(t *testing.T) {
	out, err := runResolve(t, "--path", "ticket oldsub")
	if err == nil {
		t.Fatalf("unknown subcommand resolved without error; got:\n%s", out)
	}
	if !strings.Contains(err.Error(), "oldsub") {
		t.Errorf("error = %q, want it to name the unknown token", err)
	}
}

func TestResolveErrorsOnUnknownTopLevel(t *testing.T) {
	if _, err := runResolve(t, "--path", "bogus"); err == nil {
		t.Fatal("unknown top-level command resolved without error")
	}
}

func TestResolveFindsHiddenCommand(t *testing.T) {
	out := mustResolve(t, "--path", "tools surface", "-o", "plain")
	if strings.TrimSpace(out) != "bitwing tools surface" {
		t.Errorf("plain output = %q, want canonical hidden path", out)
	}
}

func TestResolveAcceptsAliasAndPrintsCanonical(t *testing.T) {
	out := mustResolve(t, "--path", "t status", "-o", "plain")
	if strings.TrimSpace(out) != "bitwing ticket status" {
		t.Errorf("alias resolved to %q, want canonical \"bitwing ticket status\"", out)
	}
}

func TestResolvePlainIsSingleLine(t *testing.T) {
	out := mustResolve(t, "--path", "ticket list", "-o", "plain")
	if strings.Count(out, "\n") != 1 {
		t.Errorf("plain output = %q, want exactly one line", out)
	}
}

func TestResolveRejectsFlagTokenInPath(t *testing.T) {
	_, err := runResolve(t, "--path", "ticket list --status")
	if err == nil {
		t.Fatal("flag token in --path was accepted; want rejection")
	}
	if !strings.Contains(err.Error(), "command names only") {
		t.Errorf("error = %q, want a command-names-only message", err)
	}
}

func TestResolveRequiresPath(t *testing.T) {
	if _, err := runResolve(t); err == nil {
		t.Fatal("missing --path was accepted; want required-flag error")
	}
}

func mustResolve(t *testing.T, args ...string) string {
	t.Helper()
	out, err := runResolve(t, args...)
	if err != nil {
		t.Fatalf("resolve %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}
