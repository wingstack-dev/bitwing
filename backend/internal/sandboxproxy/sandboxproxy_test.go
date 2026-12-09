package sandboxproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
)

// Copied verbatim from a sandboxed session that reproduced the fault.
const sandboxSSHCommand = `ssh -o ControlMaster=no -o ControlPath=none -o ProxyCommand='nc -X 5 -x localhost:60191 %h %p'`

// What `git ls-remote origin main` printed in that session.
const sandboxGitOutput = `nc: authentication method negotiation failed
Connection closed by UNKNOWN port 65535
fatal: Could not read from remote repository.

Please make sure you have the correct access rights
and the repository exists.`

// Negative control: nothing here may be relabeled as a proxy fault.
const badKeyGitOutput = `git@github.com: Permission denied (publickey).
fatal: Could not read from remote repository.

Please make sure you have the correct access rights
and the repository exists.`

func TestDetectInFindsSandboxProxy(t *testing.T) {
	d := DetectIn([]string{"PATH=/usr/bin", "GIT_SSH_COMMAND=" + sandboxSSHCommand})
	if !d.Active {
		t.Fatal("want Active for the harness GIT_SSH_COMMAND, got inactive")
	}
	if d.ProxyAddr != "localhost:60191" {
		t.Errorf("ProxyAddr = %q, want localhost:60191", d.ProxyAddr)
	}
	if !strings.HasPrefix(d.ProxyCommand, "nc -X 5") {
		t.Errorf("ProxyCommand = %q, want the unquoted nc command", d.ProxyCommand)
	}
}

func TestDetectInIgnoresBenignEnvironments(t *testing.T) {
	cases := []struct {
		name    string
		environ []string
	}{
		{"unsandboxed session has no GIT_SSH_COMMAND", []string{"PATH=/usr/bin"}},
		{"empty value", []string{"GIT_SSH_COMMAND="}},
		{"ssh options but no proxy", []string{`GIT_SSH_COMMAND=ssh -o ControlMaster=no -i /example/.ssh/id_ed25519`}},
		{"proxy to a real host is not the sandbox", []string{`GIT_SSH_COMMAND=ssh -o ProxyCommand='nc -X 5 -x proxy.corp.example:1080 %h %p'`}},
		{"jump host proxy", []string{`GIT_SSH_COMMAND=ssh -o ProxyCommand='ssh -W %h:%p bastion.example.com'`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if d := DetectIn(tc.environ); d.Active {
				t.Errorf("want inactive, got Active with ProxyAddr %q", d.ProxyAddr)
			}
		})
	}
}

func TestDetectInAcceptsProxyCommandSpellings(t *testing.T) {
	cases := []struct {
		name string
		ssh  string
		want string
	}{
		{"single quoted", `ssh -o ProxyCommand='nc -X 5 -x localhost:60191 %h %p'`, "localhost:60191"},
		{"double quoted", `ssh -o ProxyCommand="nc -X 5 -x 127.0.0.1:8080 %h %p"`, "127.0.0.1:8080"},
		{"space separated", `ssh -o ProxyCommand nc -X 5 -x localhost:1080 %h %p`, "localhost:1080"},
		{"lowercase key", `ssh -o proxycommand='nc -X 5 -x localhost:1080 %h %p'`, "localhost:1080"},
		{"attached -x value", `ssh -o ProxyCommand='nc -X 5 -xlocalhost:1080 %h %p'`, "localhost:1080"},
		{"ipv6 loopback", `ssh -o ProxyCommand='nc -X 5 -x [::1]:1080 %h %p'`, "[::1]:1080"},
		{"no -x flag, bare loopback token", `ssh -o ProxyCommand='proxyhelper 127.0.0.1:9000 %h %p'`, "127.0.0.1:9000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := DetectIn([]string{"GIT_SSH_COMMAND=" + tc.ssh})
			if !d.Active {
				t.Fatalf("want Active for %q", tc.ssh)
			}
			if d.ProxyAddr != tc.want {
				t.Errorf("ProxyAddr = %q, want %q", d.ProxyAddr, tc.want)
			}
		})
	}
}

