package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// serveHelperPortEnv makes this test binary hold a port and block, so ownership discovery runs against a real listening process.
const serveHelperPortEnv = "BITWING_TEST_SERVE_HELPER_PORT"

func requirePidfilelessServeOwnership(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("pidfileless ownership needs Linux process identity")
	}
}

func runServeHelperProcess() {
	port := os.Getenv(serveHelperPortEnv)
	if port == "" {
		return
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve helper: %v\n", err)
		os.Exit(1)
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			os.Exit(0)
		}
		_ = conn.Close()
	}
}

// The test binary is copied, not symlinked: discovery reads the name the kernel takes from the executable file.
func startPortHelper(t *testing.T, executable string) (int, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("executable: %v", err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatalf("read self: %v", err)
	}
	named := filepath.Join(t.TempDir(), executable)
	if err := os.WriteFile(named, body, 0o755); err != nil {
		t.Fatalf("copy self: %v", err)
	}
	port := freePort(t)
	cmd := exec.Command(named)
	if executable == serveExecutable {
		cmd = exec.Command(named, "serve", "run", "-o", "plain")
	}
	cmd.Env = append(os.Environ(), serveHelperPortEnv+"="+port)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, time.Second); err == nil {
			_ = conn.Close()
			return pid, port
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("helper did not listen on %s", port)
	return 0, ""
}

func startServeHelper(t *testing.T) (int, string) {
	t.Helper()
	return startPortHelper(t, serveExecutable)
}

func serveHomeOn(t *testing.T, port string) servePaths {
	t.Helper()
	paths, err := resolveServePaths()
	if err != nil {
		t.Fatalf("resolveServePaths: %v", err)
	}
	writePersistedOptions(paths.opts, &serveOptions{addr: "127.0.0.1:" + port, noUI: true})
	return paths
}

func listenInProcess(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return portOf(ln.Addr().String())
}

func TestFindServeOwnerAdoptsADaemonWithNoPidfile(t *testing.T) {
	requirePidfilelessServeOwnership(t)
	t.Setenv("HOME", t.TempDir())
	pid, port := startServeHelper(t)
	paths := serveHomeOn(t, port)
	if _, err := os.Stat(paths.pid); !os.IsNotExist(err) {
		t.Fatalf("test setup wrote a pidfile: %v", err)
	}

	owner := findServeOwner(paths)
	if owner.pid != pid {
		t.Errorf("pid = %d, want the listening daemon %d", owner.pid, pid)
	}
	if owner.source != pidFromPort {
		t.Errorf("source = %q, want %q", owner.source, pidFromPort)
	}
	if !owner.ours {
		t.Errorf("ours = false for %q", owner.command)
	}
}

func TestPidfilelessServeOwnerFailsClosedWithoutLinuxIdentity(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("Linux verifies the pidfileless process scope")
	}
	t.Setenv("HOME", t.TempDir())
	pid, port := startServeHelper(t)
	paths := serveHomeOn(t, port)
	owner := findServeOwner(paths)
	if owner.ours {
		t.Fatal("unverified pidfileless process was adopted")
	}
	var out bytes.Buffer
	if err := stopServeDaemon(&out, paths); owner.found() && err == nil {
		t.Fatal("stop accepted an unverified pidfileless process")
	}
	if !processAlive(pid) {
		t.Fatal("stop signaled an unverified pidfileless process")
	}
}

func TestStopServeDaemonStopsADaemonWithNoPidfile(t *testing.T) {
	requirePidfilelessServeOwnership(t)
	t.Setenv("HOME", t.TempDir())
	pid, port := startServeHelper(t)
	paths := serveHomeOn(t, port)

	var out bytes.Buffer
	if err := stopServeDaemon(&out, paths); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if !strings.Contains(out.String(), "adopted") {
		t.Errorf("stop did not say it adopted the daemon from its port:\n%s", out.String())
	}
	if !strings.Contains(out.String(), fmt.Sprintf("%d", pid)) {
		t.Errorf("stop did not name pid %d:\n%s", pid, out.String())
	}
	if waitProcessGone(pid, 5*time.Second) {
		return
	}
	t.Errorf("pid %d survived serve stop", pid)
}

