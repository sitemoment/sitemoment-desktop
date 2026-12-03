// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !windows

package app

import (
	"os"
	"syscall"
)

// lockFile takes f's exclusive lock without waiting; it fails while another process holds it.
func lockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

// killGroup ends the process group pid leads (a terminal's program and what it started).
func killGroup(pid int) {
	syscall.Kill(-pid, syscall.SIGKILL)
}
