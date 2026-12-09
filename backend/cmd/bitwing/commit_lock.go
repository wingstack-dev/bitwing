package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"

	"golang.org/x/sys/unix"
)

// withCommitLock runs fn holding an exclusive lock on one worktree, and waits
// for a holder rather than refusing. A bare `git commit` writes the whole
// index, so a second invocation staging between the first's stray check and its
// commit rides along in that commit and then has nothing of its own to commit.
// gitDir is the worktree's own git directory, which is what makes the lock
// per-worktree.
func withCommitLock(gitDir string, fn func() error) error {
	path := filepath.Join(gitDir, "bitwing-commit.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open commit lock %s: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	// hack: polled rather than a blocking LOCK_EX because Go's preemption
	// signals interrupt one. A dead holder releases when the kernel closes its
	// descriptor, so waiting cannot wedge on one.
	for announced := false; ; {
		err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if err != unix.EWOULDBLOCK && err != unix.EAGAIN {
			return fmt.Errorf("acquire commit lock %s: %w", path, err)
		}
		if !announced {
			fmt.Fprintf(os.Stderr, "%s waiting for another commit in this worktree (%s)\n", cli.Yellow("→"), path)
			announced = true
		}
		time.Sleep(50 * time.Millisecond)
	}
	defer func() { _ = unix.Flock(int(file.Fd()), unix.LOCK_UN) }()
	return fn()
}
