// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build windows

package cliagent

import (
	"errors"
	"os"
	"os/exec"
)

func startPTY(_ *exec.Cmd, _, _ int) (*os.File, error) {
	return nil, errors.New("Windows 暂不支持内置 PTY 终端，请在外部终端运行 CLI Agent")
}

func resizePTY(_ *os.File, _, _ int) error {
	return nil
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