// Refusing every offered authentication method is what the sandbox proxy does
// to `nc -X 5`.
func TestProbeDetectsRejectedHandshake(t *testing.T) {
	addr := startSocks5(t, socks5RejectAuth)
	d := DetectIn([]string{"GIT_SSH_COMMAND=" + fmt.Sprintf(`ssh -o ProxyCommand='nc -X 5 -x %s %%h %%p'`, addr)})
	if !d.Active {
		t.Fatal("want Active")
	}
	if !d.Probe(context.Background()) {
		t.Error("Probe = false, want true against a proxy that rejects the SOCKS5 handshake")
	}
}

// Negative control: a sandbox whose proxy accepts connections must not be refused.
func TestProbeAcceptsWorkingHandshake(t *testing.T) {
	addr := startSocks5(t, socks5AcceptAuth)
	d := DetectIn([]string{"GIT_SSH_COMMAND=" + fmt.Sprintf(`ssh -o ProxyCommand='nc -X 5 -x %s %%h %%p'`, addr)})
	if d.Probe(context.Background()) {
		t.Error("Probe = true against a proxy that accepts the handshake, want false")
	}
}

// No probe failure other than a handshake rejection may block the caller.
func TestProbeInconclusiveFailuresPass(t *testing.T) {
	cases := []struct {
		name string
		ssh  string
	}{
		{"nothing listening on the proxy port", `ssh -o ProxyCommand='nc -X 5 -x 127.0.0.1:1 %h %p'`},
		{"proxy helper not installed", `ssh -o ProxyCommand='bitwing-no-such-helper -x 127.0.0.1:1080 %h %p'`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := DetectIn([]string{"GIT_SSH_COMMAND=" + tc.ssh})
			if !d.Active {
				t.Fatal("want Active")
			}
			if d.Probe(context.Background()) {
				t.Error("Probe = true, want false for an inconclusive failure")
			}
		})
	}
}

func TestProbeInactiveDetectionNeverRuns(t *testing.T) {
	if (Detection{}).Probe(context.Background()) {
		t.Error("Probe = true on a zero Detection, want false")
	}
}

func TestProbeReturnsAfterCancellationWithChildHoldingOutput(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	defer close(release)
	addr := startSocks5(t, func(c net.Conn) {
		if !readMethodOffer(c) {
			return
		}
		cancel()
		<-release
	})
	// safety: the trailing command keeps sh from replacing itself with nc.
	d := Detection{Active: true, ProxyCommand: fmt.Sprintf("nc -X 5 -x %s %%h %%p; :", addr)}
	if d.Probe(ctx) {
		t.Fatal("cancelled probe reported a rejected handshake")
	}
	if ctx.Err() != context.Canceled {
		t.Fatal("probe returned before the helper reached its handshake")
	}
}

func TestPreflightUnsandboxedIsANoOp(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv(SkipEnvVar, "")
	if err := Preflight(context.Background(), "bitwing tools git push"); err != nil {
		t.Fatalf("Preflight in an unsandboxed session = %v, want nil", err)
	}
}

