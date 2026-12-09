//go:build linux

package main

import (
	"os"
	"strconv"
	"strings"
)

// processIsZombie reads the state field of /proc/<pid>/stat. The comm field is
// parenthesized and may itself contain spaces and parens, so the state is the
// character two positions after the final ')', not the second whitespace field.
// A pid with no /proc entry is reported not-a-zombie.
func processIsZombie(pid int) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	stat := string(data)
	i := strings.LastIndexByte(stat, ')')
	if i < 0 || i+2 >= len(stat) {
		return false
	}
	return stat[i+2] == 'Z'
}
