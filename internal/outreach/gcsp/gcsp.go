// SPDX-License-Identifier: AGPL-3.0-or-later

// Package gcsp is a client of GCSP/1, the read-only protocol a backend speaks to hand OutreachDex
// its people and their events (docs/outreach/gcsp.md): the protocol's types and checks, an HTTP client,
// and the conformance checker behind `outreachdex source check`.
package gcsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/netproxy"
)

// Protocol is the version this client speaks; MaxLimit the largest page.
const (
	Protocol = "gcsp/1"
	MaxLimit = 500
)

// identityKinds are a person's contact detail kinds.
var identityKinds = []string{"email", "x", "github", "instagram", "wechat", "whatsapp", "tiktok", "facebook", "linkedin", "phone", "homepage", "other"}

// Errors a source answers with.
var (
	ErrInvalidCursor = errors.New("The saved sync position is no longer valid; the next sync starts from the beginning.")
)

// AuthError is a 401 or 403.
type AuthError struct{ Status int }

func (e *AuthError) Error() string {
	return fmt.Sprintf("The source rejected the credentials (%d). Check the token and header.", e.Status)
}

// SourceInfo names the source.
type SourceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
	// DefaultLocale is the BCP 47 language most of its people use, when they name none.
	DefaultLocale string `json:"default_locale,omitempty"`
}

// AttributeSpec declares a person attribute the source sends; only declared ones are kept.
type AttributeSpec struct {
	Key   string `json:"key"`
	Label string `json:"label,omitempty"`
	Type  string `json:"type,omitempty"`
	PII   bool   `json:"pii,omitempty"`
}

// EventType names an event type.
type EventType struct {
	Type  string `json:"type"`
	Label string `json:"label,omitempty"`
}

// Manifest describes a source.
type Manifest struct {
	Protocol     string          `json:"protocol"`
	Source       SourceInfo      `json:"source"`
	Capabilities []string        `json:"capabilities"`
	Attributes   []AttributeSpec `json:"attributes"`
	EventTypes   []EventType     `json:"event_types"`
}

// Can reports whether the source declares capability.
func (m Manifest) Can(capability string) bool { return slices.Contains(m.Capabilities, capability) }

// Validate checks the manifest's protocol, source id and name, and the people capability.
func (m Manifest) Validate() error {
	if m.Protocol != Protocol {
		return fmt.Errorf("protocol should be %q but is %q", Protocol, m.Protocol)
	}
	id := m.Source.ID
	if id == "" || len(id) > 63 || strings.HasPrefix(id, "-") || strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return errors.New("source.id may contain only lowercase letters, digits and -, length 1–63")
	}
	if strings.TrimSpace(m.Source.Name) == "" {
		return errors.New("source.name must not be empty")
	}
	if !m.Can("people") {
		return errors.New(`capabilities must include "people"`)
	}
	return nil
}

// AttributeLabel is an attribute's display name.
func (m Manifest) AttributeLabel(key string) string {
	for _, a := range m.Attributes {
		if a.Key == key && a.Label != "" {
			return a.Label
		}
	}
	return key
}

// EventLabel is an event type's display name.
func (m Manifest) EventLabel(kind string) string {
	for _, t := range m.EventTypes {
		if t.Type == kind && t.Label != "" {
			return t.Label
		}
	}
	return kind
}

// Identity is one of a person's contact details.
type Identity struct {
	Kind     string `json:"kind"`
	Value    string `json:"value"`
	Verified bool   `json:"verified,omitempty"`
}

// Person is a person of the source, or with Deleted set, a tombstone.
type Person struct {
	ExternalID  string         `json:"external_id"`
	UpdatedAt   string         `json:"updated_at"`
	Deleted     bool           `json:"deleted,omitempty"`
	DisplayName string         `json:"display_name,omitempty"`
	Identities  []Identity     `json:"identities,omitempty"`
	Attributes  map[string]any `json:"attributes,omitempty"`
	URL         string         `json:"url,omitempty"`
	// Locale is the BCP 47 language the person uses, when the source knows it.
	Locale string `json:"locale,omitempty"`
	// Reason, on a tombstone: opted_out means they asked not to be contacted.
	Reason string `json:"reason,omitempty"`
}

// Emails are the person's email identities.
func (p Person) Emails() []Identity {
	var out []Identity
	for _, i := range p.Identities {
		if i.Kind == "email" {
			out = append(out, i)
		}
	}
	return out
}

// DeclaredAttributes are the attributes the manifest declares (the others are dropped).
func (p Person) DeclaredAttributes(m Manifest) map[string]any {
	out := map[string]any{}
	for k, v := range p.Attributes {
		if slices.ContainsFunc(m.Attributes, func(a AttributeSpec) bool { return a.Key == k }) {
			out[k] = v
		}
	}
	return out
}

