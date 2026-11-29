-- Keep hidden discovered keywords and their paid metrics intact.
CREATE TABLE keyword_exclusions (
 site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
 keyword TEXT NOT NULL,
 PRIMARY KEY (site_id, keyword)
);
