package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/env"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

type servePaths struct {
	pid  string
	log  string
	opts string
	// runs holds one record per live `serve run`, named for its pid.
	runs string
}

func resolveServePaths() (servePaths, error) {
	p, err := inspectServePaths()
	if err == nil {
		err = os.MkdirAll(p.runs, 0o700)
	}
	return p, err
}

func inspectServePaths() (servePaths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return servePaths{}, err
	}
	dir := filepath.Join(home, ".bitwing")
	runs := filepath.Join(dir, "serve.runs")
	return servePaths{
		pid:  filepath.Join(dir, "serve.pid"),
		log:  filepath.Join(dir, "serve.log"),
		opts: filepath.Join(dir, "serve.json"),
		runs: runs,
	}, nil
}

// persistedServeOptions is the subset of serve options recorded at start so a
// restart reproduces the same daemon. Secrets are omitted so they never touch
// disk; restart re-resolves them from the environment.
type persistedServeOptions struct {
	Addr   string `json:"addr"`
	UIPort string `json:"ui_port"`
	DB     string `json:"db"`
	NoUI   bool   `json:"no_ui"`
	Dev    bool   `json:"dev"`
	// Proxy is the remote API a daemon stands in for; empty for a local daemon.
	Proxy string `json:"proxy,omitempty"`
}

func persistOptions(o *serveOptions) persistedServeOptions {
	return persistedServeOptions{
		Addr:   o.addr,
		UIPort: o.uiPort,
		DB:     o.db,
		NoUI:   o.noUI,
		Dev:    o.dev,
		Proxy:  o.proxy,
	}
}

func writePersistedOptions(path string, o *serveOptions) {
	if data, err := json.Marshal(persistOptions(o)); err == nil {
		_ = os.WriteFile(path, data, 0o644)
	}
}

// runningServeRecord is what one `serve run` is serving right now. Every run
// owns a file named for its pid rather than sharing serve.json, so a throwaway
// foreground poke cannot redefine the daemon a later restart brings back.
type runningServeRecord struct {
	PID       int    `json:"pid"`
	Birth     string `json:"birth,omitempty"`
	StateRoot string `json:"state_root,omitempty"`
	persistedServeOptions
}

// runRecordPath keys the record by pid so two daemons never share a slot.
func runRecordPath(dir string, pid int) string {
	return filepath.Join(dir, strconv.Itoa(pid)+".json")
}

// writeRunningServeRecord records what this process is serving and returns the
// function that clears it.
func writeRunningServeRecord(dir string, o *serveOptions) func() {
	return writeRunRecord(dir, os.Getpid(), o)
}

// writeRunRecord records what pid is serving and returns the function that
// clears it.
func writeRunRecord(dir string, pid int, o *serveOptions) func() {
	path := runRecordPath(dir, pid)
	data, err := json.Marshal(runningServeRecord{PID: pid, Birth: serveProcessBirth(pid), StateRoot: canonicalServeRoot(filepath.Dir(dir)), persistedServeOptions: persistOptions(o)})
	if err != nil {
		return func() {}
	}
	// safety: landed by rename so a reader racing the write sees a whole record or none.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return func() {}
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return func() {}
	}
	return func() { _ = os.Remove(path) }
}

// runRecordFor reads the record pid left behind, if the process it names is
// still alive. Inspection leaves stale records untouched.
func runRecordFor(dir string, pid int) (runningServeRecord, bool) {
	if pid <= 0 {
		return runningServeRecord{}, false
	}
	path := runRecordPath(dir, pid)
	data, err := os.ReadFile(path)
	if err != nil {
		return runningServeRecord{}, false
	}
	var rec runningServeRecord
	if err := json.Unmarshal(data, &rec); err != nil || rec.PID != pid {
		return runningServeRecord{}, false
	}
	if !processAlive(pid) {
		return runningServeRecord{}, false
	}
	return rec, true
}

// liveServeRecords lists the runs still alive, oldest first: with more than one
// up, a bare `serve status` or `serve stop` means the longest-serving one.
func liveServeRecords(dir string) []runningServeRecord {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type dated struct {
		rec runningServeRecord
		at  time.Time
	}
	var live []dated
	for _, e := range entries {
		pid, err := strconv.Atoi(strings.TrimSuffix(e.Name(), ".json"))
		if err != nil {
			continue
		}
		rec, ok := runRecordFor(dir, pid)
		if !ok {
			continue
		}
		var at time.Time
		if info, err := e.Info(); err == nil {
			at = info.ModTime()
		}
		live = append(live, dated{rec: rec, at: at})
	}
	sort.Slice(live, func(i, j int) bool {
		if live[i].at.Equal(live[j].at) {
			return live[i].rec.PID < live[j].rec.PID
		}
		return live[i].at.Before(live[j].at)
	})
	out := make([]runningServeRecord, 0, len(live))
	for _, d := range live {
		out = append(out, d.rec)
	}
	return out
}

