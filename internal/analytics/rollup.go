package analytics

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"time"
)

// Raw page_views rows live for the retention period; the analytics_daily*
// tables keep one row per finished day forever. analytics_meta's
// rolled_through holds the last day copied over, and every report reads the
// daily tables up to that day and the raw rows after it, so a day is never
// counted twice or skipped.

const (
	metaRolledThrough = "rolled_through"
	dayLayout         = "2006-01-02"
)

func dayKey(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(dayLayout)
}

func startOfDay(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func (s *Store) rolledThrough(ctx context.Context) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM analytics_meta WHERE key = ?`, metaRolledThrough).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("analytics: read rollup state: %w", err)
	}
	return v, nil
}

// deletableBefore caps a retention cutoff at the start of the first day not
// yet rolled up, so a sweep never deletes raw rows the daily tables do not
// hold yet.
func (s *Store) deletableBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	through, err := s.rolledThrough(ctx)
	if err != nil {
		return 0, err
	}
	if through == "" {
		return 0, nil
	}
	d, err := time.ParseInLocation(dayLayout, through, s.location())
	if err != nil {
		return 0, fmt.Errorf("analytics: rollup state %q: %w", through, err)
	}
	if after := d.AddDate(0, 0, 1); after.Before(cutoff) {
		return after.Unix(), nil
	}
	return cutoff.Unix(), nil
}

// RollUp copies every finished day that is still only in page_views into
// the daily tables. Each day is its own transaction, so an interrupted run
// keeps the days it finished, and rolling a day up again replaces its rows.
// A caller that finds another rollup running returns at once: the running
// one does the same work.
func (s *Store) RollUp(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	if !s.rollUpMu.TryLock() {
		return nil
	}
	defer s.rollUpMu.Unlock()

	loc := s.location()
	today := startOfDay(time.Now(), loc)
	through, err := s.rolledThrough(ctx)
	if err != nil {
		return err
	}
	cursor := time.Unix(0, 0)
	if d, err := time.ParseInLocation(dayLayout, through, loc); err == nil {
		cursor = d.AddDate(0, 0, 1)
	}
	for {
		var next sql.NullInt64
		if err := s.db.QueryRowContext(ctx,
			`SELECT MIN(created_at) FROM page_views WHERE created_at >= ? AND created_at < ?`,
			cursor.Unix(), today.Unix()).Scan(&next); err != nil {
			return fmt.Errorf("analytics: rollup scan: %w", err)
		}
		if !next.Valid {
			break
		}
		day := startOfDay(time.Unix(next.Int64, 0), loc)
		if err := s.rollUpDay(ctx, day, loc); err != nil {
			return err
		}
		cursor = day.AddDate(0, 0, 1)
	}
	if yesterday := dayKey(today.AddDate(0, 0, -1), loc); through < yesterday {
		if _, err := s.db.ExecContext(ctx, upsertMetaSQL, metaRolledThrough, yesterday); err != nil {
			return fmt.Errorf("analytics: save rollup state: %w", err)
		}
	}
	return nil
}

const upsertMetaSQL = `
	INSERT INTO analytics_meta (key, value) VALUES (?, ?)
	ON CONFLICT(key) DO UPDATE SET value = excluded.value`

func (s *Store) rollUpDay(ctx context.Context, day time.Time, loc *time.Location) error {
	key := dayKey(day, loc)
	from, to := day.Unix(), day.AddDate(0, 0, 1).Unix()
	stmts := []struct {
		q    string
		args []any
	}{
		{`DELETE FROM analytics_daily WHERE day = ?`, []any{key}},
		{`DELETE FROM analytics_daily_totals WHERE day = ?`, []any{key}},
		{`DELETE FROM analytics_daily_referrers WHERE day = ?`, []any{key}},
		{`INSERT INTO analytics_daily (day, path, entry_id, agent_class, source_class, pv, uv, returned_uv)
			SELECT ?, p.path, MAX(p.entry_id), p.agent_class, p.source_class,
			       COUNT(*), COUNT(DISTINCT p.visitor_id), COUNT(DISTINCT r.visitor_id)
			FROM page_views p
			LEFT JOIN analytics_returned_visitors r ON r.visitor_id = p.visitor_id
			WHERE p.created_at >= ? AND p.created_at < ?
			GROUP BY p.path, p.agent_class, p.source_class`, []any{key, from, to}},
		{`INSERT INTO analytics_daily_totals (day, agent_class, pv, uv, returned_uv)
			SELECT ?, p.agent_class, COUNT(*), COUNT(DISTINCT p.visitor_id), COUNT(DISTINCT r.visitor_id)
			FROM page_views p
			LEFT JOIN analytics_returned_visitors r ON r.visitor_id = p.visitor_id
			WHERE p.created_at >= ? AND p.created_at < ?
			GROUP BY p.agent_class`, []any{key, from, to}},
		{`INSERT INTO analytics_daily_referrers (day, agent_class, source_class, referrer_host, utm_source, pv)
			SELECT ?, agent_class, source_class, referrer_host, utm_source, COUNT(*)
			FROM page_views
			WHERE created_at >= ? AND created_at < ? AND (referrer_host <> '' OR utm_source <> '')
			GROUP BY agent_class, source_class, referrer_host, utm_source`, []any{key, from, to}},
		{upsertMetaSQL, []any{metaRolledThrough, key}},
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("analytics: rollup %s: %w", key, err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, st := range stmts {
		if _, err := tx.ExecContext(ctx, st.q, st.args...); err != nil {
			return fmt.Errorf("analytics: rollup %s: %w", key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("analytics: rollup %s: %w", key, err)
	}
	return nil
}

// reportWindow splits a dashboard window into the part the daily tables
// hold (sinceDay..through) and the raw rows after it (created_at >= rawFrom).
type reportWindow struct {
	sinceDay string
	through  string
	rawFrom  int64
}

func (s *Store) window(ctx context.Context, since time.Time) (reportWindow, error) {
	if err := s.RollUp(ctx); err != nil {
		// The raw rows after rolled_through still cover the window.
		log.Printf("analytics: rollup: %v", err)
	}
	loc := s.location()
	sinceStart := startOfDay(since, loc)
	through, err := s.rolledThrough(ctx)
	if err != nil {
		return reportWindow{}, err
	}
	rawStart := sinceStart
	if d, err := time.ParseInLocation(dayLayout, through, loc); err == nil {
		if after := d.AddDate(0, 0, 1); after.After(rawStart) {
			rawStart = after
		}
	}
	return reportWindow{sinceDay: dayKey(sinceStart, loc), through: through, rawFrom: rawStart.Unix()}, nil
}

func (s *Store) humanPageViews(ctx context.Context, since time.Time) (int64, error) {
	w, err := s.window(ctx, since)
	if err != nil {
		return 0, err
	}
	var rolled, raw int64
	if err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(pv), 0) FROM analytics_daily_totals
		WHERE agent_class = 'human' AND day >= ? AND day <= ?`,
		w.sinceDay, w.through).Scan(&rolled); err != nil {
		return 0, fmt.Errorf("analytics: total: %w", err)
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM page_views WHERE agent_class = 'human' AND created_at >= ?`,
		w.rawFrom).Scan(&raw); err != nil {
		return 0, fmt.Errorf("analytics: total: %w", err)
	}
	return rolled + raw, nil
}

// pairKey identifies one row of a two-column breakdown.
type pairKey struct{ a, b string }

// sumPairs runs a query over the daily tables and one over the raw rows,
// each returning (a, b, count), and adds the counts up per (a, b).
func (s *Store) sumPairs(ctx context.Context, rolledQ string, rolledArgs []any, rawQ string, rawArgs []any) (map[pairKey]int64, error) {
	out := map[pairKey]int64{}
	for _, q := range []struct {
		sql  string
		args []any
	}{{rolledQ, rolledArgs}, {rawQ, rawArgs}} {
		if err := s.scanPairs(ctx, q.sql, q.args, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) scanPairs(ctx context.Context, q string, args []any, out map[pairKey]int64) error {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("analytics: breakdown: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var k pairKey
		var n int64
		if err := rows.Scan(&k.a, &k.b, &n); err != nil {
			return fmt.Errorf("analytics: scan breakdown: %w", err)
		}
		out[k] += n
	}
	return rows.Err()
}

// ClassCount is one row of the client or inflow breakdown.
type ClassCount struct {
	Class string
	Views int64
}

// AgentBreakdown counts pageviews per AgentClass in the window, every class
// included, in AgentClasses order.
func (s *Store) AgentBreakdown(ctx context.Context, since time.Time) ([]ClassCount, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	w, err := s.window(ctx, since)
	if err != nil {
		return nil, err
	}
	sums, err := s.sumPairs(ctx,
		`SELECT agent_class, '', SUM(pv) FROM analytics_daily_totals
		 WHERE day >= ? AND day <= ? GROUP BY agent_class`, []any{w.sinceDay, w.through},
		`SELECT agent_class, '', COUNT(*) FROM page_views
		 WHERE created_at >= ? GROUP BY agent_class`, []any{w.rawFrom})
	if err != nil {
		return nil, err
	}
	out := make([]ClassCount, 0, len(AgentClasses))
	for _, c := range AgentClasses {
		out = append(out, ClassCount{Class: string(c), Views: sums[pairKey{a: string(c)}]})
	}
	return out, nil
}

// SourceBreakdown counts reader pageviews per SourceClass in the window, in
// SourceClasses order. SourceUnknown appears only when rows recorded before
// sources were kept fall in the window.
func (s *Store) SourceBreakdown(ctx context.Context, since time.Time) ([]ClassCount, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	w, err := s.window(ctx, since)
	if err != nil {
		return nil, err
	}
	sums, err := s.sumPairs(ctx,
		`SELECT source_class, '', SUM(pv) FROM analytics_daily
		 WHERE agent_class = 'human' AND day >= ? AND day <= ? GROUP BY source_class`, []any{w.sinceDay, w.through},
		`SELECT source_class, '', COUNT(*) FROM page_views
		 WHERE agent_class = 'human' AND created_at >= ? GROUP BY source_class`, []any{w.rawFrom})
	if err != nil {
		return nil, err
	}
	out := make([]ClassCount, 0, len(SourceClasses))
	for _, c := range SourceClasses {
		n := sums[pairKey{a: string(c)}]
		if c == SourceUnknown && n == 0 {
			continue
		}
		out = append(out, ClassCount{Class: string(c), Views: n})
	}
	return out, nil
}

// SourceCount is one referring host or utm_source value with the inflow
// class it was filed under.
type SourceCount struct {
	Name  string
	Class string
	Views int64
}

// TopReferrers returns the referring hosts that sent the most reader
// pageviews in the window.
func (s *Store) TopReferrers(ctx context.Context, since time.Time, limit int) ([]SourceCount, error) {
	return s.topSourceValues(ctx, since, limit, "referrer_host")
}

// TopUTMSources returns the utm_source values that brought the most reader
// pageviews in the window.
func (s *Store) TopUTMSources(ctx context.Context, since time.Time, limit int) ([]SourceCount, error) {
	return s.topSourceValues(ctx, since, limit, "utm_source")
}

// topSourceValues takes column from the two callers above only; it is
// spliced into the SQL.
func (s *Store) topSourceValues(ctx context.Context, since time.Time, limit int, column string) ([]SourceCount, error) {
	if s == nil || s.db == nil || limit <= 0 {
		return nil, nil
	}
	w, err := s.window(ctx, since)
	if err != nil {
		return nil, err
	}
	sums, err := s.sumPairs(ctx,
		`SELECT `+column+`, source_class, SUM(pv) FROM analytics_daily_referrers
		 WHERE agent_class = 'human' AND `+column+` <> '' AND day >= ? AND day <= ?
		 GROUP BY `+column+`, source_class`, []any{w.sinceDay, w.through},
		`SELECT `+column+`, source_class, COUNT(*) FROM page_views
		 WHERE agent_class = 'human' AND `+column+` <> '' AND created_at >= ?
		 GROUP BY `+column+`, source_class`, []any{w.rawFrom})
	if err != nil {
		return nil, err
	}
	out := make([]SourceCount, 0, len(sums))
	for k, n := range sums {
		out = append(out, SourceCount{Name: k.a, Class: k.b, Views: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Views != out[j].Views {
			return out[i].Views > out[j].Views
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Class < out[j].Class
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// DayPoint is one day of the dashboard's daily table.
type DayPoint struct {
	Day   string // YYYY-MM-DD
	Views int64  // reader pageviews
	// Visitors counts readers whose cookie came back; AllVisitors counts
	// every reader visitor id.
	Visitors    int64
	AllVisitors int64
	BotViews    int64 // pageviews from every non-human class
}

func (p *DayPoint) add(agent string, pv, uv, returned int64) {
	if agent == string(AgentHuman) {
		p.Views += pv
		p.Visitors += returned
		p.AllVisitors += uv
		return
	}
	p.BotViews += pv
}

// DailyViews returns one point per day with pageviews in the window, oldest
// first.
func (s *Store) DailyViews(ctx context.Context, since time.Time) ([]DayPoint, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	w, err := s.window(ctx, since)
	if err != nil {
		return nil, err
	}
	points := map[string]*DayPoint{}
	point := func(day string) *DayPoint {
		if p, ok := points[day]; ok {
			return p
		}
		p := &DayPoint{Day: day}
		points[day] = p
		return p
	}
	if err := s.dailyRolled(ctx, w, point); err != nil {
		return nil, err
	}
	if err := s.dailyRaw(ctx, w, point); err != nil {
		return nil, err
	}
	out := make([]DayPoint, 0, len(points))
	for _, p := range points {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day < out[j].Day })
	return out, nil
}

func (s *Store) dailyRolled(ctx context.Context, w reportWindow, point func(string) *DayPoint) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT day, agent_class, pv, uv, returned_uv FROM analytics_daily_totals
		WHERE day >= ? AND day <= ?`, w.sinceDay, w.through)
	if err != nil {
		return fmt.Errorf("analytics: daily: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var day, agent string
		var pv, uv, returned int64
		if err := rows.Scan(&day, &agent, &pv, &uv, &returned); err != nil {
			return fmt.Errorf("analytics: scan daily: %w", err)
		}
		point(day).add(agent, pv, uv, returned)
	}
	return rows.Err()
}

