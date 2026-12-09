package main

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestPidfileServeControllerDetection(t *testing.T) {
	t.Run("no pidfile and nothing listening means not running", func(t *testing.T) {
		isolateServeHome(t)
		pid, err := pidfileServeController{}.runningPID()
		if err != nil {
			t.Fatalf("runningPID: %v", err)
		}
		if pid != 0 {
			t.Errorf("pid = %d, want 0 when no daemon runs", pid)
		}
	})

	t.Run("pidfile naming a verified live process is detected", func(t *testing.T) {
		paths := isolateServeHome(t)
		expected := liveForeignPID(t)
		if err := os.WriteFile(paths.pid, []byte(strconv.Itoa(expected)), 0o644); err != nil {
			t.Fatalf("write pidfile: %v", err)
		}
		recordRunFor(t, paths, expected, loadServeOptions(paths.opts))
		pid, err := pidfileServeController{}.runningPID()
		if err != nil {
			t.Fatalf("runningPID: %v", err)
		}
		if pid != expected {
			t.Errorf("pid = %d, want %d", pid, expected)
		}
	})

	t.Run("stale pidfile is ignored without deletion", func(t *testing.T) {
		paths := isolateServeHome(t)
		pidAboveAnyLiveProcess := "2147480000"
		if err := os.WriteFile(paths.pid, []byte(pidAboveAnyLiveProcess), 0o644); err != nil {
			t.Fatalf("write pidfile: %v", err)
		}
		pid, err := pidfileServeController{}.runningPID()
		if err != nil {
			t.Fatalf("runningPID: %v", err)
		}
		if pid != 0 {
			t.Errorf("pid = %d, want 0 for a stale pidfile", pid)
		}
		if _, err := os.Stat(paths.pid); err != nil {
			t.Errorf("inspection deleted stale pidfile: err = %v", err)
		}
	})
}

func TestUpdateNoRestartFlagRegistered(t *testing.T) {
	cmd := updateCmd()
	if cmd.Flags().Lookup("no-restart") == nil {
		t.Fatal("update is missing the --no-restart flag")
	}
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	if err := cmd.Help(); err != nil {
		t.Fatalf("help: %v", err)
	}
	if !strings.Contains(buf.String(), "no-restart") {
		t.Errorf("help does not mention --no-restart:\n%s", buf.String())
	}
}
