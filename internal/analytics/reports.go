package analytics

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// windowDays lists every day key from since's day through today, oldest
// first, in the Store's location.
func (s *Store) windowDays(since time.Time) []string {
	loc := s.location()
	end := startOfDay(time.Now(), loc)
	var out []string
	for d := startOfDay(since, loc); !d.After(end); d = d.AddDate(0, 0, 1) {
		out = append(out, dayKey(d, loc))
	}
	return out
}

// densify returns one point per day key, zero-filled where points has none,
// so a chart's x axis is evenly spaced in time.
func densify(days []string, points []DayPoint) []DayPoint {
	byDay := make(map[string]DayPoint, len(points))
	for _, p := range points {
		byDay[p.Day] = p
	}
	out := make([]DayPoint, 0, len(days))
	for _, d := range days {
		p := byDay[d]
		p.Day = d
		out = append(out, p)
	}
	return out
}

// DailySeries is DailyViews with every day of the window present, days
// without pageviews as zero points.
func (s *Store) DailySeries(ctx context.Context, since time.Time) ([]DayPoint, error) {
	points, err := s.DailyViews(ctx, since)
	if err != nil {
		return nil, err
	}
	return densify(s.windowDays(since), points), nil
}

// PeriodTotals sums one run of days. Visitors is the average per day of the
// readers whose cookie came back: unique visitors over the whole run need
// raw rows, which a previous period past the retention no longer has, while
// the per-day figure is kept in the daily tables forever.
type PeriodTotals struct {
	Days          int
	PageViews     int64
	DailyVisitors float64
	FirstDay      string
	LastDay       string
}

// Comparison pairs the window the dashboard shows with the run of days of
// the same length just before it.
type Comparison struct {
	Current  PeriodTotals
	Previous PeriodTotals
}

// ComparePeriods totals the window from since's day through today and the
// same number of days before it. Today is still in progress, so the current
// period ends on a partial day.
func (s *Store) ComparePeriods(ctx context.Context, since time.Time) (Comparison, error) {
	if s == nil || s.db == nil {
		return Comparison{}, nil
	}
	loc := s.location()
	current := s.windowDays(since)
	prevStart := startOfDay(since, loc).AddDate(0, 0, -len(current))
	all := s.windowDays(prevStart)
	points, err := s.DailyViews(ctx, prevStart)
	if err != nil {
		return Comparison{}, err
	}
	series := densify(all, points)
	split := len(series) - len(current)
	return Comparison{
		Previous: totalPeriod(series[:split]),
		Current:  totalPeriod(series[split:]),
	}, nil
}

func totalPeriod(points []DayPoint) PeriodTotals {
	t := PeriodTotals{Days: len(points)}
	if len(points) == 0 {
		return t
	}
	t.FirstDay, t.LastDay = points[0].Day, points[len(points)-1].Day
	var visitorDays int64
	for _, p := range points {
		t.PageViews += p.Views
		visitorDays += p.Visitors
	}
	t.DailyVisitors = float64(visitorDays) / float64(len(points))
	return t
}

// ---- per entry ----

// EntryDailyViews returns one point per day of the window with the entry's
// reader pageviews in Views. Visitors are left at zero: a per-entry visitor
// count would have to add up the daily rows of every path and inflow class
// the entry was reached by, which counts a reader twice.
func (s *Store) EntryDailyViews(ctx context.Context, entryID int64, since time.Time) ([]DayPoint, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	w, err := s.window(ctx, since)
	if err != nil {
		return nil, err
	}
	views := map[string]int64{}
	if err := s.entryRolledDays(ctx, entryID, w, views); err != nil {
		return nil, err
	}
	if err := s.entryRawDays(ctx, entryID, w.rawFrom, views); err != nil {
		return nil, err
	}
	points := make([]DayPoint, 0, len(views))
	for day, n := range views {
		points = append(points, DayPoint{Day: day, Views: n})
	}
	return densify(s.windowDays(since), points), nil
}

