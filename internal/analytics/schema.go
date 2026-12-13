package analytics

import (
	"context"
	"fmt"
)

// The DDL here mirrors migrations/0007_analytics.sql,
// migrations/0056_analytics_classes.sql and
// migrations/0057_analytics_not_found.sql. goose only runs against the main
// DB, so a separate SB_ANALYTICS_DB file is created and upgraded from here;
// a change to either side has to land in both.

var pageViewsBaseDDL = []string{
	`CREATE TABLE IF NOT EXISTS page_views (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		visitor_id TEXT    NOT NULL,
		path       TEXT    NOT NULL,
		entry_id   INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_page_views_created ON page_views(created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_page_views_entry   ON page_views(entry_id, created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_page_views_visitor ON page_views(visitor_id, created_at)`,
}

// pageViewsAddedColumns are added with ALTER TABLE so a file created before
// 0056 is upgraded the same way a new one is built.
var pageViewsAddedColumns = []struct{ name, ddl string }{
	{"agent_class", `ALTER TABLE page_views ADD COLUMN agent_class TEXT NOT NULL DEFAULT 'human'`},
	{"source_class", `ALTER TABLE page_views ADD COLUMN source_class TEXT NOT NULL DEFAULT 'unknown'`},
	{"referrer_host", `ALTER TABLE page_views ADD COLUMN referrer_host TEXT NOT NULL DEFAULT ''`},
	{"utm_source", `ALTER TABLE page_views ADD COLUMN utm_source TEXT NOT NULL DEFAULT ''`},
}

var aggregateDDL = []string{
	`CREATE TABLE IF NOT EXISTS analytics_returned_visitors (
		visitor_id TEXT    PRIMARY KEY,
		seen_at    INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_analytics_returned_seen ON analytics_returned_visitors(seen_at)`,
	`CREATE TABLE IF NOT EXISTS analytics_daily (
		day          TEXT    NOT NULL,
		path         TEXT    NOT NULL,
		entry_id     INTEGER NOT NULL DEFAULT 0,
		agent_class  TEXT    NOT NULL,
		source_class TEXT    NOT NULL,
		pv           INTEGER NOT NULL,
		uv           INTEGER NOT NULL,
		returned_uv  INTEGER NOT NULL,
		PRIMARY KEY (day, path, agent_class, source_class)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_analytics_daily_entry ON analytics_daily(entry_id, day)`,
	`CREATE TABLE IF NOT EXISTS analytics_daily_totals (
		day         TEXT    NOT NULL,
		agent_class TEXT    NOT NULL,
		pv          INTEGER NOT NULL,
		uv          INTEGER NOT NULL,
		returned_uv INTEGER NOT NULL,
		PRIMARY KEY (day, agent_class)
	)`,
	`CREATE TABLE IF NOT EXISTS analytics_daily_referrers (
		day           TEXT    NOT NULL,
		agent_class   TEXT    NOT NULL,
		source_class  TEXT    NOT NULL,
		referrer_host TEXT    NOT NULL,
		utm_source    TEXT    NOT NULL,
		pv            INTEGER NOT NULL,
		PRIMARY KEY (day, agent_class, source_class, referrer_host, utm_source)
	)`,
	`CREATE TABLE IF NOT EXISTS analytics_not_found (
		day         TEXT    NOT NULL,
		path        TEXT    NOT NULL,
		agent_class TEXT    NOT NULL,
		hits        INTEGER NOT NULL,
		last_seen   INTEGER NOT NULL,
		PRIMARY KEY (day, path, agent_class)
	)`,
	`CREATE TABLE IF NOT EXISTS analytics_meta (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
}

const backfillReturnedVisitorsSQL = `
	INSERT OR IGNORE INTO analytics_returned_visitors (visitor_id, seen_at)
	SELECT visitor_id, MAX(created_at) FROM page_views
	GROUP BY visitor_id HAVING COUNT(*) >= 2`

func (s *Store) ensureSchema(ctx context.Context) error {
	for _, q := range pageViewsBaseDDL {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("analytics: ensure schema: %w", err)
		}
	}
	have, err := s.pageViewsColumns(ctx)
	if err != nil {
		return err
	}
	upgraded := false
	for _, c := range pageViewsAddedColumns {
		if have[c.name] {
			continue
		}
		if _, err := s.db.ExecContext(ctx, c.ddl); err != nil {
			return fmt.Errorf("analytics: add column %s: %w", c.name, err)
		}
		upgraded = true
	}
	for _, q := range aggregateDDL {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("analytics: ensure schema: %w", err)
		}
	}
	if upgraded {
		if _, err := s.db.ExecContext(ctx, backfillReturnedVisitorsSQL); err != nil {
			return fmt.Errorf("analytics: backfill returned visitors: %w", err)
		}
	}
	return nil
}

func (s *Store) pageViewsColumns(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM pragma_table_info('page_views')`)
	if err != nil {
		return nil, fmt.Errorf("analytics: read columns: %w", err)
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("analytics: read columns: %w", err)
		}
		have[name] = true
	}
	return have, rows.Err()
}
