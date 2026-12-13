package rebuild_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/serendipitynz/serenebach/internal/app"
	"github.com/serendipitynz/serenebach/internal/config"
	"github.com/serendipitynz/serenebach/internal/rebuild"
)

// newSeededApp builds an app with seeded sample content suitable for
// exercising the static builder. Two entries + one category are enough
// to verify every output bucket.
func newSeededApp(t *testing.T) *app.App {
	t.Helper()
	cfg := &config.Config{
		Mode:   config.ModeServer,
		Addr:   ":0",
		DBPath: filepath.Join(t.TempDir(), "dev.db"),
	}
	a, err := app.New(cfg)
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	if err := a.Seed(context.Background(), app.DefaultSeed()); err != nil {
		t.Fatalf("Seed: %v", err)
	}
	return a
}

func TestBuildProducesAllSections(t *testing.T) {
	a := newSeededApp(t)
	out := filepath.Join(t.TempDir(), "public")

	rep, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !rep.Home {
		t.Errorf("home page not written")
	}
	if rep.Entries != 2 {
		t.Errorf("entries written = %d, want 2", rep.Entries)
	}
	if rep.Categories != 1 {
		t.Errorf("categories written = %d, want 1", rep.Categories)
	}
	if rep.ArchiveMonth == 0 {
		t.Errorf("expected at least one month archive")
	}
	if rep.ArchiveYear == 0 {
		t.Errorf("expected at least one year archive")
	}
	if !rep.CSSWritten {
		t.Errorf("css file not written")
	}
	if !rep.RSSWritten {
		t.Errorf("rss.xml not written")
	}
	if !rep.AtomWritten {
		t.Errorf("atom.xml not written")
	}

	// Key files exist on disk.
	for _, p := range []string{
		"index.html",
		"style.css",
		"entry/1/index.html",
		"entry/2/index.html",
		"category/news/index.html",
		"rss.xml",
		"atom.xml",
	} {
		full := filepath.Join(out, p)
		if _, err := os.Stat(full); err != nil {
			t.Errorf("expected file %s: %v", p, err)
		}
	}

	// rss.xml must actually contain the seeded entry titles — an empty
	// feed file would still pass the Stat check above.
	rss, err := os.ReadFile(filepath.Join(out, "rss.xml"))
	if err != nil {
		t.Fatalf("read rss.xml: %v", err)
	}
	if !strings.Contains(string(rss), "<rss version=\"2.0\"") {
		t.Errorf("rss.xml missing RSS 2.0 declaration")
	}
	if !strings.Contains(string(rss), "<item>") {
		t.Errorf("rss.xml has no <item> entries")
	}
}

func TestBuildHomeContainsSeededTitles(t *testing.T) {
	a := newSeededApp(t)
	out := filepath.Join(t.TempDir(), "public")

	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	s := string(body)
	for _, want := range []string{
		"ようこそ Serene Bach へ",
		"カテゴリとテンプレートについて",
		`href="/entry/1/"`,
		`href="/entry/2/"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("home missing %q; body:\n%s", want, s)
			return
		}
	}
}

// TestBuildSkipsPrevNextForHiddenCategoryEntry verifies the static
// rebuild does not write a prev/next navigation pointing into the
// visible feed from an entry that lives in a hidden category. The
// dynamic permalink handler already drops the nav in this case
// (internal/handler/public/entry.go); the static surface must match,
// or a deploy will re-expose a chain back into the main timeline.
func TestBuildSkipsPrevNextForHiddenCategoryEntry(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()

	// Seed a hidden category and plant one published entry inside it,
	// dated between the two seeded entries so that without the skip
	// it would have both prev and next links.
	now := time.Now()
	mid := now.Add(-12 * time.Hour).Unix()
	res, err := a.DB.ExecContext(ctx, `
		INSERT INTO categories (wid, parent_id, name, slug, sort_order, hidden, created_at, updated_at)
		VALUES (1, 0, 'Internal', 'internal', 0, 1, ?, ?)`, mid, mid)
	if err != nil {
		t.Fatal(err)
	}
	hiddenCat, _ := res.LastInsertId()
	er, err := a.DB.ExecContext(ctx, `
		INSERT INTO entries (wid, author_id, category_id, title, body, more, format, status, posted_at, created_at, updated_at)
		VALUES (1, 1, ?, 'INTERNAL-ENTRY', '<p>internal</p>', '', '', 1, ?, ?, ?)`,
		hiddenCat, mid, mid, mid)
	if err != nil {
		t.Fatal(err)
	}
	hiddenID, _ := er.LastInsertId()

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	// The hidden entry page must exist (direct URL stays live by design)
	// but the entry_navi region must not link into the visible feed via
	// prev/next. Sidebar fragments (latest entries, etc.) can still link
	// to the seeded entries — only the prev/next nav matters here.
	body, err := os.ReadFile(filepath.Join(out, "entry", strconv.FormatInt(hiddenID, 10), "index.html"))
	if err != nil {
		t.Fatalf("read hidden entry page: %v", err)
	}
	s := string(body)
	openIdx := strings.Index(s, `<div class="entry_navi">`)
	if openIdx < 0 {
		t.Fatalf("entry_navi region not found in rendered entry; default template changed?\nbody:\n%s", s)
	}
	closeIdx := strings.Index(s[openIdx:], "</div>")
	if closeIdx < 0 {
		t.Fatalf("entry_navi region not terminated; body:\n%s", s)
	}
	nav := s[openIdx : openIdx+closeIdx]
	for _, leak := range []string{
		`href="/entry/`, // any prev/next link to a sibling entry
		"« ",            // navLink prefix for prev
		" »",            // navLink suffix for next
	} {
		if strings.Contains(nav, leak) {
			t.Errorf("entry_navi contains %q — prev/next should be empty for hidden category\nnav:\n%s", leak, nav)
		}
	}
}