func (s *Store) entryRolledDays(ctx context.Context, entryID int64, w reportWindow, views map[string]int64) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT day, SUM(pv) FROM analytics_daily
		WHERE entry_id = ? AND agent_class = 'human' AND day >= ? AND day <= ?
		GROUP BY day`, entryID, w.sinceDay, w.through)
	if err != nil {
		return fmt.Errorf("analytics: entry daily: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var day string
		var n int64
		if err := rows.Scan(&day, &n); err != nil {
			return fmt.Errorf("analytics: scan entry daily: %w", err)
		}
		views[day] += n
	}
	return rows.Err()
}

// entryRawDays buckets the entry's raw rows in Go so day boundaries follow
// the Store's location, as dailyRaw does for the whole site.
func (s *Store) entryRawDays(ctx context.Context, entryID, from int64, views map[string]int64) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT created_at FROM page_views
		WHERE entry_id = ? AND agent_class = 'human' AND created_at >= ?`, entryID, from)
	if err != nil {
		return fmt.Errorf("analytics: entry raw daily: %w", err)
	}
	defer rows.Close()
	loc := s.location()
	for rows.Next() {
		var at int64
		if err := rows.Scan(&at); err != nil {
			return fmt.Errorf("analytics: scan entry raw daily: %w", err)
		}
		views[dayKey(time.Unix(at, 0), loc)]++
	}
	return rows.Err()
}

// EntrySourceBreakdown is SourceBreakdown for one entry.
func (s *Store) EntrySourceBreakdown(ctx context.Context, entryID int64, since time.Time) ([]ClassCount, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	w, err := s.window(ctx, since)
	if err != nil {
		return nil, err
	}
	sums, err := s.sumPairs(ctx,
		`SELECT source_class, '', SUM(pv) FROM analytics_daily
		 WHERE entry_id = ? AND agent_class = 'human' AND day >= ? AND day <= ? GROUP BY source_class`,
		[]any{entryID, w.sinceDay, w.through},
		`SELECT source_class, '', COUNT(*) FROM page_views
		 WHERE entry_id = ? AND agent_class = 'human' AND created_at >= ? GROUP BY source_class`,
		[]any{entryID, w.rawFrom})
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

// EntrySources is the referring hosts and utm_source values that brought
// readers to one entry. The daily referrer table is not kept per entry, so
// these come from raw rows only and start at Since, which is later than the
// window's start when the window outruns the retention.
type EntrySources struct {
	Since      time.Time
	Referrers  []SourceCount
	UTMSources []SourceCount
}

func (s *Store) EntrySourceValues(ctx context.Context, entryID int64, since time.Time, limit int) (*EntrySources, error) {
	out := &EntrySources{Since: since}
	if s == nil || s.db == nil || limit <= 0 {
		return out, nil
	}
	if s.retentionDays > 0 {
		if kept := time.Now().Add(-time.Duration(s.retentionDays) * 24 * time.Hour); kept.After(since) {
			out.Since = kept
		}
	}
	var err error
	if out.Referrers, err = s.entryTopValues(ctx, entryID, out.Since, limit, "referrer_host"); err != nil {
		return nil, err
	}
	if out.UTMSources, err = s.entryTopValues(ctx, entryID, out.Since, limit, "utm_source"); err != nil {
		return nil, err
	}
	return out, nil
}

// entryTopValues takes column from EntrySourceValues only; it is spliced
// into the SQL.
func (s *Store) entryTopValues(ctx context.Context, entryID int64, since time.Time, limit int, column string) ([]SourceCount, error) {
	sums := map[pairKey]int64{}
	if err := s.scanPairs(ctx, `
		SELECT `+column+`, source_class, COUNT(*) FROM page_views
		WHERE entry_id = ? AND agent_class = 'human' AND `+column+` <> '' AND created_at >= ?
		GROUP BY `+column+`, source_class`, []any{entryID, since.Unix()}, sums); err != nil {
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
