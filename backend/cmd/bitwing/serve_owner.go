package main

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type pidSource string

const (
	pidFromFile pidSource = "pidfile"
	pidFromPort pidSource = "port"
)

// portReleaseGrace covers the gap between a stop returning (process gone) and
// the kernel releasing the listening socket.
const portReleaseGrace = 3 * time.Second

// serveOwner is whatever holds the daemon's API port. A crash, a kill -9, or a
// plain `serve run` all leave the pidfile missing while the server keeps
// serving, so the port is the more reliable evidence of ownership.
type serveOwner struct {
	pid     int
	birth   string
	source  pidSource
	command string
	ours    bool
	addr    string
}

func (o serveOwner) found() bool { return o.pid != 0 }

func (o serveOwner) describe() string {
	if o.command == "" {
		return fmt.Sprintf("pid %d", o.pid)
	}
	return fmt.Sprintf("pid %d (%s)", o.pid, o.command)
}

func (o serveOwner) adopted() bool { return o.found() && o.source == pidFromPort }

func findServeOwner(paths servePaths) serveOwner {
	if pid := readLivePID(paths.pid); pid != 0 {
		return recordedOwner(paths, pid, pidFromFile, serveAddrForPID(paths, pid))
	}
	for _, rec := range liveServeRecords(paths.runs) {
		return recordedOwner(paths, rec.PID, pidFromFile, rec.Addr)
	}
	if _, known := readPersistedOptions(paths.opts); !known {
		return serveOwner{}
	}
	return discoverServeOwner(paths)
}

func findServeOwnerOn(paths servePaths, addr string) serveOwner {
	if pid := readLivePID(paths.pid); pid != 0 {
		return recordedOwner(paths, pid, pidFromFile, serveAddrForPID(paths, pid))
	}
	return ownerOfAddr(addr)
}

func discoverServeOwner(paths servePaths) serveOwner {
	var stranger serveOwner
	for _, addr := range serveAddrCandidates(paths) {
		owner := ownerOfAddr(addr)
		if !owner.found() {
			continue
		}
		if owner.ours {
			return owner
		}
		if !stranger.found() {
			stranger = owner
		}
	}
	return stranger
}

// Never empty: callers always have an address to report as the one checked.
func serveAddrCandidates(paths servePaths) []string {
	var addrs []string
	for _, rec := range liveServeRecords(paths.runs) {
		addrs = append(addrs, rec.Addr)
	}
	addrs = append(addrs, loadServeOptions(paths.opts).addr)
	seen := make(map[string]bool, len(addrs))
	candidates := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		if addr == "" || seen[addr] {
			continue
		}
		seen[addr] = true
		candidates = append(candidates, addr)
	}
	return candidates
}

// Reads a record because the pidfile names a process, not a port.
func serveAddrForPID(paths servePaths, pid int) string {
	if rec, ok := runRecordFor(paths.runs, pid); ok && rec.Addr != "" {
		return rec.Addr
	}
	return loadServeOptions(paths.opts).addr
}

func ownerOfAddr(addr string) serveOwner {
	owner := ownerOfPort(portOf(addr))
	if owner.found() {
		owner.addr = addr
	}
	return owner
}

func ownerOfPort(port string) serveOwner {
	pid, command := portListener(port)
	if pid == 0 {
		return serveOwner{}
	}
	paths, err := inspectServePaths()
	ours := err == nil && (legacyServeProcess(pid) && serveScopeMatches(paths, pid, runningServeRecord{}))
	return serveOwner{pid: pid, birth: serveProcessBirth(pid), source: pidFromPort, command: command, ours: ours, addr: ":" + port}
}

func serveAPIAddr(paths servePaths) string {
	return serveAddrCandidates(paths)[0]
}

func serveURLs(paths servePaths, owner serveOwner) (api, ui string) {
	addr := owner.addr
	if addr == "" {
		addr = serveAPIAddr(paths)
	}
	if owner.found() && !owner.ours {
		return apiBaseURL(addr), ""
	}
	if o := serveOptionsForOwner(paths, owner); !o.noUI {
		ui = "http://localhost:" + o.uiPort
	}
	return apiBaseURL(addr), ui
}

func portOf(addr string) string {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return ""
	}
	return strings.TrimSuffix(addr[i+1:], "/")
}

// A machine without lsof falls back to a zero pid, i.e. pidfile-only truth.
func portListener(port string) (int, string) {
	if port == "" {
		return 0, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-nP", "+c", "0", "-iTCP:"+port, "-sTCP:LISTEN", "-F", "pc").Output()
	if err != nil {
		return 0, ""
	}
	pid := 0
	for line := range strings.SplitSeq(string(out), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			if v, convErr := strconv.Atoi(line[1:]); convErr == nil {
				pid = v
			}
		case 'c':
			if pid != 0 {
				return pid, line[1:]
			}
		}
	}
	return pid, ""
}

