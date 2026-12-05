// SPDX-License-Identifier: AGPL-3.0-or-later

// Package sitesource reads a SiteMoment site's synced product data (MXDP people and events, in
// SiteMoment's database) as a GCSP source, so 外联 (outreach) gets the site's users without
// asking the product's backend a second time. A position is the last row's updated_at and id.
package sitesource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/service"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// Store is what the reader needs of SiteMoment's database.
type Store interface {
	Site(ctx context.Context, id int64) (store.Site, error)
	MXDPProduct(ctx context.Context, siteID int64) (store.MXDPProduct, error)
	MXDPPeopleAfter(ctx context.Context, siteID, updatedAt int64, id string, limit int) ([]store.MXDPPerson, error)
	MXDPEventsAfter(ctx context.Context, siteID, updatedAt int64, id string, limit int) ([]store.MXDPEvent, error)
}

// Open answers the reader of the site a source base (service.SiteBase) names.
func Open(st Store, base string) (gcsp.Reader, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(base, service.SiteScheme), 10, 64)
	if !service.IsSiteSource(base) || err != nil {
		return nil, fmt.Errorf("%s isn't a SiteMoment site", base)
	}
	return &Reader{Store: st, SiteID: id}, nil
}

// Reader reads one site.
type Reader struct {
	Store  Store
	SiteID int64
}

// The kinds GCSP knows; others become "other".
var identityKinds = []string{"email", "x", "github", "instagram", "wechat", "whatsapp", "tiktok", "facebook", "linkedin", "phone", "homepage", "other"}

// Manifest is the site's: service.SiteKey(host) is the source id, the
// product's declared attributes and event types are the source's.
func (r *Reader) Manifest(ctx context.Context) (gcsp.Manifest, error) {
	site, err := r.Store.Site(ctx, r.SiteID)
	if err != nil {
		return gcsp.Manifest{}, fmt.Errorf("site %d: %w", r.SiteID, err)
	}
	m := gcsp.Manifest{Protocol: gcsp.Protocol, Source: gcsp.SourceInfo{ID: service.SiteKey(site.Host), Name: site.Host, URL: "https://" + site.Host},
		Capabilities: []string{"people", "events"}}
	product, err := r.Store.MXDPProduct(ctx, r.SiteID)
	if errors.Is(err, store.ErrNotFound) {
		return m, nil // bound, not synced yet
	}
	if err != nil {
		return m, err
	}
	if product.Name != "" {
		m.Source.Name = product.Name
	}
	var manifest struct {
		Attributes []struct {
			Key  string `json:"key"`
			Type string `json:"type"`
		} `json:"attributes"`
		EventTypes []struct {
			Type string `json:"type"`
		} `json:"event_types"`
	}
	json.Unmarshal([]byte(product.Manifest), &manifest)
	seenAttr := map[string]bool{}
	for _, a := range manifest.Attributes {
		if a.Key != "" {
			seenAttr[a.Key] = true
			m.Attributes = append(m.Attributes, gcsp.AttributeSpec{Key: a.Key, Type: a.Type})
		}
	}
	if !seenAttr["signed_up_at"] {
		m.Attributes = append(m.Attributes, gcsp.AttributeSpec{Key: "signed_up_at", Type: "datetime"})
	}
	if !seenAttr["signed_up_day"] {
		m.Attributes = append(m.Attributes, gcsp.AttributeSpec{Key: "signed_up_day", Type: "date"})
	}
	for _, t := range manifest.EventTypes {
		if t.Type != "" {
			m.EventTypes = append(m.EventTypes, gcsp.EventType{Type: t.Type})
		}
	}
	return m, nil
}

// quiet are event types left out of the stream: one a day per active person, they would bury
// the timeline (the person's last_active_at attribute says the same).
var quiet = map[string]bool{"active_day": true}

