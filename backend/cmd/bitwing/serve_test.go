package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckExposure(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		token   string
		wantErr bool
	}{
		{"loopback no token", "127.0.0.1:3201", "", false},
		{"loopback with token", "127.0.0.1:3201", "x", false},
		{"all interfaces no token", ":3201", "", true},
		{"all interfaces with token", ":3201", "x", false},
		{"explicit 0.0.0.0 no token", "0.0.0.0:3201", "", true},
		{"external ip no token", "192.168.1.5:3201", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkExposure(c.addr, c.token)
			if (err != nil) != c.wantErr {
				t.Errorf("checkExposure(%q, %q) err = %v, wantErr %v", c.addr, c.token, err, c.wantErr)
			}
		})
	}
}

func TestResolveAPIToken(t *testing.T) {
	t.Setenv("BITWING_API_TOKEN", "fromenv")
	if got := resolveAPIToken("fromflag"); got != "fromflag" {
		t.Errorf("flag should win: got %q", got)
	}
	if got := resolveAPIToken(""); got != "fromenv" {
		t.Errorf("env fallback: got %q", got)
	}
}

func TestServeOptionsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "serve.json")
	o := &serveOptions{addr: "0.0.0.0:9000", uiPort: "4000", db: "/tmp/x.db", noUI: true, dev: true}
	writePersistedOptions(path, o)
	got := loadServeOptions(path)
	if got.addr != o.addr || got.uiPort != o.uiPort || got.db != o.db || got.noUI != o.noUI || got.dev != o.dev {
		t.Errorf("round trip mismatch: got %+v, want %+v", got, o)
	}
}

func TestServeHasNoModelSelection(t *testing.T) {
	cmd := serveRunCmd()
	if flag := cmd.Flags().Lookup("model"); flag != nil {
		t.Fatal("serve still exposes removed model selection")
	}
}

func TestServeRestartsIntoProductionUnlessDevWasChosen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "serve.json")
	writePersistedOptions(path, &serveOptions{addr: "127.0.0.1:3201", uiPort: "3200"})
	if loadServeOptions(path).dev {
		t.Error("a restart must not promote a production server to the dev server")
	}
	if args := strings.Join(serveChildArgs(&serveOptions{}, "/tmp/pid"), " "); strings.Contains(args, "--dev") {
		t.Errorf("production child argv carries --dev: %s", args)
	}
	if args := strings.Join(serveChildArgs(&serveOptions{dev: true}, "/tmp/pid"), " "); !strings.Contains(args, "--dev") {
		t.Errorf("dev child argv drops --dev: %s", args)
	}
}

func TestLoadServeOptionsDefaultsWhenMissing(t *testing.T) {
	got := loadServeOptions(filepath.Join(t.TempDir(), "absent.json"))
	if got.addr != "127.0.0.1:3201" || got.uiPort != "3200" {
		t.Errorf("defaults wrong: %+v", got)
	}
	if got.db == "" {
		t.Error("db default should be set")
	}
}

func TestPersistedOptionsOmitSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "serve.json")
	writePersistedOptions(path, &serveOptions{addr: "127.0.0.1:3201", token: "supersecret"})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "supersecret") {
		t.Errorf("secrets leaked into serve.json: %s", data)
	}
}

func TestServeChildArgsCarryNoSecrets(t *testing.T) {
	o := &serveOptions{addr: "127.0.0.1:3201", uiPort: "3200", db: "/tmp/x.db", noUI: true, token: "supersecret"}
	args := strings.Join(serveChildArgs(o, "/tmp/pid"), " ")
	if strings.Contains(args, "supersecret") {
		t.Errorf("secret leaked into child argv: %s", args)
	}
	if strings.Contains(args, "--token") {
		t.Errorf("token flag passed on child argv: %s", args)
	}
}

func TestServeChildEnvCarriesAPIToken(t *testing.T) {
	env := serveChildEnv([]string{"PATH=/usr/bin"}, "supersecret")
	var gotAPI bool
	for _, kv := range env {
		switch kv {
		case "BITWING_API_TOKEN=supersecret":
			gotAPI = true
		}
	}
	if !gotAPI {
		t.Error("API token not carried in child env")
	}
}

func TestServeChildEnvOmitsEmptyToken(t *testing.T) {
	env := serveChildEnv([]string{"PATH=/usr/bin"}, "")
	for _, kv := range env {
		if strings.HasPrefix(kv, "BITWING_API_TOKEN=") {
			t.Errorf("empty secret should not be set: %q", kv)
		}
	}
}

func TestUpdateRestartNoOpWhenNotRunning(t *testing.T) {
	paths := isolateServeHome(t)
	var out strings.Builder
	pid, err := restartRunningServe(&out, paths, systemdSupervisor())
	if err != nil || pid != 0 || out.Len() != 0 {
		t.Fatalf("update restart started absent server: %d %v %q", pid, err, out.String())
	}
}

func frontendFixture(t *testing.T, checkout bool) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "frontend"), 0o755); err != nil {
		t.Fatal(err)
	}
	if checkout {
		cmdDir := filepath.Join(root, "backend", "cmd", "bitwing")
		if err := os.MkdirAll(cmdDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cmdDir, "main.go"), []byte("package main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestFindFrontendDirFromPrefersSourceRoot(t *testing.T) {
	sourceRoot, checkoutRoot := frontendFixture(t, true), frontendFixture(t, true)
	want := filepath.Join(sourceRoot, "frontend")
	if got := findFrontendDirFrom(sourceRoot, checkoutRoot); got != want {
		t.Errorf("frontend dir = %q, want source checkout %q", got, want)
	}
}

func TestFindFrontendDirFallsBackToEnclosingCheckout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BITWING_SRC", frontendFixture(t, false))
	checkout := frontendFixture(t, true)
	t.Chdir(filepath.Join(checkout, "backend"))
	want := filepath.Join(checkout, "frontend")
	if got := findFrontendDir(); got != want {
		t.Errorf("frontend dir = %q, want enclosing checkout %q", got, want)
	}
}

func TestPrebuildFrontendRejectsUnrelatedRepository(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BITWING_SRC", "")
	root := frontendFixture(t, false)
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("initialize unrelated repo: %v: %s", err, out)
	}
	t.Chdir(root)
	err := prebuildFrontend(io.Discard, &serveOptions{dev: true})
	if err == nil || !strings.Contains(err.Error(), "frontend directory not found") {
		t.Fatalf("pre-build error = %v, want frontend directory not found", err)
	}
}

func TestProbeHealth(t *testing.T) {
	okServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer okServer.Close()
	if !probeHealth(okServer.URL, 0) {
		t.Fatal("healthy server reported unhealthy")
	}

	failServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failServer.Close()
	if probeHealth(failServer.URL, 0) {
		t.Fatal("failing server reported healthy")
	}
}

func TestFrontendHealthURLDoesNotRenderTheDashboard(t *testing.T) {
	if got, want := frontendHealthURL("4320"), "http://localhost:4320/healthz"; got != want {
		t.Fatalf("frontend health URL = %q, want cheap liveness endpoint %q", got, want)
	}
	if got, want := frontendHealthURLForBase("http://localhost:4320/"), "http://localhost:4320/healthz"; got != want {
		t.Fatalf("frontend health URL from status base = %q, want %q", got, want)
	}
}
