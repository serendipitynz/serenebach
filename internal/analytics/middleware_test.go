package analytics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func countViews(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM page_views`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMiddlewareRecordsOnlyHTMLOK(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		contentType string
		write       bool
		want        int
	}{
		{"html 200", http.StatusOK, "text/html; charset=utf-8", true, 1},
		{"html 404", http.StatusNotFound, "text/html; charset=utf-8", true, 0},
		{"html 304", http.StatusNotModified, "text/html; charset=utf-8", false, 0},
		{"redirect", http.StatusMovedPermanently, "text/html; charset=utf-8", false, 0},
		{"image", http.StatusOK, "image/png", true, 0},
		{"rss feed", http.StatusOK, "application/rss+xml; charset=utf-8", true, 0},
		{"plain text", http.StatusOK, "text/plain; charset=utf-8", true, 0},
		{"empty body", 0, "", false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := freshStore(t, 0)
			h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if c.contentType != "" {
					w.Header().Set("Content-Type", c.contentType)
				}
				if c.status != 0 {
					w.WriteHeader(c.status)
				}
				if c.write {
					_, _ = w.Write([]byte("body"))
				}
			}))
			req := httptest.NewRequest(http.MethodGet, "/some/path", nil)
			req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
			h.ServeHTTP(httptest.NewRecorder(), req)
			if got := countViews(t, s); got != c.want {
				t.Errorf("page_views = %d, want %d", got, c.want)
			}
		})
	}
}

func TestMiddlewareHonoursRequestExclusion(t *testing.T) {
	s := freshStore(t, 0).WithRequestExclusion(func(r *http.Request) bool {
		return r.Header.Get("X-Test-Excluded") == "1"
	})
	h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<p>hi</p>"))
	}))

	excluded := httptest.NewRequest(http.MethodGet, "/", nil)
	excluded.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	excluded.Header.Set("X-Test-Excluded", "1")
	h.ServeHTTP(httptest.NewRecorder(), excluded)
	if got := countViews(t, s); got != 0 {
		t.Fatalf("excluded request recorded: page_views = %d", got)
	}

	plain := httptest.NewRequest(http.MethodGet, "/", nil)
	plain.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	h.ServeHTTP(httptest.NewRecorder(), plain)
	if got := countViews(t, s); got != 1 {
		t.Errorf("page_views = %d, want 1", got)
	}
}

func TestMiddlewareRecordsAfterClientDisconnect(t *testing.T) {
	s := freshStore(t, 0)
	ctx, cancel := context.WithCancel(context.Background())
	h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<p>hi</p>"))
		cancel()
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got := countViews(t, s); got != 1 {
		t.Errorf("page_views = %d, want 1", got)
	}
}

func htmlHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<p>hi</p>"))
	})
}

// TestMiddlewareCookielessClientDoesNotInflateUV covers a crawler that
// never keeps the cookie: every request mints a new visitor id, and none of
// them may count as a unique visitor.
func TestMiddlewareCookielessClientDoesNotInflateUV(t *testing.T) {
	s := freshStore(t, 0)
	h := s.Middleware(htmlHandler())
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, "/entry/1/", nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (pretends to be a browser)")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	sum, err := s.Summarise(context.Background(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if sum.PageViews != 5 || sum.AllVisitors != 5 {
		t.Errorf("PageViews/AllVisitors = %d/%d, want 5/5", sum.PageViews, sum.AllVisitors)
	}
	if sum.UniqueVisitors != 0 {
		t.Errorf("UniqueVisitors = %d, want 0", sum.UniqueVisitors)
	}
}

// TestMiddlewareCountsOnePageReaderViaAssetRequest covers a reader who
// opens one page and leaves: the stylesheet request carries the cookie
// back, which is enough to count them.
func TestMiddlewareCountsOnePageReaderViaAssetRequest(t *testing.T) {
	s := freshStore(t, 0)
	h := s.Middleware(htmlHandler())

	page := httptest.NewRequest(http.MethodGet, "/entry/1/", nil)
	page.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, page)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != visitorCookieName {
		t.Fatalf("visitor cookie not set: %v", cookies)
	}

	css := httptest.NewRequest(http.MethodGet, "/style.css", nil)
	css.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	css.AddCookie(cookies[0])
	cssRec := httptest.NewRecorder()
	h.ServeHTTP(cssRec, css)
	if len(cssRec.Result().Cookies()) != 0 {
		t.Error("a returned cookie must not be minted again")
	}

	sum, err := s.Summarise(context.Background(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if sum.PageViews != 1 || sum.UniqueVisitors != 1 {
		t.Errorf("PageViews/UniqueVisitors = %d/%d, want 1/1", sum.PageViews, sum.UniqueVisitors)
	}
}

func TestMiddlewareReplacesMalformedVisitorCookie(t *testing.T) {
	s := freshStore(t, 0)
	h := s.Middleware(htmlHandler())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (reader)")
	req.AddCookie(&http.Cookie{Name: visitorCookieName, Value: "'; DROP TABLE page_views; --"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var stored string
	if err := s.DB().QueryRow(`SELECT visitor_id FROM page_views`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !validVisitorID(stored) {
		t.Errorf("stored visitor_id %q is not a minted id", stored)
	}
	var returned int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM analytics_returned_visitors`).Scan(&returned); err != nil {
		t.Fatal(err)
	}
	if returned != 0 {
		t.Errorf("malformed cookie marked as returned: %d rows", returned)
	}
}

func TestMiddlewareRecordsClassAndSource(t *testing.T) {
	s := freshStore(t, 0).WithSiteHosts([]string{"blog.example.jp"})
	h := s.Middleware(htmlHandler())
	req := httptest.NewRequest(http.MethodGet, "/?utm_source=newsletter", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; ClaudeBot/1.0)")
	req.Header.Set("Referer", "https://bsky.app/profile/x/post/y")
	h.ServeHTTP(httptest.NewRecorder(), req)

	var agent, source, host, utm string
	if err := s.DB().QueryRow(`SELECT agent_class, source_class, referrer_host, utm_source FROM page_views`).
		Scan(&agent, &source, &host, &utm); err != nil {
		t.Fatal(err)
	}
	if agent != "ai" || source != "social" || host != "bsky.app" || utm != "newsletter" {
		t.Errorf("row = %s/%s/%s/%s, want ai/social/bsky.app/newsletter", agent, source, host, utm)
	}
}
