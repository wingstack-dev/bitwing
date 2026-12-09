// Package sandboxproxy detects a sandboxed session whose loopback SOCKS proxy
// rejects git-over-ssh, and relabels git's misleading credentials error.
// Everything here is inert without a loopback ProxyCommand in the environment.
package sandboxproxy

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// SkipEnvVar disables the preflight probe. It does not affect Explain.
const SkipEnvVar = "BITWING_SKIP_SANDBOX_PROXY_CHECK"

// A probe that times out is inconclusive and lets the operation proceed.
const probeTimeout = 3 * time.Second

// The SOCKS handshake rejection nc emits before any ssh traffic; it is what
// separates this fault from a dead port, a bad key or a wrong remote URL.
const negotiationFailure = "authentication method negotiation failed"

// ssh's report of a ProxyCommand that hung up early: suggestive, never proof.
const unknownPortMarker = "Connection closed by UNKNOWN port 65535"

// Detection is what the environment says about the session's git-over-ssh path.
// A zero Detection means no loopback ProxyCommand was configured.
type Detection struct {
	Active bool
	// ProxyCommand is the command ssh would run, with %h and %p unsubstituted.
	ProxyCommand string
	ProxyAddr    string
}

// Detect reads the current process environment. See DetectIn.
func Detect() Detection { return DetectIn(os.Environ()) }

// DetectIn reports whether environ configures git-over-ssh through a loopback
// ProxyCommand. It makes no claim that the proxy is broken; ask Probe for that.
func DetectIn(environ []string) Detection {
	sshCommand, ok := lookup(environ, "GIT_SSH_COMMAND")
	if !ok {
		return Detection{}
	}
	proxy, ok := proxyCommandOf(sshCommand)
	if !ok {
		return Detection{}
	}
	addr, ok := loopbackTargetOf(proxy)
	if !ok {
		return Detection{}
	}
	return Detection{Active: true, ProxyCommand: proxy, ProxyAddr: addr}
}

