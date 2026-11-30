// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func TestHiddenKeywordsSurviveDiscoveryAndCanBeRestored(t *testing.T) {
	st := open(t)
	site, _ := st.AddSite(ctx, "hidden.example.com", 1)
	other, _ := st.AddSite(ctx, "other.example.com", 1)
	if err := st.ReplaceGSC(ctx, site.ID, "query", "2026-11-01", "2026-11-01", []GSCRow{{Day: "2026-11-01", Query: "hidden word", Impressions: 10}}, 1); err != nil {
		t.Fatal(err)
	}
	kw, err := st.AddKeyword(ctx, site.ID, "hidden word", KindFound, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetKeywordMetric(ctx, kw.ID, "volume", 123, "sitemoment", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateKeywordNotes(ctx, kw.ID, "keep my paid research"); err != nil {
		t.Fatal(err)
	}
	if err := st.HideKeyword(ctx, kw.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := st.AddFoundKeywords(ctx, site.ID, "2026-11-01", "2026-11-01", 200, 2); err != nil || n != 0 {
		t.Fatalf("rediscovered hidden word: %d, %v", n, err)
	}
	if list, err := st.Keywords(ctx, site.ID, "", "", ""); err != nil || len(list) != 0 {
		t.Fatalf("hidden list = %+v, %v", list, err)
	}
	if k, err := st.AddKeyword(ctx, other.ID, "hidden word", KindFound, 1); err != nil || k.ID == kw.ID {
		t.Fatalf("exclusion leaked to another site: %+v, %v", k, err)
	}
	restored, err := st.AddKeyword(ctx, site.ID, " HIDDEN  word ", KindTarget, 3)
	if err != nil || restored.ID != kw.ID || restored.Notes != "keep my paid research" || restored.Volume.Value == nil || *restored.Volume.Value != 123 {
		t.Fatalf("restore lost data: %+v, %v", restored, err)
	}
	if list, err := st.Keywords(ctx, site.ID, "", "", ""); err != nil || len(list) != 1 {
		t.Fatalf("restored list = %+v, %v", list, err)
	}
	if err := st.HideKeyword(ctx, kw.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSite(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := st.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM keyword_exclusions WHERE site_id = ?", site.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("orphaned exclusions: %d, %v", count, err)
	}
}

func TestKeywordNotesAndKindSaveIndependently(t *testing.T) {
	st := open(t)
	site, _ := st.AddSite(ctx, "notes.example.com", 1)
	a, _ := st.AddKeyword(ctx, site.ID, "a", KindTarget, 1)
	b, _ := st.AddKeyword(ctx, site.ID, "b", KindTarget, 1)
	if err := st.UpdateKeywordNotes(ctx, a.ID, "notes A"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateKeywordNotes(ctx, b.ID, "notes B"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetKeywordKind(ctx, a.ID, KindScene); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateKeywordNotes(ctx, a.ID, "new notes A"); err != nil {
		t.Fatal(err)
	}
	gotA, _ := st.Keyword(ctx, a.ID)
	gotB, _ := st.Keyword(ctx, b.ID)
	if gotA.Kind != KindScene || gotA.Notes != "new notes A" || gotB.Notes != "notes B" {
		t.Fatalf("field or row overwritten: %+v, %+v", gotA, gotB)
	}
}

// Upgrade a pre-exclusion database with existing purchased keyword data.
func TestKeywordExclusionMigrationPreservesExistingData(t *testing.T) {
	file := filepath.Join(t.TempDir(), "upgrade.db")
	st, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.db.ExecContext(ctx, "CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "0015_keyword_exclusions.sql") {
			break
		}
		body, err := migrationsFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.ExecContext(ctx, string(body)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.ExecContext(ctx, "INSERT INTO schema_migrations VALUES (?, 1)", strings.TrimSuffix(path.Base(name), ".sql")); err != nil {
			t.Fatal(err)
		}
	}
	// Populate the old schema directly: current Site reads require newer columns.
	res, err := st.db.ExecContext(ctx, "INSERT INTO sites(host,created_at) VALUES('upgrade.example.com',1)")
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	site := Site{ID: id, Host: "upgrade.example.com"}
	if err != nil {
		t.Fatal(err)
	}
	// AddKeyword uses the new exclusion table for manually added words;
	// a discovered word exercises the old schema without touching that table.
	kw, err := st.AddKeyword(ctx, site.ID, "paid word", KindFound, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetKeywordMetric(ctx, kw.ID, "volume", 100, "sitemoment", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.HideKeyword(ctx, kw.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	list, err := st.Keywords(ctx, site.ID, "", "", "")
	if err != nil || len(list) != 0 {
		t.Fatalf("hidden word reappeared after reopening: %+v, %v", list, err)
	}
	got, err := st.Keyword(ctx, kw.ID)
	if err != nil || got.Volume.Value == nil || *got.Volume.Value != 100 {
		t.Fatalf("upgrade lost purchased data: %+v, %v", got, err)
	}
}
