// SPDX-License-Identifier: AGPL-3.0-or-later

// Command mailfixture serves a test mailbox (IMAP) and an SMTP server on local ports for the
// browser suites, until its standard input closes. It prints {"imap":<port>,"smtp":<port>} on
// one line, then each SMTP session's transcript as a JSON string on a line of its own. The
// mailbox is me@example.test with the password "secret"; each line `deliver <JSON string>` on
// standard input adds a message to it.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail/mailtest"
)

type fixture struct{ cleanups []func() }

func (*fixture) Helper()             {}
func (*fixture) Fatal(args ...any)   { log.Fatal(args...) }
func (f *fixture) Cleanup(fn func()) { f.cleanups = append(f.cleanups, fn) }

func main() {
	f := &fixture{}
	box := mailtest.IMAP(f, "me@example.test", "secret")
	port, sessions := mailtest.SMTP(f)
	out := json.NewEncoder(os.Stdout)
	out.Encode(map[string]int{"imap": box.Port, "smtp": port})
	go func() {
		for s := range sessions {
			out.Encode(s)
		}
	}()
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 32<<20)
	for in.Scan() {
		if raw, ok := strings.CutPrefix(in.Text(), "deliver "); ok {
			var message string
			if err := json.Unmarshal([]byte(raw), &message); err != nil {
				fmt.Fprintln(os.Stderr, err)
				continue
			}
			box.Deliver(message)
		}
	}
	for _, fn := range f.cleanups {
		fn()
	}
}