// Probe runs the session's ProxyCommand and reports whether the proxy refuses to
// carry a connection at all. Only the handshake rejection counts as blocked; any
// other failure is inconclusive and reports false. After cancellation or shell
// exit, output collection waits at most one second for inherited pipes to close.
func (d Detection) Probe(ctx context.Context) bool {
	if !d.Active {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	// safety: ssh runs ProxyCommand through the shell, so the probe must too,
	// or the quoting inside the command string would not survive.
	cmd := exec.CommandContext(ctx, "sh", "-c", substituteHostPort(d.ProxyCommand))
	// safety: a shell child can retain the output pipe after cancellation kills sh.
	cmd.WaitDelay = time.Second
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.CombinedOutput()
	if err == nil {
		return false
	}
	return strings.Contains(string(out), negotiationFailure)
}

// Preflight refuses op by name when a live probe shows the session's loopback
// proxy rejects connections, and returns nil in every other case. op is worded
// for the user, e.g. "bitwing tools git push". Call it only for an operation that
// really reaches the network; PreflightRemote decides that from a remote URL.
func Preflight(ctx context.Context, op string) error {
	if os.Getenv(SkipEnvVar) != "" {
		return nil
	}
	d := Detect()
	if !probeCached(ctx, d) {
		return nil
	}
	return &BlockedError{Op: op, Detection: d}
}

// PreflightRemote is Preflight for an operation against a named remote. It
// returns nil for any remote git does not reach over ssh.
func PreflightRemote(ctx context.Context, op, remoteURL string) error {
	if !IsSSHRemote(remoteURL) {
		return nil
	}
	return Preflight(ctx, op)
}

// IsSSHRemote reports whether git would reach remoteURL over ssh: an explicit
// ssh:// URL, or the scp-like [user@]host:path form. Everything else is false.
func IsSSHRemote(remoteURL string) bool {
	u := strings.TrimSpace(remoteURL)
	if u == "" {
		return false
	}
	if strings.HasPrefix(strings.ToLower(u), "ssh://") {
		return true
	}
	if strings.Contains(u, "://") || strings.HasPrefix(u, "/") || strings.HasPrefix(u, ".") || strings.HasPrefix(u, "~") {
		return false
	}
	host, _, found := strings.Cut(u, ":")
	if !found || host == "" || strings.Contains(host, "/") {
		return false
	}
	return true
}

// Keyed on the ProxyCommand value rather than on first use so a test that swaps
// the environment still gets a fresh verdict.
var probeMemo = struct {
	sync.Mutex
	byCommand map[string]bool
}{byCommand: map[string]bool{}}

func probeCached(ctx context.Context, d Detection) bool {
	if !d.Active {
		return false
	}
	probeMemo.Lock()
	defer probeMemo.Unlock()
	if blocked, ok := probeMemo.byCommand[d.ProxyCommand]; ok {
		return blocked
	}
	blocked := d.Probe(ctx)
	probeMemo.byCommand[d.ProxyCommand] = blocked
	return blocked
}

// BlockedError reports that the session's sandbox proxy, not the repository's
// credentials, is what stops a remote git operation.
type BlockedError struct {
	Op        string
	Detection Detection
}

func (e *BlockedError) Error() string {
	op := e.Op
	if op == "" {
		op = "this operation"
	}
	return fmt.Sprintf(`this session cannot reach a git remote, so it cannot run:
  %s

Cause: the session is sandboxed. Its only network egress is the proxy at %s,
and GIT_SSH_COMMAND routes git-over-ssh through it with `+"`nc -X 5`"+`, which
offers SOCKS5 with no credentials. The proxy rejects that handshake, so git
never opens a connection. Probed just now: %q.

This is not a credentials problem. The ssh key, the ssh agent and the remote
URL are all fine, and changing them will not help. Git's own error names ssh
authentication and access rights because the connection dies before ssh can
say anything more useful.

Fix: run it again with the sandbox disabled. In Claude Code that is the Bash
tool's dangerouslyDisableSandbox option; from a shell it is any session where
GIT_SSH_COMMAND is unset. Unsetting GIT_SSH_COMMAND on its own does not work,
because the sandbox blocks direct DNS as well.

To run anyway and let git fail: set %s=1.`,
		op, e.Detection.ProxyAddr, negotiationFailure, SkipEnvVar)
}

// Explain returns err annotated when git's combined output shows a remote
// command died in the sandbox proxy rather than on credentials. err comes back
// unchanged whenever it is nil or the proxy's fingerprint is absent.
func Explain(err error, output string) error {
	return explainWith(Detect(), err, output)
}

func explainWith(d Detection, err error, output string) error {
	if err == nil || !d.Active || !fingerprint(output) {
		return err
	}
	return fmt.Errorf(`%w

This failed in the session's sandbox proxy, not on credentials. Egress runs
through the proxy at %s, and GIT_SSH_COMMAND routes git-over-ssh
through it with `+"`nc -X 5`"+`, whose credential-less SOCKS5 handshake the proxy
rejects. Git reports that as an ssh authentication problem because the
connection dies before ssh gets a turn. The key, the ssh agent and the remote
URL are not the problem, and changing them will not help.

Re-run with the sandbox disabled. In Claude Code that is the Bash tool's
dangerouslyDisableSandbox option, and `+"`bitwing docs contracts`"+` explains the rest`, err, d.ProxyAddr)
}

// The UNKNOWN-port line only counts alongside an nc diagnostic, since ssh
// prints it for any ProxyCommand that hangs up early.
func fingerprint(output string) bool {
	if strings.Contains(output, negotiationFailure) {
		return true
	}
	return strings.Contains(output, unknownPortMarker) && strings.Contains(output, "nc: ")
}

// Accepts both `-o ProxyCommand=<cmd>` and `-o ProxyCommand <cmd>`, quoted or not.
func proxyCommandOf(sshCommand string) (string, bool) {
	const key = "proxycommand"
	lower := strings.ToLower(sshCommand)
	at := strings.Index(lower, key)
	if at < 0 {
		return "", false
	}
	rest := strings.TrimSpace(sshCommand[at+len(key):])
	rest = strings.TrimSpace(strings.TrimPrefix(rest, "="))
	if rest == "" {
		return "", false
	}
	if q := rest[0]; q == '\'' || q == '"' {
		if end := strings.IndexByte(rest[1:], q); end >= 0 {
			return rest[1 : 1+end], true
		}
		return rest[1:], true
	}
	return rest, true
}

// Falls back to scanning every token so a proxy helper other than nc is still
// recognized by its address.
func loopbackTargetOf(proxyCommand string) (string, bool) {
	fields := strings.Fields(proxyCommand)
	for i, f := range fields {
		if f == "-x" && i+1 < len(fields) {
			if isLoopbackAddr(fields[i+1]) {
				return fields[i+1], true
			}
		}
		if target, ok := strings.CutPrefix(f, "-x"); ok && target != "" && isLoopbackAddr(target) {
			return target, true
		}
	}
	for _, f := range fields {
		if strings.HasPrefix(f, "-") {
			continue
		}
		if isLoopbackAddr(f) {
			return f, true
		}
	}
	return "", false
}

// "localhost" is matched by name, never resolved: a sandboxed session has no
// working resolver.
func isLoopbackAddr(addr string) bool {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// The probed handshake happens before the proxy reads the destination, so the
// reserved .invalid host keeps the probe from reaching anywhere real.
func substituteHostPort(proxyCommand string) string {
	r := strings.NewReplacer("%h", "sandboxproxy-probe.invalid", "%p", "443")
	return r.Replace(proxyCommand)
}

func lookup(environ []string, name string) (string, bool) {
	prefix := name + "="
	for _, kv := range environ {
		if val, ok := strings.CutPrefix(kv, prefix); ok {
			return val, true
		}
	}
	return "", false
}