func waitPortFree(port string, grace time.Duration) serveOwner {
	deadline := time.Now().Add(grace)
	for {
		owner := ownerOfPort(port)
		if !owner.found() || time.Now().After(deadline) {
			return owner
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func strangerError(what, port string, owner serveOwner) error {
	return fmt.Errorf("the %s port %s is held by %s, which is not a server this bitwing started; free it with `bitwing tools ports kill -p %s` or choose another port",
		what, port, owner.describe(), port)
}

func occupiedError(what, port string, owner serveOwner) error {
	return fmt.Errorf("the %s port %s is still held by %s after stopping the running server; free it with `bitwing tools ports kill -p %s`",
		what, port, owner.describe(), port)
}

// Without this, a start whose child cannot bind health-checks whatever already
// answers on the port and reports that stranger's verdict as its own. checked
// is the pid the caller found unsupervised; another holder is not stopped.
func replaceServePorts(out io.Writer, paths servePaths, o *serveOptions, checked int) error {
	apiPort := portOf(o.addr)
	uiPort := ""
	if !o.noUI {
		uiPort = o.uiPort
	}

	owner := findServeOwnerOn(paths, o.addr)
	if !owner.found() {
		return refuseHeldFrontend(uiPort)
	}
	if !owner.ours {
		return strangerError("API", apiPort, owner)
	}
	if owner.pid != checked {
		return fmt.Errorf("the API port %s moved from pid %d to %s during the restart; run serve restart again", apiPort, checked, owner.describe())
	}

	// safety: before the stop, because afterwards nothing records whose that process was.
	frontend := ownerOfPort(uiPort)
	if frontend.found() && !runningServeOwnsFrontend(paths, owner, uiPort) {
		return strangerError("frontend", uiPort, frontend)
	}

	fmt.Fprintf(out, "restarting running server (%s)\n", owner.describe())
	if err := stopServeOwner(out, paths, owner); err != nil {
		return err
	}
	if holder := waitPortFree(apiPort, portReleaseGrace); holder.found() {
		return occupiedError("API", apiPort, holder)
	}
	if !frontend.found() {
		return nil
	}
	holder := waitPortFree(uiPort, portReleaseGrace)
	if !holder.found() {
		return nil
	}
	return occupiedError("frontend", uiPort, holder)
}

func refuseHeldFrontend(uiPort string) error {
	if uiPort == "" {
		return nil
	}
	if holder := ownerOfPort(uiPort); holder.found() {
		return strangerError("frontend", uiPort, holder)
	}
	return nil
}

// Requires a record, never the compiled defaults, so a daemon no record
// describes never lends its name to whatever holds the port.
func runningServeOwnsFrontend(paths servePaths, owner serveOwner, uiPort string) bool {
	running, recorded := recordedServeOptions(paths, owner)
	return recorded && !running.noUI && running.uiPort == uiPort
}

func recordedOwner(paths servePaths, pid int, source pidSource, addr string) serveOwner {
	birth := serveProcessBirth(pid)
	rec, ok := runRecordFor(paths.runs, pid)
	ours := birth != "" && serveScopeMatches(paths, pid, rec) && ((ok && rec.Birth != "" && rec.Birth == birth) || legacyServeProcess(pid))
	return serveOwner{pid: pid, birth: birth, source: source, ours: ours, addr: addr}
}

func claimServePorts(out io.Writer, paths servePaths, o *serveOptions) error {
	if owner := findServeOwnerOn(paths, o.addr); owner.found() {
		return strangerError("API", portOf(o.addr), owner)
	}
	return refuseHeldFrontend(map[bool]string{true: "", false: o.uiPort}[o.noUI])
}

func canonicalServeRoot(path string) string {
	if path == "" {
		return ""
	}
	absolute, e := filepath.Abs(path)
	if e != nil {
		return ""
	}
	if resolved, e := filepath.EvalSymlinks(absolute); e == nil {
		return resolved
	}
	parent, e := filepath.EvalSymlinks(filepath.Dir(absolute))
	if e != nil {
		return ""
	}
	return filepath.Join(parent, filepath.Base(absolute))
}

func serveScopeMatches(paths servePaths, pid int, record runningServeRecord) bool {
	expected := canonicalServeRoot(filepath.Dir(paths.pid))
	if expected == "" {
		return false
	}
	if record.StateRoot != "" && record.StateRoot != expected {
		return false
	}
	if actual, known := serveProcessStateRoot(pid); known {
		return actual == expected
	}
	return record.StateRoot != "" && record.StateRoot == expected
}
