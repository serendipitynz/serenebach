package app_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/serendipitynz/serenebach/internal/app"
	"github.com/serendipitynz/serenebach/internal/auth"
)

// /admin preview mode: `__sb_preview=1` unlocks drafts and closed
// entries for logged-in admins, `__sb_template=<id>` forces a template
// swap for the request. Both collapse silently on anonymous requests
// so a leaked URL can't expose unpublished content.

func TestPreviewDraftRequiresAdminSession(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	// Seeded entry 1 starts as published; flip to draft so the public
	// handler's normal 404 filter kicks in.
	if _, err := a.DB.ExecContext(context.Background(),
		`UPDATE entries SET status = 0 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}

	// Anonymous request with the preview flag must still 404 — the
	// flag is ignored without a session cookie.
	req := httptest.NewRequest("GET", "/entry/1/?__sb_preview=1", nil)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("anonymous preview status = %d, want 404", w.Code)
	}

	// Logged-in admin request with the flag sees the draft body.
	cookies := login(t, a.Handler(), "admin", "changeme")
	req = httptest.NewRequest("GET", "/entry/1/?__sb_preview=1", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("admin preview status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "ようこそ Serene Bach へ") {
		t.Errorf("admin preview missing entry body; body=%s", w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Errorf("preview response missing no-store Cache-Control: %q", got)
	}
	if got := w.Header().Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
		t.Errorf("preview response missing noindex X-Robots-Tag: %q", got)
	}
}

func TestPreviewDraftWithoutFlagStill404(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	if _, err := a.DB.ExecContext(context.Background(),
		`UPDATE entries SET status = 0 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	// Even an admin without the flag sees the canonical 404 — preview
	// is explicit, not implicit.
	cookies := login(t, a.Handler(), "admin", "changeme")
	req := httptest.NewRequest("GET", "/entry/1/", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("admin unflagged draft status = %d, want 404", w.Code)
	}
}

func TestPreviewTemplateOverrideRequiresAdminSession(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)

	// Seed a second template with a distinctive marker in its MainBody
	// so we can grep the response to tell which template rendered.
	// sbtemplate is strictly line-based — BEGIN/END blocks must sit on
	// their own lines, so the template body is multi-line rather than
	// a single string.
	marker := "PHASE-46-PREVIEW-TEMPLATE-MARKER"
	body := "<!doctype html>\n<html>\n<body>\n" + marker + "\n" +
		"<!-- BEGIN entry -->\n<h2>{entry_title}</h2>\n<!-- END entry -->\n" +
		"</body>\n</html>\n"
	res, err := a.DB.ExecContext(context.Background(), `
		INSERT INTO templates (wid, name, main_body, css, created_at, updated_at)
		VALUES (1, 'preview-candidate', ?, '', strftime('%s','now'), strftime('%s','now'))`, body)
	if err != nil {
		t.Fatalf("insert template: %v", err)
	}
	id, _ := res.LastInsertId()

	// Anonymous: the override must be ignored — marker must NOT appear.
	req := httptest.NewRequest("GET", "/?__sb_template="+itoa(int(id)), nil)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if strings.Contains(w.Body.String(), marker) {
		t.Fatalf("anonymous template override leaked marker into response")
	}

	// Admin: override takes effect — marker appears.
	cookies := login(t, a.Handler(), "admin", "changeme")
	req = httptest.NewRequest("GET", "/?__sb_template="+itoa(int(id)), nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("admin template preview status = %d, body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), marker) {
		t.Fatalf("admin template preview missing marker; body=%s", w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Errorf("template preview response missing no-store: %q", got)
	}
}

// insertPreviewUser adds a user whose password is "secret" and returns
// its id. role follows domain.Role: 1 admin, 2 power, 3 regular.
func insertPreviewUser(t *testing.T, a *app.App, name string, role int) int64 {
	t.Helper()
	hash, err := auth.HashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.DB.Exec(`INSERT INTO users (wid, name, display_name, email, password_hash, role, created_at, updated_at, list_visible, description_format)
		VALUES (1, ?, ?, '', ?, ?, strftime('%s','now'), strftime('%s','now'), 1, 'html')`, name, name, hash, role)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func insertPreviewEntry(t *testing.T, a *app.App, authorID int64, title string, status int) int64 {
	t.Helper()
	res, err := a.DB.Exec(`
		INSERT INTO entries (wid, author_id, category_id, title, body, more, format, status, posted_at, created_at, updated_at)
		VALUES (1, ?, 0, ?, '<p>x</p>', '', '', ?, strftime('%s','now'), strftime('%s','now'), strftime('%s','now'))`,
		authorID, title, status)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// TestPreviewDraftLimitedToEditors pins the draft preview to the admin
// edit-screen rule (domain.User.CanEditEntry): a regular author previews
// only their own unpublished entries, and gets the ordinary 404 / 410 for
// anyone else's, while power and admin users preview every entry.
func TestPreviewDraftLimitedToEditors(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	const adminID = 1
	regularID := insertPreviewUser(t, a, "regular", 3)
	insertPreviewUser(t, a, "power", 2)

	adminDraft := insertPreviewEntry(t, a, adminID, "ADMIN-DRAFT", 0)
	adminClosed := insertPreviewEntry(t, a, adminID, "ADMIN-CLOSED", -1)
	ownDraft := insertPreviewEntry(t, a, regularID, "REGULAR-DRAFT", 0)
	ownClosed := insertPreviewEntry(t, a, regularID, "REGULAR-CLOSED", -1)

	jars := map[string][]*http.Cookie{
		"regular": login(t, a.Handler(), "regular", "secret"),
		"power":   login(t, a.Handler(), "power", "secret"),
		"admin":   login(t, a.Handler(), "admin", "changeme"),
	}
	cases := []struct {
		user  string
		entry int64
		title string
		want  int
	}{
		{"regular", adminDraft, "ADMIN-DRAFT", http.StatusNotFound},
		{"regular", adminClosed, "ADMIN-CLOSED", http.StatusGone},
		{"regular", ownDraft, "REGULAR-DRAFT", http.StatusOK},
		{"regular", ownClosed, "REGULAR-CLOSED", http.StatusOK},
		{"power", adminDraft, "ADMIN-DRAFT", http.StatusOK},
		{"power", adminClosed, "ADMIN-CLOSED", http.StatusOK},
		{"admin", ownDraft, "REGULAR-DRAFT", http.StatusOK},
		{"admin", ownClosed, "REGULAR-CLOSED", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.user+" "+tc.title, func(t *testing.T) {
			w := authedGET(t, a.Handler(), "/entry/"+itoa(int(tc.entry))+"/?__sb_preview=1", jars[tc.user])
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d", w.Code, tc.want)
			}
			if tc.want == http.StatusOK && !strings.Contains(w.Body.String(), tc.title) {
				t.Errorf("preview body missing %q", tc.title)
			}
			if tc.want != http.StatusOK && strings.Contains(w.Body.String(), tc.title) {
				t.Errorf("rejected preview leaked %q", tc.title)
			}
		})
	}
}

// TestPreviewTemplateOverrideRequiresDesignRole limits __sb_template to
// users who can reach the /admin/templates screens that link to it.
func TestPreviewTemplateOverrideRequiresDesignRole(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	insertPreviewUser(t, a, "regular", 3)
	insertPreviewUser(t, a, "power", 2)

	marker := "DESIGN-ROLE-PREVIEW-TEMPLATE-MARKER"
	body := "<!doctype html>\n<html>\n<body>\n" + marker + "\n" +
		"<!-- BEGIN entry -->\n<h2>{entry_title}</h2>\n<!-- END entry -->\n" +
		"</body>\n</html>\n"
	res, err := a.DB.ExecContext(context.Background(), `
		INSERT INTO templates (wid, name, main_body, css, created_at, updated_at)
		VALUES (1, 'preview-candidate', ?, '', strftime('%s','now'), strftime('%s','now'))`, body)
	if err != nil {
		t.Fatalf("insert template: %v", err)
	}
	id, _ := res.LastInsertId()
	path := "/?__sb_template=" + itoa(int(id))

	w := authedGET(t, a.Handler(), path, login(t, a.Handler(), "regular", "secret"))
	if w.Code != http.StatusOK {
		t.Fatalf("regular status = %d, want 200", w.Code)
	}
	if strings.Contains(w.Body.String(), marker) {
		t.Errorf("regular user's template override took effect")
	}

	w = authedGET(t, a.Handler(), path, login(t, a.Handler(), "power", "secret"))
	if w.Code != http.StatusOK {
		t.Fatalf("power status = %d, want 200", w.Code)
	}
	if !strings.Contains(w.Body.String(), marker) {
		t.Errorf("power user's template override did not take effect")
	}
}