// Page answers the people or events stream after cursor.
func (r *Reader) Page(ctx context.Context, stream, cursor string, limit int) (gcsp.Page, error) {
	at, id, err := parseCursor(cursor)
	if err != nil {
		return gcsp.Page{}, gcsp.ErrInvalidCursor
	}
	limit = min(max(limit, 1), gcsp.MaxLimit)
	var items []json.RawMessage
	var lastAt int64
	var lastID string
	fetched := 0
	switch stream {
	case "people":
		people, err := r.Store.MXDPPeopleAfter(ctx, r.SiteID, at, id, limit)
		if err != nil {
			return gcsp.Page{}, err
		}
		fetched = len(people)
		for _, p := range people {
			b, _ := json.Marshal(person(p))
			items = append(items, b)
			lastAt, lastID = p.UpdatedAt, p.ID
		}
	case "events":
		events, err := r.Store.MXDPEventsAfter(ctx, r.SiteID, at, id, limit)
		if err != nil {
			return gcsp.Page{}, err
		}
		fetched = len(events)
		for _, e := range events {
			lastAt, lastID = e.UpdatedAt, e.ID
			if quiet[e.Type] {
				continue
			}
			b, _ := json.Marshal(event(e))
			items = append(items, b)
		}
	default:
		return gcsp.Page{}, fmt.Errorf("unknown stream %s", stream)
	}
	page := gcsp.Page{Items: items, HasMore: fetched == limit}
	if fetched > 0 {
		next := fmt.Sprintf("%d:%s", lastAt, lastID)
		page.NextCursor = &next
	} else if cursor != "" {
		page.NextCursor = &cursor
	}
	return page, nil
}

func parseCursor(cursor string) (int64, string, error) {
	if cursor == "" {
		return 0, "", nil
	}
	at, id, ok := strings.Cut(cursor, ":")
	n, err := strconv.ParseInt(at, 10, 64)
	if !ok || err != nil {
		return 0, "", errors.New("invalid cursor")
	}
	return n, id, nil
}

func rfc3339(unix int64) string { return time.Unix(unix, 0).UTC().Format(time.RFC3339) }

// data is the JSON SiteMoment keeps of an MXDP person or event.
type data struct {
	Identities   []gcsp.Identity `json:"identities"`
	Attributes   map[string]any  `json:"attributes"`
	URL          string          `json:"url"`
	BodyMarkdown string          `json:"body_markdown"`
}

func parseData(text string) data {
	var d data
	json.Unmarshal([]byte(text), &d)
	return d
}

func person(p store.MXDPPerson) gcsp.Person {
	out := gcsp.Person{ExternalID: p.ID, UpdatedAt: rfc3339(p.UpdatedAt), Deleted: p.Deleted, Reason: p.Reason}
	if p.Deleted {
		return out
	}
	d := parseData(p.Data)
	out.DisplayName, out.Locale, out.URL = p.DisplayName, p.Locale, d.URL
	out.Attributes = flat(d.Attributes)
	if p.CreatedAt > 0 || p.Day != "" {
		if out.Attributes == nil {
			out.Attributes = map[string]any{}
		}
		if p.CreatedAt > 0 {
			if _, ok := out.Attributes["signed_up_at"]; !ok {
				out.Attributes["signed_up_at"] = rfc3339(p.CreatedAt)
			}
		}
		if p.Day != "" {
			if _, ok := out.Attributes["signed_up_day"]; !ok {
				out.Attributes["signed_up_day"] = p.Day
			}
		}
	}
	for _, i := range d.Identities {
		if strings.TrimSpace(i.Value) == "" {
			continue
		}
		if !slices.Contains(identityKinds, i.Kind) {
			i.Kind = "other"
		}
		out.Identities = append(out.Identities, i)
	}
	return out
}

func event(e store.MXDPEvent) gcsp.Event {
	d := parseData(e.Data)
	return gcsp.Event{ExternalID: e.ID, PersonExternalID: e.PersonID, OccurredAt: rfc3339(e.OccurredAt), UpdatedAt: rfc3339(e.UpdatedAt),
		Type: e.Type, Title: e.Title, BodyMarkdown: d.BodyMarkdown, URL: d.URL, Attributes: flat(d.Attributes)}
}

// flat keeps scalar attributes and writes lists and objects as JSON text, as GCSP takes them.
func flat(attrs map[string]any) map[string]any {
	if len(attrs) == 0 {
		return nil
	}
	out := make(map[string]any, len(attrs))
	for k, v := range attrs {
		switch v.(type) {
		case nil, string, bool, float64, json.Number:
			out[k] = v
		default:
			b, _ := json.Marshal(v)
			out[k] = string(b)
		}
	}
	return out
}
