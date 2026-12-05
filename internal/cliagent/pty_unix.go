// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !windows

package cliagent

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/creack/pty"
)

func startPTY(cmd *exec.Cmd, cols, rows int) (*os.File, error) {
	ws := &pty.Winsize{
		Cols: uint16(min(max(cols, 20), 400)),
		Rows: uint16(min(max(rows, 4), 200)),
	}
	return pty.StartWithSize(cmd, ws)
}

func resizePTY(f *os.File, cols, rows int) error {
	ws := &pty.Winsize{
		Cols: uint16(min(max(cols, 20), 400)),
		Rows: uint16(min(max(rows, 4), 200)),
	}
	return pty.Setsize(f, ws)
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}