func serveOptionsForOwner(paths servePaths, owner serveOwner) *serveOptions {
	o, _ := recordedServeOptions(paths, owner)
	return o
}

// recordedServeOptions reconstructs the options the running daemon was launched
// with, and reports whether any record named it at all: an unrecorded daemon
// falls back to compiled defaults, which is a guess, not evidence.
func recordedServeOptions(paths servePaths, owner serveOwner) (*serveOptions, bool) {
	if rec, ok := runRecordFor(paths.runs, owner.pid); ok {
		o := rec.persistedServeOptions
		return &serveOptions{addr: o.Addr, uiPort: o.UIPort, db: o.DB, noUI: o.NoUI, dev: o.Dev, proxy: o.Proxy}, true
	}
	return readPersistedOptions(paths.opts)
}

// loadServeOptions falls back to the defaults addServeFlags mirrors when no
// record exists, as for a daemon started by a binary predating the records.
func loadServeOptions(path string) *serveOptions {
	o, _ := readPersistedOptions(path)
	return o
}

func readPersistedOptions(path string) (*serveOptions, bool) {
	o := &serveOptions{
		addr:   defaultServeAddr,
		uiPort: "3200",
		db:     work.DBPath(),
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return o, false
	}
	var p persistedServeOptions
	if err := json.Unmarshal(data, &p); err != nil {
		return o, false
	}
	if p.Addr != "" {
		o.addr = p.Addr
	}
	if p.UIPort != "" {
		o.uiPort = p.UIPort
	}
	if p.DB != "" {
		o.db = p.DB
	}
	o.noUI = p.NoUI
	o.dev = p.Dev
	o.proxy = p.Proxy
	return o, true
}

// readLivePID returns 0 when the pid file names no live process.
func readLivePID(pidPath string) int {
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0
	}
	if !processAlive(pid) {
		return 0
	}
	return pid
}

func apiBaseURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err == nil {
		if host == "" || host == "0.0.0.0" {
			host = "127.0.0.1"
		}
		if host == "::" {
			host = "::1"
		}
		return "http://" + net.JoinHostPort(host, port)
	}
	return "http://" + addr
}

// serveStatusReport is the JSON shape of `bitwing serve status`.
type serveStatusReport struct {
	Running    bool   `json:"running"`
	Healthy    bool   `json:"healthy"`
	PID        int    `json:"pid,omitempty"`
	API        string `json:"api,omitempty"`
	APIHealthy bool   `json:"api_healthy,omitempty"`
	UI         string `json:"ui,omitempty"`
	UIHealthy  bool   `json:"ui_healthy,omitempty"`
	Log        string `json:"log"`
	// Stale records an artifact difference, without claiming version direction.
	Stale             bool   `json:"stale,omitempty"`
	RunningRevision   string `json:"running_revision,omitempty"`
	InstalledRevision string `json:"installed_revision,omitempty"`
	// BuildProbe says why the running build could not be read, empty when it was.
	BuildProbe string `json:"build_probe,omitempty"`
	// PIDSource is "pidfile" or "port"; "port" means the pidfile is gone.
	PIDSource string `json:"pid_source,omitempty"`
	// Proxy is the remote API the daemon stands in for, empty for a local one.
	Proxy string `json:"proxy,omitempty"`
	// ForeignListener names a process holding the API port that is not a bitwing
	// server, so "running: false" is never the whole story.
	ForeignListener string `json:"foreign_listener,omitempty"`
}

type daemonBuild struct {
	VCSRevision string `json:"vcs_revision"`
	Dirty       bool   `json:"dirty"`
}

