package app_test

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const commentFormMarker = `<textarea name="description"`

func setWeblogCommentMode(t *testing.T, db *sql.DB, mode string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(),
		`UPDATE weblogs SET comment_mode = ? WHERE id = 1`, mode); err != nil {
		t.Fatal(err)
	}
}

func setEntryCommentMode(t *testing.T, db *sql.DB, entryID int64, mode string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(),
		`UPDATE entries SET comment_mode = ? WHERE id = ?`, mode, entryID); err != nil {
		t.Fatal(err)
	}
}

func entryCommentMode(t *testing.T, db *sql.DB, entryID int64) string {
	t.Helper()
	var mode string
	if err := db.QueryRowContext(context.Background(),
		`SELECT comment_mode FROM entries WHERE id = ?`, entryID).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	return mode
}

func TestEntryCommentModeOverridesWeblog(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		weblogMode  string
		entryMode   string
		wantCode    int
		wantForm    bool
		wantVisible bool // the submitted comment shows up without approval
	}{
		{"open entry on closed weblog", "closed", "open", http.StatusSeeOther, true, true},
		{"moderated entry on closed weblog", "closed", "moderated", http.StatusSeeOther, true, false},
		{"closed entry on open weblog", "open", "closed", http.StatusForbidden, false, false},
		{"moderated entry on open weblog", "open", "moderated", http.StatusSeeOther, true, false},
		{"default entry on open weblog", "open", "default", http.StatusSeeOther, true, true},
		{"default entry on closed weblog", "closed", "default", http.StatusForbidden, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := newTestApp(t)
			setWeblogCommentMode(t, a.DB, tc.weblogMode)
			setEntryCommentMode(t, a.DB, 1, tc.entryMode)

			before := httpGet(t, a.Handler(), "/entry/1/")
			if got := strings.Contains(before, commentFormMarker); got != tc.wantForm {
				t.Errorf("comment form rendered = %v, want %v", got, tc.wantForm)
			}

			body := "comment for " + tc.name
			w := submitComment(t, a.Handler(), 1, url.Values{
				"name":        {"visitor"},
				"description": {body},
			})
			if w.Code != tc.wantCode {
				t.Fatalf("submit status = %d, want %d", w.Code, tc.wantCode)
			}
			after := httpGet(t, a.Handler(), "/entry/1/")
			if got := strings.Contains(after, body); got != tc.wantVisible {
				t.Errorf("comment public right after submit = %v, want %v", got, tc.wantVisible)
			}
		})
	}
}

func TestAdminEntryFormCommentMode(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	setWeblogCommentMode(t, a.DB, "closed")
	cookie := login(t, a.Handler(), "admin", "changeme")

	newForm := authedGET(t, a.Handler(), "/admin/entries/new", cookie).Body.String()
	if !strings.Contains(newForm, `<select name="comment_mode">`) {
		t.Fatalf("comment mode select should render even when the weblog is closed")
	}
	if !strings.Contains(newForm, `<option value="default" selected>`) {
		t.Errorf("new entry should start on the default comment mode")
	}
	if !strings.Contains(newForm, "既定 (ブログの設定: closed)") {
		t.Errorf("default option should name the weblog's current mode")
	}

	base := url.Values{
		"title":       {"comment-mode-entry"},
		"body":        {"<p>x</p>"},
		"category_id": {"-1"},
		"status":      {"1"},
		"posted_at":   {"2026-04-19T12:00"},
	}
	w := authedPOSTForm(t, a.Handler(), "/admin/entries/new", base, cookie)
	if w.Code != http.StatusFound {
		t.Fatalf("create status = %d, body:\n%s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if i := strings.Index(loc, "?"); i >= 0 {
		loc = loc[:i]
	}
	id := entryIDFromEditPath(t, loc)
	if got := entryCommentMode(t, a.DB, id); got != "default" {
		t.Errorf("create without comment_mode stored %q, want default", got)
	}

	withMode := cloneValues(base)
	withMode.Set("comment_mode", "open")
	if w := authedPOSTForm(t, a.Handler(), loc, withMode, cookie); w.Code != http.StatusFound {
		t.Fatalf("update status = %d, body:\n%s", w.Code, w.Body.String())
	}
	if got := entryCommentMode(t, a.DB, id); got != "open" {
		t.Errorf("update with comment_mode=open stored %q", got)
	}
	editForm := authedGET(t, a.Handler(), loc, cookie).Body.String()
	if !strings.Contains(editForm, `<option value="open" selected>`) {
		t.Errorf("edit form should select the stored mode")
	}

	// A post without the field keeps the stored mode.
	if w := authedPOSTForm(t, a.Handler(), loc, base, cookie); w.Code != http.StatusFound {
		t.Fatalf("update without field status = %d", w.Code)
	}
	if got := entryCommentMode(t, a.DB, id); got != "open" {
		t.Errorf("update without comment_mode changed it to %q", got)
	}

	bad := cloneValues(base)
	bad.Set("comment_mode", "sometimes")
	if w := authedPOSTForm(t, a.Handler(), loc, bad, cookie); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "コメントモードの値が不正です。") {
		t.Errorf("invalid comment_mode should re-render with an error; status = %d", w.Code)
	}
	if got := entryCommentMode(t, a.DB, id); got != "open" {
		t.Errorf("invalid comment_mode was stored as %q", got)
	}
}

func TestCommentSettingsSaveDefaultMode(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	cookie := login(t, a.Handler(), "admin", "changeme")

	w := authedPOSTForm(t, a.Handler(), "/admin/comments/settings", url.Values{
		"comment_mode": {"closed"},
	}, cookie)
	if w.Code != http.StatusFound {
		t.Fatalf("save status = %d, body:\n%s", w.Code, w.Body.String())
	}
	var mode string
	if err := a.DB.QueryRow(`SELECT comment_mode FROM weblogs WHERE id = 1`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "closed" {
		t.Errorf("weblog comment_mode = %q, want closed", mode)
	}
	page := authedGET(t, a.Handler(), "/admin/comments/settings", cookie).Body.String()
	if !strings.Contains(page, "既定のコメントモード") {
		t.Errorf("settings page should label the weblog mode as the default comment mode")
	}
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	return out
}

func entryIDFromEditPath(t *testing.T, path string) int64 {
	t.Helper()
	rest := strings.TrimPrefix(path, "/admin/entries/")
	rest = strings.TrimSuffix(rest, "/edit")
	id, err := parseInt(rest)
	if err != nil || id == 0 {
		t.Fatalf("cannot read entry id from %q", path)
	}
	return id
}