func TestBuildArchiveFiltersByMonth(t *testing.T) {
	a := newSeededApp(t)

	// Push one of the seeded entries far into the past so it lands in a
	// separate archive month. This verifies the archive filter actually
	// partitions entries rather than dumping them all together.
	ctx := context.Background()
	old := time.Now().AddDate(-3, 0, 0).Unix()
	if _, err := a.DB.ExecContext(ctx, `UPDATE entries SET posted_at = ? WHERE id = 2`, old); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(t.TempDir(), "public")
	rep, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if rep.ArchiveMonth < 2 {
		t.Errorf("expected at least 2 month archives (spread across years); got %d", rep.ArchiveMonth)
	}

	// Walk the archive tree and confirm at least two year directories
	// exist, one current and one three years back.
	archiveDir := filepath.Join(out, "archive")
	entries, err := os.ReadDir(archiveDir)
	if err != nil {
		t.Fatalf("read archive dir: %v", err)
	}
	if len(entries) < 2 {
		t.Errorf("expected at least 2 year dirs under archive/, got %d", len(entries))
	}
}

func TestBuildEmitsLLMsTxtWhenEnabled(t *testing.T) {
	a := newSeededApp(t)
	// Opt in via the weblog row — the rebuild honours the same
	// toggle as the dynamic routes.
	if _, err := a.DB.Exec(`UPDATE weblogs SET llms_enabled = 1 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "public")
	rep, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !rep.LLMSWritten {
		t.Errorf("expected LLMSWritten true when weblog opted in")
	}
	for _, name := range []string{"llms.txt", "llms-full.txt"} {
		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Errorf("read %s: %v", name, err)
			continue
		}
		if !strings.HasPrefix(string(data), "# ") {
			t.Errorf("%s should start with Markdown H1; got %q", name, string(data[:min3(50, len(data))]))
		}
	}
}

func TestBuildSkipsLLMsTxtByDefault(t *testing.T) {
	a := newSeededApp(t)
	out := filepath.Join(t.TempDir(), "public")
	rep, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if rep.LLMSWritten {
		t.Errorf("LLMSWritten should be false without opt-in")
	}
	if _, err := os.Stat(filepath.Join(out, "llms.txt")); !os.IsNotExist(err) {
		t.Errorf("llms.txt should not exist without opt-in; stat err = %v", err)
	}
}

func min3(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestBuildRejectsEmptyOutDir(t *testing.T) {
	a := newSeededApp(t)
	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: ""}); err == nil {
		t.Fatal("expected error for empty OutDir")
	}
}

func TestBuildSurfacesMissingTemplate(t *testing.T) {
	a := newSeededApp(t)

	// Remove the active template to force the loader to fail.
	if _, err := a.DB.ExecContext(context.Background(),
		`DELETE FROM templates WHERE is_active = 1`); err != nil {
		t.Fatal(err)
	}

	_, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{
		OutDir: filepath.Join(t.TempDir(), "public"),
		WID:    1,
	})
	if err == nil {
		t.Fatal("expected error when no active template")
	}
}

// TestBuildPrunesStaleManagedSubtrees verifies the cleanup contract:
// when an entry/category/tag/archive page from a previous run no
// longer matches the current DB state, Build must remove the stale
// `*/index.html` so a static host stops serving deleted, unpublished,
// or slug-changed content.
func TestBuildPrunesStaleManagedSubtrees(t *testing.T) {
	a := newSeededApp(t)
	out := filepath.Join(t.TempDir(), "public")

	// Plant stale fixtures that resemble output from a previous run
	// where extra entries / categories / tags / archive months
	// existed. None of these IDs / slugs / years exist in the seeded
	// DB so they must all be pruned.
	stale := []string{
		"entry/9999/index.html",
		"entry/old-slug/index.html",
		"category/9999/index.html",
		"tag/dead-tag/index.html",
		"archive/2010/index.html",
		"archive/2010/01/index.html",
	}
	for _, p := range stale {
		full := filepath.Join(out, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("stale"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	for _, p := range stale {
		if _, err := os.Stat(filepath.Join(out, p)); !os.IsNotExist(err) {
			t.Errorf("stale file %s should have been pruned (err = %v)", p, err)
		}
	}

	// Sanity: live entry pages must still exist after the cleanup.
	for _, p := range []string{"entry/1/index.html", "entry/2/index.html"} {
		if _, err := os.Stat(filepath.Join(out, p)); err != nil {
			t.Errorf("live page %s missing after rebuild: %v", p, err)
		}
	}
}

// TestBuildRemovesStaleLLMSFilesWhenDisabled covers the toggle-off
// path: a previous rebuild emitted llms*.txt while the weblog had
// LLMS publishing on. Once the operator switches the toggle off, the
// next rebuild must remove those files so the static host stops
// advertising the agent-discovery feed.
func TestBuildRemovesStaleLLMSFilesWhenDisabled(t *testing.T) {
	a := newSeededApp(t)
	out := filepath.Join(t.TempDir(), "public")

	// Plant the stale llms files (LLMSEnabled is 0 in the seeded weblog).
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"llms.txt", "llms-full.txt"} {
		if err := os.WriteFile(filepath.Join(out, name), []byte("stale"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	for _, name := range []string{"llms.txt", "llms-full.txt"} {
		if _, err := os.Stat(filepath.Join(out, name)); !os.IsNotExist(err) {
			t.Errorf("stale %s should have been removed when LLMS is off (err = %v)", name, err)
		}
	}
}

// TestBuildPreservesExistingOutputOnFailure verifies the staging
// contract: a build that fails after a previous successful run must
// leave the live snapshot intact. Auto-rebuild swallows errors and
// lets the underlying save still succeed, so a transient failure
// must not tear the public site down.
func TestBuildPreservesExistingOutputOnFailure(t *testing.T) {
	a := newSeededApp(t)
	out := filepath.Join(t.TempDir(), "public")

	preservesRunInitialBuild(t, a, out)
	wantHome, wantEntry := preservesSnapshotLive(t, out)
	preservesForceFailure(t, a, out)
	preservesAssertLiveByteMatch(t, out, wantHome, wantEntry)
	preservesAssertOtherPagesIntact(t, out)
	preservesAssertNoStagingLeak(t, out)
}

// preservesRunInitialBuild builds once and confirms the four core
// outputs landed. Failure here aborts the whole test because every
// later step assumes the live snapshot exists.
func preservesRunInitialBuild(t *testing.T, a *app.App, out string) {
	t.Helper()
	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("initial Build: %v", err)
	}
	for _, p := range []string{"index.html", "entry/1/index.html", "entry/2/index.html", "category/news/index.html"} {
		if _, err := os.Stat(filepath.Join(out, p)); err != nil {
			t.Fatalf("first build: missing %s: %v", p, err)
		}
	}
}

// preservesSnapshotLive captures the bytes of index.html and the first
// entry page so the later assertion can prove the failed rebuild left
// them untouched.
func preservesSnapshotLive(t *testing.T, out string) (home, entry []byte) {
	t.Helper()
	home, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	entry, err = os.ReadFile(filepath.Join(out, "entry/1/index.html"))
	if err != nil {
		t.Fatal(err)
	}
	return home, entry
}

// preservesForceFailure removes the active template and runs Build
// again. Same trick TestBuildSurfacesMissingTemplate uses — breaks
// rendering after the staging dir is created, exercising the
// "fail mid-flight" path the staging swap is designed to survive.
func preservesForceFailure(t *testing.T, a *app.App, out string) {
	t.Helper()
	if _, err := a.DB.ExecContext(context.Background(),
		`DELETE FROM templates WHERE is_active = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1}); err == nil {
		t.Fatal("expected Build to fail without an active template")
	}
}

