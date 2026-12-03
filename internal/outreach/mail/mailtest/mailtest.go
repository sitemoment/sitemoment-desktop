// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mailtest serves mailboxes and an SMTP server on local ports for tests.
package mailtest

import (
	"bufio"
	"bytes"
	"net"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

type literal struct{ *bytes.Reader }

// T is what the fixtures need of a test: *testing.T, or the mailfixture command's stand-in.
type T interface {
	Helper()
	Fatal(args ...any)
	Cleanup(func())
}

// Mailbox is an IMAP account served from memory.
type Mailbox struct {
	t    T
	user *imapmemserver.User
	Port int
}

// IMAP serves an in-memory INBOX for username and password (no TLS) until the test ends.
func IMAP(t T, username, password string) *Mailbox {
	t.Helper()
	mem := imapmemserver.New()
	user := imapmemserver.NewUser(username, password)
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	mem.AddUser(user)
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapID: {}},
		InsecureAuth: true,
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	return &Mailbox{t: t, user: user, Port: l.Addr().(*net.TCPAddr).Port}
}

// Deliver adds a message to the INBOX; raw's line ends may be \n.
func (m *Mailbox) Deliver(raw string) { m.DeliverAt(raw, time.Time{}) }

// DeliverAt adds a message received at (its INTERNALDATE; zero is now).
func (m *Mailbox) DeliverAt(raw string, at time.Time) {
	m.t.Helper()
	raw = strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\n", "\r\n")
	if _, err := m.user.Append("INBOX", literal{bytes.NewReader([]byte(raw))}, &imap.AppendOptions{Time: at}); err != nil {
		m.t.Fatal(err)
	}
}

// SMTP accepts sessions on a local port (no TLS) and sends each session's transcript, the
// commands and the message text, on the channel. AUTH PLAIN with the password "wrong" fails.
func SMTP(t T, extensions ...string) (int, chan string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	sessions := make(chan string, 16)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go serveSMTP(conn, extensions, sessions)
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, sessions
}

func serveSMTP(conn net.Conn, extensions []string, sessions chan string) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	var log strings.Builder
	defer func() { sessions <- log.String() }()
	conn.Write([]byte("220 fixture\r\n"))
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		log.WriteString(line)
		switch {
		case strings.HasPrefix(line, "EHLO"):
			conn.Write([]byte("250-fixture\r\n"))
			for _, e := range extensions {
				conn.Write([]byte("250-" + e + "\r\n"))
			}
			conn.Write([]byte("250 8BITMIME\r\n"))
		case strings.HasPrefix(line, "AUTH PLAIN"):
			if strings.Contains(line, "AHRlc3QAd3Jvbmc=") { // test / wrong
				conn.Write([]byte("535 5.7.8 authentication failed\r\n"))
			} else {
				conn.Write([]byte("235 ok\r\n"))
			}
		case strings.HasPrefix(line, "DATA"):
			conn.Write([]byte("354 continue\r\n"))
			for {
				data, err := r.ReadString('\n')
				if err != nil || data == ".\r\n" {
					break
				}
				log.WriteString(data)
			}
			conn.Write([]byte("250 queued\r\n"))
		case strings.HasPrefix(line, "QUIT"):
			conn.Write([]byte("221 bye\r\n"))
			return
		default:
			conn.Write([]byte("250 ok\r\n"))
		}
	}
}
