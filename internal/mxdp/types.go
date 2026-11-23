// SPDX-License-Identifier: AGPL-3.0-or-later
package mxdp

import (
	"encoding/json"
	"fmt"
	"time"
)

// Protocol is the protocol version this client speaks.
const Protocol = "mxdp/1"

// Scopes a token can have.
const (
	ScopePeople = "people" // people and events (personal data)
	ScopeOps    = "ops"    // errors, requests and ai (no personal data)
)

// Resource names, as listed in a manifest's resources.
const (
	ResourcePeople   = "people"
	ResourceEvents   = "events"
	ResourceErrors   = "errors"
	ResourceRequests = "requests"
	ResourceAI       = "ai"
)

// Resources are the list resources in the order a sync should read them
// (people before events, so tombstones land before their events would).
var Resources = []string{ResourcePeople, ResourceEvents, ResourceErrors, ResourceRequests, ResourceAI}

// Manifest describes a product and what the token may read.
type Manifest struct {
	Protocol    string      `json:"protocol"`
	GeneratedAt int64       `json:"generated_at"`
	Product     Product     `json:"product"`
	Scopes      []string    `json:"scopes"`
	Resources   []Resource  `json:"resources"`
	Attributes  []Attribute `json:"attributes,omitempty"`
	EventTypes  []EventType `json:"event_types,omitempty"`

	// Raw is the manifest exactly as served.
	Raw json.RawMessage `json:"-"`
}

// Has reports whether the manifest lists the resource (by name).
func (m Manifest) Has(resource string) bool {
	for _, r := range m.Resources {
		if r.Name == resource {
			return true
		}
	}
	return false
}

// Location is the product's timezone, UTC when empty or unknown.
func (m Manifest) Location() *time.Location {
	if m.Product.Timezone == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(m.Product.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// Product is the manifest's product block.
type Product struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	Description   string `json:"description"`
	Release       string `json:"release"`
	Repository    string `json:"repository"`
	SourceRoot    string `json:"source_root"`
	Timezone      string `json:"timezone"`
	RetentionDays int    `json:"retention_days"`
}

// Resource is one readable resource in the manifest.
type Resource struct {
	Name        string  `json:"name"`
	Path        string  `json:"path"`
	Scope       string  `json:"scope"`
	Description string  `json:"description"`
	Params      []Field `json:"params,omitempty"`
	Fields      []Field `json:"fields,omitempty"`
}

// Field describes a query parameter or a returned field.
type Field struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

// Attribute describes a key of people[].attributes or of an event type's attributes.
type Attribute struct {
	Key         string `json:"key"`
	Type        string `json:"type"`
	Description string `json:"description"`
	PII         bool   `json:"pii,omitempty"`
}

// EventType is one value of events[].type.
type EventType struct {
	Type        string      `json:"type"`
	Description string      `json:"description"`
	Attributes  []Attribute `json:"attributes,omitempty"`
}

// Page is one page of a list resource.
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor"`
	HasMore    bool   `json:"has_more"`
}

// Person is a user of the product. A tombstone has only ID, UpdatedAt,
// Deleted and Reason.
type Person struct {
	ID          string         `json:"id"`
	UpdatedAt   int64          `json:"updated_at"`
	CreatedAt   int64          `json:"created_at,omitempty"`
	DisplayName string         `json:"display_name,omitempty"`
	Identities  []Identity     `json:"identities,omitempty"`
	Attributes  map[string]any `json:"attributes,omitempty"`
	Locale      string         `json:"locale,omitempty"`
	URL         string         `json:"url,omitempty"`
	Deleted     bool           `json:"deleted,omitempty"`
	Reason      string         `json:"reason,omitempty"` // deleted | opted_out
}

// Identity is a way to reach or recognise a person.
type Identity struct {
	Kind     string `json:"kind"`
	Value    string `json:"value"`
	Verified bool   `json:"verified,omitempty"`
}

// Event is something meaningful a person did.
type Event struct {
	ID           string         `json:"id"`
	PersonID     string         `json:"person_id"`
	Type         string         `json:"type"`
	OccurredAt   int64          `json:"occurred_at"`
	UpdatedAt    int64          `json:"updated_at"`
	Title        string         `json:"title"`
	BodyMarkdown string         `json:"body_markdown,omitempty"`
	Attributes   map[string]any `json:"attributes,omitempty"`
}

// Error is a group of errors with one fingerprint.
type Error struct {
	ID           string     `json:"id"`
	UpdatedAt    int64      `json:"updated_at"`
	Source       string     `json:"source"`
	Level        string     `json:"level"`
	Type         string     `json:"type"`
	Message      string     `json:"message"`
	Location     Location   `json:"location"`
	Route        string     `json:"route"`
	FirstSeen    int64      `json:"first_seen"`
	LastSeen     int64      `json:"last_seen"`
	FirstRelease string     `json:"first_release"`
	LastRelease  string     `json:"last_release"`
	Count        int64      `json:"count"`
	Daily        []DayCount `json:"daily"`
	// Samples is only filled by Client.ErrorDetail.
	Samples []Sample `json:"samples,omitempty"`
}

// Location is the first frame of the product's own code.
type Location struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Function string `json:"function"`
}

// DayCount is an error group's count on a day (YYYYMMDD).
type DayCount struct {
	Day   int   `json:"day"`
	Count int64 `json:"count"`
}

// Sample is one recent occurrence of an error group.
type Sample struct {
	OccurredAt int64  `json:"occurred_at"`
	Release    string `json:"release"`
	Message    string `json:"message"`
	Stack      string `json:"stack"`
	Route      string `json:"route"`
	Path       string `json:"path"`
	Status     int    `json:"status"`
	Platform   string `json:"platform"`
	Browser    string `json:"browser"`
	OS         string `json:"os"`
}

// Latency is the latency summary of a stats row, in milliseconds.
type Latency struct {
	AvgMs int64 `json:"avg_ms"`
	P50Ms int64 `json:"p50_ms"`
	P95Ms int64 `json:"p95_ms"`
	P99Ms int64 `json:"p99_ms"`
	MaxMs int64 `json:"max_ms"`
}

// Request is a route's stats for a day (YYYYMMDD).
type Request struct {
	ID        string `json:"id"`
	UpdatedAt int64  `json:"updated_at"`
	Day       int    `json:"day"`
	Route     string `json:"route"`
	Count     int64  `json:"count"`
	Status4xx int64  `json:"status_4xx"`
	Status5xx int64  `json:"status_5xx"`
	Latency
}

// AI is an AI route's stats for a day (YYYYMMDD).
type AI struct {
	ID            string `json:"id"`
	UpdatedAt     int64  `json:"updated_at"`
	Day           int    `json:"day"`
	Kind          string `json:"kind"`
	Model         string `json:"model"`
	Credential    string `json:"credential"`
	UpstreamModel string `json:"upstream_model"`
	Calls         int64  `json:"calls"`
	Failures      int64  `json:"failures"`
	Retried       int64  `json:"retried"`
	Latency
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	Images           int64 `json:"images"`
}

// FormatDay turns an MXDP day (20261120) into YYYY-MM-DD.
func FormatDay(day int) (string, error) {
	t, err := time.Parse("20060102", fmt.Sprintf("%08d", day))
	if err != nil || day < 0 {
		return "", fmt.Errorf("mxdp: bad day %d", day)
	}
	return t.Format("2006-01-02"), nil
}

// DayOf is the YYYY-MM-DD day of a Unix time in loc, "" for 0.
func DayOf(unix int64, loc *time.Location) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).In(loc).Format("2006-01-02")
}
