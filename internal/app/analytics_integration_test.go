package app_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendipitynz/serenebach/internal/analytics"
)

func TestAnalyticsRecordsPublicGET(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	req.RemoteAddr = "10.0.0.1:1"
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)

	var n int
	if err := a.DB.QueryRow(`SELECT COUNT(*) FROM page_views WHERE path = '/'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("page_views count for / = %d, want 1", n)
	}
}

func TestAnalyticsExtractsEntryID(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	req := httptest.NewRequest("GET", "/entry/1/", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	req.RemoteAddr = "10.0.0.1:1"
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)

	var entryID int64
	if err := a.DB.QueryRow(`SELECT entry_id FROM page_views WHERE path = '/entry/1/'`).Scan(&entryID); err != nil {
		t.Fatal(err)
	}
	if entryID != 1 {
		t.Errorf("entry_id = %d, want 1", entryID)
	}
}

// TestAnalyticsSkipsNonPageResponses covers public URLs that are not pages
// a reader opened: an uploaded image, a feed, and a 404.
func TestAnalyticsSkipsNonPageResponses(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	if err := os.MkdirAll(a.Config.ImageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.Config.ImageDir, "photo.png"), []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/img/photo.png", "/rss.xml", "/no-such-page"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
		req.RemoteAddr = "10.0.0.1:1"
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		if path == "/img/photo.png" && w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, w.Code)
		}
	}

	var n int
	if err := a.DB.QueryRow(`SELECT COUNT(*) FROM page_views`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("non-page responses recorded %d pageviews, want 0", n)
	}
}

func TestAnalyticsSkipsLoggedInUser(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	cookie := login(t, a.Handler(), "admin", "changeme")
	w := authedGET(t, a.Handler(), "/entry/1/", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	// login() itself fetches "/" anonymously for a CSRF token, so only the
	// entry view made under the session is asserted on.
	var n int
	if err := a.DB.QueryRow(`SELECT COUNT(*) FROM page_views WHERE path = '/entry/1/'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("logged-in view recorded %d pageviews, want 0", n)
	}
}

func TestAnalyticsSkipsAdmin(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	req := httptest.NewRequest("GET", "/admin/login", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)

	var n int
	if err := a.DB.QueryRow(
		`SELECT COUNT(*) FROM page_views WHERE path LIKE '/admin/%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("admin paths should not be tracked; got %d", n)
	}
}

// TestAnalyticsRecordsBotUAWithClass checks that a crawler is kept under
// its class instead of being dropped, and stays out of the reader numbers.
func TestAnalyticsRecordsBotUAWithClass(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)

	var class string
	if err := a.DB.QueryRow(`SELECT agent_class FROM page_views`).Scan(&class); err != nil {
		t.Fatal(err)
	}
	if class != "search" {
		t.Errorf("agent_class = %q, want search", class)
	}
	sum, err := a.Analytics.Summarise(context.Background(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if sum.PageViews != 0 {
		t.Errorf("reader PageViews = %d, want 0", sum.PageViews)
	}
}

// TestAnalyticsRecordsReferrerHostOnly checks that an external referrer is
// cut down to its host and classified, and a same-site one is not stored.
func TestAnalyticsRecordsReferrerHostOnly(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	for _, ref := range []string{
		"https://www.google.co.jp/search?q=secret+words",
		"http://example.com/entry/2/",
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
		req.Header.Set("Referer", ref)
		a.Handler().ServeHTTP(httptest.NewRecorder(), req)
	}

	rows, err := a.DB.Query(`SELECT source_class, referrer_host FROM page_views ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var class, host string
		if err := rows.Scan(&class, &host); err != nil {
			t.Fatal(err)
		}
		got = append(got, class+" "+host)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []string{"search google.co.jp", "internal "}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

func TestAnalyticsSkipsPOSTs(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	req := httptest.NewRequest("POST", "/entry/1/like", nil)
	req.Header.Set("Origin", testPublicOrigin)
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	req.RemoteAddr = "10.0.0.1:1"
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)

	var n int
	if err := a.DB.QueryRow(`SELECT COUNT(*) FROM page_views`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("POST requests should not record a pageview; got %d", n)
	}
}

func TestAnalyticsSetsVisitorCookie(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)

	found := false
	for _, c := range w.Result().Cookies() {
		if c.Name == "sb_visitor_id" && c.Value != "" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("sb_visitor_id cookie should be set on first visit")
	}
}

