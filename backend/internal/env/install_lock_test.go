package env

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBitwingInstallLockRecoversDeadOwnerAndSerializesGoWaiters(t *testing.T) {
	lockDir := filepath.Join(t.TempDir(), "install.lock")
	t.Setenv(installLockDirEnv, lockDir)
	t.Setenv(installLockHeldEnv, "")

	helper := repositoryScript(t, "with-install-lock.sh")
	ownerReady := filepath.Join(t.TempDir(), "owner-ready")
	deadOwner := exec.Command("bash", helper, lockDir,
		"bash", "-c", `touch "$1"; sleep 30`, "dead-owner", ownerReady)
	if err := deadOwner.Start(); err != nil {
		t.Fatal(err)
	}
	waitForPath(t, ownerReady)

	var active atomic.Int32
	var overlap atomic.Bool
	start := make(chan struct{})
	const waiters = 8
	errs := make(chan error, waiters)
	var wg sync.WaitGroup
	for range waiters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- withBitwingInstallLock(func() error {
				if active.Add(1) != 1 {
					overlap.Store(true)
				}
				time.Sleep(75 * time.Millisecond)
				active.Add(-1)
				return nil
			})
		}()
	}
	close(start)
	time.Sleep(150 * time.Millisecond)
	if got := active.Load(); got != 0 {
		t.Fatalf("%d Go install bodies entered while the shell owner still held the lock", got)
	}
	if err := deadOwner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = deadOwner.Wait()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if overlap.Load() {
		t.Fatal("concurrent Go install callers entered the critical section together")
	}
}

func TestBitwingInstallLockHonorsInheritedShellOwner(t *testing.T) {
	lockDir := filepath.Join(t.TempDir(), "install.lock")
	if err := os.Mkdir(lockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(installLockDirEnv, lockDir)
	t.Setenv(installLockHeldEnv, lockDir)
	called := false
	if err := withBitwingInstallLock(func() error {
		called = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("nested install did not reuse the shell-owned lock")
	}
}
