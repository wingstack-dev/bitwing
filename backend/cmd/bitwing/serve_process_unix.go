//go:build unix

package main

import "syscall"

func processAlive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	// safety: a zombie occupies the process table until its parent reaps it, so
	// kill(pid, 0) reports it alive when recovery must treat it as dead.
	return !processIsZombie(pid)
}

// yieldProcessTree is terminateProcessTree with SIGTERM, so the cycle's own
// handler can settle and close its session rather than die mid-write.
func yieldProcessTree(pid int) error {
	if pid <= 0 {
		return nil
	}
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid == pid {
		return syscall.Kill(-pid, syscall.SIGTERM)
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}

// terminateProcessTree signals the whole group when pid leads one (a detached
// dispatch uses setsid), and pid alone otherwise, so recovery never signals an
// unrelated process group.
func terminateProcessTree(pid int) error {
	if pid <= 0 {
		return nil
	}
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid == pid {
		return syscall.Kill(-pid, syscall.SIGKILL)
	}
	return syscall.Kill(pid, syscall.SIGKILL)
}

// detachSysProcAttr starts the child in its own session so it survives the
// parent's terminal closing.
func detachSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
