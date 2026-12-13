package analytics

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type beaconRow struct {
	visitor, path, agent, source, host, utm string
}

func beaconRows(t *testing.T, s *Store) []beaconRow {
	t.Helper()
	rows, err := s.DB().Query(`SELECT visitor_id, path, agent_class, source_class, referrer_host, utm_source FROM page_views ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []beaconRow
	for rows.Next() {
		var r beaconRow
		if err := rows.Scan(&r.visitor, &r.path, &r.agent, &r.source, &r.host, &r.utm); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func beaconRequest(page, referrer string) *http.Request {
	form := url.Values{"u": {page}, "r": {referrer}}
	req := httptest.NewRequest(http.MethodPost, "/analytics/beacon", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	return req
}

func beaconHandler(s *Store) http.Handler {
	return s.Middleware(http.HandlerFunc(s.ServeBeacon))
}

func TestBeaconRecordsPageWithSourceFromPayload(t *testing.T) {
	s := freshStore(t, 0).WithSitePathPrefixes([]string{"/blog/"})
	w := httptest.NewRecorder()
	beaconHandler(s).ServeHTTP(w, beaconRequest(
		"http://example.com/blog/entry/3/index.html?utm_source=Newsletter#c1",
		"https://www.google.co.jp/search?q=secret"))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w.Code)
	}
	rows := beaconRows(t, s)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	got := rows[0]
	want := beaconRow{path: "/entry/3/", agent: "human", source: "search", host: "google.co.jp", utm: "newsletter"}
	want.visitor = got.visitor
	if got != want {
		t.Errorf("row = %+v, want %+v", got, want)
	}
	if !validVisitorID(got.visitor) {
		t.Errorf("visitor id %q is not a minted id", got.visitor)
	}
	var entryID int64
	if err := s.DB().QueryRow(`SELECT entry_id FROM page_views`).Scan(&entryID); err != nil {
		t.Fatal(err)
	}
	if entryID != 3 {
		t.Errorf("entry_id = %d, want 3", entryID)
	}
}

// TestBeaconReusesVisitorCookie shows the beacon and the middleware agree
// on who the visitor is, which is what makes a second static page count
// the visitor as returned.
func TestBeaconReusesVisitorCookie(t *testing.T) {
	s := freshStore(t, 0)
	h := beaconHandler(s)

	first := httptest.NewRecorder()
	h.ServeHTTP(first, beaconRequest("http://example.com/", ""))
	cookies := first.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != visitorCookieName {
		t.Fatalf("first beacon set cookies %v, want %s", cookies, visitorCookieName)
	}

	second := beaconRequest("http://example.com/about/", "http://example.com/")
	second.AddCookie(cookies[0])
	h.ServeHTTP(httptest.NewRecorder(), second)

	rows := beaconRows(t, s)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	for _, r := range rows {
		if r.visitor != cookies[0].Value {
			t.Errorf("row %s visitor = %q, want the cookie %q", r.path, r.visitor, cookies[0].Value)
		}
	}
	if rows[1].source != string(SourceInternal) {
		t.Errorf("second page source = %q, want internal", rows[1].source)
	}
	var returned int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM analytics_returned_visitors`).Scan(&returned); err != nil {
		t.Fatal(err)
	}
	if returned != 1 {
		t.Errorf("returned visitors = %d, want 1", returned)
	}
}

func TestBeaconRefusesPathsTheMiddlewareNeverRecords(t *testing.T) {
	for _, page := range []string{
		"http://example.com/admin/entries",
		"http://example.com/style.css",
		"relative/path",
		"http://example.com/" + strings.Repeat("a", maxPathLen),
		"http://example.com/a%00b",
		"",
	} {
		s := freshStore(t, 0)
		w := httptest.NewRecorder()
		beaconHandler(s).ServeHTTP(w, beaconRequest(page, ""))
		if w.Code != http.StatusNoContent {
			t.Errorf("%q: status = %d, want 204", page, w.Code)
		}
		if n := countViews(t, s); n != 0 {
			t.Errorf("%q: recorded %d views, want 0", page, n)
		}
	}
}

func TestBeaconHonoursRequestExclusion(t *testing.T) {
	s := freshStore(t, 0).WithRequestExclusion(func(*http.Request) bool { return true })
	beaconHandler(s).ServeHTTP(httptest.NewRecorder(), beaconRequest("http://example.com/", ""))
	if n := countViews(t, s); n != 0 {
		t.Errorf("recorded %d views for an excluded request, want 0", n)
	}
}

func TestBeaconRejectsOversizedBody(t *testing.T) {
	s := freshStore(t, 0)
	req := beaconRequest("http://example.com/"+strings.Repeat("a", beaconMaxBytes), "")
	w := httptest.NewRecorder()
	beaconHandler(s).ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
	if n := countViews(t, s); n != 0 {
		t.Errorf("recorded %d views, want 0", n)
	}
}

func TestBeaconPagePathStripsSitePrefix(t *testing.T) {
	s := (&Store{}).WithSitePathPrefixes([]string{"", "/", "/sb4", "/blog/"})
	cases := map[string]string{
		"/sb4":                   "/",
		"/sb4/":                  "/",
		"/sb4/entry/1/":          "/entry/1/",
		"/blog/index.html":       "/",
		"/sb4x/entry/1/":         "/sb4x/entry/1/",
		"/entry/1/":              "/entry/1/",
		"/category/2/index.html": "/category/2/",
	}
	for in, want := range cases {
		got, ok := s.beaconPagePath(in)
		if !ok || got != want {
			t.Errorf("beaconPagePath(%q) = %q, %v; want %q, true", in, got, ok, want)
		}
	}
}
