package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

const unitCgroup = "0::/user.slice/user-1000.slice/user@1000.service/app.slice/bitwing-serve.service\n"

func TestSystemdUserService(t *testing.T) {
	for name, tc := range map[string]struct{ cgroup, want string }{
		"user unit":                   {unitCgroup, "bitwing-serve.service"},
		"unit outside any app slice":  {"0::/user.slice/user-1000.slice/user@1000.service/bitwing-serve.service\n", "bitwing-serve.service"},
		"nested slices":               {"0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-wing.slice/bitwing-serve.service\n", "bitwing-serve.service"},
		"named systemd hierarchy":     {"12:pids:/user.slice\n1:name=systemd:/user.slice/user-1000.slice/user@1000.service/app.slice/bitwing-serve.service\n", "bitwing-serve.service"},
		"delegated subgroup":          {"0::/user.slice/user-1000.slice/user@1000.service/app.slice/bitwing-serve.service/payload\n", "bitwing-serve.service"},
		"delegated service subgroup":  {"0::/user.slice/user-1000.slice/user@1000.service/app.slice/runner.service/job.service\n", "runner.service"},
		"cgroup-escaped name":         {"0::/user.slice/user-1000.slice/user@1000.service/app.slice/_cpu.service\n", "cpu.service"},
		"escaped leading underscore":  {"0::/user.slice/user-1000.slice/user@1000.service/app.slice/__wing.service\n", "_wing.service"},
		"unit-name escape kept":       {"0::/user.slice/user-1000.slice/user@1000.service/app.slice/my\\x20ledger.service\n", "my\\x20ledger.service"},
		"user manager itself":         {"0::/user.slice/user-1000.slice/user@1000.service/init.scope\n", ""},
		"terminal scope":              {"0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-term-1.scope\n", ""},
		"service inside a scope":      {"0::/user.slice/user-1000.slice/user@1000.service/app.slice/agent.scope/serve.service\n", ""},
		"non-numeric manager":         {"0::/user.slice/user-1000.slice/user@me.service/app.slice/bitwing-serve.service\n", ""},
		"login session":               {"0::/user.slice/user-1000.slice/session-3.scope\n", ""},
		"system unit outside manager": {"0::/system.slice/bitwing.service\n", ""},
	} {
		if got := systemdUserService([]byte(tc.cgroup)); got != tc.want {
			t.Errorf("%s: unit = %q, want %q", name, got, tc.want)
		}
	}
}

// fakeUnit answers systemctl for one user unit.
type fakeUnit struct {
	main      atomic.Int64
	active    string
	showErr   error
	onShow    func(n int)
	onRestart func()
	shows     int
	calls     []string
}

func (f *fakeUnit) supervisor(cgroup string) serveSupervisor {
	return serveSupervisor{
		cgroup: func(int) ([]byte, error) { return []byte(cgroup), nil },
		systemctl: func(args ...string) ([]byte, error) {
			f.calls = append(f.calls, strings.Join(args, " "))
			switch {
			case slices.Contains(args, "show"):
				f.shows++
				if f.onShow != nil {
					f.onShow(f.shows)
				}
				if f.showErr != nil {
					return []byte("Failed to connect to bus: No medium found\n"), f.showErr
				}
				return []byte("MainPID=" + strconv.FormatInt(f.main.Load(), 10) + "\nActiveState=" + f.active + "\n"), nil
			case slices.Contains(args, "restart"):
				if f.onRestart != nil {
					f.onRestart()
				}
				return nil, nil
			}
			return nil, errors.New("unexpected systemctl call")
		},
	}
}

func (f *fakeUnit) restarted() bool {
	return slices.Contains(f.calls, "--user restart bitwing-serve.service")
}