// Event is an event of a person, or with Deleted set, a tombstone.
type Event struct {
	ExternalID       string         `json:"external_id"`
	PersonExternalID string         `json:"person_external_id"`
	OccurredAt       string         `json:"occurred_at"`
	UpdatedAt        string         `json:"updated_at,omitempty"`
	Deleted          bool           `json:"deleted,omitempty"`
	Type             string         `json:"type"`
	Title            string         `json:"title,omitempty"`
	BodyMarkdown     string         `json:"body_markdown,omitempty"`
	URL              string         `json:"url,omitempty"`
	Attributes       map[string]any `json:"attributes,omitempty"`
}

func rfc3339(v string) bool {
	_, err := time.Parse(time.RFC3339, v)
	return err == nil
}

func flat(m map[string]any) bool {
	for _, v := range m {
		switch v.(type) {
		case map[string]any, []any:
			return false
		}
	}
	return true
}

// ParsePerson reads and checks one person item.
func ParsePerson(raw json.RawMessage) (Person, error) {
	var p Person
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, fmt.Errorf("Invalid person fields: %w", err)
	}
	switch {
	case strings.TrimSpace(p.ExternalID) == "" || len(p.ExternalID) > 200:
		return p, errors.New("person.external_id must be non-empty and at most 200 characters")
	case !rfc3339(p.UpdatedAt):
		return p, fmt.Errorf("updated_at of person %s is not an RFC 3339 time", p.ExternalID)
	case p.Deleted:
		return p, nil
	}
	for _, i := range p.Identities {
		if !slices.Contains(identityKinds, i.Kind) || strings.TrimSpace(i.Value) == "" {
			return p, fmt.Errorf("Identity %s:%s of person %s is invalid", i.Kind, i.Value, p.ExternalID)
		}
	}
	if !flat(p.Attributes) {
		return p, fmt.Errorf("attributes of person %s must be flat scalar values", p.ExternalID)
	}
	return p, nil
}

// ParseEvent reads and checks one event item.
func ParseEvent(raw json.RawMessage) (Event, error) {
	var e Event
	if err := json.Unmarshal(raw, &e); err != nil {
		return e, fmt.Errorf("Invalid event fields: %w", err)
	}
	switch {
	case strings.TrimSpace(e.ExternalID) == "" || len(e.ExternalID) > 200:
		return e, errors.New("event.external_id must be non-empty and at most 200 characters")
	case e.Deleted:
		return e, nil
	case strings.TrimSpace(e.PersonExternalID) == "":
		return e, fmt.Errorf("event %s is missing person_external_id", e.ExternalID)
	case !rfc3339(e.OccurredAt):
		return e, fmt.Errorf("occurred_at of event %s is not an RFC 3339 time", e.ExternalID)
	case e.Type == "" || len(e.Type) > 64 || strings.Trim(e.Type, "abcdefghijklmnopqrstuvwxyz0123456789_.-") != "":
		return e, fmt.Errorf("type of event %s is invalid", e.ExternalID)
	case e.UpdatedAt != "" && !rfc3339(e.UpdatedAt):
		return e, fmt.Errorf("updated_at of event %s is not an RFC 3339 time", e.ExternalID)
	case !flat(e.Attributes):
		return e, fmt.Errorf("attributes of event %s must be flat scalar values", e.ExternalID)
	}
	return e, nil
}

// Page is one page of a stream.
type Page struct {
	Items      []json.RawMessage
	NextCursor *string
	HasMore    bool
}

// NormalizeBase checks a source URL: https://, or http:// on this computer only, with no query
// or fragment; it answers the URL without a trailing slash.
func NormalizeBase(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("Enter the full URL, e.g. https://admin.example.com/gcsp")
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && local:
	case u.Scheme == "http":
		return "", errors.New("To protect the token, the source URL must use https:// (http://127.0.0.1 is allowed for local testing).")
	default:
		return "", errors.New("The source URL must start with https://.")
	}
	if u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "?#") {
		return "", errors.New("The source URL can't contain ? or # parts.")
	}
	return raw, nil
}

// Reader is what a sync reads of a source: its manifest and pages of its people and events.
// A Client reads a source over HTTP; SiteMoment's own sites are read from its database
// (internal/outreach/sitesource).
type Reader interface {
	Manifest(ctx context.Context) (Manifest, error)
	Page(ctx context.Context, stream, cursor string, limit int) (Page, error)
}

// Client reads one source.
type Client struct {
	base, header, token string
	http                *http.Client
}

// transport is shared by every client, so their connections are pooled once. It follows the
// system proxy, then the proxy variables, like every outbound request of the app (netproxy).
var transport = netproxy.New().Transport()

