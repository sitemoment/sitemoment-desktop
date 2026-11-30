ALTER TABLE sites ADD COLUMN repo_path TEXT NOT NULL DEFAULT '';
CREATE TABLE devbridge_calls (
 id INTEGER PRIMARY KEY,
 created_at INTEGER NOT NULL,
 client TEXT NOT NULL,
 tool TEXT NOT NULL,
 site_id INTEGER REFERENCES sites(id) ON DELETE SET NULL,
 result_count INTEGER NOT NULL DEFAULT 0,
 is_write INTEGER NOT NULL DEFAULT 0,
 error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX devbridge_calls_time ON devbridge_calls(created_at);
INSERT INTO settings(key, value) VALUES ('devbridge.enabled', 'false'), ('devbridge.write', 'false'), ('devbridge.sites', '[]') ON CONFLICT(key) DO NOTHING;

ALTER TABLE pages ADD COLUMN description TEXT NOT NULL DEFAULT '';
ALTER TABLE pages ADD COLUMN h1 TEXT NOT NULL DEFAULT 'null';
ALTER TABLE pages ADD COLUMN internal_links INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pages ADD COLUMN redirects INTEGER NOT NULL DEFAULT 0;

-- SQLite can reuse a deleted site's integer id. Grants must not follow it.
CREATE TRIGGER devbridge_revoke_deleted_site AFTER DELETE ON sites BEGIN
 UPDATE settings SET value = (
   SELECT json_group_array(j.value)
   FROM json_each(CASE WHEN json_valid(settings.value) THEN settings.value ELSE '[]' END) AS j
   WHERE j.value != OLD.id
 ) WHERE key = 'devbridge.sites';
END;
