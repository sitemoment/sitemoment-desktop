// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// An OutreachDex database file (tables without the outreach_ prefix, an older column set)
// imports into the shared database once its tables exist there.
func TestSharedAndImport(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "outreachdex.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`INSERT INTO settings VALUES ('last_workspace', '"/w"')`,
		`CREATE TABLE sources (id TEXT PRIMARY KEY, workspace TEXT NOT NULL, source_key TEXT NOT NULL, name TEXT NOT NULL, base_url TEXT NOT NULL, header TEXT NOT NULL, secret TEXT NOT NULL, manifest TEXT NOT NULL, created_at INTEGER NOT NULL)`,
		`INSERT INTO sources VALUES ('s1', '/w', 'shop', 'Shop', 'https://x', '', '', '{}', 1)`,
		`CREATE TABLE outreach_sends (workspace TEXT NOT NULL, path TEXT NOT NULL, at INTEGER NOT NULL, PRIMARY KEY(workspace, path))`,
		`INSERT INTO outreach_sends VALUES ('/w', 'drafts/a.md', 5)`,
		`CREATE TABLE gone (x)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()

	app, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "sitemoment.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Exec(`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`) // SiteMoment's own
	db, err := Shared(app)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Import(ctx, filepath.Join(dir, "outreachdex.sqlite")); err != nil {
		t.Fatal(err)
	}
	var last string
	if err := db.Setting("last_workspace", &last); err != nil || last != "/w" {
		t.Fatalf("last_workspace %q, %v", last, err)
	}
	var interval int
	if err := db.QueryRow(`SELECT interval_minutes FROM outreach_sources WHERE id = 's1'`).Scan(&interval); err != nil || interval != 60 {
		t.Fatalf("source: interval %d (the column the old file lacked takes its default), %v", interval, err)
	}
	var at int
	if err := db.QueryRow(`SELECT at FROM outreach_sends`).Scan(&at); err != nil || at != 5 {
		t.Fatalf("sends %d, %v", at, err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&n)
	if n != 0 {
		t.Fatalf("SiteMoment's settings table got %d outreach rows", n)
	}
	// Closing the shared database leaves it to its owner.
	db.Close()
	if err := app.Ping(); err != nil {
		t.Fatalf("Close closed the app's database: %v", err)
	}
}
