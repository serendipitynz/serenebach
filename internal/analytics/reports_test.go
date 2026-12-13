package analytics

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func insertEntryView(t *testing.T, s *Store, entryID int64, v rawView) {
	t.Helper()
	if _, err := s.DB().Exec(`
		INSERT INTO page_views (visitor_id, path, entry_id, created_at, agent_class, source_class, referrer_host, utm_source)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		v.visitor, v.path, entryID, v.at.Unix(), v.agent, v.source, v.host, v.utm); err != nil {
		t.Fatal(err)
	}
}

func daysSince(n int) time.Time { return time.Now().Add(-time.Duration(n) * 24 * time.Hour) }

func TestDailySeriesFillsEveryDay(t *testing.T) {
	s := freshStore(t, 0)
	insertRaw(t, s,
		rawView{"a", "/", "human", "direct", "", "", noonDaysAgo(5)},
		rawView{"a", "/", "human", "direct", "", "", noonDaysAgo(1)},
	)
	got, err := s.DailySeries(context.Background(), daysSince(7))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 8 {
		t.Fatalf("points = %d, want 8 (7 days back through today)", len(got))
	}
	views := make([]int64, 0, len(got))
	for _, p := range got {
		views = append(views, p.Views)
	}
	if want := []int64{0, 0, 1, 0, 0, 0, 1, 0}; !reflect.DeepEqual(views, want) {
		t.Errorf("views = %v, want %v", views, want)
	}
	if got[7].Day != dayKey(time.Now(), time.Local) {
		t.Errorf("last day = %s, want today", got[7].Day)
	}
}

// TestComparePeriodsReadsRolledUpPreviousPeriod: the previous period is
// usually past the raw retention, so its totals must come from the daily
// tables.
func TestComparePeriodsReadsRolledUpPreviousPeriod(t *testing.T) {
	s := freshStore(t, 7)
	insertRaw(t, s,
		// previous period (days 15..8 back for a 7-day window)
		rawView{"a", "/", "human", "direct", "", "", noonDaysAgo(12)},
		rawView{"a", "/x/", "human", "direct", "", "", noonDaysAgo(12)},
		rawView{"b", "/", "human", "direct", "", "", noonDaysAgo(10)},
		rawView{"g", "/", "search", "direct", "", "", noonDaysAgo(10)},
		// current period
		rawView{"c", "/", "human", "direct", "", "", noonDaysAgo(3)},
	)
	markReturnedRaw(t, s, "a", noonDaysAgo(12))
	markReturnedRaw(t, s, "b", noonDaysAgo(10))
	if err := s.CleanupNow(context.Background()); err != nil {
		t.Fatal(err)
	}

	got, err := s.ComparePeriods(context.Background(), daysSince(7))
	if err != nil {
		t.Fatal(err)
	}
	if got.Current.Days != 8 || got.Previous.Days != 8 {
		t.Fatalf("days = %d / %d, want 8 / 8", got.Current.Days, got.Previous.Days)
	}
	if got.Previous.PageViews != 3 || got.Current.PageViews != 1 {
		t.Errorf("page views = prev %d / cur %d, want 3 / 1", got.Previous.PageViews, got.Current.PageViews)
	}
	if want := 2.0 / 8; got.Previous.DailyVisitors != want {
		t.Errorf("previous daily visitors = %v, want %v", got.Previous.DailyVisitors, want)
	}
	if got.Previous.LastDay != dayKey(startOfDay(daysSince(7), time.Local).AddDate(0, 0, -1), time.Local) {
		t.Errorf("previous period ends %s, want the day before the window", got.Previous.LastDay)
	}
}

func seedEntryViews(t *testing.T) *Store {
	t.Helper()
	s := freshStore(t, 7)
	old := noonDaysAgo(20)
	insertEntryView(t, s, 1, rawView{"a", "/entry/1/", "human", "search", "google.com", "", old})
	insertEntryView(t, s, 1, rawView{"b", "/entry/slug/", "human", "social", "t.co", "", old})
	insertEntryView(t, s, 1, rawView{"g", "/entry/1/", "search", "direct", "", "", old})
	insertEntryView(t, s, 2, rawView{"a", "/entry/2/", "human", "direct", "", "", old})
	recent := noonDaysAgo(2)
	insertEntryView(t, s, 1, rawView{"c", "/entry/1/", "human", "referral", "example.org", "", recent})
	insertEntryView(t, s, 1, rawView{"d", "/entry/1/", "human", "social", "", "mastodon", recent})
	insertEntryView(t, s, 2, rawView{"e", "/entry/2/", "human", "referral", "example.org", "", recent})
	// The sweep rolls every finished day up and drops the day 20 back; the
	// recent day stays in the raw rows too, inside the 7-day retention.
	if err := s.CleanupNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	insertEntryView(t, s, 1, rawView{"f", "/entry/1/", "human", "direct", "", "", time.Now()})
	return s
}

func TestEntryDailyViewsCombinesRolledAndRaw(t *testing.T) {
	s := seedEntryViews(t)
	got, err := s.EntryDailyViews(context.Background(), 1, daysSince(30))
	if err != nil {
		t.Fatal(err)
	}
	byDay := map[string]int64{}
	var total int64
	for _, p := range got {
		byDay[p.Day] = p.Views
		total += p.Views
	}
	if len(got) != 31 {
		t.Errorf("points = %d, want 31", len(got))
	}
	if n := byDay[dayKey(noonDaysAgo(20), time.Local)]; n != 2 {
		t.Errorf("rolled-up day = %d, want 2 (two paths, crawler excluded)", n)
	}
	if n := byDay[dayKey(noonDaysAgo(2), time.Local)]; n != 2 {
		t.Errorf("rolled-up recent day = %d, want 2", n)
	}
	if n := byDay[dayKey(time.Now(), time.Local)]; n != 1 {
		t.Errorf("today (raw) = %d, want 1", n)
	}
	if total != 5 {
		t.Errorf("total = %d, want 5", total)
	}
}

func TestEntrySourceBreakdown(t *testing.T) {
	s := seedEntryViews(t)
	got, err := s.EntrySourceBreakdown(context.Background(), 1, daysSince(30))
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, c := range got {
		counts[c.Class] = c.Views
	}
	want := map[string]int64{"search": 1, "social": 2, "referral": 1, "direct": 1, "internal": 0}
	if !reflect.DeepEqual(counts, want) {
		t.Errorf("breakdown = %v, want %v", counts, want)
	}
}

func TestEntrySourceValuesReadRetainedRowsOnly(t *testing.T) {
	s := seedEntryViews(t)
	since := daysSince(30)
	got, err := s.EntrySourceValues(context.Background(), 1, since, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Since.After(since) {
		t.Errorf("Since = %v, want it clipped to the 7-day retention", got.Since)
	}
	if want := []SourceCount{{Name: "example.org", Class: "referral", Views: 1}}; !reflect.DeepEqual(got.Referrers, want) {
		t.Errorf("referrers = %v, want %v", got.Referrers, want)
	}
	if want := []SourceCount{{Name: "mastodon", Class: "social", Views: 1}}; !reflect.DeepEqual(got.UTMSources, want) {
		t.Errorf("utm sources = %v, want %v", got.UTMSources, want)
	}
}
