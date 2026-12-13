package admin

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/serendipitynz/serenebach/internal/domain"
	"github.com/serendipitynz/serenebach/internal/session"
	"github.com/serendipitynz/serenebach/internal/storage/repo"
)

// ---- bulk ---------------------------------------------------------------

type entryBulkKind int

const (
	bulkCommentMode entryBulkKind = iota + 1
	bulkStatus
	bulkCategory
	bulkDelete
)

// entryBulkAction is one option of the list page's "selected entries"
// select, parsed from its "<kind>:<value>" form.
type entryBulkAction struct {
	kind        entryBulkKind
	commentMode domain.CommentMode
	status      domain.EntryStatus
	categoryID  int64
}

// parseEntryBulkAction accepts only the values the list page offers. A
// category must still exist, so a stale page cannot point entries at a
// category deleted in the meantime.
func (h *Handler) parseEntryBulkAction(ctx context.Context, raw string) (entryBulkAction, bool) {
	kind, value, _ := strings.Cut(raw, ":")
	switch kind {
	case "delete":
		return entryBulkAction{kind: bulkDelete}, value == ""
	case "comment":
		mode := domain.CommentMode(value)
		return entryBulkAction{kind: bulkCommentMode, commentMode: mode}, mode.ValidForEntry()
	case "status":
		switch value {
		case "0":
			return entryBulkAction{kind: bulkStatus, status: domain.EntryDraft}, true
		case "1":
			return entryBulkAction{kind: bulkStatus, status: domain.EntryPublished}, true
		case "-1":
			return entryBulkAction{kind: bulkStatus, status: domain.EntryClosed}, true
		}
	case "category":
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return entryBulkAction{}, false
		}
		if id == domain.Uncategorized {
			return entryBulkAction{kind: bulkCategory, categoryID: id}, true
		}
		cats, err := h.Store.CategoriesByIDs(ctx, []int64{id})
		if err != nil {
			log.Printf("admin.parseEntryBulkAction: categories: %v", err)
			return entryBulkAction{}, false
		}
		if c, ok := cats[id]; ok && c.WID == h.wid() {
			return entryBulkAction{kind: bulkCategory, categoryID: id}, true
		}
	}
	return entryBulkAction{}, false
}

// apply mutates e in place and reports whether anything changed, so an
// entry already in the requested state is neither saved nor announced.
func (a entryBulkAction) apply(e *domain.Entry) bool {
	switch a.kind {
	case bulkCommentMode:
		current := e.CommentMode
		if !current.ValidForEntry() {
			current = domain.CommentDefault
		}
		if current == a.commentMode {
			return false
		}
		e.CommentMode = a.commentMode
	case bulkStatus:
		if e.Status == a.status {
			return false
		}
		e.Status = a.status
	case bulkCategory:
		if e.CategoryID == a.categoryID {
			return false
		}
		e.CategoryID = a.categoryID
	default:
		return false
	}
	return true
}

