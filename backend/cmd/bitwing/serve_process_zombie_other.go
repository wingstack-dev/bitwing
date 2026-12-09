//go:build unix && !linux && !darwin

package main

// processIsZombie has no portable implementation outside linux and darwin, so processAlive's kill(pid, 0) is the only signal.
func processIsZombie(int) bool { return false }
