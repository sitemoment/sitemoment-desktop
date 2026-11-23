// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mxdp is a client for MXDP/1, the read-only data API matrix
// products serve under {product}/mxdp/v1: a manifest, and cursor-paginated
// lists of people, events, errors, request stats and AI stats. It uses the
// standard library only. The bearer token is only ever sent in the
// Authorization header and never appears in an error.
package mxdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MaxLimit is the largest page size a server honours.
const MaxLimit = 500

// maxAttempts is how many times a request is tried on a 5xx or a transport error.
const maxAttempts = 3

// maxBody caps a response body (a var so tests can lower it).
var maxBody int64 = 32 << 20

var (
	// ErrBadBase means the address is not an https URL (http only for localhost).
	ErrBadBase = errors.New("mxdp: the address must be an https URL (http only for localhost)")
	// ErrProtocol means the manifest is not MXDP/1 or has no product id.
	ErrProtocol = errors.New("mxdp: the address does not serve MXDP/1")
	// ErrBadRequest is HTTP 400 bad_request.
	ErrBadRequest = errors.New("mxdp: bad request")
	// ErrInvalidCursor is HTTP 400 invalid_cursor: drop the cursor and start over.
	ErrInvalidCursor = errors.New("mxdp: invalid cursor")
	// ErrUnauthorized is HTTP 401: no token or an invalid one.
	ErrUnauthorized = errors.New("mxdp: invalid token")
	// ErrForbidden is HTTP 403: the token lacks the resource's scope.
	ErrForbidden = errors.New("mxdp: the token lacks the scope")
	// ErrNotFound is HTTP 404: MXDP is not enabled there, or the resource or id does not exist.
	ErrNotFound = errors.New("mxdp: not found")
	// ErrRateLimited is HTTP 429; the APIError carries Retry-After.
	ErrRateLimited = errors.New("mxdp: rate limited")
	// ErrServer is a 5xx on every attempt.
	ErrServer = errors.New("mxdp: server error")
	// ErrTooLarge means a response body exceeded the 32 MB cap.
	ErrTooLarge = errors.New("mxdp: response too large")

	// errBadJSON is a 200 whose body does not decode.
	errBadJSON = errors.New("bad JSON")
)

// APIError is a non-2xx answer. errors.Is matches it against the Err*
// sentinels by status and code.
type APIError struct {
	Status     int
	Code       string // error.code of the body, "" when there is none
	Message    string // error.message of the body
	Path       string // the request path below the API base, without the query
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	s := fmt.Sprintf("mxdp: GET %s: HTTP %d", e.Path, e.Status)
	if e.Code != "" {
		s += " " + e.Code
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	if e.RetryAfter > 0 {
		s += fmt.Sprintf(" (retry after %s)", e.RetryAfter)
	}
	return s
}

// Is maps the status and code to a sentinel.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrInvalidCursor:
		return e.Status == http.StatusBadRequest && e.Code == "invalid_cursor"
	case ErrBadRequest:
		return e.Status == http.StatusBadRequest && e.Code != "invalid_cursor"
	case ErrUnauthorized:
		return e.Status == http.StatusUnauthorized
	case ErrForbidden:
		return e.Status == http.StatusForbidden
	case ErrNotFound:
		return e.Status == http.StatusNotFound
	case ErrRateLimited:
		return e.Status == http.StatusTooManyRequests
	case ErrServer:
		return e.Status >= 500
	}
	return false
}

// RetryAfter is the wait a rate-limited error asks for, or 0.
func RetryAfter(err error) time.Duration {
	var e *APIError
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// IsLoopback reports whether host is localhost or 127.0.0.1, the only hosts
// a plain-http address may use.
func IsLoopback(host string) bool { return host == "localhost" || host == "127.0.0.1" }

// NormalizeBase turns a product address ("https://example.com") or an API
// address ("https://example.com/mxdp/v1", optionally with "/manifest") into
// the API base, "https://example.com/mxdp/v1". The scheme must be https;
// http is allowed only for localhost and 127.0.0.1.
func NormalizeBase(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return "", ErrBadBase
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", ErrBadBase
	}
	u.Scheme = strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && IsLoopback(host):
	default:
		return "", ErrBadBase
	}
	if host == "" {
		return "", ErrBadBase
	}
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else {
		u.Host = host
	}
	p := strings.TrimRight(u.Path, "/")
	p = strings.TrimSuffix(p, "/manifest")
	if !strings.HasSuffix(p, "/mxdp/v1") {
		p += "/mxdp/v1"
	}
	u.Path, u.RawPath = p, ""
	return u.String(), nil
}

// Limiter paces requests per key (the API host); *ratelimit.Limiter satisfies it.
type Limiter interface {
	Acquire(ctx context.Context, key string) (release func(), err error)
}

// Client reads one product's MXDP API with one token.
type Client struct {
	// HTTP sends the requests (from internal/netproxy). Redirects are not
	// followed, so the token never travels to another address.
	HTTP *http.Client
	// Base is the API base from NormalizeBase.
	Base  string
	Token string
	// Limiter, when set, paces every HTTP attempt under the base's host.
	Limiter Limiter

	// sleep waits between attempts; nil uses a real, ctx-aware sleep.
	sleep func(context.Context, time.Duration) error
}

// Params are a list request's parameters. Limit 0 is the server default
// (100); above MaxLimit the server uses MaxLimit. Types applies to Events,
// Source to Errors, From/To (days like 20261120, inclusive) to Requests
// and AI. Changing a filter invalidates a cursor made with other filters.
type Params struct {
	Limit    int
	Cursor   string
	Types    []string
	Source   string
	From, To int
}

