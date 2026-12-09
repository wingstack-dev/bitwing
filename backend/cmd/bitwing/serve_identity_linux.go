//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func serveProcessBirth(pid int) string {
	b, e := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if e != nil {
		return ""
	}
	i := strings.LastIndex(string(b), ")")
	if i < 0 {
		return ""
	}
	f := strings.Fields(string(b)[i+1:])
	if len(f) < 20 {
		return ""
	}
	boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(boot)) + ":" + f[19]
}

func legacyServeProcess(pid int) bool {
	b, e := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if e != nil {
		return false
	}
	a := strings.Split(string(b), "\x00")
	return len(a) > 2 && filepath.Base(a[0]) == "bitwing" && a[1] == "serve" && a[2] == "run"
}

func runningArtifactPath(pid int) string { return fmt.Sprintf("/proc/%d/exe", pid) }

func signalServeOwner(owner serveOwner, signal unix.Signal) error {
	fd, err := unix.PidfdOpen(owner.pid, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	if owner.birth == "" || serveProcessBirth(owner.pid) != owner.birth {
		return fmt.Errorf("server process identity changed; refusing to signal pid %d", owner.pid)
	}
	return unix.PidfdSendSignal(fd, signal, nil, 0)
}

func serveProcessStateRoot(pid int) (string, bool) {
	f, e := os.Open(fmt.Sprintf("/proc/%d/environ", pid))
	if e != nil {
		return "", false
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, 1<<20))
	if e != nil {
		return "", false
	}
	for _, entry := range strings.Split(string(data), "\x00") {
		if home, ok := strings.CutPrefix(entry, "HOME="); ok && filepath.IsAbs(home) {
			root := canonicalServeRoot(filepath.Join(home, ".bitwing"))
			return root, root != ""
		}
	}
	return "", false
}