// parseBulkEntryIDs drops malformed and duplicate ids rather than
// rejecting the request: they can only come from a hand-edited form.
func parseBulkEntryIDs(raw []string) []int64 {
	seen := make(map[int64]bool, len(raw))
	ids := make([]int64, 0, len(raw))
	for _, s := range raw {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

// entryBulkResult counts what happened to the selected entries.
// Skipped covers entries the user may not touch and entries that no
// longer exist; Failed covers store errors.
type entryBulkResult struct {
	Changed int
	Skipped int
	Failed  int
}

// entryBulk applies one list-page action to every selected entry the
// user may edit (or delete), each through the same store call and
// webhook rule as the single-entry handlers. The static rebuild runs
// once at the end: it rebuilds the whole site, so running it per entry
// would only repeat the same work (and the busy guard would skip most
// of the runs anyway). Webhooks stay per entry because their payload
// describes one entry.
func (h *Handler) entryBulk(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	back := listURLState{
		BasePath: root(r) + "/admin/entries",
		Search:   repo.NormalizeSearch(r.PostFormValue("q")),
		SortKey:  repo.ParseEntrySortKey(r.PostFormValue("sort")).String(),
		SortDir:  sortDirString(repo.ParseSortDir(r.PostFormValue("dir"))),
	}
	if p, err := strconv.Atoi(r.PostFormValue("page")); err == nil {
		back.Page = p
	}

	ids := parseBulkEntryIDs(r.PostForm["ids"])
	action, ok := h.parseEntryBulkAction(r.Context(), r.PostFormValue("bulk_action"))
	if !ok || len(ids) == 0 {
		back.Extras = map[string]string{"ok": "bulk-invalid"}
		http.Redirect(w, r, back.encode(back), http.StatusFound)
		return
	}

	u := session.UserFrom(r.Context())
	var res entryBulkResult
	for _, id := range ids {
		e, err := h.Store.EntryByID(r.Context(), h.wid(), id)
		if err != nil {
			if errors.Is(err, repo.ErrNotFound) {
				res.Skipped++
				continue
			}
			log.Printf("admin.entryBulk: load %d: %v", id, err)
			res.Failed++
			continue
		}
		if action.kind == bulkDelete {
			if !u.CanDeleteEntry(e.AuthorID) {
				res.Skipped++
				continue
			}
			h.bulkDeleteEntry(r.Context(), *e, &res)
			continue
		}
		if !u.CanEditEntry(e.AuthorID) {
			res.Skipped++
			continue
		}
		h.bulkUpdateEntry(r.Context(), *e, action, &res)
	}
	if res.Changed > 0 {
		h.maybeAutoRebuild(r.Context())
	}

	flash := "bulk"
	if action.kind == bulkDelete {
		flash = "bulk-deleted"
	}
	back.Extras = map[string]string{
		"ok":      flash,
		"changed": strconv.Itoa(res.Changed),
		"skipped": strconv.Itoa(res.Skipped),
		"failed":  strconv.Itoa(res.Failed),
	}
	http.Redirect(w, r, back.encode(back), http.StatusFound)
}

func (h *Handler) bulkUpdateEntry(ctx context.Context, e domain.Entry, action entryBulkAction, res *entryBulkResult) {
	wasPublished := e.Status == domain.EntryPublished
	if !action.apply(&e) {
		return
	}
	if err := h.Store.UpdateEntry(ctx, e); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			res.Skipped++
			return
		}
		log.Printf("admin.entryBulk: save %d: %v", e.ID, err)
		res.Failed++
		return
	}
	res.Changed++
	switch {
	case e.Status == domain.EntryPublished && !wasPublished:
		h.dispatchEntryEvent(ctx, "entry.published", e)
	case e.Status == domain.EntryPublished && wasPublished:
		h.dispatchEntryEvent(ctx, "entry.updated", e)
	}
}

func (h *Handler) bulkDeleteEntry(ctx context.Context, e domain.Entry, res *entryBulkResult) {
	if err := h.Store.DeleteEntry(ctx, h.wid(), e.ID); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			res.Skipped++
			return
		}
		log.Printf("admin.entryBulk: delete %d: %v", e.ID, err)
		res.Failed++
		return
	}
	res.Changed++
	h.removeOGCard(e.ID)
	h.dispatchEntryEvent(ctx, "entry.deleted", e)
}

// parseEntryBulkResult reads back the counts entryBulk put on its
// redirect. They only drive the flash message, so junk reads as zero.
func parseEntryBulkResult(q url.Values) entryBulkResult {
	count := func(key string) int {
		n, err := strconv.Atoi(q.Get(key))
		if err != nil || n < 0 {
			return 0
		}
		return n
	}
	return entryBulkResult{
		Changed: count("changed"),
		Skipped: count("skipped"),
		Failed:  count("failed"),
	}
}
