package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// serveSupervisor restarts a serve daemon that a systemd user unit owns. A
// daemon Bitwing stops itself exits cleanly, so a unit with Restart=on-failure
// stays down, and the replacement Bitwing would spawn lives outside the unit.
type serveSupervisor struct {
	cgroup    func(pid int) ([]byte, error)
	systemctl func(args ...string) ([]byte, error)
}

const systemctlTimeout = 2 * time.Minute

func systemdSupervisor() serveSupervisor {
	return serveSupervisor{
		cgroup: func(pid int) ([]byte, error) { return os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid)) },
		systemctl: func(args ...string) ([]byte, error) {
			ctx, cancel := context.WithTimeout(context.Background(), systemctlTimeout)
			defer cancel()
			out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return out, fmt.Errorf("timed out after %s", systemctlTimeout)
			}
			return out, err
		},
	}
}

// supervisingUnit returns the systemd user service whose main process is pid,
// or "" when no user service supervises pid. It errs when pid runs inside a
// user service whose state systemctl cannot settle, because stopping pid
// directly could then leave that unit down.
func (s serveSupervisor) supervisingUnit(pid int) (string, error) {
	data, err := s.cgroup(pid)
	if err != nil {
		return "", nil
	}
	unit := systemdUserService(data)
	if unit == "" {
		return "", nil
	}
	st, err := s.unitState(unit)
	if err != nil {
		return "", fmt.Errorf("pid %d runs in the systemd user unit %s, and %w; refusing to stop it directly, which would leave the unit down (restart it with: systemctl --user restart %s)", pid, unit, err, unit)
	}
	switch {
	case st.mainPID == pid:
		return unit, nil
	// safety: a daemon started from a shell inside another unit, such as a
	// runner's, shares that unit's cgroup but not its lifecycle.
	case st.activeState == "active" && st.mainPID > 0:
		return "", nil
	}
	return "", fmt.Errorf("pid %d runs in the systemd user unit %s, which is %s with main pid %d; refusing to stop it directly (check: systemctl --user status %s)", pid, unit, st.activeState, st.mainPID, unit)
}

type unitState struct {
	mainPID     int
	activeState string
}

func (s serveSupervisor) unitState(unit string) (unitState, error) {
	out, err := s.systemctl("--user", "show", "--property", "MainPID", "--property", "ActiveState", unit)
	if err != nil {
		return unitState{}, fmt.Errorf("systemctl --user show %s failed: %w%s", unit, err, outputSuffix(out))
	}
	var st unitState
	for line := range strings.SplitSeq(string(out), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "MainPID":
			st.mainPID, _ = strconv.Atoi(value)
		case "ActiveState":
			st.activeState = value
		}
	}
	return st, nil
}

func outputSuffix(out []byte) string {
	if msg := strings.TrimSpace(string(out)); msg != "" {
		return ": " + msg
	}
	return ""
}

// runRecordWait bounds how long a restarted unit may take to record what it
// serves; serve run writes the record before it builds or listens.
const runRecordWait = 8 * time.Second

// restart has systemd replace the daemon, then waits until the unit's new main
// process serves what it recorded. The unit, not o, decides the binary and
// startup options, so readiness follows the new process's run record.
func (s serveSupervisor) restart(out io.Writer, paths servePaths, unit string, oldPID int, o *serveOptions) error {
	if err := prebuildFrontend(out, o); err != nil {
		return err
	}
	// safety: the frontend build can take minutes, so recheck the unit still
	// runs the process this restart is replacing.
	if again, err := s.supervisingUnit(oldPID); err != nil {
		return err
	} else if again != unit {
		return fmt.Errorf("%s no longer runs pid %d as its main process; check: systemctl --user status %s", unit, oldPID, unit)
	}
	fmt.Fprintf(out, "restarting %s through systemd (pid %d)\n", unit, oldPID)
	if b, err := s.systemctl("--user", "restart", unit); err != nil {
		return fmt.Errorf("systemctl --user restart %s failed: %w%s", unit, err, outputSuffix(b))
	}
	journal := "journalctl --user -u " + unit
	st, err := s.unitState(unit)
	if err != nil {
		return fmt.Errorf("%s restarted, but %w", unit, err)
	}
	if st.mainPID <= 0 || st.mainPID == oldPID {
		return fmt.Errorf("%s has no new main process after restart (state %s, main pid %d; check %s)", unit, st.activeState, st.mainPID, journal)
	}
	running, err := awaitRunRecord(paths, st.mainPID, runRecordWait)
	if err != nil {
		return fmt.Errorf("%s: %w (check %s)", unit, err, journal)
	}
	if running.addr != o.addr {
		fmt.Fprintf(out, "%s now serves the API on %s (was %s)\n", unit, running.addr, o.addr)
	}
	if !running.noUI && running.uiPort != o.uiPort {
		fmt.Fprintf(out, "%s now serves the dashboard on port %s (was %s)\n", unit, running.uiPort, o.uiPort)
	}
	return awaitServeReady(running, st.mainPID, resolveAPIToken(o.token), journal)
}

// awaitRunRecord waits for pid's run record. A unit started with another HOME
// or state directory records elsewhere, and probing the old address would only
// time out against nothing.
func awaitRunRecord(paths servePaths, pid int, wait time.Duration) (*serveOptions, error) {
	deadline := time.Now().Add(wait)
	for {
		if rec, ok := runRecordFor(paths.runs, pid); ok {
			r := rec.persistedServeOptions
			return &serveOptions{addr: r.Addr, uiPort: r.UIPort, db: r.DB, noUI: r.NoUI, dev: r.Dev, proxy: r.Proxy}, nil
		}
		if !processAlive(pid) {
			return nil, fmt.Errorf("new main process %d exited before it recorded what it serves", pid)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("new main process %d recorded no run in %s within %s; the unit may run with another HOME or state directory", pid, paths.runs, wait)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// systemdUserService names the unit directly below the user manager in a
// /proc/<pid>/cgroup listing, from the unified or the named systemd hierarchy.
// It returns "" when that unit is not a service, such as a terminal's scope.
func systemdUserService(cgroup []byte) string {
	for line := range strings.SplitSeq(string(cgroup), "\n") {
		fields := strings.SplitN(line, ":", 3)
		if len(fields) != 3 || (fields[0] != "0" && fields[1] != "name=systemd") {
			continue
		}
		if unit, managed := unitBelowUserManager(fields[2]); managed {
			return unit
		}
	}
	return ""
}

// unitBelowUserManager skips the user manager's slices and returns the first
// unit after them; a service's delegated subgroups may also end in .service.
func unitBelowUserManager(path string) (unit string, managed bool) {
	segs := strings.Split(path, "/")
	for i, seg := range segs {
		if !isUserManager(seg) {
			continue
		}
		for _, seg := range segs[i+1:] {
			name := cgroupUnescape(seg)
			if strings.HasSuffix(name, ".slice") {
				continue
			}
			if strings.HasSuffix(name, ".service") {
				return name, true
			}
			return "", true
		}
		return "", true
	}
	return "", false
}

func isUserManager(seg string) bool {
	uid, ok := strings.CutPrefix(seg, "user@")
	if !ok {
		return false
	}
	uid, ok = strings.CutSuffix(uid, ".service")
	if !ok || uid == "" {
		return false
	}
	for _, c := range uid {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// cgroupUnescape undoes systemd's cg_escape, which prefixes "_" to a cgroup
// name that starts with "_" or "." or collides with a kernel file. Unit-name
// escapes such as \x20 stay, because systemctl expects them.
func cgroupUnescape(seg string) string {
	return strings.TrimPrefix(seg, "_")
}
