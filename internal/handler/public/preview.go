package public

import (
	"net/http"
	"strconv"

	"github.com/serendipitynz/serenebach/internal/domain"
	"github.com/serendipitynz/serenebach/internal/session"
)

// Query-param names driving admin preview mode. Match SB3's `tid=`
// spirit (a single URL knob forces a dynamic render) but live under
// a `__sb_` namespace so they can't collide with author-chosen slugs
// or template tag values.
const (
	previewDraftParam    = "__sb_preview"
	previewTemplateParam = "__sb_template"
)

// previewOverride carries the two knobs the admin preview buttons
// can flip on a public request. Zero values mean "no override" — the
// page renders exactly as an anonymous visitor would see it.
type previewOverride struct {
	// AllowDraft lifts the EntryDraft / EntryClosed rejections in
	// the /entry/{key} handler. Only forEntry sets it: who may see an
	// unpublished entry depends on its author, which is unknown until
	// the entry is loaded, so a caller that skips forEntry gets the
	// strict 404 / 410 contract rather than an unchecked draft.
	AllowDraft bool
	// TemplateID swaps the active template for this one request —
	// the authoritative DB row is not touched. Admin confirms a
	// template candidate against the live site without having to
	// mark it "use" first.
	TemplateID int64

	draftRequested bool
	viewer         *domain.User
}

// Active reports whether any preview knob is flipped, so callers can
// decide to set no-store / noindex response headers.
func (p previewOverride) Active() bool { return p.AllowDraft || p.TemplateID > 0 }

// previewFromRequest parses the preview query params against the
// session user. A template swap needs the design capability, matching
// the /admin/templates routes it is launched from; a draft request is
// only recorded here and resolved by forEntry. Knobs the caller may not
// use collapse silently to the zero value, so a leaked preview link
// never exposes drafts or unused templates.
func previewFromRequest(r *http.Request) previewOverride {
	// Short-circuit when nothing is on the URL to avoid the ctx lookup
	// for every public page render.
	q := r.URL.Query()
	draftRaw := q.Get(previewDraftParam)
	tmplRaw := q.Get(previewTemplateParam)
	if draftRaw == "" && tmplRaw == "" {
		return previewOverride{}
	}
	u := session.UserFrom(r.Context())
	if u == nil {
		return previewOverride{}
	}
	p := previewOverride{viewer: u}
	if draftRaw == "1" || draftRaw == "true" {
		p.draftRequested = true
	}
	if tmplRaw != "" && u.CanManageDesign() {
		if id, err := strconv.ParseInt(tmplRaw, 10, 64); err == nil && id > 0 {
			p.TemplateID = id
		}
	}
	return p
}

// forEntry grants a requested draft preview only to a viewer who may
// edit the entry, the same rule as the admin edit screen.
func (p previewOverride) forEntry(authorID int64) previewOverride {
	p.AllowDraft = p.draftRequested && p.viewer != nil && p.viewer.CanEditEntry(authorID)
	return p
}

// markPreviewResponse stamps no-store + noindex on a response known
// to carry preview data. Keeps admin drafts out of shared caches and
// search indexes even if a preview URL accidentally leaks.
func markPreviewResponse(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
}
