//go:build darwin

package main

import "golang.org/x/sys/unix"

// sZomb is SZOMB in <sys/proc.h>: x/sys does not export it, and the value is stable kernel ABI.
const sZomb = 5

// processIsZombie reads kinfo_proc via sysctl since macOS has no /proc; a reaped pid errors and is not-a-zombie.
func processIsZombie(pid int) bool {
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return false
	}
	return proc.Proc.P_stat == sZomb
}