func preservesAssertLiveByteMatch(t *testing.T, out string, wantHome, wantEntry []byte) {
	t.Helper()
	if got, err := os.ReadFile(filepath.Join(out, "index.html")); err != nil {
		t.Errorf("home page disappeared after failed rebuild: %v", err)
	} else if string(got) != string(wantHome) {
		t.Errorf("home page mutated by failed rebuild")
	}
	if got, err := os.ReadFile(filepath.Join(out, "entry/1/index.html")); err != nil {
		t.Errorf("entry/1 disappeared after failed rebuild: %v", err)
	} else if string(got) != string(wantEntry) {
		t.Errorf("entry/1 mutated by failed rebuild")
	}
}

func preservesAssertOtherPagesIntact(t *testing.T, out string) {
	t.Helper()
	for _, p := range []string{"entry/2/index.html", "category/news/index.html"} {
		if _, err := os.Stat(filepath.Join(out, p)); err != nil {
			t.Errorf("%s disappeared after failed rebuild: %v", p, err)
		}
	}
}

func preservesAssertNoStagingLeak(t *testing.T, out string) {
	t.Helper()
	dirEntries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range dirEntries {
		if strings.HasPrefix(de.Name(), ".sb-rebuild-") {
			t.Errorf("staging dir leaked: %s", de.Name())
		}
	}
}

