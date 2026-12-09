//go:build !linux

package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func serveProcessBirth(pid int) string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	b, e := exec.CommandContext(ctx, "ps", "-p", fmt.Sprint(pid), "-o", "lstart=").Output()
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func legacyServeProcess(pid int) bool    { return false }
func runningArtifactPath(pid int) string { return "" }
func signalServeOwner(owner serveOwner, signal unix.Signal) error {
	if owner.birth == "" || serveProcessBirth(owner.pid) != owner.birth {
		return fmt.Errorf("server process identity changed; refusing to signal pid %d", owner.pid)
	}
	return unix.Kill(owner.pid, signal)
}

func serveProcessStateRoot(pid int) (string, bool) { return "", false }