func TestPreflightBlocksAndNamesTheOperation(t *testing.T) {
	addr := startSocks5(t, socks5RejectAuth)
	t.Setenv("GIT_SSH_COMMAND", fmt.Sprintf(`ssh -o ProxyCommand='nc -X 5 -x %s %%h %%p'`, addr))
	t.Setenv(SkipEnvVar, "")

	err := Preflight(context.Background(), "bitwing tools git push")
	if err == nil {
		t.Fatal("Preflight = nil against a rejecting proxy, want a BlockedError")
	}
	var blocked *BlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("Preflight returned %T, want a BlockedError", err)
	}
	msg := err.Error()
	for _, want := range []string{"bitwing tools git push", addr, "sandboxed", "not a credentials problem", SkipEnvVar} {
		if !strings.Contains(msg, want) {
			t.Errorf("message missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(strings.ToLower(msg), "make sure you have the correct access rights") {
		t.Error("message repeats git's misleading access-rights advice")
	}
}

func TestPreflightHonorsSkipEnvVar(t *testing.T) {
	addr := startSocks5(t, socks5RejectAuth)
	t.Setenv("GIT_SSH_COMMAND", fmt.Sprintf(`ssh -o ProxyCommand='nc -X 5 -x %s %%h %%p'`, addr))
	t.Setenv(SkipEnvVar, "1")
	if err := Preflight(context.Background(), "bitwing tools git push"); err != nil {
		t.Fatalf("Preflight with %s set = %v, want nil", SkipEnvVar, err)
	}
}

func TestBlockedErrorUnwrapsWithErrorsAs(t *testing.T) {
	base := &BlockedError{Op: "bitwing ticket drain-queue", Detection: Detection{Active: true, ProxyAddr: "localhost:1"}}
	wrapped := fmt.Errorf("drain pass 3: %w", base)
	var got *BlockedError
	if !errors.As(wrapped, &got) {
		t.Fatal("errors.As failed through a wrap")
	}
	if got.Op != base.Op {
		t.Errorf("Op = %q, want %q", got.Op, base.Op)
	}
}

func TestExplainRelabelsProxyFailure(t *testing.T) {
	d := DetectIn([]string{"GIT_SSH_COMMAND=" + sandboxSSHCommand})
	base := errors.New("git push origin feature-branch: exit status 128")
	got := explainWith(d, base, sandboxGitOutput)
	if got == nil {
		t.Fatal("Explain = nil")
	}
	msg := got.Error()
	if !strings.Contains(msg, "sandbox proxy") {
		t.Errorf("annotation missing:\n%s", msg)
	}
	if !strings.Contains(msg, base.Error()) {
		t.Errorf("original error text dropped:\n%s", msg)
	}
	if !errors.Is(got, base) {
		t.Error("Explain broke the error chain; want the original still unwrappable")
	}
}

// A real credentials failure must keep reporting as one, even inside a sandbox.
func TestExplainLeavesGenuineCredentialFailures(t *testing.T) {
	d := DetectIn([]string{"GIT_SSH_COMMAND=" + sandboxSSHCommand})
	if !d.Active {
		t.Fatal("precondition: want the sandbox detected, so this test proves the output check and not the env check")
	}
	base := errors.New("git push origin feature-branch: exit status 128")
	if got := explainWith(d, base, badKeyGitOutput); !sameError(got, base) {
		t.Fatalf("Explain rewrote a publickey failure:\n%v", got)
	}
}

// Compares rendered text rather than pointers, because "untouched" is a claim
// about what the caller will read.
func sameError(got, want error) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return got.Error() == want.Error()
}

func TestExplainNoOps(t *testing.T) {
	sandboxed := DetectIn([]string{"GIT_SSH_COMMAND=" + sandboxSSHCommand})
	unsandboxed := DetectIn([]string{"PATH=/usr/bin"})
	base := errors.New("git fetch origin main: exit status 128")

	t.Run("nil error", func(t *testing.T) {
		if got := explainWith(sandboxed, nil, sandboxGitOutput); got != nil {
			t.Errorf("Explain(nil) = %v, want nil", got)
		}
	})
	t.Run("unsandboxed session", func(t *testing.T) {
		if got := explainWith(unsandboxed, base, sandboxGitOutput); !sameError(got, base) {
			t.Errorf("Explain annotated an unsandboxed failure:\n%v", got)
		}
	})
	t.Run("unrelated failure", func(t *testing.T) {
		out := "fatal: couldn't find remote ref refs/heads/nope"
		if got := explainWith(sandboxed, base, out); !sameError(got, base) {
			t.Errorf("Explain annotated an unrelated failure:\n%v", got)
		}
	})
	t.Run("host key mismatch", func(t *testing.T) {
		out := "@@@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @@@\nHost key verification failed."
		if got := explainWith(sandboxed, base, out); !sameError(got, base) {
			t.Errorf("Explain annotated a host key failure:\n%v", got)
		}
	})
}

