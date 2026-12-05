ALTER TABLE ga_facts ADD COLUMN engagement_seconds REAL NOT NULL DEFAULT 0;
ALTER TABLE ga_facts ADD COLUMN page_views REAL NOT NULL DEFAULT 0;

-- Clear GA sync ledger so existing bound properties re-fetch engagement_seconds and page_views.
DELETE FROM sync_days WHERE source = 'ga';
