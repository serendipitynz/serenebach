// Package analytics records pageviews for the public side of a weblog and
// exposes the queries the admin dashboard needs on top of them. Everything
// is kept first-party: no third-party beacons, no IP / User-Agent / full
// referrer logging — a per-visitor random cookie, the path / entry id being
// viewed, the class of client and inflow, and the referring host name.
//
// Storage is either the main application SQLite database (the default — a
// single file is still the simplest thing to back up) or a user-configured
// separate analytics file. The Store exposed by this package hides which
// one the handler is talking to.
package analytics

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	mathrand "math/rand/v2"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// EntryResolver translates a request path into an entry id. When the
// canonical URL uses a slug (e.g. /entry/my-slug/) the numeric id can't
// be extracted from the path alone, so the resolver queries the main
// repo. A nil or zero-value return falls back to EntryIDFromPath.
type EntryResolver func(ctx context.Context, path string) int64

// Store wraps the *sql.DB analytics rows live in. Construct one with Open
// (separate file) or WrapMain (main-DB mode).
type Store struct {
	db             *sql.DB
	retentionDays  int
	cleanupEvery   int             // each write sweeps with a 1 in cleanupEvery chance
	cleanupDraw    func(n int) int // nil means math/rand/v2's IntN
	ownsConnection bool
	entryResolver  EntryResolver
	excludeRequest func(*http.Request) bool
	siteHosts      []string
	pathPrefixes   []string
	loc            *time.Location
	returned       returnedCache
	rollUpMu       sync.Mutex
}

// WrapMain returns a Store backed by the main application database. This is
// the default analytics storage and assumes the page_views table already
// exists via migrations.
func WrapMain(db *sql.DB, retentionDays int) *Store {
	return &Store{
		db:            db,
		retentionDays: retentionDays,
		cleanupEvery:  100,
	}
}

