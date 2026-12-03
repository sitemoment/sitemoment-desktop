// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFile takes f's exclusive lock without waiting; it fails while another process holds it.
func lockFile(f *os.File) error {
	var o windows.Overlapped
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &o)
}

// killGroup does nothing on Windows: the caller kills the process itself.
func killGroup(int) {}
