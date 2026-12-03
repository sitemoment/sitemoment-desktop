// SPDX-License-Identifier: AGPL-3.0-or-later

// Package store is outreach's part of SiteMoment's SQLite database (sitemoment.db): its tables
// are named outreach_* (settings, mail connections, sync state, terminals, sources, lists).
// Workspace content lives in the workspace, never here.
package store

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

type DB struct {
	*sql.DB
	shared bool // the app's database, which its owner closes
}

// Shared puts outreach's tables in the app's database db (they are created if missing) and
// answers it; Close leaves db open for its owner.
func Shared(db *sql.DB) (*DB, error) {
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	return &DB{DB: db, shared: true}, nil
}

// Close closes a database Open opened; a Shared one stays open.
func (db *DB) Close() error {
	if db.shared {
		return nil
	}
	return db.DB.Close()
}

// Open opens a database file of outreach's own (tests and tools).
func Open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{DB: db}, nil
}

// Setting decodes the JSON setting key into v; a missing key leaves v as it is.
func (db *DB) Setting(key string, v any) error {
	var text string
	err := db.QueryRow(`SELECT value FROM outreach_settings WHERE key = ?`, key).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(text), v)
}

func (db *DB) SetSetting(key string, v any) error {
	text, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO outreach_settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(text))
	return err
}