func (p Params) values() url.Values {
	q := url.Values{}
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	if p.Cursor != "" {
		q.Set("cursor", p.Cursor)
	}
	return q
}

// Manifest reads the manifest and checks it is MXDP/1 with a product id.
func (c *Client) Manifest(ctx context.Context) (Manifest, error) {
	var raw json.RawMessage
	if err := c.get(ctx, "/manifest", nil, &raw); err != nil {
		if errors.Is(err, errBadJSON) {
			return Manifest{}, ErrProtocol
		}
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("%w: %v", ErrProtocol, err)
	}
	if m.Protocol != Protocol || strings.TrimSpace(m.Product.ID) == "" {
		return Manifest{}, ErrProtocol
	}
	m.Raw = raw
	return m, nil
}

// People lists people and tombstones.
func (c *Client) People(ctx context.Context, p Params) (Page[Person], error) {
	return list[Person](ctx, c, "/people", p.values())
}

// Person reads one person (or tombstone).
func (c *Client) Person(ctx context.Context, id string) (Person, error) {
	var out Person
	err := c.get(ctx, "/people/"+url.PathEscape(id), nil, &out)
	return out, err
}

// Events lists events, of p.Types only when set.
func (c *Client) Events(ctx context.Context, p Params) (Page[Event], error) {
	q := p.values()
	if len(p.Types) > 0 {
		q.Set("type", strings.Join(p.Types, ","))
	}
	return list[Event](ctx, c, "/events", q)
}

// Errors lists error groups, of p.Source only when set.
func (c *Client) Errors(ctx context.Context, p Params) (Page[Error], error) {
	q := p.values()
	if p.Source != "" {
		q.Set("source", p.Source)
	}
	return list[Error](ctx, c, "/errors", q)
}

// ErrorDetail reads one error group with its latest samples and stacks.
func (c *Client) ErrorDetail(ctx context.Context, id string) (Error, error) {
	var out Error
	err := c.get(ctx, "/errors/"+url.PathEscape(id), nil, &out)
	return out, err
}

// Requests lists per-route daily request stats, within p.From/p.To when set.
func (c *Client) Requests(ctx context.Context, p Params) (Page[Request], error) {
	return list[Request](ctx, c, "/requests", days(p))
}

// AI lists per-route daily AI stats, within p.From/p.To when set.
func (c *Client) AI(ctx context.Context, p Params) (Page[AI], error) {
	return list[AI](ctx, c, "/ai", days(p))
}

func days(p Params) url.Values {
	q := p.values()
	if p.From > 0 {
		q.Set("from", strconv.Itoa(p.From))
	}
	if p.To > 0 {
		q.Set("to", strconv.Itoa(p.To))
	}
	return q
}

func list[T any](ctx context.Context, c *Client, path string, q url.Values) (Page[T], error) {
	var out Page[T]
	if err := c.get(ctx, path, q, &out); err != nil {
		return Page[T]{}, err
	}
	if out.Items == nil {
		out.Items = []T{}
	}
	return out, nil
}

func realSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// redact drops the request URL from a transport error.
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// retryAfter parses Retry-After (seconds or an HTTP date).
func retryAfter(h http.Header, now time.Time) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n < 0 {
			return 0
		}
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now).Round(time.Second)
	}
	return 0
}

func (c *Client) httpClient() *http.Client {
	hc := http.Client{}
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &hc
}

// acquire takes a Limiter slot for the base's host.
func (c *Client) acquire(ctx context.Context, u *url.URL) (func(), error) {
	if c.Limiter == nil {
		return func() {}, nil
	}
	return c.Limiter.Acquire(ctx, u.Hostname())
}

// get calls GET base+path?q and decodes a 200 body into out.
func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	base, err := NormalizeBase(c.Base)
	if err != nil {
		return err
	}
	u, err := url.Parse(base + path)
	if err != nil {
		return ErrBadBase
	}
	if len(q) > 0 {
		u.RawQuery = q.Encode()
	}
	sleep := c.sleep
	if sleep == nil {
		sleep = realSleep
	}
	hc := c.httpClient()
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 {
			if err := sleep(ctx, time.Duration(attempt-1)*time.Second); err != nil {
				return err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return fmt.Errorf("mxdp: GET %s: cannot build the request", path)
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set("Accept", "application/json")
		release, err := c.acquire(ctx, u)
		if err != nil {
			return err
		}
		res, err := hc.Do(req)
		if err != nil {
			release()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = fmt.Errorf("mxdp: GET %s: %w", path, redact(err))
			continue
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
		res.Body.Close()
		release()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = fmt.Errorf("mxdp: GET %s: %w", path, redact(err))
			continue
		}
		if int64(len(data)) > maxBody {
			return fmt.Errorf("%w (GET %s)", ErrTooLarge, path)
		}
		if res.StatusCode == http.StatusOK {
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("mxdp: GET %s: %w: %v", path, errBadJSON, err)
			}
			return nil
		}
		apiErr := &APIError{Status: res.StatusCode, Path: path}
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &body) == nil {
			msg := body.Error.Message
			if c.Token != "" {
				msg = strings.ReplaceAll(msg, c.Token, "<token>")
			}
			apiErr.Code, apiErr.Message = body.Error.Code, clip(msg, 300)
		}
		if res.StatusCode == http.StatusTooManyRequests {
			apiErr.RetryAfter = retryAfter(res.Header, time.Now())
		}
		if res.StatusCode >= 500 {
			lastErr = apiErr
			continue
		}
		return apiErr
	}
	return lastErr
}

// clip shortens a server message for an error string.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
