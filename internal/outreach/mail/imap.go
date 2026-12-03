// SPDX-License-Identifier: AGPL-3.0-or-later

package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/version"
)

// IMAP limits: a run's time, and the messages one fetch downloads, at most FetchBytes of them
// (a message over MaxRawMessage isn't downloaded at all).
const (
	imapTimeout = 120 * time.Second
	FetchLimit  = 100
	FetchBytes  = 64 << 20
)

// IMAP error codes.
const (
	ErrAuthentication = "authentication_failed"
	ErrConnection     = "connection_failed"
	ErrMailbox        = "mailbox_unavailable"
	ErrTLS            = "tls_failed"
	ErrInvalidConfig  = "invalid_config"
)

// SyncError is a failed mailbox operation with a classified code.
type SyncError struct{ Code, Message string }

func (e *SyncError) Error() string { return e.Message }

func syncError(code, operation string, err any) *SyncError {
	return &SyncError{code, fmt.Sprintf("%s: %v", operation, err)}
}

// IMAPConfig is an incoming mailbox, as the page saves it.
type IMAPConfig struct {
	Proxy    string `json:"proxy"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLSMode  string `json:"tls_mode"` // tls, starttls or plain
	Username string `json:"username"`
	Mailbox  string `json:"mailbox"`
}

// Normalized trims the fields and fills in tls and INBOX.
func (c IMAPConfig) Normalized() IMAPConfig {
	c.Host, c.Username, c.Mailbox = strings.TrimSpace(c.Host), strings.TrimSpace(c.Username), strings.TrimSpace(c.Mailbox)
	c.TLSMode = strings.ToLower(strings.TrimSpace(c.TLSMode))
	if c.TLSMode == "" {
		c.TLSMode = "tls"
	}
	if c.Mailbox == "" {
		c.Mailbox = "INBOX"
	}
	return c
}

// Validate checks a mailbox's settings and password.
func (c IMAPConfig) Validate(password string) error {
	switch {
	case c.Host == "":
		return errors.New("IMAP host is required")
	case c.Port < 1 || c.Port > 65535:
		return errors.New("IMAP port must be between 1 and 65535")
	case c.TLSMode != "tls" && c.TLSMode != "starttls" && c.TLSMode != "plain":
		return errors.New("IMAP TLS mode must be tls, starttls, or plain")
	case c.Username == "":
		return errors.New("IMAP username is required")
	case password == "":
		return errors.New("IMAP password is required")
	case c.Mailbox == "":
		return errors.New("IMAP mailbox is required")
	}
	return nil
}

// Cursor is where the last sync stopped: the mailbox's UIDVALIDITY and the last UID filed.
type Cursor struct{ UIDValidity, UID uint32 }

// Fetched is one downloaded message, or, with a Problem, one that can't be imported (too
// large, or listed by the server but not returned): it has no Raw.
type Fetched struct {
	UID          uint32
	InternalDate time.Time
	Raw          []byte
	Problem      string
}

// Batch is the messages after a cursor: at most FetchLimit of Total.
type Batch struct {
	UIDValidity uint32
	Total       int
	Messages    []Fetched
	// Floor, on a first sync, is the last UID before FirstSyncDays: older mail isn't imported, and
	// the cursor starts there.
	Floor uint32
}

// FirstSyncDays is how far back the first sync of a mailbox goes.
const FirstSyncDays = 30

// Fetcher reads a mailbox. Tests replace the IMAP one.
type Fetcher interface {
	Test(ctx context.Context, c IMAPConfig, password string) error
	Fetch(ctx context.Context, c IMAPConfig, password string, cursor Cursor) (Batch, error)
}

// IMAP is the Fetcher for real mailboxes.
type IMAP struct{}

func tlsError(mode string, err error) string {
	if mode == "plain" {
		return ErrConnection
	}
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "tls") || strings.Contains(text, "certificate") || strings.Contains(text, "handshake") {
		return ErrTLS
	}
	return ErrConnection
}

// connect dials (through the proxy when set), negotiates TLS, signs in and identifies itself.
func connect(ctx context.Context, c IMAPConfig, password string) (*imapclient.Client, error) {
	c = c.Normalized()
	if err := c.Validate(password); err != nil {
		return nil, &SyncError{ErrInvalidConfig, err.Error()}
	}
	conn, err := Dial(ctx, c.Proxy, c.Host, c.Port, 30*time.Second)
	if err != nil {
		return nil, syncError(tlsError("plain", err), "connect to IMAP server", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	tlsConfig := &tls.Config{ServerName: c.Host}
	var client *imapclient.Client
	switch c.TLSMode {
	case "tls":
		tlsConn := tls.Client(conn, tlsConfig)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, syncError(ErrTLS, "connect to IMAP server", err)
		}
		client = imapclient.New(tlsConn, nil)
	case "starttls":
		if client, err = imapclient.NewStartTLS(conn, &imapclient.Options{TLSConfig: tlsConfig}); err != nil {
			conn.Close()
			return nil, syncError(tlsError(c.TLSMode, err), "connect to IMAP server", err)
		}
	default:
		client = imapclient.New(conn, nil)
	}
	if err := client.WaitGreeting(); err != nil {
		client.Close()
		return nil, syncError(ErrConnection, "read IMAP greeting", err)
	}
	if err := client.Login(c.Username, password).Wait(); err != nil {
		client.Close()
		return nil, syncError(ErrAuthentication, "authenticate IMAP account", err)
	}
	if client.Caps().Has(imap.CapID) {
		if _, err := client.ID(&imap.IDData{Name: "OutreachDex", Version: version.App, Vendor: "OutreachDex", SupportURL: "https://outreachdex.com"}).Wait(); err != nil {
			client.Close()
			return nil, syncError(ErrConnection, "identify IMAP client", err)
		}
	}
	return client, nil
}

func closeClient(c *imapclient.Client) {
	c.Logout().Wait()
	c.Close()
}

// Test signs in and opens the mailbox.
func (IMAP) Test(ctx context.Context, c IMAPConfig, password string) error {
	ctx, cancel := context.WithTimeout(ctx, imapTimeout)
	defer cancel()
	client, err := connect(ctx, c, password)
	if err != nil {
		return err
	}
	defer closeClient(client)
	if _, err := client.Select(c.Normalized().Mailbox, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		return syncError(ErrMailbox, "select mailbox", err)
	}
	return nil
}

// Fetch downloads the messages after cursor, the oldest FetchLimit first, without marking
// them read. A first sync (no cursor, or a changed UIDVALIDITY) starts with the mail of the last
// FirstSyncDays, so the newest mail arrives first rather than the mailbox's whole history.
func (IMAP) Fetch(ctx context.Context, c IMAPConfig, password string, cursor Cursor) (Batch, error) {
	ctx, cancel := context.WithTimeout(ctx, imapTimeout)
	defer cancel()
	client, err := connect(ctx, c, password)
	if err != nil {
		return Batch{}, err
	}
	defer closeClient(client)
	selected, err := client.Select(c.Normalized().Mailbox, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return Batch{}, syncError(ErrMailbox, "select mailbox", err)
	}
	start := imap.UID(1)
	first := cursor.UIDValidity == 0 || cursor.UIDValidity != selected.UIDValidity || cursor.UID == 0
	if !first {
		start = imap.UID(cursor.UID + 1)
	} else {
		since := time.Now().AddDate(0, 0, -FirstSyncDays)
		recent, err := client.UIDSearch(&imap.SearchCriteria{Since: since}, nil).Wait()
		if err != nil {
			return Batch{}, syncError(ErrConnection, "search recent mail", err)
		}
		if uids := recent.AllUIDs(); len(uids) > 0 {
			start = slices.Min(uids)
		} else {
			// Nothing recent: start after the newest message.
			var all imap.UIDSet
			all.AddRange(1, 0)
			every, err := client.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{all}}, nil).Wait()
			if err != nil {
				return Batch{}, syncError(ErrConnection, "search mailbox", err)
			}
			if uids := every.AllUIDs(); len(uids) > 0 {
				start = slices.Max(uids) + 1
			}
		}
	}
	var set imap.UIDSet
	set.AddRange(start, 0)
	found, err := client.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{set}}, nil).Wait()
	if err != nil {
		return Batch{}, syncError(ErrConnection, "search mailbox", err)
	}
	uids := slices.DeleteFunc(found.AllUIDs(), func(u imap.UID) bool { return u < start })
	// Some providers cut ranged UID SEARCH results short: list UIDs by sequence number too, the
	// whole mailbox when everything is new, else back from its end only as far as new mail goes.
	if selected.NumMessages > 0 && (len(uids) == 1 || start == 1 && int(selected.NumMessages) > len(uids)) {
		more, err := listFrom(client, selected.NumMessages, start)
		if err != nil {
			return Batch{}, syncError(ErrConnection, "list mailbox UIDs", err)
		}
		if len(more) > len(uids) {
			uids = more
		}
	}
	slices.Sort(uids)
	uids = slices.Compact(uids)
	batch := Batch{UIDValidity: selected.UIDValidity, Total: len(uids)}
	if first {
		batch.Floor = uint32(start - 1)
	}
	uids = uids[:min(len(uids), FetchLimit)]
	if len(uids) == 0 {
		return batch, nil
	}
	// Sizes first: a message over the import limit isn't downloaded, and the batch stops at
	// FetchBytes (always at least one message), so a run's memory stays bounded.
	sized, err := client.Fetch(imap.UIDSetNum(uids...), &imap.FetchOptions{UID: true, RFC822Size: true}).Collect()
	if err != nil {
		return Batch{}, syncError(ErrConnection, "fetch message sizes", err)
	}
	sizes := map[imap.UID]int64{}
	for _, m := range sized {
		if m.UID != 0 {
			sizes[m.UID] = m.RFC822Size
		}
	}
	problems := map[imap.UID]string{}
	var download []imap.UID
	var total int64
	for _, uid := range uids {
		size, listed := sizes[uid]
		if !listed {
			problems[uid] = missing(uid)
			continue
		}
		if size > MaxRawMessage {
			problems[uid] = tooLarge(uid)
			continue
		}
		if len(download) > 0 && total+size > FetchBytes {
			break // the rest comes with the next batch
		}
		download = append(download, uid)
		total += size
	}
	if len(download) > 0 {
		section := &imap.FetchItemBodySection{Peek: true}
		messages, err := client.Fetch(imap.UIDSetNum(download...), &imap.FetchOptions{UID: true, InternalDate: true, BodySection: []*imap.FetchItemBodySection{section}}).Collect()
		if err != nil {
			return Batch{}, syncError(ErrConnection, "fetch messages", err)
		}
		returned := map[imap.UID]bool{}
		for _, m := range messages {
			if m.UID == 0 || !slices.Contains(download, m.UID) || returned[m.UID] {
				continue
			}
			returned[m.UID] = true
			raw := m.FindBodySection(section)
			if len(raw) > MaxRawMessage {
				problems[m.UID] = tooLarge(m.UID)
				continue
			}
			batch.Messages = append(batch.Messages, Fetched{UID: uint32(m.UID), InternalDate: m.InternalDate, Raw: raw})
		}
		for _, uid := range download {
			if !returned[uid] {
				problems[uid] = missing(uid)
			}
		}
	}
	for uid, problem := range problems {
		batch.Messages = append(batch.Messages, Fetched{UID: uint32(uid), Problem: problem})
	}
	slices.SortFunc(batch.Messages, func(a, b Fetched) int { return int(a.UID) - int(b.UID) })
	return batch, nil
}

func tooLarge(uid imap.UID) string {
	return fmt.Sprintf("message UID %d is too large: it exceeds the %d MB import limit", uid, MaxRawMessage>>20)
}

func missing(uid imap.UID) string {
	return fmt.Sprintf("message UID %d was listed by the server but not returned", uid)
}

// listFrom lists the UIDs from start on by sequence number: from the mailbox's end (num
// messages) back, a widening range at a time, until it reaches older mail or the first message.
func listFrom(client *imapclient.Client, num uint32, start imap.UID) ([]imap.UID, error) {
	span := uint32(FetchLimit)
	if start == 1 {
		span = num
	}
	for {
		low := uint32(1)
		if num > span {
			low = num - span + 1
		}
		var set imap.SeqSet
		set.AddRange(low, num)
		listed, err := client.Fetch(set, &imap.FetchOptions{UID: true}).Collect()
		if err != nil {
			return nil, err
		}
		var out []imap.UID
		older := false
		for _, m := range listed {
			if m.UID >= start {
				out = append(out, m.UID)
			} else if m.UID != 0 {
				older = true
			}
		}
		if older || low == 1 {
			return out, nil
		}
		span *= 4
	}
}
