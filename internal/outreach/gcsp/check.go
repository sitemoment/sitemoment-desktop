// SPDX-License-Identifier: AGPL-3.0-or-later

package gcsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Level is how a check went.
type Level string

const (
	OK   Level = "ok"
	Warn Level = "warn"
	Fail Level = "fail"
)

// Finding is one check's outcome.
type Finding struct {
	Name   string `json:"name"`
	Level  Level  `json:"level"`
	Detail string `json:"detail"`
}

// Report is a source's conformance: what passed, its manifest, and its first few people (the
// connect wizard's preview).
type Report struct {
	Findings []Finding         `json:"findings"`
	Manifest *Manifest         `json:"manifest"`
	Sample   []json.RawMessage `json:"sample"`
}

func (r *Report) add(name string, level Level, detail string) {
	r.Findings = append(r.Findings, Finding{name, level, detail})
}

// Passed reports whether the manifest was read and no check failed.
func (r *Report) Passed() bool {
	return r.Manifest != nil && !slices.ContainsFunc(r.Findings, func(f Finding) bool { return f.Level == Fail })
}

const (
	checkPages = 3
	checkLimit = 5
)

// Check runs the conformance checks against a source (`outreachdex source check`, and the
// connect wizard): manifest, authentication, paging and cursors, item fields, attribute
// allow-list, order, stability, person details and the invalid-cursor answer.
func Check(ctx context.Context, c *Client) *Report {
	r := &Report{Findings: []Finding{}, Sample: []json.RawMessage{}}
	m, err := c.Manifest(ctx)
	if err != nil {
		r.add("manifest", Fail, err.Error())
		return r
	}
	r.add("manifest", OK, fmt.Sprintf("%s (%s), capabilities: %s", m.Source.Name, m.Source.ID, strings.Join(m.Capabilities, ", ")))
	var auth *AuthError
	switch _, err := c.Anonymous().Manifest(ctx); {
	case errors.As(err, &auth):
		r.add("authentication", OK, "Requests without credentials are rejected")
	case err == nil:
		r.add("authentication", Warn, "The manifest can be read without credentials; if people and other endpoints are open too, add authentication")
	default:
		r.add("authentication", Warn, "Couldn't confirm authentication behavior: "+err.Error())
	}
	declared := map[string]bool{}
	for _, a := range m.Attributes {
		declared[a.Key] = true
	}
	first := checkStream(ctx, c, r, "people", declared)
	if m.Can("events") {
		checkStream(ctx, c, r, "events", declared)
	} else {
		r.add("events", OK, "events capability not declared; skipped")
	}
	if m.Can("person_detail") {
		if first == "" {
			r.add("person_detail", Warn, "No people available to check the detail endpoint")
		} else if p, err := c.Person(ctx, first); err != nil {
			r.add("person_detail", Fail, err.Error())
		} else if p.ExternalID != first {
			r.add("person_detail", Fail, fmt.Sprintf("Requested %q but got %s", first, p.ExternalID))
		} else {
			r.add("person_detail", OK, fmt.Sprintf("/people/%s returns the same person", p.ExternalID))
		}
	}
	switch _, err := c.Page(ctx, "people", "gcsp-check-invalid-cursor", 1); {
	case errors.Is(err, ErrInvalidCursor):
		r.add("invalid cursor", OK, "Returns 400 invalid_cursor")
	case err != nil:
		r.add("invalid cursor", Warn, "Should return 400 with error.code = invalid_cursor; got: "+err.Error())
	default:
		r.add("invalid cursor", Warn, "An unrecognized cursor should return 400 invalid_cursor, not normal data")
	}
	r.Sample = r.Sample[:min(len(r.Sample), 5)]
	r.Manifest = &m
	return r
}

// checkStream pages through up to checkPages pages of a stream, and answers the first live
// item's external id.
func checkStream(ctx context.Context, c *Client, r *Report, name string, declared map[string]bool) string {
	cursor, first, lastTime := "", "", ""
	var firstIDs, invalidItems []string
	undeclared := map[string]bool{}
	total, unordered := 0, false
	for index := 0; index < checkPages; index++ {
		page, err := c.Page(ctx, name, cursor, checkLimit)
		if err != nil {
			r.add(name, Fail, fmt.Sprintf("Page %d: %v", index+1, err))
			return first
		}
		if len(page.Items) > checkLimit {
			r.add(name+" paging", Warn, fmt.Sprintf("Requested limit=%d but got %d items", checkLimit, len(page.Items)))
		}
		for _, item := range page.Items {
			total++
			var id, at string
			var deleted bool
			var attributes map[string]any
			if name == "people" {
				p, err := ParsePerson(item)
				if err != nil {
					invalidItems = append(invalidItems, err.Error())
					continue
				}
				id, at, deleted, attributes = p.ExternalID, p.UpdatedAt, p.Deleted, p.Attributes
			} else {
				e, err := ParseEvent(item)
				if err != nil {
					invalidItems = append(invalidItems, err.Error())
					continue
				}
				id, at, deleted = e.ExternalID, e.OccurredAt, e.Deleted
				if e.UpdatedAt != "" {
					at = e.UpdatedAt
				}
			}
			if index == 0 {
				firstIDs = append(firstIDs, id)
			}
			if at != "" && at < lastTime {
				unordered = true
			}
			lastTime = at
			for k := range attributes {
				if !declared[k] {
					undeclared[k] = true
				}
			}
			if !deleted && first == "" {
				first = id
			}
			if name == "people" && !deleted {
				r.Sample = append(r.Sample, item)
			}
		}
		if !page.HasMore {
			if page.NextCursor == nil {
				r.add(name+" incremental", Warn, "The last page returned no next_cursor, so clients must sync from the start every time")
			} else {
				r.add(name+" incremental", OK, "The last page returned a next_cursor")
			}
			break
		}
		if *page.NextCursor == cursor {
			r.add(name+" paging", Fail, "has_more is true but next_cursor did not advance; clients would repeat the same page forever")
			return first
		}
		cursor = *page.NextCursor
	}
	if len(invalidItems) == 0 {
		r.add(name, OK, fmt.Sprintf("Checked %d items; fields are well formed", total))
	} else {
		r.add(name, Fail, fmt.Sprintf("%d / %d items are invalid, e.g.: %s", len(invalidItems), total, invalidItems[0]))
	}
	if unordered {
		r.add(name+" order", Warn, "Items are not in ascending update order; incremental sync may miss data")
	}
	if name == "people" && len(undeclared) > 0 {
		keys := make([]string, 0, len(undeclared))
		for k := range undeclared {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		r.add("attribute allowlist", Warn, "These attributes are not declared in the manifest and OutreachDex drops them: "+strings.Join(keys, ", "))
	}
	again, err := c.Page(ctx, name, "", checkLimit)
	if err != nil {
		r.add(name+" stability", Warn, err.Error())
		return first
	}
	var ids []string
	for _, item := range again.Items {
		var head struct {
			ExternalID string `json:"external_id"`
		}
		json.Unmarshal(item, &head)
		ids = append(ids, head.ExternalID)
	}
	if slices.Equal(ids, firstIDs) {
		r.add(name+" stability", OK, "Repeated requests for the first page return the same result")
	} else {
		r.add(name+" stability", Warn, "Repeated requests for the first page return different results; use a stable sort order")
	}
	return first
}
