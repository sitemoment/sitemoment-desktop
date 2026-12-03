// SPDX-License-Identifier: AGPL-3.0-or-later

package secret

import (
	"errors"
	"testing"
)

func TestPrefixed(t *testing.T) {
	base := NewMemory()
	p := Prefixed{Store: base, Prefix: "outreach."}
	exercise(t, p)
	if err := p.Set("imap/1", "pw"); err != nil {
		t.Fatal(err)
	}
	if v, err := base.Get("outreach.imap/1"); err != nil || v != "pw" {
		t.Fatalf("base = %q, %v", v, err)
	}
	if _, err := base.Get("imap/1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unprefixed key written: %v", err)
	}
}

func TestMigrating(t *testing.T) {
	store, legacy := NewMemory(), NewMemory()
	m := Migrating{Store: store, Legacy: legacy}
	exercise(t, m)

	legacy.Set("smtp/a", "old")
	if v, err := m.Get("smtp/a"); err != nil || v != "old" {
		t.Fatalf("Get = %q, %v", v, err)
	}
	if v, err := store.Get("smtp/a"); err != nil || v != "old" {
		t.Fatalf("not moved: %q, %v", v, err)
	}
	if _, err := legacy.Get("smtp/a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy copy kept: %v", err)
	}

	// The new store wins over a legacy copy, and a delete removes both.
	store.Set("imap/b", "new")
	legacy.Set("imap/b", "old")
	if v, _ := m.Get("imap/b"); v != "new" {
		t.Fatalf("Get = %q", v)
	}
	if err := m.Delete("imap/b"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get("imap/b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted secret came back: %v", err)
	}
}
