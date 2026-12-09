//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestServiceDiscoveryAndControlStayWithinSelectedHome(t *testing.T) {
	primary := isolateServeHome(t)
	pid, port := startServeHelper(t)
	options := &serveOptions{addr: "127.0.0.1:" + port, noUI: true}
	recordRunFor(t, primary, pid, options)
	writePersistedOptions(primary.opts, options)
	original, _ := os.ReadFile(runRecordPath(primary.runs, pid))
	birth := serveProcessBirth(pid)
	privateHome := t.TempDir()
	t.Setenv("HOME", privateHome)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(privateHome, "config"))
	bin := t.TempDir()
	marker := filepath.Join(bin, "port-probed")
	script := fmt.Sprintf("#!/bin/sh\nprintf probe > '%s'\nprintf 'p%d\\ncbitwing\\n'\n", marker, pid)
	if e := os.WriteFile(filepath.Join(bin, "lsof"), []byte(script), 0o700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, e := runCLI(t, newRootCmd(), "serve", "status", "-o", "json")
	var report serviceReceipt
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if report.State != "stopped" || report.PID != 0 || commandFailureCode(e, []string{"serve", "status"}) != 1 {
		t.Fatalf("fresh home adopted another service: %s %v", out, e)
	}
	if _, e = os.Stat(marker); !os.IsNotExist(e) {
		t.Fatalf("fresh home scanned global default port: %v", e)
	}
	private, e := resolveServePaths()
	if e != nil {
		t.Fatal(e)
	}
	writePersistedOptions(private.opts, options)
	for _, recordKind := range []string{"legacy-port", "legacy-record", "scoped-record"} {
		if recordKind != "legacy-port" {
			// safety: a copied old record must not authorize another home's process.
			rec := runningServeRecord{PID: pid, Birth: birth, persistedServeOptions: persistOptions(options)}
			body, _ := json.Marshal(rec)
			if recordKind == "scoped-record" {
				body = original
			}
			if e = os.WriteFile(runRecordPath(private.runs, pid), body, 0o600); e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(private.pid, []byte(strconv.Itoa(pid)), 0o600); e != nil {
				t.Fatal(e)
			}
		}
		for _, action := range []string{"start", "stop", "restart"} {
			out, e = runCLI(t, newRootCmd(), "serve", action, "-o", "json")
			if e == nil || commandFailureCode(e, []string{"serve", action}) != 2 {
				t.Fatalf("cross-home %s accepted: %s %v", action, out, e)
			}
			if !processAlive(pid) || serveProcessBirth(pid) != birth {
				t.Fatalf("cross-home %s changed primary process", action)
			}
		}
	}
	current, _ := os.ReadFile(runRecordPath(primary.runs, pid))
	if string(current) != string(original) {
		t.Fatal("primary record changed")
	}
}

func TestServiceScopeAcceptsCanonicalHomeAlias(t *testing.T) {
	paths := isolateServeHome(t)
	home, _ := os.UserHomeDir()
	pid, port := startServeHelper(t)
	recordRunFor(t, paths, pid, &serveOptions{addr: "127.0.0.1:" + port, noUI: true})
	alias := filepath.Join(t.TempDir(), "home-link")
	if e := os.Symlink(home, alias); e != nil {
		t.Fatal(e)
	}
	t.Setenv("HOME", alias)
	selected, e := inspectServePaths()
	if e != nil {
		t.Fatal(e)
	}
	if owner := findServeOwner(selected); !owner.ours || owner.pid != pid {
		t.Fatalf("canonical alias lost ownership: %+v", owner)
	}
}