// dailyRaw buckets the raw rows day by day in Go so the day boundaries
// follow the Store's location rather than SQLite's idea of local time.
func (s *Store) dailyRaw(ctx context.Context, w reportWindow, point func(string) *DayPoint) error {
	loc := s.location()
	end := startOfDay(time.Now(), loc).AddDate(0, 0, 1)
	for day := startOfDay(time.Unix(w.rawFrom, 0), loc); day.Before(end); day = day.AddDate(0, 0, 1) {
		if err := s.dailyRawDay(ctx, day, loc, point); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) dailyRawDay(ctx context.Context, day time.Time, loc *time.Location, point func(string) *DayPoint) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.agent_class, COUNT(*), COUNT(DISTINCT p.visitor_id), COUNT(DISTINCT r.visitor_id)
		FROM page_views p
		LEFT JOIN analytics_returned_visitors r ON r.visitor_id = p.visitor_id
		WHERE p.created_at >= ? AND p.created_at < ?
		GROUP BY p.agent_class`, day.Unix(), day.AddDate(0, 0, 1).Unix())
	if err != nil {
		return fmt.Errorf("analytics: daily: %w", err)
	}
	defer rows.Close()
	key := dayKey(day, loc)
	for rows.Next() {
		var agent string
		var pv, uv, returned int64
		if err := rows.Scan(&agent, &pv, &uv, &returned); err != nil {
			return fmt.Errorf("analytics: scan daily: %w", err)
		}
		point(key).add(agent, pv, uv, returned)
	}
	return rows.Err()
}
