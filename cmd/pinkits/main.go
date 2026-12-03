// SPDX-License-Identifier: AGPL-3.0-or-later

// Command pinkits writes kits.lock.json into a packaged app's Kition bundle: the SHA-256 and
// version of each kit executable as signed for this release (host contract H11). The app refuses
// an executable that doesn't match, so it runs after the kit executables are signed and before
// the app is (build/darwin/sign.sh, build/darwin/Taskfile.yml).
//
//	go run ./cmd/pinkits <app>/Contents/Resources/kition
package main

import (
	"fmt"
	"os"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: pinkits <bundle folder>")
		os.Exit(2)
	}
	lock, err := kitpool.WriteLock(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, p := range lock.Kits {
		fmt.Printf("%s %s  %s  %s\n", p.ID, p.Version, p.SHA256, p.Executable)
	}
}
