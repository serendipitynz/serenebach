package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/serendipitynz/serenebach/internal/domain"
	"github.com/serendipitynz/serenebach/internal/session"
	"github.com/serendipitynz/serenebach/internal/storage/repo"
)

func postEntryBulk(t *testing.T, h *Handler, u *domain.User, action string, ids []int64, extra url.Values) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"bulk_action": {action}}
	for _, id := range ids {
		form.Add("ids", strconv.FormatInt(id, 10))
	}
	for k, vs := range extra {
		form[k] = vs
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/entries/bulk", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req = req.WithContext(session.WithUser(req.Context(), u))
	rec := httptest.NewRecorder()
	h.entryBulk(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302; body: %s", rec.Code, rec.Body.String())
	}
	return rec
}

func bulkRedirectQuery(t *testing.T, rec *httptest.ResponseRecorder) url.Values {
	t.Helper()
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse Location: %v", err)
	}
	if loc.Path != "/admin/entries" {
		t.Errorf("redirect path = %q, want /admin/entries", loc.Path)
	}
	return loc.Query()
}

func loadEntry(t *testing.T, h *Handler, id int64) *domain.Entry {
	t.Helper()
	e, err := h.Store.EntryByID(context.Background(), 1, id)
	if err != nil {
		t.Fatalf("EntryByID(%d): %v", id, err)
	}
	return e
}

var bulkAdmin = &domain.User{ID: 1, Name: "admin", Role: domain.RoleAdmin}

func TestEntryBulk_CommentModeChangesOnlySelected(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	a := seedEntryListRow(t, h, "a", "", 1, 30)
	b := seedEntryListRow(t, h, "b", "", 1, 20)
	c := seedEntryListRow(t, h, "c", "", 1, 10)

	rec := postEntryBulk(t, h, bulkAdmin, "comment:closed", []int64{a, b}, nil)

	for _, id := range []int64{a, b} {
		if got := loadEntry(t, h, id).CommentMode; got != domain.CommentClosed {
			t.Errorf("entry %d comment mode = %q, want closed", id, got)
		}
	}
	if got := loadEntry(t, h, c).CommentMode; got != domain.CommentDefault {
		t.Errorf("unselected entry comment mode = %q, want default", got)
	}
	q := bulkRedirectQuery(t, rec)
	if q.Get("ok") != "bulk" || q.Get("changed") != "2" || q.Get("skipped") != "0" || q.Get("failed") != "0" {
		t.Errorf("redirect query = %v, want ok=bulk changed=2 skipped=0 failed=0", q)
	}

	// Back to "default" is a real choice, not an absent value.
	postEntryBulk(t, h, bulkAdmin, "comment:default", []int64{a}, nil)
	if got := loadEntry(t, h, a).CommentMode; got != domain.CommentDefault {
		t.Errorf("comment mode after reset = %q, want default", got)
	}
}

func TestEntryBulk_EntriesAlreadyInStateAreNotCounted(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	a := seedEntryListRow(t, h, "a", "", 1, 20)
	b := seedEntryListRow(t, h, "b", "", 1, 10)
	postEntryBulk(t, h, bulkAdmin, "comment:open", []int64{a}, nil)

	rec := postEntryBulk(t, h, bulkAdmin, "comment:open", []int64{a, b}, nil)

	if q := bulkRedirectQuery(t, rec); q.Get("changed") != "1" {
		t.Errorf("changed = %q, want 1 (entry a was already open)", q.Get("changed"))
	}
}

