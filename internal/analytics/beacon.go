package analytics

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// BeaconPath is where the {analytics_beacon} script posts, relative to the
// weblog's base URL.
const BeaconPath = "analytics/beacon"

const (
	beaconMaxBytes = 4 << 10
	maxPathLen     = 1024
)

// ServeBeacon records the page a statically served HTML file was opened
// on. The browser posts the page's URL and document.referrer as a form,
// because the request's own Referer is the page itself. It answers 204
// whether or not the view was recorded, and 400 only for a body it cannot
// read. Callers must mount it behind the same-origin guard and after
// Middleware, which supplies the visitor cookie.
func (s *Store) ServeBeacon(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, beaconMaxBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad beacon", http.StatusBadRequest)
		return
	}
	if v, ok := s.beaconView(r); ok {
		ctx := context.WithoutCancel(r.Context())
		v.EntryID = s.entryIDForRequest(ctx, v.Path)
		if err := s.Record(ctx, v); err != nil {
			log.Printf("analytics: beacon: %v", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Store) beaconView(r *http.Request) (View, bool) {
	if s == nil || s.db == nil {
		return View{}, false
	}
	if s.excludeRequest != nil && s.excludeRequest(r) {
		return View{}, false
	}
	page, err := url.Parse(r.PostForm.Get("u"))
	if err != nil {
		return View{}, false
	}
	path, ok := s.beaconPagePath(page.Path)
	if !ok {
		return View{}, false
	}
	return View{
		VisitorID: visitorIDFrom(r),
		Path:      path,
		Agent:     ClassifyAgent(r.UserAgent()),
		Source:    classifySource(r.PostForm.Get("r"), page.Query().Get("utm_source"), r.Host, s.siteHosts),
	}, true
}

// storablePath refuses what should not be written to the database as a
// path: both the beacon body and a request URL that missed are supplied by
// the client.
func storablePath(p string) bool {
	if !strings.HasPrefix(p, "/") || len(p) > maxPathLen || !utf8.ValidString(p) {
		return false
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// beaconPagePath turns a browser location path into the form the
// middleware records: site prefix stripped and a static host's explicit
// index.html dropped, so a page counts under one path however it was
// served. A path the middleware would never record is refused, since the
// body is client-supplied.
func (s *Store) beaconPagePath(p string) (string, bool) {
	if !storablePath(p) {
		return "", false
	}
	for _, pref := range s.pathPrefixes {
		if p == pref {
			p = "/"
			break
		}
		if strings.HasPrefix(p, pref+"/") {
			p = p[len(pref):]
			break
		}
	}
	if strings.HasSuffix(p, "/index.html") {
		p = strings.TrimSuffix(p, "index.html")
	}
	if isSkippedPath(p) {
		return "", false
	}
	return p, true
}
