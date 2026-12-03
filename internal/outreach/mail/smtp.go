// SPDX-License-Identifier: AGPL-3.0-or-later

package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

// SMTP timeouts: to connect, and for the whole session.
const (
	smtpConnectTimeout = 10 * time.Second
	smtpSessionTimeout = 30 * time.Second
)

// SMTP error codes, as the page shows and handles them.
const (
	ErrConnectionInvalid   = "connection_invalid"
	ErrAuthFailed          = "auth_failed"
	ErrTLSFailed           = "tls_failed"
	ErrStartTLSUnsupported = "starttls_unsupported"
	ErrConnectRefused      = "connect_refused"
	ErrDNSFailed           = "dns_failed"
	ErrDeliveryFailed      = "delivery_failed"
)

// SMTPError is a failed SMTP step with a classified code.
type SMTPError struct{ Code, Message string }

func (e *SMTPError) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Message
}

func smtpError(code string, err any) *SMTPError { return &SMTPError{code, fmt.Sprint(err)} }

// SMTPConfig is an SMTP account.
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	FromName string
	// TLSMode is starttls, tls (implicit) or plain.
	TLSMode string
	// Proxy is an optional http(s):// or socks5(h):// URL.
	Proxy string
}

// SMTPConfigFrom reads an account's settings as the page saves them (host, port, username,
// tlsMode, from, fromName, proxy) with its password.
func SMTPConfigFrom(settings map[string]any, password string) (SMTPConfig, error) {
	text := func(k string) string {
		switch v := settings[k].(type) {
		case string:
			return strings.TrimSpace(v)
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case nil:
			return ""
		default:
			return strings.TrimSpace(fmt.Sprint(v))
		}
	}
	port, err := strconv.Atoi(text("port"))
	if err != nil || text("port") == "" {
		port = 587
	}
	c := SMTPConfig{Host: text("host"), Port: port, Username: text("username"), Password: strings.TrimSpace(password), From: text("from"),
		FromName: text("fromName"), TLSMode: strings.ToLower(text("tlsMode")), Proxy: text("proxy")}
	if c.TLSMode == "" {
		c.TLSMode = "starttls"
	}
	switch {
	case c.Host == "":
		return c, errors.New("host required")
	case c.Port <= 0 || c.Port > 65535:
		return c, errors.New("port required")
	case c.Username == "":
		return c, errors.New("username required")
	case c.From == "":
		return c, errors.New("from address required")
	case c.TLSMode != "starttls" && c.TLSMode != "tls" && c.TLSMode != "plain":
		return c, errors.New("TLS mode must be starttls, tls or plain")
	}
	return c, nil
}

// ValidateSMTP checks an account's settings and password before saving or using them.
func ValidateSMTP(settings map[string]any, password string) error {
	c, err := SMTPConfigFrom(settings, password)
	if err != nil {
		return err
	}
	if _, err := ParseAddress(c.From); err != nil {
		return fmt.Errorf("from address invalid: %w", err)
	}
	if c.Password == "" {
		return errors.New("password required")
	}
	return nil
}

// ParseAddress is the address in `a@b.com` or `Name <a@b.com>`, after a minimal check.
func ParseAddress(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("mail: no address")
	}
	address := value
	if open := strings.LastIndex(value, "<"); open >= 0 {
		end := strings.LastIndex(value, ">")
		if end < open {
			return "", errors.New("mail: unclosed angle-addr")
		}
		address = strings.TrimSpace(value[open+1 : end])
	}
	local, domain, ok := strings.Cut(address, "@")
	switch {
	case !ok:
		return "", errors.New("mail: missing '@' or angle-addr")
	case local == "":
		return "", errors.New("mail: no local-part")
	case domain == "" || strings.Contains(domain, "@") || strings.ContainsAny(address, " \t\r\n"):
		return "", errors.New("mail: invalid string")
	}
	return address, nil
}

// OutgoingMessage is a plain-text message to send.
type OutgoingMessage struct {
	MessageID, InReplyTo, To, Subject, Body string
}

// sanitizeHeader drops CR and LF, so a value can't start another header.
func sanitizeHeader(v string) string { return strings.NewReplacer("\r", "", "\n", "").Replace(v) }

// phrase is a display name for an address header: quoted when it is ASCII, else an RFC 2047
// encoded word.
func phrase(name string) string {
	for _, r := range name {
		if r >= 128 {
			return mime.QEncoding.Encode("utf-8", name)
		}
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
}

// addressHeader is an address as a header value, its display name encoded.
func addressHeader(value string) string {
	value = sanitizeHeader(value)
	address, err := ParseAddress(value)
	open := strings.LastIndex(value, "<")
	if err != nil || open < 0 {
		return value
	}
	name := strings.TrimSpace(value[:open])
	if len(name) >= 2 && name[0] == '"' && name[len(name)-1] == '"' {
		name = name[1 : len(name)-1]
	}
	if name == "" {
		return "<" + address + ">"
	}
	return phrase(name) + " <" + address + ">"
}

// BuildMessage is a message's text as sent: headers (non-ASCII text in RFC 2047 encoded words),
// then the body, quoted-printable with CRLF line ends, so no line is longer than SMTP allows
// whatever the draft's language.
func BuildMessage(c SMTPConfig, m OutgoingMessage) string {
	from := sanitizeHeader(c.From)
	if name := sanitizeHeader(c.FromName); name != "" {
		from = phrase(name) + " <" + from + ">"
	}
	headers := []string{"From: " + from, "To: " + addressHeader(m.To), "Subject: " + mime.QEncoding.Encode("utf-8", sanitizeHeader(m.Subject)), "MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8", "Content-Transfer-Encoding: quoted-printable"}
	if m.MessageID != "" {
		headers = append(headers, "Message-ID: "+sanitizeHeader(m.MessageID))
	}
	if m.InReplyTo != "" {
		headers = append(headers, "In-Reply-To: "+sanitizeHeader(m.InReplyTo), "References: "+sanitizeHeader(m.InReplyTo))
	}
	var body strings.Builder
	w := quotedprintable.NewWriter(&body)
	w.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(m.Body, "\r\n", "\n"), "\n", "\r\n")))
	w.Close()
	return strings.Join(headers, "\r\n") + "\r\n\r\n" + body.String()
}