func TestEntryBulk_Status(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	a := seedEntryListRow(t, h, "a", "", 1, 20)
	b := seedEntryListRow(t, h, "b", "", 1, 10)

	postEntryBulk(t, h, bulkAdmin, "status:0", []int64{a, b}, nil)
	for _, id := range []int64{a, b} {
		if got := loadEntry(t, h, id).Status; got != domain.EntryDraft {
			t.Errorf("entry %d status = %d, want draft", id, got)
		}
	}

	postEntryBulk(t, h, bulkAdmin, "status:-1", []int64{a}, nil)
	if got := loadEntry(t, h, a).Status; got != domain.EntryClosed {
		t.Errorf("status = %d, want closed", got)
	}

	postEntryBulk(t, h, bulkAdmin, "status:1", []int64{a, b}, nil)
	for _, id := range []int64{a, b} {
		if got := loadEntry(t, h, id).Status; got != domain.EntryPublished {
			t.Errorf("entry %d status = %d, want published", id, got)
		}
	}
}

func TestEntryBulk_Category(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	catID, err := h.Store.CreateCategory(context.Background(), domain.Category{WID: 1, ParentID: -1, Name: "diary"}, 0)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	a := seedEntryListRow(t, h, "a", "", 1, 20)
	b := seedEntryListRow(t, h, "b", "", 1, 10)

	postEntryBulk(t, h, bulkAdmin, "category:"+strconv.FormatInt(catID, 10), []int64{a, b}, nil)
	for _, id := range []int64{a, b} {
		if got := loadEntry(t, h, id).CategoryID; got != catID {
			t.Errorf("entry %d category = %d, want %d", id, got, catID)
		}
	}

	postEntryBulk(t, h, bulkAdmin, "category:-1", []int64{a}, nil)
	if got := loadEntry(t, h, a).CategoryID; got != domain.Uncategorized {
		t.Errorf("category = %d, want uncategorized", got)
	}
}

func TestEntryBulk_UnknownCategoryChangesNothing(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	a := seedEntryListRow(t, h, "a", "", 1, 10)
	before := loadEntry(t, h, a).CategoryID

	rec := postEntryBulk(t, h, bulkAdmin, "category:9999", []int64{a}, nil)

	if q := bulkRedirectQuery(t, rec); q.Get("ok") != "bulk-invalid" {
		t.Errorf("ok = %q, want bulk-invalid", q.Get("ok"))
	}
	if got := loadEntry(t, h, a).CategoryID; got != before {
		t.Errorf("category = %d, want unchanged %d", got, before)
	}
}

func TestEntryBulk_Delete(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	a := seedEntryListRow(t, h, "a", "", 1, 30)
	b := seedEntryListRow(t, h, "b", "", 1, 20)
	c := seedEntryListRow(t, h, "c", "", 1, 10)

	rec := postEntryBulk(t, h, bulkAdmin, "delete", []int64{a, b}, nil)

	for _, id := range []int64{a, b} {
		if _, err := h.Store.EntryByID(context.Background(), 1, id); !errors.Is(err, repo.ErrNotFound) {
			t.Errorf("entry %d: err = %v, want ErrNotFound", id, err)
		}
	}
	loadEntry(t, h, c)
	q := bulkRedirectQuery(t, rec)
	if q.Get("ok") != "bulk-deleted" || q.Get("changed") != "2" {
		t.Errorf("redirect query = %v, want ok=bulk-deleted changed=2", q)
	}
}

