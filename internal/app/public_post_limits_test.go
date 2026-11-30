package app_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func commentErrFromLocation(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303; body:\n%s", w.Code, w.Body.String())
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse Location %q: %v", w.Header().Get("Location"), err)
	}
	return loc.Query().Get("err")
}

func TestCommentAuthorFieldLimits(t *testing.T) {
	t.Parallel()
	urlAt := func(n int) string {
		const prefix = "https://example.com/"
		return prefix + strings.Repeat("a", n-len(prefix))
	}
	cases := []struct {
		name    string
		field   string
		value   string
		wantErr string
	}{
		{"name at limit", "name", strings.Repeat("a", 256), ""},
		{"name over limit", "name", strings.Repeat("a", 257), "お名前が長すぎます。"},
		{"multibyte name over limit", "name", strings.Repeat("あ", 86), "お名前が長すぎます。"},
		{"email at limit", "email", strings.Repeat("a", 242) + "@example.com", ""},
		{"email over limit", "email", strings.Repeat("a", 243) + "@example.com", "メールアドレスが長すぎます。"},
		{"url at limit", "url", urlAt(2048), ""},
		{"url over limit", "url", urlAt(2049), "URL が長すぎます。"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := newTestApp(t)
			fields := url.Values{
				"name":        {"visitor"},
				"description": {"field limit test"},
			}
			fields.Set(tc.field, tc.value)
			w := submitComment(t, a.Handler(), 1, fields)

			gotErr := commentErrFromLocation(t, w)
			if gotErr != tc.wantErr {
				t.Errorf("err = %q, want %q", gotErr, tc.wantErr)
			}
			wantSaved := int64(0)
			if tc.wantErr == "" {
				wantSaved = 1
			}
			if n := countMessages(t, a); n != wantSaved {
				t.Errorf("saved %d comments, want %d", n, wantSaved)
			}
		})
	}
}

// The padding sits in a field the handler never reads, so only the
// whole-request cap can be what rejects it.
func TestCommentRequestOverLimitRejected(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	w := submitComment(t, a.Handler(), 1, url.Values{
		"name":        {"visitor"},
		"description": {"oversized request"},
		"padding":     {strings.Repeat("a", 64<<10)},
	})

	if gotErr := commentErrFromLocation(t, w); gotErr != "コメントが長すぎます。" {
		t.Errorf("err = %q, want the too-long message", gotErr)
	}
	if n := countMessages(t, a); n != 0 {
		t.Errorf("oversized request saved %d comments, want 0", n)
	}
}

func TestStampRequestOverLimitRejected(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	h := a.Handler()
	csrfCookie, token := fetchCSRF(t, h)
	form := url.Values{
		"csrf_token": {token},
		"kind":       {"heart"},
		"padding":    {strings.Repeat("a", 64<<10)},
	}
	req := httptest.NewRequest("POST", "/entry/1/stamp", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", testPublicOrigin)
	req.RemoteAddr = "192.168.0.1:1"
	req.AddCookie(csrfCookie)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", w.Code)
	}
	var total int64
	if err := a.DB.QueryRow(`SELECT stamps_count FROM entries WHERE id = 1`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 0 {
		t.Errorf("stamps_count = %d, want 0", total)
	}
}
