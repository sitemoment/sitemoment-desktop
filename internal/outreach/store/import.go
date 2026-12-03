// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Import copies the rows of an outreach database file of its own (the OutreachDex app's
// outreachdex.sqlite, whose tables have no outreach_ prefix) into db's outreach_* tables. Rows
// db already has (same key) stay as they are. The columns both sides have are copied, so a
// file from an older version imports too. It runs in one transaction.
func (db *DB) Import(ctx context.Context, path string) error {
	conn, err := db.Conn(ctx) // ATTACH is per connection
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS old`, "file:"+path+"?mode=ro"); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `DETACH DATABASE old`)
	columns := func(schema, table string) ([]string, error) {
		rows, err := conn.QueryContext(ctx, fmt.Sprintf("PRAGMA %s.table_info(`%s`)", schema, table))
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var cid, notnull, pk int
			var name, typ string
			var def any
			if err := rows.Scan(&cid, &name, &typ, &notnull, &def, &pk); err != nil {
				return nil, err
			}
			out = append(out, name)
		}
		return out, rows.Err()
	}
	rows, err := conn.QueryContext(ctx, `SELECT name FROM old.sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, name)
	}
	rows.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	for _, t := range tables {
		target := "outreach_" + strings.TrimPrefix(t, "outreach_")
		mine, err := columns("main", target)
		if err != nil {
			conn.ExecContext(ctx, `ROLLBACK`)
			return err
		}
		if len(mine) == 0 {
			continue // a table outreach no longer has
		}
		theirs, err := columns("old", t)
		if err != nil {
			conn.ExecContext(ctx, `ROLLBACK`)
			return err
		}
		var both []string
		for _, c := range theirs {
			if slices.Contains(mine, c) {
				both = append(both, "`"+c+"`")
			}
		}
		if len(both) == 0 {
			continue
		}
		list := strings.Join(both, ", ")
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("INSERT OR IGNORE INTO main.`%s` (%s) SELECT %s FROM old.`%s`", target, list, list, t)); err != nil {
			conn.ExecContext(ctx, `ROLLBACK`)
			return fmt.Errorf("import %s: %w", t, err)
		}
	}
	_, err = conn.ExecContext(ctx, `COMMIT`)
	return err
}
