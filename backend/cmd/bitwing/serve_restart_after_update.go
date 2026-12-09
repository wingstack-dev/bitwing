package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
)

// serveDaemonController abstracts detecting and restarting the background serve
// daemon so update's post-install decision is testable without real processes.
type serveDaemonController interface {
	// runningPID returns 0 when no daemon is running.
	runningPID() (int, error)
	// restart gracefully restarts and returns the pid running before it.
	restart(out io.Writer) (oldPID int, err error)
	// servedRevision asks the running daemon which build it serves.
	servedRevision() (string, error)
}

type pidfileServeController struct{}

func (pidfileServeController) runningPID() (int, error) {
	paths, err := inspectServePaths()
	if err != nil {
		return 0, err
	}
	owner := findServeOwner(paths)
	if owner.found() && !owner.ours {
		return 0, fmt.Errorf("live process ownership is unverified")
	}
	if !owner.ours {
		return 0, nil
	}
	return owner.pid, nil
}

func (pidfileServeController) restart(out io.Writer) (int, error) {
	paths, err := resolveServePaths()
	if err != nil {
		return 0, err
	}
	return restartRunningServe(out, paths, systemdSupervisor())
}

func (pidfileServeController) servedRevision() (string, error) {
	paths, err := inspectServePaths()
	if err != nil {
		return "", err
	}
	api, _ := serveURLs(paths, findServeOwner(paths))
	build, err := fetchDaemonBuild(api, resolveAPIToken(""))
	return build.VCSRevision, err
}

type serveRestartOutcome string

const (
	serveNotRunning serveRestartOutcome = "not_running"
	serveRestarted  serveRestartOutcome = "restarted"
	// serveStale means the daemon is running but was left on the OLD binary,
	// because the caller opted out or the restart failed.
	serveStale serveRestartOutcome = "stale"
)

// restartServeAfterUpdate keeps the background daemon from serving deleted
// in-memory code after `bitwing update` installs a new binary. It is called only
// after a real reinstall.
//
// A skipped or failed restart never fails `update`: the install itself
// succeeded, and a loud warning with a zero exit is the house pattern for
// degraded success. All human output goes to out, which update wires to stderr,
// so it never corrupts `update -o json` on stdout.
func restartServeAfterUpdate(out io.Writer, c serveDaemonController, noRestart bool, newRev string) serveRestartOutcome {
	pid, err := c.runningPID()
	if err != nil {
		warnServeStale(out, fmt.Sprintf("could not check the serve daemon: %v -- it may still be running the OLD binary; run: bitwing serve restart", err))
		return serveStale
	}
	if pid == 0 {
		fmt.Fprintln(out, "serve: not running")
		return serveNotRunning
	}
	if noRestart {
		warnServeStale(out, fmt.Sprintf("serve daemon (pid %d) still runs the OLD binary (--no-restart); run: bitwing serve restart", pid))
		return serveStale
	}
	oldPID, err := c.restart(out)
	if err != nil {
		warnServeStale(out, fmt.Sprintf("serve daemon (pid %d) is STALE -- restart failed: %v; run: bitwing serve restart", pid, err))
		return serveStale
	}
	// safety: a systemd unit runs the binary its ExecStart names, which need not
	// be the one update just installed.
	served, err := c.servedRevision()
	if err != nil {
		fmt.Fprintf(out, "%s serve daemon restarted (was pid %d), but its build is unconfirmed: %v\n",
			cli.Yellow("serve:"), oldPID, err)
		return serveRestarted
	}
	if !sameRevision(served, newRev) {
		warnServeStale(out, fmt.Sprintf("serve daemon restarted (was pid %d) but serves %s, not the installed %s; a systemd unit runs the binary its ExecStart names", oldPID, shortRev(served), shortRev(newRev)))
		return serveStale
	}
	fmt.Fprintf(out, "%s serve daemon restarted (was pid %d, now serves %s)\n",
		cli.Green("serve:"), oldPID, shortRev(served))
	return serveRestarted
}

// sameRevision accepts an abbreviated hash for a full one.
func sameRevision(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

// warnServeStale is loud because a stale daemon runs deleted code with no
// visible symptom until it exhausts resources.
func warnServeStale(out io.Writer, msg string) {
	fmt.Fprintf(out, "\n%s\n  %s\n\n", cli.Red("!! serve daemon may be STALE"), cli.Yellow(msg))
}
