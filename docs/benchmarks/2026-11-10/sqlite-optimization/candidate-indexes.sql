-- SQLite study candidates, not an application migration.
-- The study measured each separately on a new synthetic fixture.
-- They are intentionally commented: choose at most one after reviewing the tradeoff.

-- Compact expression index:
-- CREATE INDEX events_pageview_report_compact
-- ON events_v2(site_id,timestamp,session_id,COALESCE(NULLIF(session_visitor_id,''),user_id))
-- WHERE name='pageview';

-- Wider field index (also covers page visitor rankings):
-- CREATE INDEX events_pageview_report_wide
-- ON events_v2(site_id,timestamp,session_visitor_id,user_id,session_id,pathname)
-- WHERE name='pageview';