func TestBuildExpandsCustomTags(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()

	// Add a custom tag to the DB.
	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO site_custom_tags (wid, name, value) VALUES (?, ?, ?)`,
		1, "custom_test", "<span class=\"custom\">hello</span>"); err != nil {
		t.Fatalf("insert custom tag: %v", err)
	}

	// Inject the placeholder into the active template so the builder
	// has something to expand.
	if _, err := a.DB.ExecContext(ctx,
		`UPDATE templates SET main_body = main_body || '\n<div>{custom_test}</div>' WHERE is_active = 1`); err != nil {
		t.Fatalf("update template: %v", err)
	}

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	body, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	if !strings.Contains(string(body), `<span class="custom">hello</span>`) {
		t.Errorf("custom tag not expanded in static output; body:\n%s", string(body))
	}
}

func TestBuildWritesPublishedFlatPages(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()
	now := time.Now().Unix()

	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO pages (wid, author_id, title, body, format, slug, template_id, sort_order, status, og_bg_image_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "About", "<p>about us</p>", "html", "/about", 0, 0, 1, "", now, now); err != nil {
		t.Fatalf("insert page: %v", err)
	}

	out := filepath.Join(t.TempDir(), "public")
	rep, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if rep.Pages != 1 {
		t.Errorf("rep.Pages = %d, want 1", rep.Pages)
	}

	path := filepath.Join(out, "about", "index.html")
	if _, err := os.Stat(path); err != nil {
		t.Errorf("expected %s: %v", path, err)
	}
}

func TestBuildSkipsDraftFlatPages(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()
	now := time.Now().Unix()

	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO pages (wid, author_id, title, body, format, slug, template_id, sort_order, status, og_bg_image_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "Draft", "<p>draft</p>", "html", "/draft", 0, 0, 0, "", now, now); err != nil {
		t.Fatalf("insert page: %v", err)
	}

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "draft", "index.html")); !os.IsNotExist(err) {
		t.Errorf("draft page should not be written")
	}
}

func TestBuildFlatPageContainsPageMode(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()
	now := time.Now().Unix()

	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO pages (wid, author_id, title, body, format, slug, template_id, sort_order, status, og_bg_image_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "About", "<p>about us</p>", "html", "/about", 0, 0, 1, "", now, now); err != nil {
		t.Fatalf("insert page: %v", err)
	}

	// Override the active template with a body that uniquely proves
	// {entry_mode} was expanded by PageView.
	if _, err := a.DB.ExecContext(ctx,
		`UPDATE templates SET main_body = 'MODE:{entry_mode}' WHERE is_active = 1`); err != nil {
		t.Fatalf("update template: %v", err)
	}

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	body, err := os.ReadFile(filepath.Join(out, "about", "index.html"))
	if err != nil {
		t.Fatalf("read about/index.html: %v", err)
	}
	s := string(body)
	if !strings.Contains(s, "MODE:page") {
		t.Errorf("expected MODE:page in output, got:\n%s", s)
	}
}

func TestBuildPrunesStaleFlatPages(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()
	now := time.Now().Unix()

	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO pages (wid, author_id, title, body, format, slug, template_id, sort_order, status, og_bg_image_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "About", "<p>about</p>", "html", "/about", 0, 0, 1, "", now, now); err != nil {
		t.Fatalf("insert page: %v", err)
	}

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("first Build: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "about", "index.html")); err != nil {
		t.Fatalf("about page missing after first build: %v", err)
	}

	// Delete the page and rebuild.
	if _, err := a.DB.ExecContext(ctx, `DELETE FROM pages WHERE slug = '/about'`); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("second Build: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "about", "index.html")); !os.IsNotExist(err) {
		t.Errorf("stale about page should have been pruned")
	}
}

func TestBuildPreservesOperatorManagedSiblings(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()
	now := time.Now().Unix()

	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO pages (wid, author_id, title, body, format, slug, template_id, sort_order, status, og_bg_image_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "Pricing", "<p>pricing</p>", "html", "/service/pricing", 0, 0, 1, "", now, now); err != nil {
		t.Fatalf("insert page: %v", err)
	}

	out := filepath.Join(t.TempDir(), "public")
	// Pre-create an operator-managed file that lives under the same parent.
	manual := filepath.Join(out, "service", "downloads", "manual.pdf")
	if err := os.MkdirAll(filepath.Dir(manual), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manual, []byte("pdf"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	if _, err := os.Stat(filepath.Join(out, "service", "pricing", "index.html")); err != nil {
		t.Errorf("pricing page missing: %v", err)
	}
	if data, err := os.ReadFile(manual); err != nil {
		t.Errorf("operator-managed file was removed: %v", err)
	} else if string(data) != "pdf" {
		t.Errorf("operator-managed file was mutated")
	}
}

func TestBuildParentChildSlugsAreSafe(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()
	now := time.Now().Unix()

	// Bypass admin validation and insert both a parent and child slug.
	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO pages (wid, author_id, title, body, format, slug, template_id, sort_order, status, og_bg_image_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "Service", "<p>service</p>", "html", "/service", 0, 0, 1, "", now, now); err != nil {
		t.Fatalf("insert parent page: %v", err)
	}
	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO pages (wid, author_id, title, body, format, slug, template_id, sort_order, status, og_bg_image_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "Pricing", "<p>pricing</p>", "html", "/service/pricing", 0, 0, 1, "", now, now); err != nil {
		t.Fatalf("insert child page: %v", err)
	}

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Both pages must exist.
	for _, p := range []string{"service/index.html", "service/pricing/index.html"} {
		if _, err := os.Stat(filepath.Join(out, p)); err != nil {
			t.Errorf("missing %s: %v", p, err)
		}
	}
}

func TestBuildPrunesStaleParentWithActiveChild(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()
	now := time.Now().Unix()

	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO pages (wid, author_id, title, body, format, slug, template_id, sort_order, status, og_bg_image_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "Service", "<p>service</p>", "html", "/service", 0, 0, 1, "", now, now); err != nil {
		t.Fatalf("insert parent page: %v", err)
	}
	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO pages (wid, author_id, title, body, format, slug, template_id, sort_order, status, og_bg_image_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "Pricing", "<p>pricing</p>", "html", "/service/pricing", 0, 0, 1, "", now, now); err != nil {
		t.Fatalf("insert child page: %v", err)
	}

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("first Build: %v", err)
	}
	for _, p := range []string{"service/index.html", "service/pricing/index.html"} {
		if _, err := os.Stat(filepath.Join(out, p)); err != nil {
			t.Fatalf("missing %s after first build: %v", p, err)
		}
	}

	// Remove only the parent page; child remains published.
	if _, err := a.DB.ExecContext(ctx, `DELETE FROM pages WHERE slug = '/service'`); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("second Build: %v", err)
	}

	// Stale parent directory should be pruned, but active child must survive.
	if _, err := os.Stat(filepath.Join(out, "service", "index.html")); !os.IsNotExist(err) {
		t.Errorf("stale service/index.html should have been pruned")
	}
	if _, err := os.Stat(filepath.Join(out, "service", "pricing", "index.html")); err != nil {
		t.Errorf("active child service/pricing/index.html should remain: %v", err)
	}
}

// TestBuildMirrorsImageTreeWithoutPruningUnrelated verifies the
// image-copy contract: copyImageTree adds files, but the rebuild
// must not delete operator-managed files that already exist under
// out/img (e.g. uploads created in a previous run or copied in by
// hand). The assertion plants a sentinel under out/img and confirms
// it survives a build that mirrors a separate ImageDir.
func TestBuildMirrorsImageTreeWithoutPruningUnrelated(t *testing.T) {
	a := newSeededApp(t)
	out := filepath.Join(t.TempDir(), "public")
	imgSrc := filepath.Join(t.TempDir(), "img-src")

	// Source image directory carries one regular asset.
	if err := os.MkdirAll(imgSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	srcAsset := filepath.Join(imgSrc, "fresh.png")
	if err := os.WriteFile(srcAsset, []byte("fresh-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Operator-managed file already under out/img — must survive the
	// rebuild even though the source ImageDir does not contain it.
	if err := os.MkdirAll(filepath.Join(out, "img"), 0o755); err != nil {
		t.Fatal(err)
	}
	manualPath := filepath.Join(out, "img", "manual.png")
	if err := os.WriteFile(manualPath, []byte("manual-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{
		OutDir:   out,
		WID:      1,
		ImageDir: imgSrc,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if rep.ImagesCopied < 1 {
		t.Errorf("ImagesCopied = %d, want >= 1", rep.ImagesCopied)
	}

	// The newly-mirrored asset is in place.
	if data, err := os.ReadFile(filepath.Join(out, "img", "fresh.png")); err != nil {
		t.Errorf("mirrored fresh.png missing: %v", err)
	} else if string(data) != "fresh-bytes" {
		t.Errorf("mirrored fresh.png mutated: %q", string(data))
	}
	// The operator-managed sentinel was not deleted or overwritten.
	if data, err := os.ReadFile(manualPath); err != nil {
		t.Errorf("operator-managed manual.png removed: %v", err)
	} else if string(data) != "manual-bytes" {
		t.Errorf("operator-managed manual.png mutated: %q", string(data))
	}
}

// TestBuildMirrorsOGImagesWhenPresent ensures OG card PNGs that live
// under <ImageDir>/og/ travel into <OutDir>/img/og/ as part of the
// image-tree mirror. Static deployments depend on this so meta tags
// like {og_image} resolve to a real file on the static host.
func TestBuildMirrorsOGImagesWhenPresent(t *testing.T) {
	a := newSeededApp(t)
	out := filepath.Join(t.TempDir(), "public")
	imgSrc := filepath.Join(t.TempDir(), "img-src")

	ogDir := filepath.Join(imgSrc, "og")
	if err := os.MkdirAll(ogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Plant fake OG cards (single-pixel PNG bytes are fine — the
	// rebuild copies whatever bytes it finds without inspecting them).
	for _, name := range []string{"entry_1.png", "entry_2.png", "site_default.png"} {
		if err := os.WriteFile(filepath.Join(ogDir, name), []byte("og-"+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{
		OutDir:   out,
		WID:      1,
		ImageDir: imgSrc,
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	for _, name := range []string{"entry_1.png", "entry_2.png", "site_default.png"} {
		mirrored := filepath.Join(out, "img", "og", name)
		data, err := os.ReadFile(mirrored)
		if err != nil {
			t.Errorf("og card %s missing at %s: %v", name, mirrored, err)
			continue
		}
		if string(data) != "og-"+name {
			t.Errorf("og card %s mutated: %q", name, string(data))
		}
	}
}

// TestBuildLeavesNoStagingOrBackupDirsOnSuccess covers the cleanup
// contract: after a successful rebuild, no `.sb-rebuild-*` or
// `.sb-backup-*` directory must remain under OutDir. Operators
// frequently rsync OutDir straight to a static host; leftover
// staging would either ship to production or trigger
// "unexpected files" warnings.
func TestBuildLeavesNoStagingOrBackupDirsOnSuccess(t *testing.T) {
	a := newSeededApp(t)
	out := filepath.Join(t.TempDir(), "public")

	// Two builds in sequence so the second one exercises both the
	// staging dir and the backup-rename path.
	for i := 0; i < 2; i++ {
		if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
			t.Fatalf("Build #%d: %v", i+1, err)
		}
	}

	dirEntries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range dirEntries {
		name := de.Name()
		if strings.HasPrefix(name, ".sb-rebuild-") {
			t.Errorf("staging dir leaked after success: %s", name)
		}
		if strings.HasPrefix(name, ".sb-backup-") {
			t.Errorf("backup dir leaked after success: %s", name)
		}
	}
}

// TestBuildCleansStagingDirOnFailure verifies the "always
// best-effort clean staging on exit" defer: when render or write
// fails AFTER MkdirTemp creates the staging dir, the defer must
// still tear it down. Operators frequently rsync OutDir straight
// to a static host; leftover staging would either ship to
// production or trigger noisy "unexpected files" warnings.
//
// To exercise the post-MkdirTemp failure path we drop messages
// after a successful first build. Pre-staging fetches in Build
// (weblog / template / entries / sidebar / custom tags) do not
// touch messages, so MkdirTemp succeeds and writeHome's
// tagsForEntries logs-and-continues; writeEntries then fails on
// ApprovedMessagesByEntry, which returns an error — exactly the contract we
// want the defer to clean up after.
func TestBuildCleansStagingDirOnFailure(t *testing.T) {
	a := newSeededApp(t)
	out := filepath.Join(t.TempDir(), "public")

	// First build succeeds and seeds the live snapshot.
	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("initial Build: %v", err)
	}

	// Drop messages so writeEntries fails after staging is created.
	if _, err := a.DB.ExecContext(context.Background(), `DROP TABLE messages`); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuild.Build(context.Background(), a.Store, rebuild.Options{OutDir: out, WID: 1}); err == nil {
		t.Fatal("expected Build to fail with messages dropped")
	}

	dirEntries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range dirEntries {
		name := de.Name()
		if strings.HasPrefix(name, ".sb-rebuild-") {
			t.Errorf("staging dir leaked after failure: %s", name)
		}
		if strings.HasPrefix(name, ".sb-backup-") {
			t.Errorf("backup dir leaked after failure: %s", name)
		}
	}
}

// TestBuildPicksUpCustomTagChangesOnNextRebuild verifies the rebuild
// re-reads custom tags every run, not just once. The first rebuild
// emits the original value; updating the row and building again
// must change the static HTML accordingly.
func TestBuildPicksUpCustomTagChangesOnNextRebuild(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()

	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO site_custom_tags (wid, name, value) VALUES (?, ?, ?)`,
		1, "custom_swap", "<span>v1</span>"); err != nil {
		t.Fatalf("insert custom tag: %v", err)
	}
	if _, err := a.DB.ExecContext(ctx,
		`UPDATE templates SET main_body = main_body || '\n<div>{custom_swap}</div>' WHERE is_active = 1`); err != nil {
		t.Fatalf("update template: %v", err)
	}

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("first Build: %v", err)
	}
	first, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatalf("read first index.html: %v", err)
	}
	if !strings.Contains(string(first), "<span>v1</span>") {
		t.Fatalf("first build missing v1; body:\n%s", string(first))
	}

	// Mutate the tag value and rebuild — the static output must reflect it.
	if _, err := a.DB.ExecContext(ctx,
		`UPDATE site_custom_tags SET value = ? WHERE name = ?`,
		"<span>v2</span>", "custom_swap"); err != nil {
		t.Fatalf("update custom tag: %v", err)
	}
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("second Build: %v", err)
	}
	second, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatalf("read second index.html: %v", err)
	}
	if strings.Contains(string(second), "<span>v1</span>") {
		t.Errorf("second build still contains stale v1 value; body:\n%s", string(second))
	}
	if !strings.Contains(string(second), "<span>v2</span>") {
		t.Errorf("second build missing v2; body:\n%s", string(second))
	}
}