func TestSupervisingUnit(t *testing.T) {
	unit := &fakeUnit{active: "active"}
	unit.main.Store(41)
	sup := unit.supervisor(unitCgroup)
	if got, err := sup.supervisingUnit(41); got != "bitwing-serve.service" || err != nil {
		t.Errorf("main process: unit = %q, %v", got, err)
	}
	if got, err := sup.supervisingUnit(42); got != "" || err != nil {
		t.Errorf("a sibling in an active unit's cgroup was treated as supervised: %q, %v", got, err)
	}

	unit.active, unit.main = "deactivating", atomic.Int64{}
	if got, err := sup.supervisingUnit(41); err == nil {
		t.Errorf("a unit between main processes classified pid 41 as %q", got)
	}

	unit.showErr = errors.New("exit status 1")
	_, err := sup.supervisingUnit(41)
	if err == nil || !strings.Contains(err.Error(), "bitwing-serve.service") || !strings.Contains(err.Error(), "Failed to connect to bus") {
		t.Errorf("unreachable systemctl error = %v, want the unit and systemctl's message", err)
	}
}

// hideBitwing keeps a self-managed restart from finding a real bitwing to
// spawn, while ps stays reachable because macOS identifies processes with it.
func hideBitwing(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if ps, err := exec.LookPath("ps"); err == nil {
		if err := os.Symlink(ps, filepath.Join(bin, "ps")); err != nil {
			t.Fatalf("link ps: %v", err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("GOBIN", t.TempDir())
	t.Setenv("GOPATH", t.TempDir())
}

// fakeServeAPI answers health and identity as whatever pid main holds.
func fakeServeAPI(t *testing.T, main *atomic.Int64, status int) *serveOptions {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			if status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"pid": main.Load(), "vcs_revision": "new"})
		}
	}))
	t.Cleanup(api.Close)
	return &serveOptions{addr: strings.TrimPrefix(api.URL, "http://"), noUI: true, db: filepath.Join(t.TempDir(), "ledger.db")}
}

// Stopping a supervised daemon ourselves exits it cleanly, which a
// Restart=on-failure unit treats as final and leaves down.
func TestRestartRunningServeRestartsSystemdUnitInsteadOfStoppingIt(t *testing.T) {
	paths := isolateServeHome(t)
	oldPID, newPID := liveForeignPID(t), liveForeignPID(t)
	hideBitwing(t)
	unit := &fakeUnit{active: "active"}
	unit.main.Store(int64(oldPID))
	options := fakeServeAPI(t, &unit.main, http.StatusOK)
	recordRunFor(t, paths, oldPID, options)
	unit.onRestart = func() {
		if !processAlive(oldPID) {
			t.Error("bitwing stopped the supervised daemon before asking systemd")
		}
		unit.main.Store(int64(newPID))
		recordRunFor(t, paths, newPID, options)
	}
	var out strings.Builder
	pid, err := restartRunningServe(&out, paths, unit.supervisor(unitCgroup))
	if err != nil || pid != oldPID {
		t.Fatalf("restart = %d, %v; want %d, nil\n%s", pid, err, oldPID, out.String())
	}
	if !unit.restarted() {
		t.Errorf("systemctl calls = %q, want a unit restart", unit.calls)
	}
	if !processAlive(oldPID) {
		t.Error("bitwing signaled the supervised daemon itself")
	}
}

// With the user bus unreachable, the daemon's cgroup still shows systemd owns
// it; stopping it directly would leave a Restart=on-failure unit down.
func TestRestartRunningServeRefusesAUnitSystemctlCannotDescribe(t *testing.T) {
	paths := isolateServeHome(t)
	oldPID := liveForeignPID(t)
	hideBitwing(t)
	unit := &fakeUnit{active: "active", showErr: errors.New("exit status 1")}
	unit.main.Store(int64(oldPID))
	recordRunFor(t, paths, oldPID, fakeServeAPI(t, &unit.main, http.StatusOK))

	var out strings.Builder
	_, err := restartRunningServe(&out, paths, unit.supervisor(unitCgroup))
	if err == nil || !strings.Contains(err.Error(), "bitwing-serve.service") || !strings.Contains(err.Error(), "Failed to connect to bus") {
		t.Fatalf("restart error = %v, want a refusal naming the unit and systemctl's error\n%s", err, out.String())
	}
	if !processAlive(oldPID) || unit.restarted() {
		t.Errorf("restart acted on the daemon anyway (alive %v, calls %q)", processAlive(oldPID), unit.calls)
	}
}

