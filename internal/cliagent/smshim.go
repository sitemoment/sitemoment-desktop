// SPDX-License-Identifier: AGPL-3.0-or-later
package cliagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SMShimPath returns the standard user-local path for the `sitemoment` fast CLI shim (~/.local/bin/sitemoment).
func SMShimPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	name := "sitemoment"
	if runtime.GOOS == "windows" {
		name = "sitemoment.cmd"
	}
	return filepath.Join(home, ".local", "bin", name)
}

// InstalledSMShim returns the path to an installed `sitemoment` shim if present.
func InstalledSMShim() string {
	p := SMShimPath()
	if p == "" {
		return ""
	}
	info, err := os.Stat(p)
	if err == nil && info.Mode().IsRegular() {
		return p
	}
	return ""
}

// InstallSMShim writes a tiny executable shim at ~/.local/bin/sitemoment pointing to exePath.
func InstallSMShim(exePath string) (string, error) {
	if strings.TrimSpace(exePath) == "" {
		var err error
		exePath, err = os.Executable()
		if err != nil {
			return "", err
		}
	}
	dst := SMShimPath()
	if dst == "" {
		return "", errors.New("cannot determine user home directory")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	var content string
	if runtime.GOOS == "windows" {
		content = fmt.Sprintf("@echo off\r\n\"%s\" cli %%*\r\n", exePath)
	} else {
		escaped := strings.ReplaceAll(exePath, "'", `'\''`)
		content = fmt.Sprintf("#!/bin/sh\nexec '%s' cli \"$@\"\n", escaped)
	}
	if err := os.WriteFile(dst, []byte(content), 0o755); err != nil {
		return "", err
	}
	return dst, nil
}
