package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestStartPreservesRunningServiceAndEffectiveOptions(t *testing.T) {
	paths := isolateServeHome(t)
	pid, port := startServeHelper(t)
	options := &serveOptions{addr: "127.0.0.1:" + port, noUI: true, db: filepath.Join(t.TempDir(), "ledger.db")}
	recordRunFor(t, paths, pid, options)
	writePersistedOptions(paths.opts, options)
	before, _ := os.ReadFile(paths.opts)
	out, err := runCLI(t, newRootCmd(), "serve", "start", "--addr", "127.0.0.1:"+freePort(t), "--no-ui", "--db", filepath.Join(t.TempDir(), "new.db"), "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var receipt serviceReceipt
	if err = json.Unmarshal([]byte(out), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.Outcome != "already_running" || receipt.PID != pid || receipt.Warning == "" || receipt.Readiness != "not_ready" || receipt.Effective.Addr != options.addr {
		t.Fatalf("retained receipt: %s", out)
	}
	after, _ := os.ReadFile(paths.opts)
	if string(before) != string(after) || !processAlive(pid) {
		t.Fatal("start changed live service")
	}
}

func TestReusedPIDRecordNeverSignalsUnrelatedProcess(t *testing.T) {
	paths := isolateServeHome(t)
	pid := liveForeignPID(t)
	if e := os.WriteFile(paths.pid, []byte(strconv.Itoa(pid)), 0o600); e != nil {
		t.Fatal(e)
	}
	rec := runningServeRecord{PID: pid, Birth: "a previous process", persistedServeOptions: persistedServeOptions{Addr: "127.0.0.1:" + freePort(t), NoUI: true}}
	b, _ := json.Marshal(rec)
	if e := os.WriteFile(runRecordPath(paths.runs, pid), b, 0o600); e != nil {
		t.Fatal(e)
	}
	for _, action := range []string{"start", "stop", "restart"} {
		out, e := runCLI(t, newRootCmd(), "serve", action, "-o", "json")
		if e == nil || commandFailureCode(e, []string{"serve", action}) != 2 {
			t.Fatalf("%s accepted reused PID: %v", action, e)
		}
		var receipt serviceReceipt
		if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.Outcome != "unverified" || receipt.Ownership != "unknown" {
			t.Fatalf("unknown ownership receipt: %s %v", out, err)
		}
		if !processAlive(pid) {
			t.Fatalf("%s signaled unrelated process", action)
		}
	}
}

func TestServeInspectionAndBadArgumentsLeaveFreshHomeUntouched(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GOBIN", filepath.Join(home, "bin"))
	t.Setenv("BITWING_REMOTE", "off")
	for _, args := range [][]string{{"serve"}, {"serve", "status", "-o", "json"}, {"serve", "logs"}, {"serve", "start", "--help", "-o", "json"}, {"serve", "start", "-o", "bad"}, {"serve", "start", "--addr", "nonsense"}, {"serve", "start", "--ui-port", "0"}, {"serve", "stop", "unexpected"}, {"serve", "logs", "--limit", "-1"}} {
		_, _ = runCLI(t, newRootCmd(), args...)
		entries, e := os.ReadDir(home)
		if e != nil {
			t.Fatal(e)
		}
		if len(entries) != 0 {
			t.Fatalf("%v wrote %v", args, entries)
		}
	}
}

func TestServiceLogsBoundRecordsAndEncodeEachLine(t *testing.T) {
	paths := isolateServeHome(t)
	if e := os.WriteFile(paths.log, []byte(strings.Repeat("line\n", 100)), 0o600); e != nil {
		t.Fatal(e)
	}
	out, e := runCLI(t, newRootCmd(), "serve", "logs", "-o", "json")
	if e != nil {
		t.Fatal(e)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 40 {
		t.Fatalf("got %d lines", len(lines))
	}
	for _, line := range lines {
		var record map[string]string
		if e = json.Unmarshal([]byte(line), &record); e != nil || record["kind"] != "log" || record["line"] != "line" {
			t.Fatalf("record %q: %v", line, e)
		}
	}
	out, e = runCLI(t, newRootCmd(), "serve", "logs", "--limit", "0")
	if e != nil || out != "" {
		t.Fatalf("zero tail: %q %v", out, e)
	}
}

func TestServiceBuildUsesRunningImageAfterInstalledReplacement(t *testing.T) {
	if runningArtifactPath(os.Getpid()) == "" {
		t.Skip("OS has no running-image artifact reader")
	}
	paths := isolateServeHome(t)
	pid, port := startServeHelper(t)
	recordRunFor(t, paths, pid, &serveOptions{addr: "127.0.0.1:" + port, noUI: true})
	target := filepath.Join(t.TempDir(), "bitwing")
	t.Setenv("GOBIN", filepath.Dir(target))
	body, e := os.ReadFile(runningArtifactPath(pid))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(target, body, 0o700); e != nil {
		t.Fatal(e)
	}
	owner := recordedOwner(paths, pid, pidFromFile, "127.0.0.1:"+port)
	first := serveBuild(owner)
	if first.Status != "match" {
		t.Fatalf("same image: %+v", first)
	}
	if e = os.WriteFile(target+".new", []byte("different dirty artifact"), 0o700); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(target+".new", target); e != nil {
		t.Fatal(e)
	}
	second := serveBuild(owner)
	if second.Status != "different" || first.Running.SHA256 != second.Running.SHA256 {
		t.Fatalf("replacement lost running image: %+v", second)
	}
	if e = os.Remove(target); e != nil {
		t.Fatal(e)
	}
	if got := serveBuild(owner); got.Status != "unknown" {
		t.Fatalf("missing artifact: %+v", got)
	}
}

func TestServeReadinessVerifiesAuthenticatedChildPID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]int{"pid": 123})
	}))
	defer server.Close()
	if err := serveAnswersAsPID(server.URL, 123, "fixture-token"); err != nil {
		t.Fatalf("authenticated child rejected: %v", err)
	}
	if err := serveAnswersAsPID(server.URL, 999, "fixture-token"); err == nil {
		t.Fatal("wrong child accepted")
	}
	err := serveAnswersAsPID(server.URL, 123, "")
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "BITWING_API_TOKEN") {
		t.Fatalf("missing credential error = %v, want a token rejection", err)
	}
}

func TestAbsentRestartUsesStartDefaultsWithoutChangingUpdatePolicy(t *testing.T) {
	isolateServeHome(t)
	db := filepath.Join(t.TempDir(), "controlled.db")
	t.Setenv("BITWING_DB", db)
	t.Setenv("BITWING_REMOTE", "off")
	called := false
	halt := errors.New("fixture start boundary")
	cmd := serveActionCmdWithStart("restart", func(_ io.Writer, o *serveOptions) (bool, error) {
		called = true
		if o.addr != defaultServeAddr || o.uiPort != "3200" || o.db != db || o.noUI || o.localDB {
			t.Fatalf("restart defaults: %+v", o)
		}
		return false, halt
	})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"-o", "json"})
	if e := cmd.Execute(); e == nil || !strings.Contains(e.Error(), halt.Error()) || !called {
		t.Fatalf("absent restart did not reach start: %v", e)
	}
}

func TestWaitForHealthNamesTheEndpointThatTimedOut(t *testing.T) {
	url := "http://127.0.0.1:" + freePort(t) + "/healthz"
	err := waitForHealth(url, 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), url) || !strings.Contains(err.Error(), "300ms") {
		t.Fatalf("timeout error = %v, want the endpoint and the wait", err)
	}
}