// The unit can replace its main process while the frontend builds, before
// the restart rechecks it.
func TestSupervisedRestartRechecksTheMainProcessBeforeRestarting(t *testing.T) {
	paths := isolateServeHome(t)
	oldPID := liveForeignPID(t)
	hideBitwing(t)
	unit := &fakeUnit{active: "active"}
	unit.main.Store(int64(oldPID))
	options := fakeServeAPI(t, &unit.main, http.StatusOK)
	unit.onShow = func(n int) {
		if n == 1 {
			unit.main.Store(int64(oldPID + 100000))
		}
	}
	var out strings.Builder
	err := unit.supervisor(unitCgroup).restart(&out, paths, "bitwing-serve.service", oldPID, options)
	if err == nil || unit.restarted() {
		t.Fatalf("restart = %v with calls %q; want a refusal before restarting", err, unit.calls)
	}
}

func TestSupervisedRestartKeepsTheSystemctlErrorAfterRestart(t *testing.T) {
	paths := isolateServeHome(t)
	oldPID := liveForeignPID(t)
	hideBitwing(t)
	unit := &fakeUnit{active: "active"}
	unit.main.Store(int64(oldPID))
	options := fakeServeAPI(t, &unit.main, http.StatusOK)
	unit.onRestart = func() { unit.showErr = errors.New("exit status 1") }
	err := unit.supervisor(unitCgroup).restart(&strings.Builder{}, paths, "bitwing-serve.service", oldPID, options)
	if err == nil || !strings.Contains(err.Error(), "Failed to connect to bus") {
		t.Fatalf("restart error = %v, want systemctl's own message", err)
	}
}

// The unit, not the recorded options, decides where the new process listens.
func TestSupervisedRestartFollowsTheUnitsNewAddress(t *testing.T) {
	paths := isolateServeHome(t)
	oldPID, newPID := liveForeignPID(t), liveForeignPID(t)
	hideBitwing(t)
	unit := &fakeUnit{active: "active"}
	unit.main.Store(int64(oldPID))
	moved := fakeServeAPI(t, &unit.main, http.StatusOK)
	old := &serveOptions{addr: "127.0.0.1:" + freePort(t), noUI: true, db: moved.db}
	recordRunFor(t, paths, oldPID, old)
	unit.onRestart = func() {
		unit.main.Store(int64(newPID))
		recordRunFor(t, paths, newPID, moved)
	}
	var out strings.Builder
	if _, err := restartRunningServe(&out, paths, unit.supervisor(unitCgroup)); err != nil {
		t.Fatalf("restart: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), moved.addr) || !strings.Contains(out.String(), old.addr) {
		t.Errorf("output %q does not report the move from %s to %s", out.String(), old.addr, moved.addr)
	}
}

func TestSupervisedRestartReportsARejectedToken(t *testing.T) {
	paths := isolateServeHome(t)
	oldPID, newPID := liveForeignPID(t), liveForeignPID(t)
	hideBitwing(t)
	t.Setenv("BITWING_API_TOKEN", "")
	unit := &fakeUnit{active: "active"}
	unit.main.Store(int64(oldPID))
	options := fakeServeAPI(t, &unit.main, http.StatusUnauthorized)
	recordRunFor(t, paths, oldPID, options)
	unit.onRestart = func() {
		unit.main.Store(int64(newPID))
		recordRunFor(t, paths, newPID, options)
	}
	_, err := restartRunningServe(&strings.Builder{}, paths, unit.supervisor(unitCgroup))
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "BITWING_API_TOKEN") {
		t.Fatalf("restart error = %v, want the token rejection", err)
	}
}
