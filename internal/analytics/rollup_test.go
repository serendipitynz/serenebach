package analytics

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type rawView struct {
	visitor, path, agent, source, host, utm string
	at                                      time.Time
}

func insertRaw(t *testing.T, s *Store, views ...rawView) {
	t.Helper()
	for _, v := range views {
		if _, err := s.DB().Exec(`
			INSERT INTO page_views (visitor_id, path, entry_id, created_at, agent_class, source_class, referrer_host, utm_source)
			VALUES (?, ?, 0, ?, ?, ?, ?, ?)`,
			v.visitor, v.path, v.at.Unix(), v.agent, v.source, v.host, v.utm); err != nil {
			t.Fatal(err)
		}
	}
}

func markReturnedRaw(t *testing.T, s *Store, visitor string, at time.Time) {
	t.Helper()
	if _, err := s.DB().Exec(`INSERT INTO analytics_returned_visitors (visitor_id, seen_at) VALUES (?, ?)`, visitor, at.Unix()); err != nil {
		t.Fatal(err)
	}
}

// noonDaysAgo keeps test rows clear of day boundaries in any time zone.
func noonDaysAgo(n int) time.Time {
	d := startOfDay(time.Now(), time.Local).AddDate(0, 0, -n)
	return d.Add(12 * time.Hour)
}

// seedSweptStore records a day 20 days back plus one view today on a store
// with 7-day retention, then runs the retention sweep, so only the daily
// tables still know about the old day.
func seedSweptStore(t *testing.T) (*Store, time.Time) {
	t.Helper()
	s := freshStore(t, 7)
	old := noonDaysAgo(20)
	insertRaw(t, s,
		rawView{"a", "/entry/1/", "human", "search", "google.com", "", old},
		rawView{"a", "/entry/2/", "human", "internal", "", "", old},
		rawView{"b", "/entry/1/", "human", "social", "t.co", "", old},
		rawView{"c", "/entry/1/", "human", "direct", "", "newsletter", old},
		rawView{"g", "/entry/1/", "search", "direct", "", "", old},
	)
	markReturnedRaw(t, s, "a", old)
	insertRaw(t, s, rawView{"d", "/", "human", "direct", "", "", time.Now()})

	if err := s.CleanupNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	var raw int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM page_views`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw != 1 {
		t.Fatalf("raw rows after cleanup = %d, want 1", raw)
	}
	return s, old
}

func reportSince() time.Time { return time.Now().Add(-30 * 24 * time.Hour) }

// The tests below are the core promise of the daily tables: after the raw
// rows are swept, the per-day PV / UV and the inflow counts are still there.

func TestDailyViewsOutliveRawRetention(t *testing.T) {
	s, old := seedSweptStore(t)
	daily, err := s.DailyViews(context.Background(), reportSince())
	if err != nil {
		t.Fatal(err)
	}
	oldKey := dayKey(old, time.Local)
	for _, p := range daily {
		if p.Day != oldKey {
			continue
		}
		if p.Views != 4 || p.AllVisitors != 3 || p.Visitors != 1 || p.BotViews != 1 {
			t.Errorf("old day = %+v, want Views 4, AllVisitors 3, Visitors 1, BotViews 1", p)
		}
		return
	}
	t.Fatalf("day %s missing from %+v", oldKey, daily)
}

func TestSourcesOutliveRawRetention(t *testing.T) {
	s, _ := seedSweptStore(t)
	ctx := context.Background()
	sources, err := s.SourceBreakdown(ctx, reportSince())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, c := range sources {
		got[c.Class] = c.Views
	}
	want := map[string]int64{"search": 1, "social": 1, "referral": 0, "direct": 2, "internal": 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sources = %v, want %v", got, want)
	}

	refs, err := s.TopReferrers(ctx, reportSince(), 10)
	if err != nil {
		t.Fatal(err)
	}
	wantRefs := []SourceCount{{"google.com", "search", 1}, {"t.co", "social", 1}}
	if !reflect.DeepEqual(refs, wantRefs) {
		t.Errorf("referrers = %+v, want %+v", refs, wantRefs)
	}
	utms, err := s.TopUTMSources(ctx, reportSince(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if want := []SourceCount{{"newsletter", "direct", 1}}; !reflect.DeepEqual(utms, want) {
		t.Errorf("utm sources = %+v, want %+v", utms, want)
	}
}

func TestSummaryAndAgentsOutliveRawRetention(t *testing.T) {
	s, _ := seedSweptStore(t)
	ctx := context.Background()
	agents, err := s.AgentBreakdown(ctx, reportSince())
	if err != nil {
		t.Fatal(err)
	}
	want := []ClassCount{{"human", 5}, {"search", 1}, {"ai", 0}, {"feed", 0}, {"bot", 0}}
	if !reflect.DeepEqual(agents, want) {
		t.Errorf("agents = %+v, want %+v", agents, want)
	}

	sum, err := s.Summarise(ctx, reportSince())
	if err != nil {
		t.Fatal(err)
	}
	if sum.PageViews != 5 {
		t.Errorf("PageViews = %d, want 5 (4 rolled up + 1 raw)", sum.PageViews)
	}
	if !sum.VisitorsSince.After(sum.Since) {
		t.Errorf("VisitorsSince = %v, want clipped to retention", sum.VisitorsSince)
	}
}

func TestRollUpIsIdempotentAndLeavesTodayRaw(t *testing.T) {
	s := freshStore(t, 0)
	ctx := context.Background()
	insertRaw(t, s,
		rawView{"a", "/", "human", "direct", "", "", noonDaysAgo(2)},
		rawView{"b", "/", "human", "direct", "", "", noonDaysAgo(1)},
		rawView{"c", "/", "human", "direct", "", "", time.Now()},
	)
	for i := 0; i < 2; i++ {
		if err := s.RollUp(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var rows, pv int64
	if err := s.DB().QueryRow(`SELECT COUNT(*), COALESCE(SUM(pv), 0) FROM analytics_daily_totals`).Scan(&rows, &pv); err != nil {
		t.Fatal(err)
	}
	if rows != 2 || pv != 2 {
		t.Errorf("rolled totals rows/pv = %d/%d, want 2/2 (today stays raw)", rows, pv)
	}
	through, err := s.rolledThrough(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := dayKey(noonDaysAgo(1), time.Local); through != want {
		t.Errorf("rolled_through = %q, want %q", through, want)
	}
	sum, err := s.Summarise(ctx, time.Now().Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if sum.PageViews != 3 {
		t.Errorf("PageViews = %d, want 3", sum.PageViews)
	}
}

// TestOpenUpgradesPre0056File covers SB_ANALYTICS_DB files created before
// the classes existed: Open must add the columns and backfill the visitors
// whose cookie had already come back.
func TestOpenUpgradesPre0056File(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range append(pageViewsBaseDDL,
		`INSERT INTO page_views (visitor_id, path, entry_id, created_at) VALUES ('twice', '/', 0, 1), ('twice', '/', 0, 2), ('once', '/', 0, 3)`) {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()

	s, err := Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	var agent, source string
	if err := s.DB().QueryRow(`SELECT agent_class, source_class FROM page_views LIMIT 1`).Scan(&agent, &source); err != nil {
		t.Fatal(err)
	}
	if agent != "human" || source != "unknown" {
		t.Errorf("old row classes = %s/%s, want human/unknown", agent, source)
	}
	var returned string
	if err := s.DB().QueryRow(`SELECT group_concat(visitor_id) FROM analytics_returned_visitors`).Scan(&returned); err != nil {
		t.Fatal(err)
	}
	if returned != "twice" {
		t.Errorf("backfilled returned visitors = %q, want twice", returned)
	}
	for _, table := range []string{"analytics_daily", "analytics_daily_totals", "analytics_daily_referrers", "analytics_meta"} {
		if _, err := s.DB().Exec(`SELECT COUNT(*) FROM ` + table); err != nil {
			t.Errorf("table %s: %v", table, err)
		}
	}
}

// TestCleanupKeepsRowsWhileRollUpIsBusy covers a sweep that runs while
// another caller holds the rollup: RollUp returns at once, and the sweep
// must still not delete days the daily tables do not have yet.
func TestCleanupKeepsRowsWhileRollUpIsBusy(t *testing.T) {
	s := freshStore(t, 7)
	insertRaw(t, s, rawView{"a", "/entry/1/", "human", "direct", "", "", noonDaysAgo(20)})
	markReturnedRaw(t, s, "a", noonDaysAgo(20))

	s.rollUpMu.Lock()
	err := s.CleanupNow(context.Background())
	s.rollUpMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var raw, returned int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM page_views`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM analytics_returned_visitors`).Scan(&returned); err != nil {
		t.Fatal(err)
	}
	if raw != 1 || returned != 1 {
		t.Errorf("rows after busy sweep = %d raw / %d returned, want 1 / 1", raw, returned)
	}

	if err := s.CleanupNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM page_views`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw != 0 {
		t.Errorf("raw rows after the next sweep = %d, want 0", raw)
	}
}