func TestServeStatusReportsAPidfilelessDaemonAsRunning(t *testing.T) {
	requirePidfilelessServeOwnership(t)
	t.Setenv("HOME", t.TempDir())
	pid, port := startServeHelper(t)
	paths := serveHomeOn(t, port)

	r := buildServeStatus(paths, findServeOwner(paths))
	if !r.Running {
		t.Error("running = false while the daemon holds its own port")
	}
	if r.PID != pid {
		t.Errorf("pid = %d, want %d", r.PID, pid)
	}
	if r.PIDSource != string(pidFromPort) {
		t.Errorf("pid_source = %q, want %q", r.PIDSource, pidFromPort)
	}
}

func TestAForegroundRunLeavesTheServingDaemonDiscoverable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	daemonPID, daemonPort := startServeHelper(t)
	// safety: serve.json names a port nobody holds, so only the daemon's own record can find it.
	paths := serveHomeOn(t, freePort(t))
	recordRunFor(t, paths, daemonPID, &serveOptions{addr: "127.0.0.1:" + daemonPort, noUI: true})
	older := time.Now().Add(-time.Minute)
	if err := os.Chtimes(runRecordPath(paths.runs, daemonPID), older, older); err != nil {
		t.Fatal(err)
	}

	pokePID, pokePort := startServeHelper(t)
	recordRunFor(t, paths, pokePID, &serveOptions{addr: "127.0.0.1:" + pokePort, noUI: true})
	if owner := findServeOwner(paths); owner.pid != daemonPID {
		t.Errorf("while the foreground run was up: owner = %+v, want the daemon %d", owner, daemonPID)
	}

	if err := os.Remove(runRecordPath(paths.runs, pokePID)); err != nil {
		t.Fatal(err)
	}
	process, err := os.FindProcess(pokePID)
	if err != nil {
		t.Fatal(err)
	}
	_ = process.Kill()

	owner := findServeOwner(paths)
	if owner.pid != daemonPID {
		t.Fatalf("after the foreground run: owner = %+v, want the daemon %d still listening on %s", owner, daemonPID, daemonPort)
	}
	r := buildServeStatus(paths, owner)
	if !r.Running || r.PID != daemonPID {
		t.Errorf("status = %+v, want running with pid %d", r, daemonPID)
	}
	if r.API != "http://127.0.0.1:"+daemonPort {
		t.Errorf("api = %q, want the daemon's own http://127.0.0.1:%s", r.API, daemonPort)
	}
	healPID, err := pidfileServeController{}.runningPID()
	if err != nil {
		t.Fatalf("runningPID: %v", err)
	}
	if healPID != daemonPID {
		t.Errorf("the heal saw pid %d, want the daemon %d it has to restart", healPID, daemonPID)
	}

	var out bytes.Buffer
	if err := stopServeDaemon(&out, paths); err != nil {
		t.Fatalf("stop: %v (%s)", err, out.String())
	}
	if !waitProcessGone(daemonPID, 5*time.Second) {
		t.Errorf("pid %d survived serve stop after a foreground run:\n%s", daemonPID, out.String())
	}
}

func TestPidfileServeControllerAdoptsAPortDiscoveredDaemon(t *testing.T) {
	requirePidfilelessServeOwnership(t)
	t.Setenv("HOME", t.TempDir())
	pid, port := startServeHelper(t)
	serveHomeOn(t, port)

	got, err := pidfileServeController{}.runningPID()
	if err != nil {
		t.Fatalf("runningPID: %v", err)
	}
	if got != pid {
		t.Errorf("runningPID = %d, want the running daemon %d", got, pid)
	}
}

func TestStopServeDaemonRefusesAStranger(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	port := listenInProcess(t)
	paths := serveHomeOn(t, port)

	var out bytes.Buffer
	err := stopServeDaemon(&out, paths)
	if err == nil {
		t.Fatalf("stop signaled a stranger instead of refusing; output: %s", out.String())
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("pid %d", os.Getpid())) {
		t.Errorf("refusal does not name the holder: %v", err)
	}
	if owner := ownerOfPort(port); owner.pid != os.Getpid() {
		t.Errorf("the stranger was not left alone: port owner is now %+v", owner)
	}
}

func TestClaimServePortsRefusesAStrangerOnTheAPIPort(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	port := listenInProcess(t)
	paths := serveHomeOn(t, port)

	var out bytes.Buffer
	err := claimServePorts(&out, paths, &serveOptions{addr: "127.0.0.1:" + port, noUI: true})
	if err == nil {
		t.Fatal("start adopted a stranger on its API port instead of refusing")
	}
	if !strings.Contains(err.Error(), port) || !strings.Contains(err.Error(), fmt.Sprintf("pid %d", os.Getpid())) {
		t.Errorf("refusal does not name the port and its holder: %v", err)
	}
}

