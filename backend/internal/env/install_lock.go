package env

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	installLockDirEnv  = "BITWING_INSTALL_LOCK_DIR"
	installLockHeldEnv = "BITWING_INSTALL_LOCK_HELD"
)

// withBitwingInstallLock serializes Go-owned replacement of the global Bitwing
// binary with the shell installer and post-commit hook; a caller already inside
// that hook passes the lock path back as a reentrancy token.
func withBitwingInstallLock(fn func() error) error {
	lockDir, err := bitwingInstallLockDir()
	if err != nil {
		return err
	}
	if os.Getenv(installLockHeldEnv) == lockDir {
		return fn()
	}
	lockFile := lockDir + ".guard"
	if err := os.MkdirAll(filepath.Dir(lockFile), 0o755); err != nil {
		return fmt.Errorf("prepare bitwing install lock: %w", err)
	}
	file, err := os.OpenFile(lockFile, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open bitwing install lock: %w", err)
	}
	defer file.Close()

	limit := 2400
	if raw := os.Getenv("BITWING_INSTALL_LOCK_TIMEOUT_TICKS"); raw != "" {
		if parsed, parseErr := strconv.Atoi(raw); parseErr == nil && parsed >= 0 {
			limit = parsed
		}
	}
	for waited := 0; ; waited++ {
		err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if err != unix.EWOULDBLOCK && err != unix.EAGAIN {
			return fmt.Errorf("acquire bitwing install lock: %w", err)
		}
		if waited >= limit {
			return fmt.Errorf("timed out waiting for bitwing install lock %s", lockDir)
		}
		time.Sleep(50 * time.Millisecond)
	}
	defer func() {
		_ = unix.Flock(int(file.Fd()), unix.LOCK_UN)
	}()
	return fn()
}

func bitwingInstallLockDir() (string, error) {
	if configured := strings.TrimSpace(os.Getenv(installLockDirEnv)); configured != "" {
		return configured, nil
	}
	binDir, err := goBinDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(binDir, ".bitwing-install.lock"), nil
}
