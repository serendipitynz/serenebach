package analytics

import (
	"context"
	"fmt"
	"time"
)

// Misses are kept apart from page_views so they never reach a page view
// report, and are swept by the same retention without a rollup: the list
// is for finding links to fix now, not a history.

// RecordNotFound counts one GET of path that was answered with 404. It
// shares Record's probabilistic sweep, so a site whose traffic is mostly
// misses is still kept within the retention.
func (s *Store) RecordNotFound(ctx context.Context, path string, agent AgentClass) error {
	if s == nil || s.db == nil {
		return nil
	}
	if agent == "" {
		agent = AgentHuman
	}
	now := time.Now()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO analytics_not_found (day, path, agent_class, hits, last_seen)
		VALUES (?, ?, ?, 1, ?)
		ON CONFLICT(day, path, agent_class) DO UPDATE SET
			hits = hits + 1,
			last_seen = MAX(last_seen, excluded.last_seen)`,
		dayKey(now, s.location()), path, string(agent), now.Unix()); err != nil {
		return fmt.Errorf("analytics: record not found: %w", err)
	}
	if s.shouldCleanup() {
		_ = s.cleanupOld(ctx)
	}
	return nil
}

// notFoundKeptFrom is the first day the retention sweep keeps.
func (s *Store) notFoundKeptFrom() string {
	return dayKey(time.Now().Add(-time.Duration(s.retentionDays)*24*time.Hour), s.location())
}

type NotFoundPath struct {
	Path       string
	ReaderHits int64
	// OtherHits counts every non-reader class: crawlers, AI fetchers,
	// feed readers and unidentified tools.
	OtherHits int64
	LastSeen  time.Time
}

type NotFoundReport struct {
	// Since is the first day counted. It is later than the requested
	// window when the window reaches past the retention.
	Since time.Time
	Paths []NotFoundPath
}

// NotFoundPaths lists the paths that missed most often since since,
// paths readers hit first: a crawler probing for WordPress is noise, a
// reader following a dead link is a link to fix.
func (s *Store) NotFoundPaths(ctx context.Context, since time.Time, limit int) (NotFoundReport, error) {
	loc := s.location()
	from := dayKey(since, loc)
	if s.retentionDays > 0 {
		if kept := s.notFoundKeptFrom(); kept > from {
			from = kept
		}
	}
	report := NotFoundReport{}
	if d, err := time.ParseInLocation(dayLayout, from, loc); err == nil {
		report.Since = d
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT path,
			SUM(CASE WHEN agent_class = ? THEN hits ELSE 0 END) AS readers,
			SUM(CASE WHEN agent_class = ? THEN 0 ELSE hits END) AS others,
			MAX(last_seen)
		FROM analytics_not_found
		WHERE day >= ?
		GROUP BY path
		ORDER BY readers DESC, readers + others DESC, path
		LIMIT ?`, string(AgentHuman), string(AgentHuman), from, limit)
	if err != nil {
		return report, fmt.Errorf("analytics: not found paths: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p NotFoundPath
		var last int64
		if err := rows.Scan(&p.Path, &p.ReaderHits, &p.OtherHits, &last); err != nil {
			return report, fmt.Errorf("analytics: not found paths: %w", err)
		}
		p.LastSeen = time.Unix(last, 0).In(loc)
		report.Paths = append(report.Paths, p)
	}
	return report, rows.Err()
}