func TestClaimServePortsRefusesAFrontendPortHeldWithNoServerRunning(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	uiPort := listenInProcess(t)
	paths := serveHomeOn(t, freePort(t))

	var out bytes.Buffer
	err := claimServePorts(&out, paths, &serveOptions{addr: "127.0.0.1:" + freePort(t), uiPort: uiPort})
	if err == nil {
		t.Fatal("start accepted a frontend port held by something else")
	}
	if !strings.Contains(err.Error(), "frontend") || !strings.Contains(err.Error(), uiPort) {
		t.Errorf("refusal does not name the frontend port: %v", err)
	}
}

// The frontend outlives the daemon that spawned it, so refusing here would leave nothing running.
func TestReplaceServePortsLeavesUnverifiedOrphanFrontend(t *testing.T) {
	requirePidfilelessServeOwnership(t)
	t.Setenv("HOME", t.TempDir())
	daemonPID, apiPort := startServeHelper(t)
	frontendPID, uiPort := startPortHelper(t, "node")
	paths := serveHomeOn(t, apiPort)
	writePersistedOptions(paths.opts, &serveOptions{addr: "127.0.0.1:" + apiPort, uiPort: uiPort})
	var out bytes.Buffer
	err := replaceServePorts(&out, paths, &serveOptions{addr: "127.0.0.1:" + apiPort, uiPort: uiPort}, daemonPID)
	if err == nil || !strings.Contains(err.Error(), "frontend") {
		t.Fatalf("orphan should block replacement: %v", err)
	}
	if !waitProcessGone(daemonPID, 5*time.Second) {
		t.Fatal("server did not stop")
	}
	if !processAlive(frontendPID) {
		t.Fatal("signaled unverified frontend")
	}
}

func TestReplaceServePortsRefusesAForeignFrontendBeforeStoppingTheServer(t *testing.T) {
	requirePidfilelessServeOwnership(t)
	t.Setenv("HOME", t.TempDir())
	daemonPID, apiPort := startServeHelper(t)
	frontendPID, uiPort := startPortHelper(t, "node")
	paths := serveHomeOn(t, apiPort)
	// safety: the running daemon is headless, so nothing it spawned can be on that port.
	writePersistedOptions(paths.opts, &serveOptions{addr: "127.0.0.1:" + apiPort, noUI: true})

	var out bytes.Buffer
	err := replaceServePorts(&out, paths, &serveOptions{addr: "127.0.0.1:" + apiPort, uiPort: uiPort}, daemonPID)
	if err == nil {
		t.Fatalf("claim adopted a frontend the running server never spawned: %s", out.String())
	}
	if !strings.Contains(err.Error(), uiPort) || !strings.Contains(err.Error(), "node") {
		t.Errorf("refusal does not name the frontend port and its holder: %v", err)
	}
	if !processAlive(frontendPID) {
		t.Errorf("pid %d was signaled despite the refusal", frontendPID)
	}
	if !processAlive(daemonPID) {
		t.Errorf("daemon pid %d was stopped by a claim that then refused", daemonPID)
	}
}

func TestServeStatusJSONReportsAPortDiscoveredDaemonAsRunning(t *testing.T) {
	requirePidfilelessServeOwnership(t)
	t.Setenv("HOME", t.TempDir())
	pid, port := startServeHelper(t)
	serveHomeOn(t, port)

	cmd := serveStatusCmd()
	out := &strings.Builder{}
	cmd.SetOut(out)
	cmd.SetArgs([]string{"-o", "json"})
	if err := cmd.Execute(); commandFailureCode(err, []string{"serve", "status"}) != 2 {
		t.Fatalf("unready status: %v", err)
	}
	for _, want := range []string{`"running":true`, `"pid_source":"port"`, fmt.Sprintf(`"pid":%d`, pid)} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status JSON missing %s:\n%s", want, out.String())
		}
	}
}

func TestClaimServePortsPassesWhenNothingIsListening(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	paths := serveHomeOn(t, freePort(t))
	var out bytes.Buffer
	if err := claimServePorts(&out, paths, &serveOptions{addr: "127.0.0.1:" + freePort(t), uiPort: freePort(t)}); err != nil {
		t.Fatalf("claim on free ports: %v", err)
	}
}

func waitProcessGone(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return !processAlive(pid)
}
