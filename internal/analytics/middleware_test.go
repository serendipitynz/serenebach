package analytics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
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
