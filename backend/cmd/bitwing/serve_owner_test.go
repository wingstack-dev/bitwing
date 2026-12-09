package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// isolateServeHome keeps port discovery off any daemon really running here.
const serveExecutable = "bitwing"

func isolateServeHome(t *testing.T) servePaths {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	paths, err := resolveServePaths()
	if err != nil {
		t.Fatalf("resolveServePaths: %v", err)
	}
	writePersistedOptions(paths.opts, &serveOptions{addr: "127.0.0.1:" + freePort(t)})
	return paths
}

func recordRunFor(t *testing.T, paths servePaths, pid int, o *serveOptions) {
	t.Helper()
	data, err := json.Marshal(runningServeRecord{PID: pid, Birth: serveProcessBirth(pid), StateRoot: canonicalServeRoot(filepath.Dir(paths.pid)), persistedServeOptions: persistOptions(o)})
	if err != nil {
		t.Fatalf("marshal record: %v", err)
	}
	if err := os.WriteFile(runRecordPath(paths.runs, pid), data, 0o644); err != nil {
		t.Fatalf("write record: %v", err)
	}
}

// liveForeignPID starts a live process that is not this one.
func liveForeignPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return pid
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := portOf(ln.Addr().String())
	if err := ln.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return port
}

func TestPortOf(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:3201":         "3201",
		":3201":                  "3201",
		"localhost:3200":         "3200",
		"localhost:3200/":        "3200",
		"[::1]:3201":             "3201",
		"no-port-here":           "",
		"127.0.0.1:0":            "0",
		"http://127.0.0.1:39201": "39201",
	}
	for addr, want := range cases {
		if got := portOf(addr); got != want {
			t.Errorf("portOf(%q) = %q, want %q", addr, got, want)
		}
	}
}

func TestServeAddrCandidatesKeepEveryLiveRunsAddress(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	paths, err := resolveServePaths()
	if err != nil {
		t.Fatal(err)
	}

	if got := serveAddrCandidates(paths); len(got) != 1 || got[0] != defaultServeAddr {
		t.Errorf("with no records: %v, want just the compiled default %q", got, defaultServeAddr)
	}

	writePersistedOptions(paths.opts, &serveOptions{addr: "127.0.0.1:4444"})
	if got := serveAddrCandidates(paths); len(got) != 1 || got[0] != "127.0.0.1:4444" {
		t.Errorf("with serve.json: %v, want just 127.0.0.1:4444", got)
	}

	daemon := liveForeignPID(t)
	recordRunFor(t, paths, daemon, &serveOptions{addr: "127.0.0.1:6666"})
	endPoke := writeRunningServeRecord(paths.runs, &serveOptions{addr: "127.0.0.1:39401"})
	older := time.Now().Add(-time.Minute)
	if err := os.Chtimes(runRecordPath(paths.runs, daemon), older, older); err != nil {
		t.Fatal(err)
	}
	want := []string{"127.0.0.1:6666", "127.0.0.1:39401", "127.0.0.1:4444"}
	if got := serveAddrCandidates(paths); !slices.Equal(got, want) {
		t.Errorf("during a poke: %v, want %v", got, want)
	}

	endPoke()
	want = []string{"127.0.0.1:6666", "127.0.0.1:4444"}
	if got := serveAddrCandidates(paths); !slices.Equal(got, want) {
		t.Errorf("after the poke: %v, want %v -- the daemon's own address survived it", got, want)
	}

	if got := serveAPIAddr(paths); got != "127.0.0.1:6666" {
		t.Errorf("serveAPIAddr = %q, want the longest-serving run's 127.0.0.1:6666", got)
	}
}

func TestServeOptionsForOwnerIgnoresAnotherProcessesRunRecord(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	paths, err := resolveServePaths()
	if err != nil {
		t.Fatal(err)
	}
	managed := &serveOptions{addr: "127.0.0.1:3201", uiPort: "3200", db: "/managed.db"}
	writePersistedOptions(paths.opts, managed)
	throwaway := &serveOptions{addr: "127.0.0.1:39401", uiPort: "3200", db: "/throwaway.db", noUI: true}
	defer writeRunningServeRecord(paths.runs, throwaway)()

	got := serveOptionsForOwner(paths, serveOwner{pid: liveForeignPID(t), source: pidFromFile, ours: true})
	if got.addr != managed.addr || got.db != managed.db || got.noUI {
		t.Errorf("restarting another daemon used the run record: %+v", got)
	}

	got = serveOptionsForOwner(paths, serveOwner{pid: os.Getpid(), source: pidFromPort, ours: true})
	if got.addr != throwaway.addr || got.db != throwaway.db || !got.noUI {
		t.Errorf("restarting the recorded daemon ignored its own record: %+v", got)
	}
}

func TestServeURLsReportTheDaemonsOwnAddressesThroughAPoke(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	paths, err := resolveServePaths()
	if err != nil {
		t.Fatal(err)
	}
	daemon := serveOwner{pid: os.Getpid(), source: pidFromPort, ours: true, addr: "127.0.0.1:3201"}
	defer writeRunningServeRecord(paths.runs, &serveOptions{addr: "127.0.0.1:3201", uiPort: "3200"})()

	poke := liveForeignPID(t)
	recordRunFor(t, paths, poke, &serveOptions{addr: "127.0.0.1:39401", noUI: true})

	api, ui := serveURLs(paths, daemon)
	if api != "http://127.0.0.1:3201" || ui != "http://localhost:3200" {
		t.Errorf("during the poke: api = %q, ui = %q; want the daemon's own addresses", api, ui)
	}

	if err := os.Remove(runRecordPath(paths.runs, poke)); err != nil {
		t.Fatal(err)
	}
	api, ui = serveURLs(paths, daemon)
	if api != "http://127.0.0.1:3201" || ui != "http://localhost:3200" {
		t.Errorf("after the poke: api = %q, ui = %q; want the daemon's own addresses", api, ui)
	}

	// safety: a daemon no record describes is still reported on the port it was found on.
	api, _ = serveURLs(paths, serveOwner{pid: liveForeignPID(t), source: pidFromPort, ours: true, addr: "127.0.0.1:3301"})
	if api != "http://127.0.0.1:3301" {
		t.Errorf("api = %q, want the address it was found on", api)
	}
}

func TestRunRecordFromADeadProcessDescribesNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	paths, err := resolveServePaths()
	if err != nil {
		t.Fatal(err)
	}
	pidAboveAnyLiveProcess := 2147480000
	if err := os.WriteFile(runRecordPath(paths.runs, pidAboveAnyLiveProcess), []byte(`{"pid":2147480000,"addr":"127.0.0.1:39401"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec, ok := runRecordFor(paths.runs, pidAboveAnyLiveProcess); ok {
		t.Errorf("a dead process's record was believed: %+v", rec)
	}
	if _, err := os.Stat(runRecordPath(paths.runs, pidAboveAnyLiveProcess)); err != nil {
		t.Errorf("read-only inspection removed stale record: %v", err)
	}
	if got := serveAPIAddr(paths); got != defaultServeAddr {
		t.Errorf("serveAPIAddr = %q, want the compiled default %q", got, defaultServeAddr)
	}
}

func TestWriteRunningServeRecordClearsOnlyItsOwnRecord(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	paths, err := resolveServePaths()
	if err != nil {
		t.Fatal(err)
	}
	other := liveForeignPID(t)
	recordRunFor(t, paths, other, &serveOptions{addr: "127.0.0.1:3201"})

	endRun := writeRunningServeRecord(paths.runs, &serveOptions{addr: "127.0.0.1:39401"})
	endRun()
	if _, err := os.Stat(runRecordPath(paths.runs, os.Getpid())); !os.IsNotExist(err) {
		t.Errorf("the run left its own record behind: %v", err)
	}
	if _, ok := runRecordFor(paths.runs, other); !ok {
		t.Error("a run's exit took another live run's record with it")
	}
}

func TestBuildServeStatusReportsAPortDiscoveredDaemonAsRunning(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	paths, err := resolveServePaths()
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer api.Close()
	addr := strings.TrimPrefix(api.URL, "http://")
	writePersistedOptions(paths.opts, &serveOptions{addr: addr, noUI: true})

	r := buildServeStatus(paths, serveOwner{
		pid: 4242, source: pidFromPort, command: serveExecutable, ours: true, addr: addr,
	})
	if !r.Running {
		t.Error("running = false for a daemon holding its own port")
	}
	if r.PID != 4242 {
		t.Errorf("pid = %d, want 4242", r.PID)
	}
	if r.PIDSource != string(pidFromPort) {
		t.Errorf("pid_source = %q, want %q", r.PIDSource, pidFromPort)
	}
	if !r.APIHealthy || !r.Healthy {
		t.Errorf("health = %+v, want healthy", r)
	}
	if r.ForeignListener != "" {
		t.Errorf("foreign_listener = %q, want empty for our own daemon", r.ForeignListener)
	}
}

func TestBuildServeStatusNamesAForeignListener(t *testing.T) {
	paths := isolateServeHome(t)
	r := buildServeStatus(paths, serveOwner{pid: 99, source: pidFromPort, command: "node"})
	if r.Running {
		t.Error("running = true for a process that is not a bitwing server")
	}
	if !strings.Contains(r.ForeignListener, "99") || !strings.Contains(r.ForeignListener, "node") {
		t.Errorf("foreign_listener = %q, want it to name pid 99 and the command", r.ForeignListener)
	}
}

func TestBuildServeStatusWithNothingListening(t *testing.T) {
	paths := isolateServeHome(t)
	r := buildServeStatus(paths, serveOwner{})
	if r.Running || r.ForeignListener != "" || r.PIDSource != "" {
		t.Errorf("report = %+v, want a plain not-running report", r)
	}
	if r.API == "" {
		t.Error("api address should still be reported so an operator knows what was checked")
	}
}

func TestServeStatusJSONForAPidfileDaemon(t *testing.T) {
	paths := isolateServeHome(t)
	pid := liveForeignPID(t)
	if err := os.WriteFile(paths.pid, []byte(strconv.Itoa(pid)), 0o644); err != nil {
		t.Fatal(err)
	}
	recordRunFor(t, paths, pid, loadServeOptions(paths.opts))
	cmd := serveStatusCmd()
	out := &strings.Builder{}
	cmd.SetOut(out)
	cmd.SetArgs([]string{"-o", "json"})
	if err := cmd.Execute(); commandFailureCode(err, []string{"serve", "status"}) != 2 {
		t.Fatalf("unready status: %v", err)
	}
	if !strings.Contains(out.String(), `"running":true`) {
		t.Errorf("status did not report running:\n%s", out.String())
	}
	if !strings.Contains(out.String(), `"pid_source":"pidfile"`) {
		t.Errorf("status did not report the pid source:\n%s", out.String())
	}
}

func TestStrangerAndOccupiedErrorsNameTheHolder(t *testing.T) {
	owner := serveOwner{pid: 16588, source: pidFromPort, command: "node"}
	for _, err := range []error{
		strangerError("API", "3201", owner),
		occupiedError("frontend", "3200", owner),
	} {
		msg := err.Error()
		for _, want := range []string{"16588", "node", "bitwing tools ports kill"} {
			if !strings.Contains(msg, want) {
				t.Errorf("error %q does not mention %q", msg, want)
			}
		}
	}
}
