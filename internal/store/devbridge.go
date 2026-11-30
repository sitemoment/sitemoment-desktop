// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"database/sql"
	"time"
)

type DevbridgeCall struct {
	ID          int64  `json:"id"`
	CreatedAt   int64  `json:"createdAt"`
	Client      string `json:"client"`
	Tool        string `json:"tool"`
	SiteID      int64  `json:"siteId"`
	ResultCount int    `json:"resultCount"`
	IsWrite     bool   `json:"isWrite"`
	Error       string `json:"error"`
}

func (s *Store) SetRepoPath(ctx context.Context, id int64, path string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE sites SET repo_path = ? WHERE id = ?", path, id)
	return err
}
func (s *Store) PruneDevbridgeCalls(ctx context.Context, now int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM devbridge_calls WHERE created_at < ?", now-30*24*60*60)
	return err
}
func (s *Store) RecordDevbridgeCall(ctx context.Context, c DevbridgeCall) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM devbridge_calls WHERE created_at < ?", time.Now().AddDate(0, 0, -30).Unix()); err != nil {
			return err
		}
		var site any
		if c.SiteID != 0 {
			site = c.SiteID
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO devbridge_calls(created_at,client,tool,site_id,result_count,is_write,error) VALUES(?,?,?,?,?,?,?)", c.CreatedAt, c.Client, c.Tool, site, c.ResultCount, c.IsWrite, c.Error)
		return err
	})
}
func (s *Store) DevbridgeCalls(ctx context.Context) ([]DevbridgeCall, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,created_at,client,tool,COALESCE(site_id,0),result_count,is_write,error FROM devbridge_calls WHERE created_at >= ? ORDER BY id DESC LIMIT 200", time.Now().AddDate(0, 0, -30).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DevbridgeCall{}
	for rows.Next() {
		var c DevbridgeCall
		if err := rows.Scan(&c.ID, &c.CreatedAt, &c.Client, &c.Tool, &c.SiteID, &c.ResultCount, &c.IsWrite, &c.Error); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetDevbridgeSettings changes the permission snapshot atomically.
func (s *Store) SetDevbridgeSettings(ctx context.Context, values map[string]string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for k, v := range values {
			if _, err := tx.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", k, v); err != nil {
				return err
			}
		}
		return nil
	})
}
