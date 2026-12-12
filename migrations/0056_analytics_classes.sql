-- +goose Up
-- +goose StatementBegin

-- Bots used to be dropped before recording, so every existing row is a
-- reader; where a row came from was never kept, hence 'unknown'.
ALTER TABLE page_views ADD COLUMN agent_class   TEXT NOT NULL DEFAULT 'human';
ALTER TABLE page_views ADD COLUMN source_class  TEXT NOT NULL DEFAULT 'unknown';
ALTER TABLE page_views ADD COLUMN referrer_host TEXT NOT NULL DEFAULT '';
ALTER TABLE page_views ADD COLUMN utm_source    TEXT NOT NULL DEFAULT '';

CREATE TABLE analytics_returned_visitors (
    visitor_id TEXT    PRIMARY KEY,
    seen_at    INTEGER NOT NULL
);
CREATE INDEX idx_analytics_returned_seen ON analytics_returned_visitors(seen_at);

-- A visitor_id on two rows means the browser sent the cookie back for the
-- second one.
INSERT INTO analytics_returned_visitors (visitor_id, seen_at)
SELECT visitor_id, MAX(created_at) FROM page_views
GROUP BY visitor_id HAVING COUNT(*) >= 2;

CREATE TABLE analytics_daily (
    day          TEXT    NOT NULL,
    path         TEXT    NOT NULL,
    entry_id     INTEGER NOT NULL DEFAULT 0,
    agent_class  TEXT    NOT NULL,
    source_class TEXT    NOT NULL,
    pv           INTEGER NOT NULL,
    uv           INTEGER NOT NULL,
    returned_uv  INTEGER NOT NULL,
    PRIMARY KEY (day, path, agent_class, source_class)
);
CREATE INDEX idx_analytics_daily_entry ON analytics_daily(entry_id, day);

CREATE TABLE analytics_daily_totals (
    day         TEXT    NOT NULL,
    agent_class TEXT    NOT NULL,
    pv          INTEGER NOT NULL,
    uv          INTEGER NOT NULL,
    returned_uv INTEGER NOT NULL,
    PRIMARY KEY (day, agent_class)
);

CREATE TABLE analytics_daily_referrers (
    day           TEXT    NOT NULL,
    agent_class   TEXT    NOT NULL,
    source_class  TEXT    NOT NULL,
    referrer_host TEXT    NOT NULL,
    utm_source    TEXT    NOT NULL,
    pv            INTEGER NOT NULL,
    PRIMARY KEY (day, agent_class, source_class, referrer_host, utm_source)
);

CREATE TABLE analytics_meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE analytics_meta;
DROP TABLE analytics_daily_referrers;
DROP TABLE analytics_daily_totals;
DROP TABLE analytics_daily;
DROP TABLE analytics_returned_visitors;
ALTER TABLE page_views DROP COLUMN utm_source;
ALTER TABLE page_views DROP COLUMN referrer_host;
ALTER TABLE page_views DROP COLUMN source_class;
ALTER TABLE page_views DROP COLUMN agent_class;

-- +goose StatementEnd