// Open opens a dedicated analytics SQLite file, creating the schema if
// needed. Use this when the operator set SB_ANALYTICS_DB so the page_views
// table doesn't mix with the weblog content DB.
func Open(path string, retentionDays int) (*Store, error) {
	if path == "" {
		return nil, fmt.Errorf("analytics.Open: empty path")
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)", filepath.ToSlash(path))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("analytics: open %q: %w", path, err)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("analytics: ping %q: %w", path, err)
	}
	s := &Store{
		db:             db,
		retentionDays:  retentionDays,
		cleanupEvery:   100,
		ownsConnection: true,
	}
	if err := s.ensureSchema(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the underlying *sql.DB only when the Store owns it (i.e.
// when created via Open). Main-DB mode never closes here — that belongs to
// the app.
func (s *Store) Close() error {
	if s.ownsConnection && s.db != nil {
		return s.db.Close()
	}
	return nil
}

// DB exposes the underlying connection so tests can poke at the rows.
func (s *Store) DB() *sql.DB { return s.db }

// WithEntryResolver sets the path-to-entry-id translator and returns
// the same Store so callers can chain it at construction time.
func (s *Store) WithEntryResolver(resolve EntryResolver) *Store {
	s.entryResolver = resolve
	return s
}

// WithRequestExclusion sets a predicate for requests the middleware must
// never count (e.g. the blog's own logged-in users), and returns the same
// Store so callers can chain it at construction time.
func (s *Store) WithRequestExclusion(exclude func(*http.Request) bool) *Store {
	s.excludeRequest = exclude
	return s
}

// WithSiteHosts sets the weblog's own host names (besides the request's
// Host header) so a referrer from one of them counts as navigation inside
// the site rather than an inflow.
func (s *Store) WithSiteHosts(hosts []string) *Store {
	s.siteHosts = hosts
	return s
}

// WithSitePathPrefixes sets the URL path prefixes the weblog is served
// under (the base path, the path part of weblogs.base_url). A beacon
// reports the browser's location, which carries them; the middleware
// records paths with them already stripped.
func (s *Store) WithSitePathPrefixes(prefixes []string) *Store {
	s.pathPrefixes = nil
	for _, p := range prefixes {
		p = strings.TrimRight(p, "/")
		if p != "" {
			s.pathPrefixes = append(s.pathPrefixes, p)
		}
	}
	return s
}

// WithLocation sets the time zone daily buckets are cut in. Without one the
// host clock's zone is used.
func (s *Store) WithLocation(loc *time.Location) *Store {
	s.loc = loc
	return s
}

func (s *Store) location() *time.Location {
	if s.loc != nil {
		return s.loc
	}
	return time.Local
}

// RetentionDays is how long raw page_views rows are kept; 0 means forever.
func (s *Store) RetentionDays() int {
	if s == nil {
		return 0
	}
	return s.retentionDays
}

// entryIDForRequest returns the entry id for a request path, using the
// injected resolver when available and falling back to EntryIDFromPath.
func (s *Store) entryIDForRequest(ctx context.Context, path string) int64 {
	if s.entryResolver != nil {
		if id := s.entryResolver(ctx, path); id > 0 {
			return id
		}
	}
	return EntryIDFromPath(path)
}

// View is one pageview as the middleware hands it to Record.
type View struct {
	VisitorID string
	Path      string
	EntryID   int64
	Agent     AgentClass
	Source    Source
}

// Record inserts one pageview. Also triggers a probabilistic cleanup so
// retention is enforced without a separate cron job. Errors here are never
// user-visible — callers log them but return 200 to the browser anyway.
// An empty Agent records a reader and an empty Source.Class a direct visit.
func (s *Store) Record(ctx context.Context, v View) error {
	if s == nil || s.db == nil {
		return nil
	}
	if v.Agent == "" {
		v.Agent = AgentHuman
	}
	if v.Source.Class == "" {
		v.Source.Class = SourceDirect
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO page_views (visitor_id, path, entry_id, created_at, agent_class, source_class, referrer_host, utm_source)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		v.VisitorID, v.Path, v.EntryID, time.Now().Unix(),
		string(v.Agent), string(v.Source.Class), v.Source.ReferrerHost, v.Source.UTMSource); err != nil {
		return fmt.Errorf("analytics: record: %w", err)
	}
	if s.shouldCleanup() {
		// Best-effort — never block a request on retention maintenance.
		_ = s.cleanupOld(ctx)
	}
	return nil
}

func (s *Store) shouldCleanup() bool {
	if s.retentionDays <= 0 || s.cleanupEvery <= 0 {
		return false
	}
	// A draw rather than a per-process write counter: under CGI every
	// request is a new process, so a counter never reaches N and nothing
	// would ever be deleted. A persisted "last swept" time would also work,
	// but reading it costs a query on every pageview.
	draw := mathrand.IntN
	if s.cleanupDraw != nil {
		draw = s.cleanupDraw
	}
	return draw(s.cleanupEvery) == 0
}

func (s *Store) cleanupOld(ctx context.Context) error {
	if s.retentionDays <= 0 {
		return nil
	}
	// Raw rows are the only source of the daily aggregates, so nothing past
	// the last rolled-up day may go, whatever the retention says. RollUp
	// returns at once when another call holds it, so the bound is read
	// after it rather than assumed.
	if err := s.RollUp(ctx); err != nil {
		return err
	}
	cutoff, err := s.deletableBefore(ctx, time.Now().Add(-time.Duration(s.retentionDays)*24*time.Hour))
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM page_views WHERE created_at < ?`, cutoff); err != nil {
		return fmt.Errorf("analytics: cleanup: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM analytics_returned_visitors WHERE seen_at < ?`, cutoff); err != nil {
		return fmt.Errorf("analytics: cleanup returned visitors: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM analytics_not_found WHERE day < ?`, s.notFoundKeptFrom()); err != nil {
		return fmt.Errorf("analytics: cleanup not found: %w", err)
	}
	return nil
}

// CleanupNow forces a retention sweep — useful in tests and for an admin
// "tidy up" button we haven't built yet.
func (s *Store) CleanupNow(ctx context.Context) error {
	return s.cleanupOld(ctx)
}

// ---- aggregates --------------------------------------------------------

// Summary captures the top-line numbers shown on the admin dashboard. Only
// pageviews classified as AgentHuman are counted.
type Summary struct {
	Since     time.Time
	PageViews int64
	// UniqueVisitors counts visitors whose cookie came back at least once,
	// so a client that never keeps the cookie does not add one per request.
	UniqueVisitors int64
	// AllVisitors counts every visitor id: the upper bound UniqueVisitors
	// trims.
	AllVisitors    int64
	ReturnVisitors int64 // visitor_ids seen before Since
	// VisitorsSince is where the visitor counts start. They need raw rows,
	// which are kept only for the retention period, so it can be later
	// than Since; PageViews also reads the daily aggregates and is not cut.
	VisitorsSince time.Time
}

// The window is [since, now]; `now` is taken at call time.
func (s *Store) Summarise(ctx context.Context, since time.Time) (*Summary, error) {
	if s == nil || s.db == nil {
		return &Summary{Since: since, VisitorsSince: since}, nil
	}
	sum := &Summary{Since: since, VisitorsSince: since}
	// Compared by day: the cutoff is taken a moment after the caller took
	// since, so with retention equal to the window it would always be
	// later and the dashboard would always say the counts are cut.
	if s.retentionDays > 0 {
		loc := s.location()
		if kept := time.Now().Add(-time.Duration(s.retentionDays) * 24 * time.Hour); dayKey(kept, loc) > dayKey(since, loc) {
			sum.VisitorsSince = kept
		}
	}

	pv, err := s.humanPageViews(ctx, since)
	if err != nil {
		return nil, err
	}
	sum.PageViews = pv

	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT p.visitor_id), COUNT(DISTINCT r.visitor_id)
		FROM page_views p
		LEFT JOIN analytics_returned_visitors r ON r.visitor_id = p.visitor_id
		WHERE p.created_at >= ? AND p.agent_class = 'human'`,
		since.Unix()).Scan(&sum.AllVisitors, &sum.UniqueVisitors); err != nil {
		return nil, fmt.Errorf("analytics: uniques: %w", err)
	}

	// Return visitors: distinct visitor_ids seen in the window whose
	// first-ever visit predates the window. The subquery captures every
	// visitor with at least one view before `since`, and the outer query
	// restricts to those that also appear in the window.
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT visitor_id) FROM page_views
		WHERE created_at >= ? AND agent_class = 'human'
		  AND visitor_id IN (
		      SELECT visitor_id FROM page_views WHERE created_at < ?
		  )`, since.Unix(), since.Unix()).Scan(&sum.ReturnVisitors); err != nil {
		return nil, fmt.Errorf("analytics: returning: %w", err)
	}

	return sum, nil
}