// fetchDaemonBuild reads the running daemon's build stamp with the token the
// daemon itself was given, and says why when it cannot, so a status never
// passes off an unreadable build as an absent one.
func fetchDaemonBuild(apiURL, token string) (daemonBuild, error) {
	client := &http.Client{Timeout: 500 * time.Millisecond}
	req, err := http.NewRequest(http.MethodGet, apiURL+"/version", nil)
	if err != nil {
		return daemonBuild{}, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return daemonBuild{}, fmt.Errorf("version probe: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return daemonBuild{}, fmt.Errorf("version probe answered %s", resp.Status)
	}
	var build daemonBuild
	if err := json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&build); err != nil {
		return daemonBuild{}, fmt.Errorf("version probe: %w", err)
	}
	if build.VCSRevision == "" {
		return daemonBuild{}, errors.New("version probe carried no revision")
	}
	return build, nil
}

func serveStartCmd() *cli.Command { return serveActionCmd("start") }

// serveChildArgs carries no secrets: tokens travel through the environment (see
// serveChildEnv) so they never appear in process listings.
func serveChildArgs(o *serveOptions, pidPath string) []string {
	args := []string{
		"serve", "run", "--output", "plain",
		"--addr", o.addr,
		"--ui-port", o.uiPort,
		"--db", o.db,
		"--pid-file", pidPath,
	}
	if o.noUI {
		args = append(args, "--no-ui")
	}
	if o.dev {
		args = append(args, "--dev")
	}
	if o.proxy != "" {
		args = append(args, "--proxy", o.proxy)
	}
	return args
}

// serveChildEnv augments base with the resolved secrets, never argv: a token on
// the command line is exposed in ps output for the daemon's whole lifetime.
func serveChildEnv(base []string, apiToken string) []string {
	env := base
	if apiToken != "" {
		env = append(env, "BITWING_API_TOKEN="+apiToken)
	}
	return env
}

// startServeDaemon spawns the background server, waits for it to become
// healthy, and records the options so a later restart reproduces it. A live
// daemon stays unchanged. With a remote configured the daemon is a loopback
// proxy to that host's API under the local dashboard.
func startServeDaemon(out io.Writer, o *serveOptions) (bool, error) {
	paths, err := inspectServePaths()
	if err != nil {
		return false, err
	}
	if owner := findServeOwner(paths); owner.found() {
		if !owner.ours {
			return false, strangerError("API", portOf(owner.addr), owner)
		}
		fmt.Fprintln(out, "already running; unchanged; use bitwing serve restart to replace it")
		return true, nil
	}
	remote, err := serveProxyRemote(o)
	if err != nil {
		return false, err
	}
	if remote == nil {
		if err = checkExposure(o.addr, resolveAPIToken(o.token)); err != nil {
			return false, err
		}
	} else if err := proxyAddrAllowed(o.addr, remote.URL); err != nil {
		return false, err
	}
	paths, err = resolveServePaths()
	if err != nil {
		return false, err
	}
	unlock, err := lockServe(paths)
	if err != nil {
		return false, err
	}
	defer unlock()
	owner := findServeOwner(paths)
	if owner.found() {
		if !owner.ours {
			return false, strangerError("API", portOf(owner.addr), owner)
		}
		fmt.Fprintln(out, "already running; unchanged; use bitwing serve restart to replace it")
		return true, nil
	}
	return false, startNewServeDaemon(out, o)
}

func startNewServeDaemon(out io.Writer, o *serveOptions) error {
	remote, err := serveProxyRemote(o)
	if err != nil {
		return err
	}
	o.proxy = ""
	if remote != nil {
		o.proxy = remote.URL
	}
	apiToken := resolveAPIToken(o.token)
	if err := checkExposure(o.addr, apiToken); err != nil {
		return err
	}

	paths, err := resolveServePaths()
	if err != nil {
		return err
	}
	if err := claimServePorts(out, paths, o); err != nil {
		return err
	}

	if err := prebuildFrontend(out, o); err != nil {
		return err
	}

	self, err := env.BitwingBinary()
	if err != nil {
		return fmt.Errorf("locate own binary: %w", err)
	}
	logF, err := os.OpenFile(paths.log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open log: %w", err)
	}
	defer func() { _ = logF.Close() }()

	child := exec.Command(self, serveChildArgs(o, paths.pid)...)
	child.Stdin = nil
	child.Stdout = logF
	child.Stderr = logF
	child.Env = serveChildEnv(os.Environ(), apiToken)
	child.SysProcAttr = detachSysProcAttr()
	if err := child.Start(); err != nil {
		return fmt.Errorf("spawn server: %w", err)
	}
	pid := child.Process.Pid
	childOwner := serveOwner{pid: pid, birth: serveProcessBirth(pid), ours: true}
	_ = child.Process.Release()

	if err := awaitServeReady(o, pid, apiToken, paths.log); err != nil {
		_ = signalServeOwner(childOwner, syscall.SIGTERM)
		return err
	}
	writePersistedOptions(paths.opts, o)
	api := apiBaseURL(o.addr)
	fmt.Fprintf(out, "api: %s\n", api)
	if !o.noUI {
		fmt.Fprintf(out, "ui:  http://localhost:%s%s\n", o.uiPort, uiModeSuffix(o.dev))
	}
	fmt.Fprintf(out, "log: %s\npid: %d\n", paths.log, pid)
	return nil
}

