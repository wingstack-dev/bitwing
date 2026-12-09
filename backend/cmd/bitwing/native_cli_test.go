package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeCLIProcess(t *testing.T) {
	if os.Getenv("BITWING_NATIVE_CLI_TEST") != "1" {
		return
	}
	for i, a := range os.Args {
		if a == "--" {
			os.Args = append([]string{"bitwing"}, os.Args[i+1:]...)
			main()
			os.Exit(0)
		}
	}
	os.Exit(99)
}

type cliProcessResult struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Status int    `json:"status"`
}

func nativeCLI(t *testing.T, home string, terminal bool, args ...string) cliProcessResult {
	t.Helper()
	env := append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "BITWING_DB="+filepath.Join(home, "ledger.db"), "BITWING_REMOTE=off", "BITWING_NATIVE_CLI_TEST=1", "NO_COLOR=", "TERM=xterm-256color")
	argv := append([]string{"-test.run=^TestNativeCLIProcess$", "--"}, args...)
	if terminal {
		python, err := exec.LookPath("python3")
		if err != nil {
			t.Skip("python3 is required for the PTY probe")
		}
		code := `import errno,json,os,pty,subprocess,sys
master,slave=pty.openpty()
p=subprocess.Popen(sys.argv[1:],stdout=slave,stderr=subprocess.PIPE)
os.close(slave)
out=b''
while True:
 try:
  part=os.read(master,65536)
  if not part: break
  out+=part
 except OSError as e:
  if e.errno!=errno.EIO: raise
  break
os.close(master)
err=p.communicate()[1]
print(json.dumps({'stdout':out.decode().replace('\r\n','\n'),'stderr':err.decode(),'status':p.returncode}))`
		cmd := exec.Command(python, append([]string{"-c", code, os.Args[0]}, argv...)...)
		cmd.Env = env
		cmd.Dir = home
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("PTY probe: %v\n%s", err, out)
		}
		var result cliProcessResult
		if err := json.Unmarshal(out, &result); err != nil {
			t.Fatalf("PTY response: %v\n%s", err, out)
		}
		return result
	}
	cmd := exec.Command(os.Args[0], argv...)
	cmd.Env = env
	cmd.Dir = home
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	status := 0
	if err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) {
			status = e.ExitCode()
		} else {
			t.Fatal(err)
		}
	}
	return cliProcessResult{stdout.String(), stderr.String(), status}
}

func TestNativeCLIContracts(t *testing.T) {
	home := t.TempDir()
	for _, args := range [][]string{
		{"ticket", "create", "-t", "first", "-o", "plain"},
		{"ticket", "-o=plain", "create", "--title=second", "--label=one,two"},
		{"-o", "plain", "t", "create", "-tthird"},
	} {
		r := nativeCLI(t, home, false, args...)
		if r.Status != 0 || !strings.HasPrefix(r.Stdout, "BW-") {
			t.Fatalf("%v: %+v", args, r)
		}
	}
	for _, args := range [][]string{
		{"group", "missing"},
		{"missing"},
		{"ticket", "create", "--unknown"},
		{"ticket", "create"},
		{"ticket", "create", "-t", "unwritten", "--output="},
		{"ticket", "create", "-t", "unwritten", "--output", "wrong"},
		{"ticket", "create", "-t", "unwritten", "--output"},
		{"ticket", "create", "-t", "unwritten", "--help", "-o", "wrong"},
		{"ticket", "list", "--all=wrong"},
		{"ticket", "show", "--", "--id", "BW-1"},
	} {
		r := nativeCLI(t, home, false, args...)
		if r.Status != 1 || r.Stdout != "" || r.Stderr == "" {
			t.Errorf("%v: expected clean failure, got %+v", args, r)
		}
	}
	r := nativeCLI(t, home, false, "ticket", "list", "--all=false")
	if r.Status != 0 {
		t.Fatal(r)
	}
	rows := decodeNDJSON[map[string]any](t, r.Stdout)
	if len(rows) != 3 {
		t.Fatalf("failed requests mutated ledger: %d rows", len(rows))
	}
	for _, args := range [][]string{{"ticket", "list", "--help"}, {"ticket", "--help", "list"}, {"help", "ticket", "list"}, {"tools", "surface", "--help"}, {"docs", "overview", "--help"}} {
		r := nativeCLI(t, home, false, args...)
		if r.Status != 0 || !strings.Contains(r.Stdout, "Usage:") {
			t.Errorf("help %v: %+v", args, r)
		}
	}
	for _, mode := range []string{"json", "plain", "pretty"} {
		for _, terminal := range []bool{false, true} {
			r := nativeCLI(t, home, terminal, "ticket", "show", "-iBW-1", "--output="+mode)
			if r.Status != 0 {
				t.Fatalf("%s terminal=%v: %+v", mode, terminal, r)
			}
			switch mode {
			case "json":
				var record map[string]any
				if err := json.Unmarshal([]byte(r.Stdout), &record); err != nil {
					t.Fatal(err)
				}
			case "plain":
				if !strings.Contains(r.Stdout, "BW-1") {
					t.Fatal(r)
				}
			case "pretty":
				if !strings.Contains(r.Stdout, "first") {
					t.Fatal(r)
				}
			}
		}
	}
	for _, args := range [][]string{{"tools", "git", "-hC", home, "branches"}, {"-a", "tools", "git", "branches", "--help"}} {
		result := nativeCLI(t, home, false, args...)
		if result.Status != 0 || !strings.Contains(result.Stdout, "Show all branches") {
			t.Fatalf("route with flags %v: %+v", args, result)
		}
	}
	r = nativeCLI(t, home, true, "ticket", "show", "-i", "BW-1")
	if r.Status != 0 || json.Valid([]byte(r.Stdout)) || !strings.Contains(r.Stdout, "first") {
		t.Fatalf("terminal default: %+v", r)
	}
	r = nativeCLI(t, home, false, "ticket", "show", "-i", "BW-1")
	if r.Status != 0 || !json.Valid([]byte(r.Stdout)) {
		t.Fatalf("pipe default: %+v", r)
	}
}

func TestNativeCLIDependencyBoundary(t *testing.T) {
	for _, name := range []string{"go.mod", "go.sum"} {
		content, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, module := range []string{"github.com/spf13/cobra", "github.com/spf13/viper"} {
			if bytes.Contains(content, []byte(module)) {
				t.Errorf("%s reintroduced %s", name, module)
			}
		}
	}
}