// EntryHit is one row of the "top entries" listing on the dashboard.
// Carries every signal the admin wants to rank by — PV, likes, and
// stamps — so the template can render all three columns side-by-side.
type EntryHit struct {
	EntryID int64
	Views   int64
	Likes   int64
	Stamps  int64
}

// TopEntrySort selects which column the listing orders by.
type TopEntrySort string

const (
	SortByViews  TopEntrySort = "views"
	SortByLikes  TopEntrySort = "likes"
	SortByStamps TopEntrySort = "stamps"
)

// TopEntries returns the N most-<sort> entries in the window. When
// sort is empty or unrecognised it falls back to SortByViews so the
// existing dashboard call keeps working without a change. Analytics
// lives in its own (optionally external) DB, so likes/stamps counters
// are sourced through the main repo via the Store's contentDB shim.
func (s *Store) TopEntries(ctx context.Context, mainDB *sql.DB, since time.Time, limit int, sort TopEntrySort) ([]EntryHit, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	sort, orderClause := resolveTopEntrySort(sort, mainDB)

	if sort == SortByViews {
		ids, viewsByID, err := s.collectTopEntryViews(ctx, since, limit)
		if err != nil {
			return nil, err
		}
		likesByID := map[int64]int64{}
		stampsByID := map[int64]int64{}
		if mainDB != nil && len(ids) > 0 {
			if err := loadEngagementByIDs(ctx, mainDB, ids, likesByID, stampsByID); err != nil {
				return nil, err
			}
		}
		return buildEntryHits(ids, viewsByID, likesByID, stampsByID), nil
	}

	viewsByID, err := s.collectEntryViews(ctx, since)
	if err != nil {
		return nil, err
	}
	ids, likesByID, stampsByID, err := loadTopEntryIDs(ctx, mainDB, orderClause, limit)
	if err != nil {
		return nil, err
	}
	return buildEntryHits(ids, viewsByID, likesByID, stampsByID), nil
}

