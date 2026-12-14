package app_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func TestAdminEntriesBulkRequiresCSRFToken(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	cookies := login(t, a.Handler(), "admin", "changeme")

	form := url.Values{"bulk_action": {"comment:closed"}, "ids": {"1"}}
	req := httptest.NewRequest("POST", "/admin/entries/bulk", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	var mode string
	if err := a.DB.QueryRow(`SELECT comment_mode FROM entries WHERE id = 1`).Scan(&mode); err != nil {
		t.Fatalf("select: %v", err)
	}
	if mode == "closed" {
		t.Error("entry changed without a CSRF token")
	}
}

func TestAdminEntriesBulkChangesThroughRouter(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	cookies := login(t, a.Handler(), "admin", "changeme")

	form := url.Values{"bulk_action": {"comment:closed"}, "ids": {"1", "2"}}
	w := authedPOSTForm(t, a.Handler(), "/admin/entries/bulk", form, cookies)
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302; body:\n%s", w.Code, w.Body.String())
	}
	var closed int
	if err := a.DB.QueryRow(`SELECT COUNT(*) FROM entries WHERE id IN (1, 2) AND comment_mode = 'closed'`).Scan(&closed); err != nil {
		t.Fatalf("select: %v", err)
	}
	if closed != 2 {
		t.Errorf("closed entries = %d, want 2", closed)
	}

	list := authedGET(t, a.Handler(), w.Header().Get("Location"), cookies)
	if !strings.Contains(list.Body.String(), "2 件の記事を変更しました") {
		t.Errorf("list page missing bulk result; body:\n%s", list.Body.String())
	}
}

// Each entry gets the event the single-entry handlers would send:
// publishing a draft announces entry.published, a change to an entry
// that stays published announces entry.updated, and deleting announces
// entry.deleted.
func TestAdminEntriesBulkDispatchesWebhooksPerEntry(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	a.Webhooks.AllowLoopback = true

	collector := newWebhookPayloadCollector()
	srv := httptest.NewServer(http.HandlerFunc(collector.handle))
	defer srv.Close()
	if _, err := a.DB.Exec(`INSERT INTO webhooks (wid, url, events, active, created_at, updated_at)
		VALUES (1, ?, '["entry.published","entry.updated","entry.deleted"]', 1, strftime('%s','now'), strftime('%s','now'))`, srv.URL); err != nil {
		t.Fatalf("insert webhook: %v", err)
	}
	if _, err := a.DB.Exec(`UPDATE entries SET status = 0 WHERE id = 1`); err != nil {
		t.Fatalf("draft entry 1: %v", err)
	}
	var published int
	if err := a.DB.QueryRow(`SELECT status FROM entries WHERE id = 2`).Scan(&published); err != nil || published != 1 {
		t.Fatalf("fixture: entry 2 should be published (status=%d, err=%v)", published, err)
	}

	cookies := login(t, a.Handler(), "admin", "changeme")
	post := func(action string, ids ...string) {
		t.Helper()
		w := authedPOSTForm(t, a.Handler(), "/admin/entries/bulk", url.Values{"bulk_action": {action}, "ids": ids}, cookies)
		if w.Code != http.StatusFound {
			t.Fatalf("%s: status = %d; body:\n%s", action, w.Code, w.Body.String())
		}
	}
	post("status:1", "1", "2")
	post("delete", "1")

	got := collector.waitFor(2, webhookDeliveryWait)
	events := make([]string, 0, len(got))
	for _, p := range got {
		data, _ := p["data"].(map[string]any)
		id, _ := data["id"].(float64)
		events = append(events, p["event"].(string)+"#"+strconv.Itoa(int(id)))
	}
	sort.Strings(events)
	want := []string{"entry.deleted#1", "entry.published#1"}
	if strings.Join(events, ",") != strings.Join(want, ",") {
		t.Errorf("events = %v, want %v (entry 2 was already published, so status:1 is no change)", events, want)
	}

	post("comment:closed", "2")
	got = collector.waitFor(3, webhookDeliveryWait)
	if len(got) != 3 || got[2]["event"] != "entry.updated" {
		t.Errorf("after comment change on a published entry, want a third delivery entry.updated; got %v", got)
	}
}
