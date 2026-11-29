// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentTerminationMigrationAndReopen(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "agent.db")
	st, err := Open(dbPath)
	ok(t, err)
	t.Cleanup(func() { st.Close() })
	_, err = st.db.ExecContext(ctx, "CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)")
	ok(t, err)
	files, err := migrationFiles()
	ok(t, err)
	for _, name := range files {
		if name == "migrations/0014_agent_termination.sql" {
			break
		}
		body, err := migrationsFS.ReadFile(name)
		ok(t, err)
		_, err = st.db.ExecContext(ctx, string(body))
		ok(t, err)
		_, err = st.db.ExecContext(ctx, "INSERT INTO schema_migrations (version, applied_at) VALUES (?, 1)", strings.TrimSuffix(filepath.Base(name), ".sql"))
		ok(t, err)
	}
	sess, err := st.CreateAgentSession(ctx, 0, "confirm", 1)
	ok(t, err)
	// Insert through the old schema, as an existing installation would have done.
	_, err = st.db.ExecContext(ctx, "INSERT INTO agent_messages (session_id, turn, role, content, created_at) VALUES (?, 1, 'assistant', ?, 1)", sess.ID, "（已停止，这一轮没有给出结论。）")
	ok(t, err)
	ok(t, st.Migrate(ctx))
	ok(t, st.Migrate(ctx))
	_, err = st.AddAgentMessage(ctx, AgentMessage{SessionID: sess.ID, Turn: 2, Role: "assistant", Content: "额度已用完", TerminationReason: "credits_exhausted", CreatedAt: 2})
	ok(t, err)
	ok(t, st.Close())
	st, err = Open(dbPath)
	ok(t, err)
	rows, err := st.AgentMessages(ctx, sess.ID)
	ok(t, err)
	if len(rows) != 2 || rows[0].TerminationReason != "stopped" || rows[1].TerminationReason != "credits_exhausted" || rows[1].Content != "额度已用完" || rows[1].Turn != 2 {
		t.Fatalf("terminal notices lost on migration/reopen: %+v", rows)
	}
	ok(t, st.DeleteAgentSession(ctx, sess.ID))
	rows, err = st.AgentMessages(ctx, sess.ID)
	ok(t, err)
	if len(rows) != 0 {
		t.Fatalf("terminal notices not deleted with session: %+v", rows)
	}
}
