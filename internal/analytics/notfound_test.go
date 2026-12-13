package analytics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestMiddlewareCountsNotFound(t *testing.T) {
	s := freshStore(t, 0).WithRequestExclusion(func(r *http.Request) bool {
		return r.Header.Get("X-Test-Excluded") == "1"
	})
	h := s.Middleware(http.NotFoundHandler())
	send := func(method, target, ua string, excluded bool) {
		t.Helper()
		req := httptest.NewRequest(method, target, nil)
		req.Header.Set("User-Agent", ua)
		if excluded {
			req.Header.Set("X-Test-Excluded", "1")
		}
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	const reader = "Mozilla/5.0 (reader)"
	send(http.MethodGet, "/old.html", reader, false)
	send(http.MethodGet, "/old.html", reader, false)
	send(http.MethodGet, "/old.html", "Mozilla/5.0 (compatible; Googlebot/2.1)", false)
	send(http.MethodGet, "/wp-login.php", "curl/8.0", false)
	send(http.MethodPost, "/old.html", reader, false)
	send(http.MethodGet, "/admin/missing", reader, false)
	send(http.MethodGet, "/old.html", reader, true)
	send(http.MethodGet, "/bad%00path", reader, false)

	got, err := s.NotFoundPaths(context.Background(), daysSince(1), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Paths) != 2 {
		t.Fatalf("paths = %+v, want /old.html and /wp-login.php", got.Paths)
	}
	if p := got.Paths[0]; p.Path != "/old.html" || p.ReaderHits != 2 || p.OtherHits != 1 {
		t.Errorf("first = %+v, want /old.html with 2 reader and 1 other hit", p)
	}
	if p := got.Paths[1]; p.Path != "/wp-login.php" || p.ReaderHits != 0 || p.OtherHits != 1 {
		t.Errorf("second = %+v, want /wp-login.php with 1 other hit", p)
	}
	if got.Paths[0].LastSeen.IsZero() {
		t.Error("last seen not set")
	}
	if n := countViews(t, s); n != 0 {
		t.Errorf("page_views = %d, want 0: a 404 is not a page view", n)
	}
}

func insertNotFound(t *testing.T, s *Store, at time.Time, path string, agent AgentClass, hits int) {
	t.Helper()
	if _, err := s.DB().Exec(`
		INSERT INTO analytics_not_found (day, path, agent_class, hits, last_seen) VALUES (?, ?, ?, ?, ?)`,
		dayKey(at, s.location()), path, string(agent), hits, at.Unix()); err != nil {
		t.Fatal(err)
	}
}

func TestNotFoundPathsOrderAndRetention(t *testing.T) {
	s := freshStore(t, 30)
	ctx := context.Background()
	insertNotFound(t, s, noonDaysAgo(40), "/gone", AgentHuman, 9)
	insertNotFound(t, s, noonDaysAgo(3), "/probe", AgentBot, 50)
	insertNotFound(t, s, noonDaysAgo(3), "/probe", AgentHuman, 1)
	insertNotFound(t, s, noonDaysAgo(2), "/dead-link", AgentHuman, 2)
	insertNotFound(t, s, noonDaysAgo(1), "/dead-link", AgentHuman, 1)
	insertNotFound(t, s, noonDaysAgo(1), "/scan", AgentSearch, 5)

	got, err := s.NotFoundPaths(ctx, daysSince(90), 10)
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0, len(got.Paths))
	for _, p := range got.Paths {
		paths = append(paths, p.Path)
	}
	if want := []string{"/dead-link", "/probe", "/scan"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("paths = %v, want %v (readers first, past retention left out)", paths, want)
	}
	if want := dayKey(time.Now().Add(-30*24*time.Hour), s.location()); dayKey(got.Since, s.location()) != want {
		t.Errorf("since = %v, want the retention's first day %s", got.Since, want)
	}

	if err := s.CleanupNow(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM analytics_not_found WHERE path = '/gone'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("rows past retention left after sweep: %d", n)
	}
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM analytics_not_found`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 5 {
		t.Errorf("rows kept = %d, want 5", n)
	}
}

func TestRecordNotFoundAddsUpADay(t *testing.T) {
	s := freshStore(t, 0)
	ctx := context.Background()
	for range 3 {
		if err := s.RecordNotFound(ctx, "/x", ""); err != nil {
			t.Fatal(err)
		}
	}
	var rows, hits int
	if err := s.DB().QueryRow(`SELECT COUNT(*), SUM(hits) FROM analytics_not_found`).Scan(&rows, &hits); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || hits != 3 {
		t.Errorf("rows = %d, hits = %d; want one row with 3 hits", rows, hits)
	}
}