// entryViewsSQL counts reader views per entry over a reportWindow: the
// daily table up to rolled_through plus the raw rows after it. Its
// placeholders are sinceDay, through, rawFrom.
const entryViewsSQL = `
	SELECT entry_id, SUM(c) AS c FROM (
		SELECT entry_id, SUM(pv) AS c FROM analytics_daily
		WHERE entry_id > 0 AND agent_class = 'human' AND day >= ? AND day <= ?
		GROUP BY entry_id
		UNION ALL
		SELECT entry_id, COUNT(*) AS c FROM page_views
		WHERE entry_id > 0 AND agent_class = 'human' AND created_at >= ?
		GROUP BY entry_id
	)
	GROUP BY entry_id`

// collectEntryViews counts reader views per entry in the window. Always
// computed — likes / stamps sort modes also display the current view
// count.
func (s *Store) collectEntryViews(ctx context.Context, since time.Time) (map[int64]int64, error) {
	w, err := s.window(ctx, since)
	if err != nil {
		return nil, err
	}
	_, viewsByID, err := s.scanEntryViews(ctx, entryViewsSQL, w.sinceDay, w.through, w.rawFrom)
	return viewsByID, err
}

// collectTopEntryViews returns the top N entry ids by view count together
// with a map of id -> views. The SQL does the ordering and limiting so
// we avoid sorting the full set in Go.
func (s *Store) collectTopEntryViews(ctx context.Context, since time.Time, limit int) ([]int64, map[int64]int64, error) {
	if limit <= 0 {
		return nil, map[int64]int64{}, nil
	}
	w, err := s.window(ctx, since)
	if err != nil {
		return nil, nil, err
	}
	return s.scanEntryViews(ctx, entryViewsSQL+` ORDER BY c DESC, entry_id DESC LIMIT ?`,
		w.sinceDay, w.through, w.rawFrom, limit)
}

func (s *Store) scanEntryViews(ctx context.Context, q string, args ...any) ([]int64, map[int64]int64, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("analytics: top entry views: %w", err)
	}
	defer rows.Close()
	var ids []int64
	viewsByID := map[int64]int64{}
	for rows.Next() {
		var id, c int64
		if err := rows.Scan(&id, &c); err != nil {
			return nil, nil, fmt.Errorf("analytics: scan top entry views: %w", err)
		}
		ids = append(ids, id)
		viewsByID[id] = c
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return ids, viewsByID, nil
}

// resolveTopEntrySort normalises sort and returns the matching ORDER BY
// clause. Engagement sorts silently degrade to views when mainDB is
// nil — without the main DB we cannot read likes_count / stamps_count,
// but the caller still wants *something* useful back.
func resolveTopEntrySort(sort TopEntrySort, mainDB *sql.DB) (TopEntrySort, string) {
	if sort != SortByLikes && sort != SortByStamps {
		sort = SortByViews
	}
	if mainDB == nil && (sort == SortByLikes || sort == SortByStamps) {
		sort = SortByViews
	}
	switch sort {
	case SortByLikes:
		return sort, "likes_count DESC, id DESC"
	case SortByStamps:
		return sort, "stamps_count DESC, id DESC"
	default:
		return SortByViews, "id DESC" // views sort is applied client-side
	}
}