func classifyDial(err error, address string) *SMTPError {
	text := err.Error()
	var dns *net.DNSError
	switch {
	case strings.Contains(text, "refused"):
		return smtpError(ErrConnectRefused, "dial tcp "+address+": connect: connection refused")
	case errors.As(err, &dns):
		return smtpError(ErrDNSFailed, "dial tcp: lookup "+dns.Name+": no such host")
	}
	return smtpError(ErrDeliveryFailed, text)
}

// classifyCommand classifies a failed SMTP command by its reply.
func classifyCommand(err error) *SMTPError {
	var reply *textproto.Error
	if errors.As(err, &reply) {
		text := fmt.Sprintf("%03d %s", reply.Code, reply.Msg)
		switch {
		case reply.Code == 535:
			return smtpError(ErrAuthFailed, text)
		case reply.Code == 550 || reply.Code == 553 || reply.Code == 554:
			return smtpError(ErrConnectionInvalid, text)
		}
		return smtpError(ErrDeliveryFailed, text)
	}
	if strings.Contains(err.Error(), "authentication failed") {
		return smtpError(ErrAuthFailed, err)
	}
	return smtpError(ErrDeliveryFailed, err)
}

// session connects, negotiates TLS and authentication, runs work, and quits.
func session(ctx context.Context, c SMTPConfig, work func(*smtp.Client) error) error {
	address := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	conn, err := Dial(ctx, c.Proxy, c.Host, c.Port, smtpConnectTimeout)
	if err != nil {
		var opErr *net.OpError
		if errors.As(err, &opErr) || strings.Contains(err.Error(), "refused") {
			return classifyDial(err, address)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return smtpError(ErrDeliveryFailed, "dial tcp "+address+": i/o timeout")
		}
		return smtpError(ErrDeliveryFailed, err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(smtpSessionTimeout))
	encrypted := false
	if c.TLSMode == "tls" {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: c.Host})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return smtpError(ErrTLSFailed, err)
		}
		conn, encrypted = tlsConn, true
	}
	client, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		return smtpError(ErrDeliveryFailed, err)
	}
	defer client.Close()
	if err := client.Hello("localhost"); err != nil {
		return smtpError(ErrDeliveryFailed, err)
	}
	if c.TLSMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return smtpError(ErrStartTLSUnsupported, fmt.Sprintf("server %s does not advertise STARTTLS but tlsMode=starttls", c.Host))
		}
		if err := client.StartTLS(&tls.Config{ServerName: c.Host}); err != nil {
			return smtpError(ErrTLSFailed, err)
		}
		encrypted = true
	}
	if c.Username != "" || c.Password != "" {
		if !encrypted && c.TLSMode != "plain" {
			return smtpError(ErrTLSFailed, fmt.Sprintf("refusing to send AUTH over plaintext connection (tlsMode=%s)", c.TLSMode))
		}
		// PlainAuth itself refuses an unencrypted connection to anything but localhost.
		if ok, _ := client.Extension("AUTH"); ok {
			if err := client.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
				return smtpError(ErrAuthFailed, classifyCommand(err).Message)
			}
		}
	}
	if err := work(client); err != nil {
		return err
	}
	if err := client.Quit(); err != nil {
		return smtpError(ErrDeliveryFailed, err)
	}
	return nil
}

// VerifySMTP connects and signs in, and checks the server answers.
func VerifySMTP(ctx context.Context, c SMTPConfig) error {
	return session(ctx, c, func(client *smtp.Client) error {
		if err := client.Noop(); err != nil {
			return classifyCommand(err)
		}
		return nil
	})
}

// Send delivers one plain-text message.
func Send(ctx context.Context, c SMTPConfig, m OutgoingMessage) error {
	to, err := ParseAddress(m.To)
	if err != nil {
		return smtpError(ErrConnectionInvalid, "email recipient invalid: "+err.Error())
	}
	if m.Subject == "" {
		return smtpError(ErrConnectionInvalid, "email subject required")
	}
	data := BuildMessage(c, m)
	return session(ctx, c, func(client *smtp.Client) error {
		if err := client.Mail(c.From); err != nil {
			return classifyCommand(err)
		}
		if err := client.Rcpt(to); err != nil {
			return classifyCommand(err)
		}
		w, err := client.Data()
		if err != nil {
			return classifyCommand(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			return classifyCommand(err)
		}
		if err := w.Close(); err != nil {
			return classifyCommand(err)
		}
		return nil
	})
}
