// SPDX-License-Identifier: AGPL-3.0-or-later

package gcsp_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp/gcsptest"
)

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func TestItems(t *testing.T) {
	p, err := gcsp.ParsePerson(raw(`{"external_id":"u1","updated_at":"2026-11-01T08:00:00Z","identities":[{"kind":"email","value":"a@b.c","verified":true}],"attributes":{"plan":"pro","x":1}}`))
	if err != nil || len(p.Emails()) != 1 {
		t.Errorf("%+v %v", p, err)
	}
	for _, bad := range []string{`{"external_id":"u1","updated_at":"yesterday"}`, `{"external_id":"u1","updated_at":"2026-11-01T08:00:00Z","attributes":{"x":{"nested":1}}}`,
		`{"external_id":"u1","updated_at":"2026-11-01T08:00:00Z","identities":[{"kind":"fax","value":"1"}]}`} {
		if _, err := gcsp.ParsePerson(raw(bad)); err == nil {
			t.Errorf("parsed %s", bad)
		}
	}
	if p, err := gcsp.ParsePerson(raw(`{"external_id":"u1","updated_at":"2026-11-01T08:00:00Z","deleted":true,"reason":"opted_out"}`)); err != nil || !p.Deleted || p.Reason != "opted_out" {
		t.Errorf("tombstone %+v %v", p, err)
	}
	if _, err := gcsp.ParseEvent(raw(`{"external_id":"e1","person_external_id":"u1","occurred_at":"2026-11-01T08:00:00Z","type":"feedback"}`)); err != nil {
		t.Error(err)
	}
	if _, err := gcsp.ParseEvent(raw(`{"external_id":"e1","person_external_id":"u1","occurred_at":"2026-11-01T08:00:00Z","type":"Bad Type"}`)); err == nil {
		t.Error("a bad event type parsed")
	}
	if _, err := gcsp.ParseEvent(raw(`{"external_id":"e1","deleted":true}`)); err != nil {
		t.Error(err)
	}
}

func TestManifestAndAttributes(t *testing.T) {
	var m gcsp.Manifest
	json.Unmarshal(raw(`{"protocol":"gcsp/1","source":{"id":"thumbnail-snap","name":"T"},"capabilities":["people","events"],"attributes":[{"key":"plan","label":"Plan"}]}`), &m)
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	p, _ := gcsp.ParsePerson(raw(`{"external_id":"u1","updated_at":"2026-11-01T08:00:00Z","attributes":{"plan":"pro","secret":1}}`))
	if kept := p.DeclaredAttributes(m); len(kept) != 1 || kept["plan"] != "pro" {
		t.Errorf("kept %v", kept)
	}
	if m.AttributeLabel("plan") != "Plan" || m.EventLabel("signup") != "signup" {
		t.Error("labels")
	}
	m.Source.ID = "Bad_ID"
	if m.Validate() == nil {
		t.Error("a bad source id validated")
	}
}

func TestBaseURLs(t *testing.T) {
	if b, err := gcsp.NormalizeBase("https://a.example.com/gcsp/"); err != nil || !strings.HasSuffix(b, "/gcsp") {
		t.Errorf("%q %v", b, err)
	}
	if _, err := gcsp.NormalizeBase("http://127.0.0.1:8787"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"http://a.example.com", "ftp://a.example.com", "https://a.example.com/?x=1", "admin.example.com"} {
		if _, err := gcsp.NormalizeBase(bad); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestCheckAgainstMock(t *testing.T) {
	ctx := context.Background()
	base := gcsptest.Mock(t, "t0ken", "--page-size", "7")
	c, _ := gcsp.NewClient(base, "", "t0ken")
	report := gcsp.Check(ctx, c)
	if !report.Passed() || len(report.Sample) == 0 || report.Manifest.Source.ID != "thumbnailsnap-mock" {
		t.Fatalf("%+v", report)
	}
	var warned []string
	for _, f := range report.Findings {
		if f.Level != gcsp.OK {
			warned = append(warned, f.Name+": "+f.Detail)
		}
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "internal_score") {
		t.Errorf("warnings %v", warned)
	}
	wrong, _ := gcsp.NewClient(base, "", "wrong")
	var auth *gcsp.AuthError
	if _, err := wrong.Manifest(ctx); !errors.As(err, &auth) {
		t.Errorf("wrong token: %v", err)
	}
	if _, err := c.Page(ctx, "people", "nonsense", 5); !errors.Is(err, gcsp.ErrInvalidCursor) {
		t.Errorf("invalid cursor: %v", err)
	}

	broken := gcsptest.Mock(t, "t", "--broken-cursor", "--page-size", "3")
	c, _ = gcsp.NewClient(broken, "Authorization", "t")
	if r := gcsp.Check(ctx, c); r.Passed() {
		t.Errorf("a cursor that never advances passed: %+v", r.Findings)
	}
}
