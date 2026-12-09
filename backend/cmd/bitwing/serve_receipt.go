package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"

	"golang.org/x/sys/unix"
)

type serviceIdentity struct {
	Revision string `json:"revision,omitempty"`
	Version  string `json:"version,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Path     string `json:"path,omitempty"`
}
type serviceBuild struct {
	Status    string          `json:"status"`
	Running   serviceIdentity `json:"running"`
	Installed serviceIdentity `json:"installed"`
}
type (
	serviceEndpoint struct {
		Role  string `json:"role"`
		Scope string `json:"scope"`
		URL   string `json:"url"`
	}
	serviceReceipt struct {
		Kind      string                 `json:"kind"`
		Tool      string                 `json:"tool"`
		Service   string                 `json:"service"`
		Action    string                 `json:"action"`
		Outcome   string                 `json:"outcome"`
		State     string                 `json:"state"`
		Ownership string                 `json:"ownership"`
		Bind      string                 `json:"bind,omitempty"`
		Endpoints []serviceEndpoint      `json:"endpoints"`
		Readiness string                 `json:"readiness"`
		Build     serviceBuild           `json:"build"`
		Warning   string                 `json:"warning,omitempty"`
		Effective *persistedServeOptions `json:"effective_options,omitempty"`
		serveStatusReport
	}
)

type serveExit struct {
	code    int
	message string
}

func (e serveExit) Error() string { return e.message }
func (e serveExit) ExitCode() int { return e.code }

func lockServe(paths servePaths) (func(), error) {
	f, e := os.OpenFile(filepath.Join(filepath.Dir(paths.pid), "serve.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if e != nil {
		return nil, e
	}
	if e = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		f.Close()
		return nil, fmt.Errorf("another service operation is in progress")
	}
	return func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); _ = f.Close() }, nil
}

func artifactSHA(path string) string {
	if path == "" {
		return ""
	}
	f, e := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if e != nil {
		return ""
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		return ""
	}
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func serveBuild(owner serveOwner) serviceBuild {
	b := serviceBuild{Status: "unknown"}
	path, reason := readOnlyInstallPath()
	if reason == "" {
		b.Installed.Path = path
		b.Installed.SHA256 = artifactSHA(path)

	}
	if owner.ours && owner.birth != "" && serveProcessBirth(owner.pid) == owner.birth {
		b.Running.SHA256 = artifactSHA(runningArtifactPath(owner.pid))
		if serveProcessBirth(owner.pid) != owner.birth {
			b.Running = serviceIdentity{}
		}
	}
	if b.Running.SHA256 != "" && b.Installed.SHA256 != "" {
		b.Status = "different"
		if b.Running.SHA256 == b.Installed.SHA256 {
			b.Status = "match"
		}
	}
	return b
}

func makeServiceReceipt(paths servePaths, owner serveOwner, action, outcome string) serviceReceipt {
	s := buildServeStatus(paths, owner)
	r := serviceReceipt{Kind: "service", Tool: "bitwing", Service: "server", Action: action, Outcome: outcome, State: "stopped", Ownership: "unknown", Endpoints: []serviceEndpoint{}, Readiness: "unknown", Build: serveBuild(owner), serveStatusReport: s}
	if owner.found() {
		r.State = "unknown"
		r.PID = owner.pid
		r.Ownership = "unknown"
		if owner.command != "" {
			r.Ownership = "external"
		}
		if owner.ours {
			r.State = "running"
			r.Ownership = "owned"
			r.Readiness = "not_ready"
			if s.Healthy {
				r.Readiness = "ready"
			}
		}
	}
	if owner.ours {
		if o, ok := recordedServeOptions(paths, owner); ok {
			p := persistOptions(o)
			r.Effective = &p
			r.Bind = o.addr
		}
	}
	for _, ep := range []struct{ role, url string }{{"ui", s.UI}, {"api", s.API}} {
		if ep.url != "" && owner.ours {
			scope := "configured"
			host, _, _ := net.SplitHostPort(r.Bind)
			if host == "localhost" || net.ParseIP(host).IsLoopback() || s.Proxy != "" {
				scope = "loopback"
			}
			r.Endpoints = append(r.Endpoints, serviceEndpoint{ep.role, scope, ep.url})
		}
	}
	return r
}

func emitService(cmd *cli.Command, r serviceReceipt) error {
	format, e := cliout.Resolve(cmd)
	if e != nil {
		return e
	}
	out := cmd.OutOrStdout()
	switch format {
	case cliout.JSON:
		return json.NewEncoder(out).Encode(r)
	case cliout.Plain:
		_, e = fmt.Fprintln(out, r.State)
		return e
	}
	for _, ep := range r.Endpoints {
		fmt.Fprintf(out, "%s: %s\n", ep.Role, ep.URL)
	}
	if r.Warning != "" {
		fmt.Fprintln(out, "warning:", r.Warning)
	}
	fmt.Fprintf(out, "%s (%s); ownership: %s; readiness: %s\n", r.State, r.Outcome, r.Ownership, r.Readiness)
	if r.PID > 0 {
		fmt.Fprintf(out, "pid: %d\n", r.PID)
	}
	fmt.Fprintf(out, "build: %s\nlog: %s\n", r.Build.Status, r.Log)
	return nil
}

func serveActionCmd(action string) *cli.Command {
	return serveActionCmdWithStart(action, startServeDaemon)
}

func serveActionCmdWithStart(action string, start func(io.Writer, *serveOptions) (bool, error)) *cli.Command {
	o := &serveOptions{}
	cmd := &cli.Command{Use: action, Short: map[string]string{"start": "Start the server; leave a running instance unchanged", "stop": "Stop the owned server gracefully", "restart": "Replace a running server, or start with defaults when absent", "status": "Report the running server and binary identity"}[action], Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		if _, e := cliout.Resolve(cmd); e != nil {
			return e
		}
		if action == "start" {
			if e := validateServeInput(o); e != nil {
				return e
			}
		}
		paths, e := inspectServePaths()
		if e != nil {
			return e
		}
		before := findServeOwner(paths)
		outcome := "observed"
		switch action {
		case "start":
			o.localDB = cmd.Flags().Changed("db")
			var retained bool
			retained, e = start(cmd.ErrOrStderr(), o)
			if retained {
				outcome = "already_running"
			} else {
				outcome = "started"
			}
		case "stop":
			outcome = "stopped"
			if !before.found() {
				outcome = "already_stopped"
			}
			if before.found() {
				e = stopServeDaemon(cmd.ErrOrStderr(), paths)
			}
		case "restart":
			outcome = "restarted"
			if !before.found() {
				var retained bool
				retained, e = start(cmd.ErrOrStderr(), defaultServeOptions())
				if retained {
					outcome = "already_running"
				}
			} else {
				_, e = restartRunningServe(cmd.ErrOrStderr(), paths, systemdSupervisor())
			}
		}
		owner := findServeOwner(paths)
		if e != nil {
			outcome = "failed"
			if owner.found() && !owner.ours {
				outcome = "unverified"
			}
		}
		r := makeServiceReceipt(paths, owner, action, outcome)
		if outcome == "already_running" {
			r.Warning = "already running; unchanged; use bitwing serve restart to replace it"
		}
		if emitErr := emitService(cmd, r); emitErr != nil {
			return emitErr
		}
		if e != nil {
			return serveExit{2, e.Error()}
		}
		if outcome == "already_running" {
			return nil
		}
		if r.State == "unknown" || r.State == "running" && r.Readiness != "ready" {
			return serveExit{2, "service ownership or readiness is unverified"}
		}
		if action == "status" && r.State == "stopped" {
			return serveExit{1, "server is stopped"}
		}
		return nil
	}
	if action == "start" {
		addServeFlags(cmd, o)
	}
	return cmd
}

func validateServeInput(o *serveOptions) error {
	_, port, e := net.SplitHostPort(o.addr)
	if e != nil {
		return fmt.Errorf("invalid --addr: %w", e)
	}
	for flag, value := range map[string]string{"addr": port, "ui-port": o.uiPort} {
		n, e := strconv.Atoi(value)
		if e != nil || n < 1 || n > 65535 {
			return fmt.Errorf("--%s requires a port from 1 to 65535", flag)
		}
	}
	if o.db == "" {
		return fmt.Errorf("--db requires a path")
	}
	return nil
}