func TestAnalyticsSameVisitorReused(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	// first request: cookie is minted
	req1 := httptest.NewRequest("GET", "/", nil)
	req1.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	req1.RemoteAddr = "10.0.0.1:1"
	w1 := httptest.NewRecorder()
	a.Handler().ServeHTTP(w1, req1)

	var cookie *http.Cookie
	for _, c := range w1.Result().Cookies() {
		if c.Name == "sb_visitor_id" {
			cookie = c
			break
		}
	}
	if cookie == nil {
		t.Fatal("visitor cookie not minted")
	}

	// second request: replays the cookie, hits different path
	req2 := httptest.NewRequest("GET", "/entry/1/", nil)
	req2.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	req2.AddCookie(cookie)
	req2.RemoteAddr = "10.0.0.1:1"
	w2 := httptest.NewRecorder()
	a.Handler().ServeHTTP(w2, req2)

	// Both views should be attributed to the same visitor_id.
	var uniques int
	if err := a.DB.QueryRow(
		`SELECT COUNT(DISTINCT visitor_id) FROM page_views`).Scan(&uniques); err != nil {
		t.Fatal(err)
	}
	if uniques != 1 {
		t.Errorf("distinct visitors = %d, want 1 (same cookie across two GETs)", uniques)
	}
}

