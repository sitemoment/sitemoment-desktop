// SPDX-License-Identifier: AGPL-3.0-or-later

package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

// Dial connects to host:port, through proxyURL when it is set (http://, https:// CONNECT, or
// socks5(h)://, with user:password when given) and host isn't in OUTREACHDEX_SMTP_NO_PROXY or
// NO_PROXY.
func Dial(ctx context.Context, proxyURL, host string, port int, timeout time.Duration) (net.Conn, error) {
	target := net.JoinHostPort(host, strconv.Itoa(port))
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if strings.TrimSpace(proxyURL) == "" || bypassProxy(host) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", target)
	}
	raw := strings.TrimSpace(proxyURL)
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("invalid proxy URL")
	}
	scheme := strings.ToLower(u.Scheme)
	port0 := map[string]string{"https": "443", "socks5": "1080", "socks5h": "1080"}[scheme]
	if port0 == "" {
		port0 = "80"
	}
	if u.Port() != "" {
		port0 = u.Port()
	}
	address := net.JoinHostPort(u.Hostname(), port0)
	switch scheme {
	case "socks5", "socks5h":
		var auth *proxy.Auth
		if u.User != nil {
			password, _ := u.User.Password()
			auth = &proxy.Auth{User: u.User.Username(), Password: password}
		}
		dialer, err := proxy.SOCKS5("tcp", address, auth, &net.Dialer{})
		if err != nil {
			return nil, err
		}
		conn, err := dialer.(proxy.ContextDialer).DialContext(ctx, "tcp", target)
		if err != nil {
			return nil, fmt.Errorf("proxy socks5 dial: %w", err)
		}
		return conn, nil
	case "http", "https":
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
		if err != nil {
			return nil, err
		}
		if deadline, ok := ctx.Deadline(); ok {
			conn.SetDeadline(deadline)
		}
		if scheme == "https" {
			tlsConn := tls.Client(conn, &tls.Config{ServerName: u.Hostname()})
			if err := tlsConn.HandshakeContext(ctx); err != nil {
				conn.Close()
				return nil, fmt.Errorf("proxy tls handshake: %w", err)
			}
			conn = tlsConn
		}
		request := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\nProxy-Connection: Keep-Alive\r\nUser-Agent: OutreachDex/1.0\r\n"
		if u.User != nil {
			if password, ok := u.User.Password(); ok {
				request += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(u.User.Username()+":"+password)) + "\r\n"
			}
		}
		if _, err := conn.Write([]byte(request + "\r\n")); err != nil {
			conn.Close()
			return nil, err
		}
		r := bufio.NewReader(conn)
		status, err := r.ReadString('\n')
		if err != nil || !strings.Contains(status, " 200 ") {
			conn.Close()
			return nil, fmt.Errorf("proxy CONNECT failed: %s", strings.TrimSpace(status))
		}
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				conn.Close()
				return nil, err
			}
			if strings.TrimSpace(line) == "" {
				break
			}
		}
		conn.SetDeadline(time.Time{})
		// Bytes read past the headers belong to the tunnel.
		return &bufferedConn{Conn: conn, r: r}, nil
	}
	return nil, fmt.Errorf("unsupported proxy scheme %q", scheme)
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// bypassProxy reports whether host is in OUTREACHDEX_SMTP_NO_PROXY, else NO_PROXY or no_proxy.
func bypassProxy(host string) bool {
	var list string
	for _, name := range []string{"OUTREACHDEX_SMTP_NO_PROXY", "NO_PROXY", "no_proxy"} {
		if list = strings.TrimSpace(os.Getenv(name)); list != "" {
			break
		}
	}
	if list == "" {
		return false
	}
	if list == "*" {
		return true
	}
	host = strings.ToLower(strings.TrimSpace(host))
	for _, entry := range strings.Split(list, ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if entry == host || strings.HasPrefix(entry, ".") && strings.HasSuffix(host, entry) || !strings.Contains(entry, "/") && !strings.HasPrefix(entry, ".") && strings.HasSuffix(host, "."+entry) {
			return true
		}
	}
	return false
}