// prebuildFrontend builds in the caller, not the server: a first build takes
// minutes, and the server only gets the seconds of awaitServeReady to answer.
func prebuildFrontend(out io.Writer, o *serveOptions) error {
	if o.noUI {
		return nil
	}
	dir := findFrontendDir()
	if dir == "" {
		return errFrontendDirectory
	}
	if o.dev {
		return nil
	}
	return ensureFrontendBuild(out, dir, apiBaseURL(o.addr))
}

var errFrontendDirectory = errors.New("frontend directory not found. Run from a Bitwing source checkout, set BITWING_SRC or source_dir, or use --no-ui to run the API only")

// awaitServeReady waits until the API answers as pid, then the dashboard
// unless o disables it. logHint tells the reader where the server logs.
func awaitServeReady(o *serveOptions, pid int, apiToken, logHint string) error {
	api := apiBaseURL(o.addr)
	if err := waitForHealth(api+"/healthz", 8*time.Second); err != nil {
		return fmt.Errorf("server did not become healthy: %w (check %s)", err, logHint)
	}
	if !o.noUI {
		if err := waitForHealth(frontendHealthURL(o.uiPort), 30*time.Second); err != nil {
			return fmt.Errorf("frontend did not become healthy: %w (check %s)", err, logHint)
		}
	}
	if !processAlive(pid) {
		return fmt.Errorf("server pid %d exited after answering health checks (check %s)", pid, logHint)
	}
	if err := serveAnswersAsPID(api, pid, apiToken); err != nil {
		return fmt.Errorf("server readiness did not identify pid %d: %w (check %s)", pid, err, logHint)
	}
	return nil
}

func waitForHealth(baseURL string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: time.Second}
	lastErr := errors.New("no answer")
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			lastErr = fmt.Errorf("healthz returned %d", resp.StatusCode)
		} else {
			lastErr = err
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("GET %s did not answer 200 within %s: %w", baseURL, timeout, lastErr)
}

// frontendHealthURL is kept out of startup orchestration so the liveness
// contract cannot drift back onto a page whose render depends on the API.
func frontendHealthURL(uiPort string) string {
	return frontendHealthURLForBase("http://localhost:" + uiPort)
}

func frontendHealthURLForBase(uiBase string) string {
	return strings.TrimRight(uiBase, "/") + "/healthz"
}

func probeHealth(baseURL string, timeout time.Duration) bool {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(baseURL)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusInternalServerError
}

func serveStopCmd() *cli.Command { return serveActionCmd("stop") }

// stopServeDaemon waits for graceful termination. A
// daemon that is not running is treated as success.
func stopServeDaemon(out io.Writer, paths servePaths) error {
	unlock, err := lockServe(paths)
	if err != nil {
		return err
	}
	defer unlock()
	return stopServeOwner(out, paths, findServeOwner(paths))
}