func TestFingerprint(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   bool
	}{
		{"handshake rejection", sandboxGitOutput, true},
		{"nc diagnostic plus early hangup", "nc: connect failed\nConnection closed by UNKNOWN port 65535", true},
		{"early hangup alone is not proof", "Connection closed by UNKNOWN port 65535\nfatal: Could not read from remote repository.", false},
		{"publickey denial", badKeyGitOutput, false},
		{"empty", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fingerprint(tc.output); got != tc.want {
				t.Errorf("fingerprint = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsLoopbackAddr(t *testing.T) {
	cases := map[string]bool{
		"localhost:60191":  true,
		"LOCALHOST":        true,
		"127.0.0.1:1080":   true,
		"127.9.9.9":        true,
		"[::1]:1080":       true,
		"::1":              true,
		"proxy.corp:1080":  false,
		"10.0.0.5:1080":    false,
		"192.168.1.1":      false,
		"github.com":       false,
		"":                 false,
		"%h":               false,
		"localhostname:80": false,
	}
	for addr, want := range cases {
		if got := isLoopbackAddr(addr); got != want {
			t.Errorf("isLoopbackAddr(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestIsSSHRemote(t *testing.T) {
	cases := map[string]bool{
		"git@github.com:wingstack-dev/bitwing.git":       true,
		"ssh://git@github.com/wingstack-dev/bitwing.git": true,
		"SSH://git@github.com/x.git":                     true,
		"github.com:x/y.git":                             true,
		"https://github.com/wingstack-dev/bitwing.git":   false,
		"git://github.com/x/y.git":                       false,
		"file:///srv/git/bitwing.git":                    false,
		"/srv/git/bitwing.git":                           false,
		"../sibling-repo":                                false,
		"~/repos/bitwing.git":                            false,
		"relative/path":                                  false,
		"":                                               false,
		"   ":                                            false,
	}
	for url, want := range cases {
		if got := IsSSHRemote(url); got != want {
			t.Errorf("IsSSHRemote(%q) = %v, want %v", url, got, want)
		}
	}
}

// A repo whose origin lives on disk reaches it without the proxy, so a broken
// proxy must not refuse it. Every test here that pushes to a temp remote
// depends on this.
func TestPreflightRemoteSkipsNonSSHRemotes(t *testing.T) {
	addr := startSocks5(t, socks5RejectAuth)
	t.Setenv("GIT_SSH_COMMAND", fmt.Sprintf(`ssh -o ProxyCommand='nc -X 5 -x %s %%h %%p'`, addr))
	t.Setenv(SkipEnvVar, "")

	for _, remote := range []string{"/srv/git/bitwing.git", "file:///srv/git/bitwing.git", "https://github.com/x/y.git", ""} {
		if err := PreflightRemote(context.Background(), "bitwing tools git push", remote); err != nil {
			t.Errorf("PreflightRemote refused the non-ssh remote %q: %v", remote, err)
		}
	}
	if err := PreflightRemote(context.Background(), "bitwing tools git push", "git@github.com:x/y.git"); err == nil {
		t.Error("PreflightRemote allowed an ssh remote through a rejecting proxy, want a BlockedError")
	}
}

func TestSubstituteHostPortUsesAnUnresolvableDestination(t *testing.T) {
	got := substituteHostPort("nc -X 5 -x localhost:60191 %h %p")
	if strings.Contains(got, "%h") || strings.Contains(got, "%p") {
		t.Errorf("tokens left unsubstituted: %q", got)
	}
	if !strings.Contains(got, ".invalid") {
		t.Errorf("probe destination %q is not in the reserved .invalid TLD", got)
	}
}
