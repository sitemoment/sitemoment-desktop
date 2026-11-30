// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"errors"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestRebindGSC(t *testing.T) {
	st := openStore(t)
	var syncs int
	svc := &SiteService{Store: st, Sync: func(int64) { syncs++ }}
	site, err := svc.Add(ctx, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.Add(ctx, "other.com")
	if err != nil {
		t.Fatal(err)
	}
	bind := func(account, property string) {
		t.Helper()
		if err := svc.BindGSC(ctx, site.ID, account, property); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(id int64) {
		t.Helper()
		if err := st.ReplaceGSC(ctx, id, "date", "2026-11-01", "2026-11-01", []store.GSCRow{{Day: "2026-11-01", Clicks: 3, Impressions: 10}}, 1); err != nil {
			t.Fatal(err)
		}
	}
	check := func(id int64, want int) {
		t.Helper()
		facts, err := st.DayImpressions(ctx, id, "2026-11-01", "2026-11-01")
		if err != nil || len(facts) != want {
			t.Fatalf("facts = %v, %v; want %d", facts, err, want)
		}
		days, err := st.SyncDays(ctx, id, "gsc", "date")
		if err != nil || len(days) != want {
			t.Fatalf("ledger = %v, %v; want %d", days, err, want)
		}
	}
	bind("a", "sc-domain:example.com")
	seed(site.ID)
	seed(other.ID)
	// Changing only the account for the same resource preserves the facts.
	bind("b", "sc-domain:example.com")
	check(site.ID, 1)
	for _, bad := range [][2]string{{"b", ""}, {"", "sc-domain:example.com"}} {
		if err := svc.BindGSC(ctx, site.ID, bad[0], bad[1]); err == nil {
			t.Fatal("incomplete binding accepted")
		}
	}
	check(site.ID, 1)
	bind("b", "https://example.com/")
	check(site.ID, 0)
	check(other.ID, 1)
	seed(site.ID)
	bind("", "")
	check(site.ID, 0)
	got, err := st.Site(ctx, site.ID)
	if err != nil || got.GSCProperty != "" || got.GoogleAccount != "" {
		t.Fatalf("unbound site = %+v, %v", got, err)
	}
	if syncs != 4 {
		t.Fatalf("syncs = %d; want 4", syncs)
	}
	if err := svc.BindGSC(ctx, -1, "", ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing site = %v", err)
	}
}
