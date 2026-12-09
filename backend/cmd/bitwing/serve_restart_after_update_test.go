package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// fakeServeController exercises the decision logic without a live daemon.
type fakeServeController struct {
	pid          int
	pidErr       error
	restartErr   error
	restartOld   int
	restartCalls int
	served       string
	servedErr    error
}

func (f *fakeServeController) runningPID() (int, error) { return f.pid, f.pidErr }

func (f *fakeServeController) restart(out io.Writer) (int, error) {
	f.restartCalls++
	return f.restartOld, f.restartErr
}

func (f *fakeServeController) servedRevision() (string, error) { return f.served, f.servedErr }

func TestRestartServeAfterUpdate(t *testing.T) {
	cases := []struct {
		name         string
		ctrl         *fakeServeController
		noRestart    bool
		wantOutcome  serveRestartOutcome
		wantRestart  bool
		wantContains string
	}{
		{
			name:         "not running stays quiet",
			ctrl:         &fakeServeController{pid: 0},
			wantOutcome:  serveNotRunning,
			wantRestart:  false,
			wantContains: "not running",
		},
		{
			name:         "running pidfile daemon is restarted",
			ctrl:         &fakeServeController{pid: 4242, restartOld: 4242, served: "abc123def456789"},
			wantOutcome:  serveRestarted,
			wantRestart:  true,
			wantContains: "was pid 4242",
		},
		{
			name:         "no-restart flag leaves a running daemon stale",
			ctrl:         &fakeServeController{pid: 4242},
			noRestart:    true,
			wantOutcome:  serveStale,
			wantRestart:  false,
			wantContains: "bitwing serve restart",
		},
		{
			name:         "restart failure warns and reports stale",
			ctrl:         &fakeServeController{pid: 4242, restartErr: errors.New("frontend did not become healthy")},
			wantOutcome:  serveStale,
			wantRestart:  true,
			wantContains: "STALE",
		},
		{
			name:         "detection failure warns and reports stale",
			ctrl:         &fakeServeController{pidErr: errors.New("home dir gone")},
			wantOutcome:  serveStale,
			wantRestart:  false,
			wantContains: "bitwing serve restart",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			got := restartServeAfterUpdate(&buf, c.ctrl, c.noRestart, "abc123def456789")
			if got != c.wantOutcome {
				t.Errorf("outcome = %q, want %q", got, c.wantOutcome)
			}
			if (c.ctrl.restartCalls > 0) != c.wantRestart {
				t.Errorf("restart called = %v, want %v", c.ctrl.restartCalls > 0, c.wantRestart)
			}
			if !strings.Contains(buf.String(), c.wantContains) {
				t.Errorf("output %q does not contain %q", buf.String(), c.wantContains)
			}
		})
	}
}

func TestRestartServeAfterUpdateNamesNewVersion(t *testing.T) {
	var buf bytes.Buffer
	restartServeAfterUpdate(&buf, &fakeServeController{pid: 7, restartOld: 7, served: "deadbeefcafebabe1234"}, false, "deadbeefcafebabe1234")
	if !strings.Contains(buf.String(), "deadbeefcafe") {
		t.Errorf("output %q does not name the new revision", buf.String())
	}
}

// A systemd unit's ExecStart can name another binary than the one update installed.
func TestRestartServeAfterUpdateReportsTheBuildTheDaemonServes(t *testing.T) {
	var buf bytes.Buffer
	got := restartServeAfterUpdate(&buf, &fakeServeController{pid: 7, restartOld: 7, served: "0123456789abcdef"}, false, "deadbeefcafebabe1234")
	if got != serveStale || strings.Contains(buf.String(), "now serves deadbeefcafe") || !strings.Contains(buf.String(), "0123456789ab") {
		t.Errorf("outcome %q, output %q; want a stale warning naming the served build", got, buf.String())
	}

	buf.Reset()
	got = restartServeAfterUpdate(&buf, &fakeServeController{pid: 7, restartOld: 7, servedErr: errors.New("version probe answered 401 Unauthorized")}, false, "deadbeefcafebabe1234")
	if got != serveRestarted || strings.Contains(buf.String(), "now serves") || !strings.Contains(buf.String(), "401") {
		t.Errorf("outcome %q, output %q; want an unconfirmed build", got, buf.String())
	}
}
