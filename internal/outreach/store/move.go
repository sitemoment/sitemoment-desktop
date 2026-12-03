// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
)

// WorkspaceUserID is the user_id the mail tables (connections, workflows, sync_runs) scope a
// workspace's rows by: derived from its root.
func WorkspaceUserID(root string) int64 {
	sum := sha256.Sum256([]byte(root))
	return int64(binary.LittleEndian.Uint64(sum[:8]) & (1<<63 - 1))
}

// workspaceTables are the tables keyed by a workspace's root.
var workspaceTables = []string{"outreach_approvals", "outreach_sent_receipts", "outreach_agent_sessions", "outreach_analysis_queue", "outreach_terminals", "outreach_sources", "outreach_list_items", "outreach_sends", "outreach_agent_activity"}

// mailTables are the tables keyed by WorkspaceUserID.
var mailTables = []string{"outreach_connections", "outreach_workflows", "outreach_sync_runs"}

// MoveWorkspace makes what the database keeps of the workspace at root from (mailboxes,
// sources, terminals, lists, approvals, settings) belong to the workspace at root to, after its
// folder was moved there. It runs in one transaction.
func (db *DB) MoveWorkspace(from, to string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range workspaceTables {
		if _, err := tx.Exec(`UPDATE `+t+` SET workspace = ? WHERE workspace = ?`, to, from); err != nil {
			return err
		}
	}
	for _, t := range mailTables {
		if _, err := tx.Exec("UPDATE `"+t+"` SET user_id = ? WHERE user_id = ?", WorkspaceUserID(to), WorkspaceUserID(from)); err != nil {
			return err
		}
	}
	// Settings keyed by the root ("source-language:<root>:<source>").
	rows, err := tx.Query(`SELECT key FROM outreach_settings WHERE key LIKE ?`, "%:"+from+":%")
	if err != nil {
		return err
	}
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, k)
	}
	rows.Close()
	for _, k := range keys {
		if _, err := tx.Exec(`UPDATE OR REPLACE outreach_settings SET key = ? WHERE key = ?`, strings.Replace(k, ":"+from+":", ":"+to+":", 1), k); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO outreach_settings(key, value) VALUES('last_workspace', json_quote(?)) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, to); err != nil {
		return err
	}
	return tx.Commit()
}