func TestAnalyticsAttributesSlugEntryViews(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	// Give entry 1 a slug so it can be reached via /entry/<slug>/
	if _, err := a.DB.ExecContext(context.Background(),
		`UPDATE entries SET slug = 'my-slug' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/entry/my-slug/", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	req.RemoteAddr = "10.0.0.1:1"
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	var entryID int64
	if err := a.Analytics.DB().QueryRow(
		`SELECT entry_id FROM page_views WHERE path = '/entry/my-slug/'`).Scan(&entryID); err != nil {
		t.Fatal(err)
	}
	if entryID != 1 {
		t.Errorf("entry_id = %d, want 1", entryID)
	}
}

func TestAdminAnalyticsDashboardRenders(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	// seed a couple of pageviews so the dashboard has content
	if err := a.Analytics.Record(context.Background(), analytics.View{VisitorID: "v1", Path: "/entry/1/", EntryID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := a.Analytics.Record(context.Background(), analytics.View{VisitorID: "v2", Path: "/entry/1/", EntryID: 1}); err != nil {
		t.Fatal(err)
	}

	cookie := login(t, a.Handler(), "admin", "changeme")
	w := authedGET(t, a.Handler(), "/admin/analytics", cookie)
	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		"アクセス解析",
		"ページビュー",
		"ユニーク訪問者",
		"人気記事",
		"アクセス元の内訳",
		"検索エンジン",
		"流入元",
		"参照元のホスト",
		"bot の PV",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
}

// TestAnalyticsSchemaMatchesSeparateFile guards the two copies of the
// analytics DDL: goose migrations for the main DB, Store.ensureSchema for an
// SB_ANALYTICS_DB file.
func TestAnalyticsSchemaMatchesSeparateFile(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	sep, err := analytics.Open(filepath.Join(t.TempDir(), "analytics.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sep.Close() })

	describe := func(db interface {
		Query(string, ...any) (*sql.Rows, error)
	}) string {
		rows, err := db.Query(`
			SELECT m.name, p.name, p.type, p."notnull", COALESCE(p.dflt_value, ''), p.pk
			FROM sqlite_master m, pragma_table_info(m.name) p
			WHERE m.type = 'table' AND (m.name = 'page_views' OR m.name LIKE 'analytics\_%' ESCAPE '\')
			ORDER BY m.name, p.name`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var table, col, typ, dflt string
			var notnull, pk int
			if err := rows.Scan(&table, &col, &typ, &notnull, &dflt, &pk); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "%s.%s %s nn=%d d=%s pk=%d\n", table, col, typ, notnull, dflt, pk)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		idx, err := db.Query(`
			SELECT name FROM sqlite_master
			WHERE type = 'index' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'
			  AND (tbl_name = 'page_views' OR tbl_name LIKE 'analytics\_%' ESCAPE '\')
			ORDER BY name`)
		if err != nil {
			t.Fatal(err)
		}
		defer idx.Close()
		for idx.Next() {
			var name string
			if err := idx.Scan(&name); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "index %s\n", name)
		}
		if err := idx.Err(); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	main, file := describe(a.Analytics.DB()), describe(sep.DB())
	if !strings.Contains(main, "analytics_daily.returned_uv") || !strings.Contains(main, "index idx_analytics_daily_entry") {
		t.Fatalf("schema description is missing the 0056 objects:\n%s", main)
	}
	if main != file {
		t.Errorf("schema differs\nmigrations:\n%s\nensureSchema:\n%s", main, file)
	}
}

func TestAdminAnalyticsShowsChartAndEntryDetail(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	ctx := context.Background()
	for _, v := range []analytics.View{
		{VisitorID: "v1", Path: "/entry/1/", EntryID: 1, Source: analytics.Source{Class: analytics.SourceReferral, ReferrerHost: "example.org"}},
		{VisitorID: "v2", Path: "/entry/1/", EntryID: 1, Source: analytics.Source{Class: analytics.SourceSocial, UTMSource: "mastodon"}},
	} {
		if err := a.Analytics.Record(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	cookie := login(t, a.Handler(), "admin", "changeme")

	w := authedGET(t, a.Handler(), "/admin/analytics?days=7", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard status = %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{`<svg viewBox="0 0 720 220"`, `class="line s1"`, `class="line s2"`, "前の期間", "/admin/analytics/entries/1?days=7"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}

	w = authedGET(t, a.Handler(), "/admin/analytics/entries/1?days=7", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("entry page status = %d", w.Code)
	}
	body = w.Body.String()
	for _, want := range []string{`class="line s1"`, "日別の PV", "流入元", "example.org", "mastodon"} {
		if !strings.Contains(body, want) {
			t.Errorf("entry page missing %q", want)
		}
	}
	if strings.Contains(body, `class="line s2"`) {
		t.Error("entry chart should carry PV only")
	}

	if w := authedGET(t, a.Handler(), "/admin/analytics/entries/abc", cookie); w.Code != http.StatusNotFound {
		t.Errorf("non-numeric id status = %d, want 404", w.Code)
	}
}

// TestAdminAnalyticsDailyTableKeepsCrawlerOnlyDays: the chart draws readers
// only, but a day with nothing but crawler views still belongs in the table.
func TestAdminAnalyticsDailyTableKeepsCrawlerOnlyDays(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	if err := a.Analytics.Record(context.Background(), analytics.View{VisitorID: "g1", Path: "/", Agent: analytics.AgentSearch}); err != nil {
		t.Fatal(err)
	}
	cookie := login(t, a.Handler(), "admin", "changeme")
	w := authedGET(t, a.Handler(), "/admin/analytics?days=7", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	body := w.Body.String()
	if strings.Contains(body, `class="line s1"`) {
		t.Error("chart drawn for a window with no reader views")
	}
	today := time.Now().Format("2006-01-02")
	// login() fetches "/" without a User-Agent, which is another bot view,
	// so only the reader columns are pinned.
	if !strings.Contains(body, "<td>"+today+"</td><td class=\"num\">0</td><td class=\"num\">0</td><td class=\"num\">") {
		t.Errorf("daily table does not list today's crawler-only row")
	}
}

// TestAnalyticsCountsNotFound covers a URL that is no page (answered by the
// public catch-all) and an entry route whose handler finds nothing.
func TestAnalyticsCountsNotFound(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	for _, path := range []string{"/no-such-page.html", "/entry/9999/"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", path, w.Code)
		}
	}
	cookie := login(t, a.Handler(), "admin", "changeme")
	if w := authedGET(t, a.Handler(), "/no-such-page.html", cookie); w.Code != http.StatusNotFound {
		t.Fatalf("logged-in status = %d, want 404", w.Code)
	}

	got, err := a.Analytics.NotFoundPaths(context.Background(), time.Now().Add(-time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	hits := map[string]int64{}
	for _, p := range got.Paths {
		hits[p.Path] = p.ReaderHits + p.OtherHits
	}
	if hits["/no-such-page.html"] != 1 || hits["/entry/9999/"] != 1 {
		t.Errorf("not-found hits = %v, want one each for /no-such-page.html and /entry/9999/ (the logged-in miss left out)", hits)
	}

	w := authedGET(t, a.Handler(), "/admin/analytics?days=7", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard status = %d", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, "<code>/no-such-page.html</code>") {
		t.Error("dashboard does not list the missed URL")
	}
}
