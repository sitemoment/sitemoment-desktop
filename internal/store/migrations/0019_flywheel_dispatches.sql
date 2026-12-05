CREATE TABLE IF NOT EXISTS flywheel_dispatches (
  action_key TEXT PRIMARY KEY,
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  title TEXT NOT NULL,
  dispatched_at INTEGER NOT NULL,
  baseline_metric REAL NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'dispatched'
);
CREATE INDEX IF NOT EXISTS idx_flywheel_dispatches_site ON flywheel_dispatches(site_id, dispatched_at DESC);
