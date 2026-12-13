package app_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/serendipitynz/serenebach/internal/analytics"
	"github.com/serendipitynz/serenebach/internal/app"
	"github.com/serendipitynz/serenebach/internal/config"
	"github.com/serendipitynz/serenebach/internal/rebuild"
)

func addBeaconTagToActiveTemplate(t *testing.T, a *app.App) {
	t.Helper()
	if _, err := a.DB.Exec(
		`UPDATE templates SET main_body = main_body || '\n<footer>{analytics_beacon}</footer>' WHERE is_active = 1`); err != nil {
		t.Fatalf("update template: %v", err)
	}
}

func postBeacon(t *testing.T, a *app.App, endpoint, page, origin string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"u": {page}, "r": {""}}
	req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	return w
}

func pageViewCount(t *testing.T, a *app.App, path string) int {
	t.Helper()
	var n int
	if err := a.DB.QueryRow(`SELECT COUNT(*) FROM page_views WHERE path = ?`, path).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestAnalyticsBeaconRecordsStaticView follows a statically served page end
// to end: the rebuilt HTML names the endpoint, and posting to it the way the
// script does records the page.
func TestAnalyticsBeaconRecordsStaticView(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	addBeaconTagToActiveTemplate(t, a)

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: app.DefaultWID, AnalyticsBeacon: true}); err != nil {
		t.Fatalf("Build: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(out, "entry", "1", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "/" + analytics.BeaconPath
	if !strings.Contains(string(body), `navigator.sendBeacon("`+endpoint+`"`) {
		t.Fatalf("static entry page does not post to %s:\n%s", endpoint, body)
	}

	if w := postBeacon(t, a, endpoint, "http://example.com/entry/1/", testPublicOrigin); w.Code != http.StatusNoContent {
		t.Fatalf("beacon status = %d, want 204", w.Code)
	}
	if n := pageViewCount(t, a, "/entry/1/"); n != 1 {
		t.Errorf("page_views for /entry/1/ = %d, want 1", n)
	}
}

func TestAnalyticsBeaconRejectsCrossOrigin(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	for _, origin := range []string{"https://evil.example", ""} {
		w := postBeacon(t, a, "/"+analytics.BeaconPath, "http://example.com/entry/1/", origin)
		if w.Code != http.StatusForbidden {
			t.Errorf("Origin %q: status = %d, want 403", origin, w.Code)
		}
	}
	if n := pageViewCount(t, a, "/entry/1/"); n != 0 {
		t.Errorf("rejected beacons recorded %d views, want 0", n)
	}
}

// TestAnalyticsBeaconTagDoesNotDoubleCountDynamicView: a dynamic render
// leaves the tag empty, so the middleware's row is the only one.
func TestAnalyticsBeaconTagDoesNotDoubleCountDynamicView(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	addBeaconTagToActiveTemplate(t, a)

	req := httptest.NewRequest(http.MethodGet, "/entry/1/", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if strings.Contains(w.Body.String(), "sendBeacon") || strings.Contains(w.Body.String(), "{analytics_beacon}") {
		t.Errorf("dynamic page carries the beacon script or the raw tag")
	}
	if n := pageViewCount(t, a, "/entry/1/"); n != 1 {
		t.Errorf("page_views for /entry/1/ = %d, want 1", n)
	}
}

func TestAnalyticsBeaconNotMountedWhenDisabled(t *testing.T) {
	t.Parallel()
	a := newTestAppWith(t, func(c *config.Config) { c.AnalyticsDisabled = true })

	w := postBeacon(t, a, "/"+analytics.BeaconPath, "http://example.com/", testPublicOrigin)
	if w.Code == http.StatusNoContent {
		t.Errorf("beacon answered 204 with analytics disabled")
	}
}