func TestTopEntriesOutliveRawRetention(t *testing.T) {
	s := freshStore(t, 7)
	ctx := context.Background()
	old := noonDaysAgo(20)
	for _, v := range []string{"a", "b", "c"} {
		if _, err := s.DB().Exec(`
			INSERT INTO page_views (visitor_id, path, entry_id, created_at, agent_class)
			VALUES (?, '/entry/1/', 1, ?, 'human')`, v, old.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(`
		INSERT INTO page_views (visitor_id, path, entry_id, created_at, agent_class)
		VALUES ('g', '/entry/1/', 1, ?, 'search')`, old.Unix()); err != nil {
		t.Fatal(err)
	}
	_ = s.Record(ctx, View{VisitorID: "d", Path: "/entry/2/", EntryID: 2})
	_ = s.Record(ctx, View{VisitorID: "e", Path: "/entry/1/", EntryID: 1})
	if err := s.CleanupNow(ctx); err != nil {
		t.Fatal(err)
	}

	top, err := s.TopEntries(ctx, nil, reportSince(), 10, SortByViews)
	if err != nil {
		t.Fatal(err)
	}
	want := []EntryHit{{EntryID: 1, Views: 4}, {EntryID: 2, Views: 1}}
	if !reflect.DeepEqual(top, want) {
		t.Errorf("top = %+v, want %+v", top, want)
	}

	mainDB := freshMainDB(t)
	if _, err := mainDB.Exec(`INSERT INTO entries (id, likes_count) VALUES (1, 0), (2, 9)`); err != nil {
		t.Fatal(err)
	}
	byLikes, err := s.TopEntries(ctx, mainDB, reportSince(), 10, SortByLikes)
	if err != nil {
		t.Fatal(err)
	}
	want = []EntryHit{{EntryID: 2, Views: 1, Likes: 9}, {EntryID: 1, Views: 4}}
	if !reflect.DeepEqual(byLikes, want) {
		t.Errorf("top by likes = %+v, want %+v", byLikes, want)
	}
}