// NewClient is a client of the source at base, sending token in header (Authorization, as a
// bearer token, by default).
func NewClient(base, header, token string) (*Client, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		header = "Authorization"
	}
	if strings.ContainsAny(header, " :\r\n\t") {
		return nil, errors.New("Invalid header name.")
	}
	b, err := NormalizeBase(base)
	if err != nil {
		return nil, err
	}
	return &Client{base: b, header: header, token: token, http: &http.Client{Timeout: 30 * time.Second, Transport: transport}}, nil
}

// Anonymous is the same client without credentials, to check the source requires them.
func (c *Client) Anonymous() *Client {
	a := *c
	a.token = ""
	return &a
}

func (c *Client) credential() string {
	if c.token == "" {
		return ""
	}
	if strings.EqualFold(c.header, "authorization") && !strings.Contains(c.token, " ") {
		return "Bearer " + c.token
	}
	return c.token
}

// Get is one GET with the protocol's error contract. A 429 asking to wait at most 60 seconds is
// retried once.
func (c *Client) Get(ctx context.Context, path string, query url.Values) (json.RawMessage, error) {
	for attempt := 0; attempt < 2; attempt++ {
		target := c.base + path
		if len(query) > 0 {
			target += "?" + query.Encode()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "OutreachDex-GCSP/1.0")
		if v := c.credential(); v != "" {
			req.Header.Set(c.header, v)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "Timeout") {
				return nil, errors.New("Couldn't connect to the source: Request timed out")
			}
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			return nil, fmt.Errorf("Couldn't connect to the source: %w", err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("Couldn't connect to the source: %w", err)
		}
		retry, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After")))
		if err != nil {
			retry = 5
		}
		var problem struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		json.Unmarshal(body, &problem)
		switch status := resp.StatusCode; {
		case status >= 200 && status < 300:
			if !json.Valid(body) {
				return nil, fmt.Errorf("The source response doesn't conform to GCSP/1: %s did not return JSON", path)
			}
			return body, nil
		case status == 401 || status == 403:
			return nil, &AuthError{status}
		case status == 400 && problem.Error.Code == "invalid_cursor":
			return nil, ErrInvalidCursor
		case status == 429 && attempt == 0 && retry <= 60:
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(retry) * time.Second):
			}
		case status == 429:
			return nil, fmt.Errorf("The source is rate limiting requests. Try again in %d seconds.", retry)
		default:
			message := problem.Error.Message
			if message == "" {
				message = string([]rune(string(body))[:min(len([]rune(string(body))), 200)])
			}
			return nil, fmt.Errorf("The source returned HTTP %d: %s", status, message)
		}
	}
	return nil, errors.New("The source is rate limiting requests. Try again in 60 seconds.")
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("The source response doesn't conform to GCSP/1: "+format, args...)
}

// Manifest reads and checks the source's manifest.
func (c *Client) Manifest(ctx context.Context) (Manifest, error) {
	var m Manifest
	raw, err := c.Get(ctx, "/manifest", nil)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, invalid("manifest: %v", err)
	}
	if err := m.Validate(); err != nil {
		return m, invalid("%v", err)
	}
	return m, nil
}

// Page reads one page of a stream (people or events) after cursor ("" from the start).
func (c *Client) Page(ctx context.Context, stream, cursor string, limit int) (Page, error) {
	q := url.Values{"limit": {strconv.Itoa(min(max(limit, 1), MaxLimit))}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	raw, err := c.Get(ctx, "/"+stream, q)
	if err != nil {
		return Page{}, err
	}
	var body struct {
		Items      *[]json.RawMessage `json:"items"`
		NextCursor json.RawMessage    `json:"next_cursor"`
		HasMore    *bool              `json:"has_more"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || body.Items == nil {
		return Page{}, invalid("/%s is missing the items array", stream)
	}
	if body.HasMore == nil {
		return Page{}, invalid("/%s is missing has_more", stream)
	}
	p := Page{Items: *body.Items, HasMore: *body.HasMore}
	if len(body.NextCursor) > 0 && string(body.NextCursor) != "null" {
		var next string
		if json.Unmarshal(body.NextCursor, &next) != nil {
			return Page{}, invalid("next_cursor of /%s should be a string", stream)
		}
		p.NextCursor = &next
	}
	if p.HasMore && p.NextCursor == nil {
		return Page{}, invalid("/%s must return next_cursor when has_more is true", stream)
	}
	return p, nil
}

// Person reads one person's current details (the person_detail capability).
func (c *Client) Person(ctx context.Context, externalID string) (Person, error) {
	raw, err := c.Get(ctx, "/people/"+url.PathEscape(externalID), nil)
	if err != nil {
		return Person{}, err
	}
	p, err := ParsePerson(raw)
	if err != nil {
		return p, invalid("%v", err)
	}
	return p, nil
}