// TestBuildFlatPagesCoexistWithEntryRoutes plants a flat page,
// entries, categories, tags, and archives all in the same OutDir
// and asserts every output bucket lands under its expected path.
// The promotion-order assumption is "deepest pages first, then
// known managed subtrees, then asset top-level files" — a regression
// would surface as a missing or overwritten directory.
func TestBuildFlatPagesCoexistWithEntryRoutes(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()
	now := time.Now().Unix()

	if _, err := a.DB.ExecContext(ctx,
		`INSERT INTO pages (wid, author_id, title, body, format, slug, template_id, sort_order, status, og_bg_image_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "About", "<p>about</p>", "html", "/about", 0, 0, 1, "", now, now); err != nil {
		t.Fatalf("insert page: %v", err)
	}

	out := filepath.Join(t.TempDir(), "public")
	rep, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if rep.Pages != 1 {
		t.Errorf("rep.Pages = %d, want 1", rep.Pages)
	}
	if rep.Entries == 0 || rep.Categories == 0 || rep.ArchiveYear == 0 {
		t.Errorf("expected entries/categories/archives also rendered; rep=%+v", rep)
	}
	for _, p := range []string{
		"index.html",
		"about/index.html",
		"entry/1/index.html",
		"category/news/index.html",
		"rss.xml",
		"atom.xml",
	} {
		if _, err := os.Stat(filepath.Join(out, p)); err != nil {
			t.Errorf("missing %s after coexist build: %v", p, err)
		}
	}
}

// TestBuildEntryUsesCategoryTemplatePin verifies the static rebuild mirrors
// SB3's per-entry template priority: an entry whose main category carries a
// template pin must be rendered with that template (EntryBody preferred),
// not with the active template.
func TestBuildEntryUsesCategoryTemplatePin(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()
	now := time.Now().Unix()

	// Add a category-specific template with a distinct EntryBody marker.
	res, err := a.DB.ExecContext(ctx, `
		INSERT INTO templates (wid, name, is_active, main_body, entry_body, css, info, sort_order, created_at, updated_at)
		VALUES (1, 'cat-tmpl', 0,
			'<!-- BEGIN entry -->'||char(10)||'CATEGORY_MAIN:{entry_title}'||char(10)||'<!-- END entry -->'||char(10),
			'<!-- BEGIN entry -->'||char(10)||'CATEGORY_ENTRY:{entry_title}'||char(10)||'<!-- END entry -->'||char(10),
			'', '', 0, ?, ?)`, now, now)
	if err != nil {
		t.Fatal(err)
	}
	catTmplID, _ := res.LastInsertId()

	// Override the active template with an identifiable marker.
	if _, err := a.DB.ExecContext(ctx, `UPDATE templates SET
		main_body = '<!-- BEGIN entry -->'||char(10)||'ACTIVE:{entry_title}'||char(10)||'<!-- END entry -->'||char(10),
		entry_body = ''
		WHERE is_active = 1`); err != nil {
		t.Fatal(err)
	}

	// Add a category pinned to catTmplID.
	res, err = a.DB.ExecContext(ctx, `
		INSERT INTO categories (wid, parent_id, name, slug, sort_order, template_id, created_at, updated_at)
		VALUES (1, 0, 'Pinned', 'pinned', 0, ?, ?, ?)`, catTmplID, now, now)
	if err != nil {
		t.Fatal(err)
	}
	catID, _ := res.LastInsertId()

	// Add a published entry in that category.
	res, err = a.DB.ExecContext(ctx, `
		INSERT INTO entries (wid, author_id, category_id, title, body, more, format, status, posted_at, created_at, updated_at)
		VALUES (1, 1, ?, 'PinnedEntry', '<p>body</p>', '', 'html', 1, ?, ?, ?)`,
		catID, now, now, now)
	if err != nil {
		t.Fatal(err)
	}
	entryID, _ := res.LastInsertId()

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	page, err := os.ReadFile(filepath.Join(out, "entry", strconv.FormatInt(entryID, 10), "index.html"))
	if err != nil {
		t.Fatalf("read entry page: %v", err)
	}
	s := string(page)

	if !strings.Contains(s, "CATEGORY_ENTRY:PinnedEntry") {
		t.Errorf("expected category EntryBody in static output; body:\n%s", s)
	}
	if strings.Contains(s, "ACTIVE:") {
		t.Errorf("active template must not appear in static output; body:\n%s", s)
	}
	if strings.Contains(s, "CATEGORY_MAIN:") {
		t.Errorf("EntryBody should beat MainBody in static output; body:\n%s", s)
	}
}

// TestBuildEntryFallsBackToActiveTmplWhenNoCategoryPin confirms that entries
// in a category without a template pin are rendered with the active template.
func TestBuildEntryFallsBackToActiveTmplWhenNoCategoryPin(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()

	if _, err := a.DB.ExecContext(ctx, `UPDATE templates SET
		main_body = '<!-- BEGIN entry -->'||char(10)||'ACTIVE:{entry_title}'||char(10)||'<!-- END entry -->'||char(10),
		entry_body = ''
		WHERE is_active = 1`); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	page, err := os.ReadFile(filepath.Join(out, "entry/1/index.html"))
	if err != nil {
		t.Fatalf("read entry page: %v", err)
	}
	if !strings.Contains(string(page), "ACTIVE:") {
		t.Errorf("expected active template for unpinned category; body:\n%s", string(page))
	}
}

// TestRebuildPrevNextTiebreakAndHiddenSkip verifies two edge cases:
//  1. When two entries share the same posted_at, prev/next resolves by
//     id DESC (matching Prev/NextPublishedEntry SQL).
//  2. A hidden-category entry between two visible entries is skipped in
//     the prev/next chain so the visible neighbours link directly.
func TestRebuildPrevNextTiebreakAndHiddenSkip(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()

	// Create a hidden category.
	now := time.Now().Unix()
	res, err := a.DB.ExecContext(ctx, `
		INSERT INTO categories (wid, parent_id, name, slug, sort_order, hidden, created_at, updated_at)
		VALUES (1, 0, 'Hidden', 'hidden', 0, 1, ?, ?)`, now, now)
	if err != nil {
		t.Fatal(err)
	}
	hiddenCat, _ := res.LastInsertId()

	// All three entries share the same posted_at so ordering depends on
	// id tie-break alone. Insert order: visibleA (oldest), hiddenB,
	// visibleC (newest).
	sharedPosted := now

	// visibleA — seeded entry 1 is already present, but we need known
	// ids for assertions, so we insert fresh entries after clearing the
	// seeded ones.
	if _, err := a.DB.ExecContext(ctx, `DELETE FROM entries WHERE wid = 1`); err != nil {
		t.Fatal(err)
	}

	ra, err := a.DB.ExecContext(ctx, `
		INSERT INTO entries (wid, author_id, category_id, title, body, more, format, status, posted_at, created_at, updated_at)
		VALUES (1, 1, 1, 'VISIBLE-A', '<p>a</p>', '', '', 1, ?, ?, ?)`,
		sharedPosted, now, now)
	if err != nil {
		t.Fatal(err)
	}
	visibleAID, _ := ra.LastInsertId()

	rb, err := a.DB.ExecContext(ctx, `
		INSERT INTO entries (wid, author_id, category_id, title, body, more, format, status, posted_at, created_at, updated_at)
		VALUES (1, 1, ?, 'HIDDEN-B', '<p>b</p>', '', '', 1, ?, ?, ?)`,
		hiddenCat, sharedPosted, now, now)
	if err != nil {
		t.Fatal(err)
	}
	_ /*hiddenBID*/, _ = rb.LastInsertId()

	rc, err := a.DB.ExecContext(ctx, `
		INSERT INTO entries (wid, author_id, category_id, title, body, more, format, status, posted_at, created_at, updated_at)
		VALUES (1, 1, 1, 'VISIBLE-C', '<p>c</p>', '', '', 1, ?, ?, ?)`,
		sharedPosted, now, now)
	if err != nil {
		t.Fatal(err)
	}
	visibleCID, _ := rc.LastInsertId()

	out := filepath.Join(t.TempDir(), "public")
	if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	// visibleC (newest id) is at the front of the DESC list.
	//   prev = visibleA (older, i+1), next = nil (edge, i-1 out of bounds).
	pageC, err := os.ReadFile(filepath.Join(out, "entry", strconv.FormatInt(visibleCID, 10), "index.html"))
	if err != nil {
		t.Fatalf("read visibleC page: %v", err)
	}
	sC := string(pageC)
	if !strings.Contains(sC, "« VISIBLE-A") { // prev = older
		t.Errorf("visibleC: expected prev link to VISIBLE-A (older), got:\n%s", sC)
	}
	if strings.Contains(sC, "VISIBLE-C »") {
		t.Errorf("visibleC: must not have next link (newest entry), got:\n%s", sC)
	}

	// visibleA (oldest id) is at the back of the DESC list.
	//   prev = nil (edge, i+1 out of bounds), next = visibleC (newer, i-1).
	pageA, err := os.ReadFile(filepath.Join(out, "entry", strconv.FormatInt(visibleAID, 10), "index.html"))
	if err != nil {
		t.Fatalf("read visibleA page: %v", err)
	}
	sA := string(pageA)
	if !strings.Contains(sA, "VISIBLE-C »") { // next = newer
		t.Errorf("visibleA: expected next link to VISIBLE-C (newer), got:\n%s", sA)
	}
	if strings.Contains(sA, "« VISIBLE-A") {
		t.Errorf("visibleA: must not have prev link (oldest entry), got:\n%s", sA)
	}
}

// silence unused import lint when test-only helpers drift
var _ = sql.Open

func TestBuildEmitsAnalyticsBeaconOnlyWhenAsked(t *testing.T) {
	a := newSeededApp(t)
	ctx := context.Background()
	if _, err := a.DB.ExecContext(ctx,
		`UPDATE templates SET main_body = main_body || '\n<footer>{analytics_beacon}</footer>' WHERE is_active = 1`); err != nil {
		t.Fatalf("update template: %v", err)
	}

	for _, enabled := range []bool{true, false} {
		out := filepath.Join(t.TempDir(), "public")
		if _, err := rebuild.Build(ctx, a.Store, rebuild.Options{OutDir: out, WID: 1, AnalyticsBeacon: enabled}); err != nil {
			t.Fatalf("Build: %v", err)
		}
		for _, page := range []string{"index.html", filepath.Join("entry", "1", "index.html")} {
			body, err := os.ReadFile(filepath.Join(out, page))
			if err != nil {
				t.Fatalf("read %s: %v", page, err)
			}
			if got := strings.Contains(string(body), "navigator.sendBeacon("); got != enabled {
				t.Errorf("AnalyticsBeacon=%v: %s has the beacon script = %v", enabled, page, got)
			}
			if strings.Contains(string(body), "{analytics_beacon}") {
				t.Errorf("AnalyticsBeacon=%v: %s leaks the raw tag", enabled, page)
			}
		}
	}
}