// stopServeOwner takes an already-resolved owner so a caller does not race a
// second lookup against its own signal. A holder that is not ours is refused,
// never signaled: stopping the server must not kill whatever answers on its port.
func stopServeOwner(out io.Writer, paths servePaths, owner serveOwner) error {
	if !owner.found() {
		fmt.Fprintln(out, "not running")
		return nil
	}
	if !owner.ours {
		return strangerError("API", portOf(owner.addr), owner)
	}
	pid := owner.pid
	if owner.adopted() {
		fmt.Fprintf(out, "no pid file; adopted %s from the port it holds\n", owner.describe())
	}
	if err := signalServeOwner(owner, syscall.SIGTERM); err != nil {
		return fmt.Errorf("terminate pid %d: %w", pid, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			forgetServeOwner(paths, pid)
			fmt.Fprintf(out, "stopped (pid %d)\n", pid)
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("server pid %d did not stop within 5s; left running", pid)
}

// forgetServeOwner drops the pid file and the run record of a daemon this
// process stopped. A daemon clears its own record on a clean exit; one that
// was killed cannot, and a record left behind would vouch for whatever
// process next gets that pid.
func forgetServeOwner(paths servePaths, pid int) {
	_ = os.Remove(paths.pid)
	_ = os.Remove(runRecordPath(paths.runs, pid))
}

func serveRestartCmd() *cli.Command { return serveActionCmd("restart") }

// restartRunningServe returns the pid that was running before the restart, or 0
// when nothing was and it is a no-op. The child is spawned from the
// PATH-installed binary, so a restart after a reinstall picks up the new code
// even though this process may still be the old binary. A daemon that sup
// reports as a unit's main process is restarted through that unit instead, and
// one sup cannot classify is left running.
func restartRunningServe(out io.Writer, paths servePaths, sup serveSupervisor) (int, error) {
	unlock, err := lockServe(paths)
	if err != nil {
		return 0, err
	}
	defer unlock()
	owner := findServeOwner(paths)
	if !owner.found() {
		return 0, nil
	}
	if !owner.ours {
		return 0, strangerError("API", portOf(owner.addr), owner)
	}
	// safety: explicit replacement waits out the gap
	// between a daemon exiting and the kernel releasing its sockets. Stopping
	// here first skips that grace and can abort with the server already down.
	o := serveOptionsForOwner(paths, owner)
	// safety: a restart reproduces the daemon that ran: a local one stays local
	// even with a remote configured, and only start switches to the proxy.
	o.proxy = proxyForOwner(paths, owner)
	o.localDB = o.proxy == ""
	unit, err := sup.supervisingUnit(owner.pid)
	if err != nil {
		return owner.pid, err
	}
	if unit != "" {
		return owner.pid, sup.restart(out, paths, unit, owner.pid, o)
	}
	if err := replaceServePorts(out, paths, o, owner.pid); err != nil {
		return owner.pid, err
	}
	return owner.pid, startNewServeDaemon(out, o)
}

// buildServeStatus leaves running false for a holder that is not ours, but
// names it rather than swallowing it: "not running" with something on the port
// sends a recovery looking for the wrong problem.
func buildServeStatus(paths servePaths, owner serveOwner) serveStatusReport {
	r := serveStatusReport{Log: paths.log}
	r.API, r.UI = serveURLs(paths, owner)
	if !owner.found() {
		return r
	}
	if !owner.ours {
		r.ForeignListener = owner.describe()
		return r
	}
	r.Running = true
	r.PID = owner.pid
	r.PIDSource = string(owner.source)
	r.Proxy = proxyForOwner(paths, owner)
	probe := 500 * time.Millisecond
	if r.Proxy != "" {
		probe = proxyProbeTimeout
	}
	r.APIHealthy = probeHealth(r.API+"/healthz", probe)
	if r.UI != "" {
		r.UIHealthy = probeHealth(frontendHealthURLForBase(r.UI), probe)
	}
	r.Healthy = r.APIHealthy && (r.UI == "" || r.UIHealthy)
	build, err := fetchDaemonBuild(r.API, resolveAPIToken(""))
	if err != nil {
		r.BuildProbe = err.Error()
	} else {
		installed := readOnlyInstallTarget()
		r.RunningRevision = build.VCSRevision
		r.InstalledRevision = installed.Identity.Revision
		r.Stale = serveBuild(owner).Status == "different"
	}
	return r
}

func serveStatusCmd() *cli.Command { return serveActionCmd("status") }

// serveAnswersAsPID checks that the API at api is served by pid. A rejected
// token gets its own error: a server started with a token this shell lacks,
// such as one from a unit's EnvironmentFile, is healthy but unverifiable here.
func serveAnswersAsPID(api string, pid int, token string) error {
	client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	url := api + "/version"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("GET %s rejected this shell's API token (%s); set BITWING_API_TOKEN or %s to the token the server uses", url, resp.Status, filepath.Join("~/.bitwing", apiTokenFile))
	default:
		return fmt.Errorf("GET %s answered %s", url, resp.Status)
	}
	var build struct {
		PID int `json:"pid"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&build); err != nil {
		return fmt.Errorf("GET %s: %w", url, err)
	}
	if build.PID != pid {
		return fmt.Errorf("GET %s answered as pid %d", url, build.PID)
	}
	return nil
}
