ALTER TABLE sites ADD COLUMN mxdp_base TEXT NOT NULL DEFAULT '';

CREATE TABLE mxdp_products (            -- manifest 的快照，一个站点一行
  site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
  product_id TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  current_release TEXT NOT NULL DEFAULT '',
  repository TEXT NOT NULL DEFAULT '',
  source_root TEXT NOT NULL DEFAULT '',
  timezone TEXT NOT NULL DEFAULT 'UTC',
  retention_days INTEGER NOT NULL DEFAULT 0,
  scopes TEXT NOT NULL DEFAULT '[]',     -- JSON 数组
  manifest TEXT NOT NULL DEFAULT '{}',   -- 原始 manifest（resources、attributes、event_types）
  fetched_at INTEGER NOT NULL
);

CREATE TABLE mxdp_cursors (
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  resource TEXT NOT NULL,                -- people | events | errors | requests | ai
  cursor TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (site_id, resource)
) WITHOUT ROWID;

CREATE TABLE mxdp_people (
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  id TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL DEFAULT 0,
  day TEXT NOT NULL DEFAULT '',          -- created_at 按产品时区换算
  display_name TEXT NOT NULL DEFAULT '',
  locale TEXT NOT NULL DEFAULT '',
  deleted INTEGER NOT NULL DEFAULT 0,
  reason TEXT NOT NULL DEFAULT '',
  data TEXT NOT NULL DEFAULT '',         -- JSON：identities、attributes、url
  PRIMARY KEY (site_id, id)
) WITHOUT ROWID;
CREATE INDEX mxdp_people_day ON mxdp_people(site_id, day);

CREATE TABLE mxdp_events (
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  id TEXT NOT NULL,
  person_id TEXT NOT NULL,
  type TEXT NOT NULL,
  occurred_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  day TEXT NOT NULL,                     -- occurred_at 按产品时区换算
  title TEXT NOT NULL DEFAULT '',
  data TEXT NOT NULL DEFAULT '',         -- JSON：body_markdown、attributes
  PRIMARY KEY (site_id, id)
) WITHOUT ROWID;
CREATE INDEX mxdp_events_type ON mxdp_events(site_id, type, day);
CREATE INDEX mxdp_events_person ON mxdp_events(site_id, person_id);

CREATE TABLE mxdp_errors (
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  id TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  source TEXT NOT NULL DEFAULT '',
  level TEXT NOT NULL DEFAULT '',
  type TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '',
  file TEXT NOT NULL DEFAULT '',
  line_no INTEGER NOT NULL DEFAULT 0,
  func_name TEXT NOT NULL DEFAULT '',
  route TEXT NOT NULL DEFAULT '',
  first_seen INTEGER NOT NULL DEFAULT 0,
  last_seen INTEGER NOT NULL DEFAULT 0,
  first_release TEXT NOT NULL DEFAULT '',
  last_release TEXT NOT NULL DEFAULT '',
  total INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (site_id, id)
) WITHOUT ROWID;
CREATE INDEX mxdp_errors_seen ON mxdp_errors(site_id, last_seen);

CREATE TABLE mxdp_error_days (          -- 上游 daily 只给 14 天，这里累积
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  error_id TEXT NOT NULL,
  day TEXT NOT NULL,
  total INTEGER NOT NULL,
  PRIMARY KEY (site_id, error_id, day)
) WITHOUT ROWID;
CREATE INDEX mxdp_error_days_day ON mxdp_error_days(site_id, day);

CREATE TABLE mxdp_requests (
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  id TEXT NOT NULL,                      -- 上游 id："{day} {route}"
  day TEXT NOT NULL,
  route TEXT NOT NULL,
  total INTEGER NOT NULL,
  status_4xx INTEGER NOT NULL,
  status_5xx INTEGER NOT NULL,
  avg_ms INTEGER NOT NULL,
  p50_ms INTEGER NOT NULL,
  p95_ms INTEGER NOT NULL,
  p99_ms INTEGER NOT NULL,
  max_ms INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (site_id, id)
) WITHOUT ROWID;
CREATE INDEX mxdp_requests_day ON mxdp_requests(site_id, day);

CREATE TABLE mxdp_ai (
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  id TEXT NOT NULL,
  day TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  credential TEXT NOT NULL DEFAULT '',
  upstream_model TEXT NOT NULL DEFAULT '',
  calls INTEGER NOT NULL,
  failures INTEGER NOT NULL,
  retried INTEGER NOT NULL,
  avg_ms INTEGER NOT NULL,
  p50_ms INTEGER NOT NULL,
  p95_ms INTEGER NOT NULL,
  max_ms INTEGER NOT NULL,
  prompt_tokens INTEGER NOT NULL,
  completion_tokens INTEGER NOT NULL,
  images INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (site_id, id)
) WITHOUT ROWID;
CREATE INDEX mxdp_ai_day ON mxdp_ai(site_id, day);