// A regular-tier author's list only shows their own entries, but the
// endpoint must not rely on that: a forged form naming someone else's
// entry has to leave it untouched.
func TestEntryBulk_RegularUserCannotTouchOthersEntries(t *testing.T) {
	regular := &domain.User{ID: 7, Name: "regular", Role: domain.RoleRegular}
	actions := []string{"comment:closed", "status:0", "category:-1", "delete"}
	for _, action := range actions {
		t.Run(action, func(t *testing.T) {
			h, _ := newAdminTestHandler(t)
			catID, err := h.Store.CreateCategory(context.Background(), domain.Category{WID: 1, ParentID: -1, Name: "diary"}, 0)
			if err != nil {
				t.Fatalf("CreateCategory: %v", err)
			}
			mine := seedEntryListRow(t, h, "mine", "", 7, 20)
			theirs := seedEntryListRow(t, h, "theirs", "", 8, 10)
			for _, id := range []int64{mine, theirs} {
				e := loadEntry(t, h, id)
				e.CategoryID = catID
				if err := h.Store.UpdateEntry(context.Background(), *e); err != nil {
					t.Fatalf("UpdateEntry: %v", err)
				}
			}
			before := *loadEntry(t, h, theirs)

			rec := postEntryBulk(t, h, regular, action, []int64{mine, theirs}, nil)

			q := bulkRedirectQuery(t, rec)
			if q.Get("changed") != "1" || q.Get("skipped") != "1" {
				t.Errorf("redirect query = %v, want changed=1 skipped=1", q)
			}
			after := loadEntry(t, h, theirs)
			if after.CommentMode != before.CommentMode || after.Status != before.Status || after.CategoryID != before.CategoryID {
				t.Errorf("other author's entry changed: before %+v, after %+v", before, *after)
			}
			if action == "delete" {
				if _, err := h.Store.EntryByID(context.Background(), 1, mine); !errors.Is(err, repo.ErrNotFound) {
					t.Errorf("own entry should be deleted, err = %v", err)
				}
			}
		})
	}
}

func TestEntryBulk_RejectsMissingSelectionOrAction(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	a := seedEntryListRow(t, h, "a", "", 1, 10)

	cases := []struct {
		name   string
		action string
		ids    []int64
	}{
		{"no entries", "comment:closed", nil},
		{"no action", "", []int64{a}},
		{"unknown action", "trackback:closed", []int64{a}},
		{"bad comment mode", "comment:sometimes", []int64{a}},
		{"bad status", "status:2", []int64{a}},
		{"delete with value", "delete:now", []int64{a}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := postEntryBulk(t, h, bulkAdmin, c.action, c.ids, nil)
			if q := bulkRedirectQuery(t, rec); q.Get("ok") != "bulk-invalid" {
				t.Errorf("ok = %q, want bulk-invalid", q.Get("ok"))
			}
		})
	}
	e := loadEntry(t, h, a)
	if e.CommentMode != domain.CommentDefault || e.Status != domain.EntryPublished {
		t.Errorf("entry changed by a rejected request: %+v", *e)
	}
}

func TestEntryBulk_MissingEntryIsSkipped(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	a := seedEntryListRow(t, h, "a", "", 1, 10)

	rec := postEntryBulk(t, h, bulkAdmin, "status:0", []int64{a, 9999}, nil)

	if q := bulkRedirectQuery(t, rec); q.Get("changed") != "1" || q.Get("skipped") != "1" {
		t.Errorf("redirect query = %v, want changed=1 skipped=1", q)
	}
}

func TestEntryBulk_RedirectKeepsListState(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	a := seedEntryListRow(t, h, "a", "", 1, 10)

	rec := postEntryBulk(t, h, bulkAdmin, "status:0", []int64{a}, url.Values{
		"q":    {"needle"},
		"sort": {"title"},
		"dir":  {"asc"},
		"page": {"2"},
	})

	q := bulkRedirectQuery(t, rec)
	for k, want := range map[string]string{"q": "needle", "sort": "title", "dir": "asc", "page": "2"} {
		if got := q.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestEntryList_RendersBulkFormAndResult(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	id := seedEntryListRow(t, h, "alpha", "", 1, 10)

	req := withAdmin(httptest.NewRequest(http.MethodGet, "/admin/entries?ok=bulk&changed=3&skipped=1&failed=0", nil))
	rec := httptest.NewRecorder()
	h.entryList(rec, req)

	body := rec.Body.String()
	for _, want := range []string{
		`action="/admin/entries/bulk"`,
		`id="entries-bulk"`,
		`value="comment:closed"`,
		`value="status:1"`,
		`value="category:-1"`,
		`value="delete"`,
		`name="ids" value="` + strconv.FormatInt(id, 10) + `" form="entries-bulk"`,
		"3 件の記事を変更しました",
		"見つからなかった 1 件",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if strings.Contains(body, "件は保存に失敗しました") {
		t.Error("failed=0 should not render the failure alert")
	}
}
