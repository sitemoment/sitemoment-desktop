// SPDX-License-Identifier: AGPL-3.0-or-later
package main

import (
	"context"
	"log"
	"os"

	"github.com/sitemoment/sitemoment-desktop/internal/devbridge"
)

func main() {
	log.SetOutput(os.Stderr)
	if err := devbridge.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
