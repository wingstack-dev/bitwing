//go:build linux || darwin

package main

import (
	"os/exec"
	"testing"
	"time"
)

// spawnZombie leaves an unreaped child occupying the process table and returns its
// pid. The child is reaped on test cleanup so no zombie outlives the test.
func spawnZombie(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	pid := cmd.Process.Pid

	deadline := time.Now().Add(2 * time.Second)
	for !processIsZombie(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("child pid %d never became a zombie", pid)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return pid
}

func TestProcessAliveTreatsZombieAsDead(t *testing.T) {
	pid := spawnZombie(t)
	if processAlive(pid) {
		t.Errorf("processAlive(%d) = true for a zombie, want false", pid)
	}
}