// loadTopEntryIDs returns the ordered entry id list plus likes/stamps
// maps for engagement-sorted modes (likes / stamps). It pulls the
// candidate pool via the main DB so an entry with zero views but many
// reactions still appears.
func loadTopEntryIDs(
	ctx context.Context,
	mainDB *sql.DB,
	orderClause string,
	limit int,
) ([]int64, map[int64]int64, map[int64]int64, error) {
	likesByID := map[int64]int64{}
	stampsByID := map[int64]int64{}
	var ids []int64
	if err := loadEngagementByOrder(ctx, mainDB, orderClause, limit, &ids, likesByID, stampsByID); err != nil {
		return nil, nil, nil, err
	}
	return ids, likesByID, stampsByID, nil
}

// buildEntryHits zips the id list together with the views / likes /
// stamps maps. Returns nil (not an empty slice) on an empty id list so
// the views-sort "no rows" caller keeps seeing the historical nil
// return.
func buildEntryHits(ids []int64, viewsByID, likesByID, stampsByID map[int64]int64) []EntryHit {
	if len(ids) == 0 {
		return nil
	}
	out := make([]EntryHit, 0, len(ids))
	for _, id := range ids {
		out = append(out, EntryHit{
			EntryID: id,
			Views:   viewsByID[id],
			Likes:   likesByID[id],
			Stamps:  stampsByID[id],
		})
	}
	return out
}

// ---- visitor id + path helpers ----------------------------------------

// NewVisitorID returns a fresh random identifier suitable for the
// sb_visitor_id cookie. 16 bytes base64url keeps the cookie short.
func NewVisitorID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// loadEngagementByOrder reads ids + likes_count + stamps_count from the
// entries table ordered by `orderClause` (caller-provided; trusted), used
// by the engagement-sorted TopEntries paths. The ids slice is grown via
// the pointer so the caller's final ordering reflects the SQL order.
func loadEngagementByOrder(ctx context.Context, mainDB *sql.DB, orderClause string, limit int, ids *[]int64, likesByID, stampsByID map[int64]int64) error {
	q := `SELECT id, likes_count, stamps_count FROM entries ORDER BY ` + orderClause + ` LIMIT ?`
	rows, err := mainDB.QueryContext(ctx, q, limit)
	if err != nil {
		return fmt.Errorf("analytics: top entries engagement: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, l, st int64
		if err := rows.Scan(&id, &l, &st); err != nil {
			return err
		}
		*ids = append(*ids, id)
		likesByID[id] = l
		stampsByID[id] = st
	}
	return rows.Err()
}

// loadEngagementByIDs fills likesByID / stampsByID for the specific id set,
// used by the views-sorted TopEntries path so the table can show the
// engagement columns even when the sort is not by them.
func loadEngagementByIDs(ctx context.Context, mainDB *sql.DB, ids []int64, likesByID, stampsByID map[int64]int64) error {
	placeholders := make([]byte, 0, 2*len(ids))
	args := make([]any, 0, len(ids))
	for i, id := range ids {
		if i > 0 {
			placeholders = append(placeholders, ',')
		}
		placeholders = append(placeholders, '?')
		args = append(args, id)
	}
	q := `SELECT id, likes_count, stamps_count FROM entries WHERE id IN (` + string(placeholders) + `)`
	rows, err := mainDB.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("analytics: top entries engagement: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, l, st int64
		if err := rows.Scan(&id, &l, &st); err != nil {
			return err
		}
		likesByID[id] = l
		stampsByID[id] = st
	}
	return rows.Err()
}

// EntryIDFromPath extracts the numeric entry id from /entry/<id>/ paths so
// the middleware can attribute pageviews to specific entries. Returns 0
// when the path isn't a single-entry page (home, archive, category, etc.).
func EntryIDFromPath(path string) int64 {
	const prefix = "/entry/"
	if !strings.HasPrefix(path, prefix) {
		return 0
	}
	rest := strings.TrimPrefix(path, prefix)
	// rest might be "123/" or "123" or "123/comment" or "123/like"
	idStr := rest
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		idStr = rest[:i]
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}
