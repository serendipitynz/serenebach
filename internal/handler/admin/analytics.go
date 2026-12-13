package admin

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/serendipitynz/serenebach/internal/analytics"
	"github.com/serendipitynz/serenebach/internal/csrf"
	"github.com/serendipitynz/serenebach/internal/session"
	"github.com/serendipitynz/serenebach/internal/storage/repo"
)

// analyticsWindowDays is the fixed list of selectable spans on the
// analytics page. Labels are resolved per-request via the i18n bundle
// so a switch to en doesn't leak the JP labels.
var analyticsWindowDays = []int{7, 30, 90}

type analyticsWindow struct {
	Label string
	Days  int
}

// localizedAnalyticsWindows resolves the standard window list against
// the active locale so the template can iterate { .Label, .Days }
// without knowing about i18n keys.
func localizedAnalyticsWindows(r *http.Request) []analyticsWindow {
	out := make([]analyticsWindow, 0, len(analyticsWindowDays))
	for _, d := range analyticsWindowDays {
		out = append(out, analyticsWindow{
			Label: tr(r, fmt.Sprintf("analytics.window.%d", d)),
			Days:  d,
		})
	}
	return out
}

// topRow is analytics.EntryHit decorated with the entry title so the
// dashboard can surface something friendlier than "entry 123".
type topRow struct {
	analytics.EntryHit
	Title string
}

type analyticsPageData struct {
	pageBase
	Disabled    bool
	CurrentDays int
	CurrentSort analytics.TopEntrySort
	Windows     []analyticsWindow
	Summary     *analytics.Summary
	// VisitorsSinceLabel is set when the visitor cards cover less than the
	// window because older raw rows are past retention.
	VisitorsSinceLabel string
	Top                []topRow
	Daily              []analytics.DayPoint
	Chart              lineChart
	Compare            periodComparison
	// HasDaily is true when any day has views of any class: the chart
	// draws readers only, but the table also lists crawler views.
	HasDaily    bool
	Agents      []analytics.ClassCount
	AgentTotal  int64
	Sources     []analytics.ClassCount
	SourceTotal int64
	Referrers   []analytics.SourceCount
	UTMSources  []analytics.SourceCount
	NotFound    analytics.NotFoundReport
	// NotFoundSinceLabel is set when the 404 list starts later than the
	// window because older days are past retention.
	NotFoundSinceLabel string
}

// analyticsTopSources is how many hosts / utm_source values the inflow
// panel lists.
const analyticsTopSources = 10

const analyticsNotFoundPaths = 20

func (h *Handler) mountAnalytics(r chi.Router) {
	r.Get("/analytics", h.analyticsHome)
	r.Get("/analytics/entries/{id}", h.analyticsEntry)
}

// analyticsDays reads ?days=, accepting 1..365 and falling back to 30.
func analyticsDays(r *http.Request) int {
	if n, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && n > 0 && n <= 365 {
		return n
	}
	return 30
}

func analyticsSince(days int) time.Time {
	return time.Now().Add(-time.Duration(days) * 24 * time.Hour)
}

func (h *Handler) analyticsHome(w http.ResponseWriter, r *http.Request) {
	data := analyticsPageData{
		pageBase: pageBase{
			Title:      tr(r, "analytics.title"),
			ActiveMenu: "analytics",
			CSRFToken:  csrf.Token(r.Context()),
			User:       session.UserFrom(r.Context()),
		},
		CurrentDays: 30,
		Windows:     localizedAnalyticsWindows(r),
	}
	if h.Analytics == nil {
		data.Disabled = true
		renderMain(w, r, pageAnalytics, data)
		return
	}
	data.CurrentDays = analyticsDays(r)
	data.CurrentSort = parseTopSort(r.URL.Query().Get("sort"))

	since := analyticsSince(data.CurrentDays)

	sum, err := h.Analytics.Summarise(r.Context(), since)
	if err != nil {
		log.Printf("admin.analytics: summary: %v", err)
		http.Error(w, "failed to load analytics", http.StatusInternalServerError)
		return
	}
	data.Summary = sum
	if sum.VisitorsSince.After(sum.Since) {
		data.VisitorsSinceLabel = sum.VisitorsSince.Format("2006-01-02")
	}

	hits, err := h.Analytics.TopEntries(r.Context(), h.Store.DB(), since, 10, data.CurrentSort)
	if err != nil {
		log.Printf("admin.analytics: top: %v", err)
	}
	data.Top = h.enrichTopRows(r, hits)

	if daily, err := h.Analytics.DailySeries(r.Context(), since); err != nil {
		log.Printf("admin.analytics: daily: %v", err)
	} else {
		data.Daily = daily
		data.Chart = siteChart(r, daily)
		for _, d := range daily {
			if d.Views > 0 || d.BotViews > 0 {
				data.HasDaily = true
				break
			}
		}
	}
	if cmp, err := h.Analytics.ComparePeriods(r.Context(), since); err != nil {
		log.Printf("admin.analytics: compare: %v", err)
	} else {
		data.Compare = newPeriodComparison(cmp)
	}

	h.loadAnalyticsBreakdowns(r, since, &data)

	renderMain(w, r, pageAnalytics, data)
}

// loadAnalyticsBreakdowns fills the client and inflow panels. A failing
// query leaves its panel empty rather than failing the page.
func (h *Handler) loadAnalyticsBreakdowns(r *http.Request, since time.Time, data *analyticsPageData) {
	ctx := r.Context()
	if agents, err := h.Analytics.AgentBreakdown(ctx, since); err != nil {
		log.Printf("admin.analytics: agents: %v", err)
	} else {
		data.Agents, data.AgentTotal = agents, sumClassViews(agents)
	}
	if sources, err := h.Analytics.SourceBreakdown(ctx, since); err != nil {
		log.Printf("admin.analytics: sources: %v", err)
	} else {
		data.Sources, data.SourceTotal = sources, sumClassViews(sources)
	}
	if refs, err := h.Analytics.TopReferrers(ctx, since, analyticsTopSources); err != nil {
		log.Printf("admin.analytics: referrers: %v", err)
	} else {
		data.Referrers = refs
	}
	if utms, err := h.Analytics.TopUTMSources(ctx, since, analyticsTopSources); err != nil {
		log.Printf("admin.analytics: utm sources: %v", err)
	} else {
		data.UTMSources = utms
	}
	if nf, err := h.Analytics.NotFoundPaths(ctx, since, analyticsNotFoundPaths); err != nil {
		log.Printf("admin.analytics: not found: %v", err)
	} else {
		data.NotFound = nf
		if from := nf.Since.Format("2006-01-02"); from > since.Format("2006-01-02") {
			data.NotFoundSinceLabel = from
		}
	}
}

func sumClassViews(rows []analytics.ClassCount) int64 {
	var n int64
	for _, c := range rows {
		n += c.Views
	}
	return n
}

func parseTopSort(raw string) analytics.TopEntrySort {
	switch analytics.TopEntrySort(raw) {
	case analytics.SortByLikes:
		return analytics.SortByLikes
	case analytics.SortByStamps:
		return analytics.SortByStamps
	}
	return analytics.SortByViews
}

// enrichTopRows turns analytics.EntryHit rows into topRow values with
// a human-readable entry title attached. Missing entries (deleted /
// wrong wid) fall back to the "entry <id>" shorthand so the table
// never shows blank cells.
func (h *Handler) enrichTopRows(r *http.Request, hits []analytics.EntryHit) []topRow {
	out := make([]topRow, 0, len(hits))
	for _, hit := range hits {
		out = append(out, topRow{EntryHit: hit, Title: h.entryTitle(r, hit.EntryID)})
	}
	return out
}

// periodComparison is analytics.Comparison with the change already
// formatted, so the template only prints.
type periodComparison struct {
	analytics.Comparison
	Ready               bool
	PageViewsChange     string
	DailyVisitors       string
	PrevDailyVisitors   string
	DailyVisitorsChange string
}

func newPeriodComparison(c analytics.Comparison) periodComparison {
	return periodComparison{
		Comparison:          c,
		Ready:               c.Previous.Days > 0,
		PageViewsChange:     changeLabel(float64(c.Current.PageViews), float64(c.Previous.PageViews)),
		DailyVisitors:       strconv.FormatFloat(c.Current.DailyVisitors, 'f', 1, 64),
		PrevDailyVisitors:   strconv.FormatFloat(c.Previous.DailyVisitors, 'f', 1, 64),
		DailyVisitorsChange: changeLabel(c.Current.DailyVisitors, c.Previous.DailyVisitors),
	}
}

// changeLabel renders the relative change from prev to cur. With nothing in
// the previous period there is no ratio to show.
func changeLabel(cur, prev float64) string {
	if prev == 0 {
		return "—"
	}
	pct := (cur - prev) / prev * 100
	switch {
	case pct > 0:
		return "+" + strconv.FormatFloat(pct, 'f', 1, 64) + "%"
	case pct < 0:
		return "−" + strconv.FormatFloat(-pct, 'f', 1, 64) + "%"
	}
	return "±0%"
}

func siteChart(r *http.Request, daily []analytics.DayPoint) lineChart {
	pvName, uvName := tr(r, "analytics.top.col.pv"), tr(r, "analytics.daily.col.uv")
	days := make([]string, len(daily))
	titles := make([]string, len(daily))
	pv := make([]int64, len(daily))
	uv := make([]int64, len(daily))
	for i, d := range daily {
		days[i], pv[i], uv[i] = d.Day, d.Views, d.Visitors
		titles[i] = fmt.Sprintf("%s  %s %d / %s %d", d.Day, pvName, d.Views, uvName, d.Visitors)
	}
	return buildLineChart(tr(r, "analytics.daily.heading"), days, titles, []chartSeries{
		{Name: pvName, Values: pv},
		{Name: uvName, Values: uv},
	})
}

// ---- per entry ----

type analyticsEntryData struct {
	pageBase
	EntryID     int64
	EntryTitle  string
	CurrentDays int
	Windows     []analyticsWindow
	Views       int64
	Daily       []analytics.DayPoint
	Chart       lineChart
	Sources     []analytics.ClassCount
	SourceTotal int64
	Values      *analytics.EntrySources
	// ValuesSinceLabel is set when the host and utm_source tables cover less
	// than the window because older raw rows are past retention.
	ValuesSinceLabel string
}

func (h *Handler) analyticsEntry(w http.ResponseWriter, r *http.Request) {
	if h.Analytics == nil {
		http.NotFound(w, r)
		return
	}
	id, ok := parsePositiveID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	data := analyticsEntryData{
		pageBase: pageBase{
			ActiveMenu: "analytics",
			CSRFToken:  csrf.Token(ctx),
			User:       session.UserFrom(ctx),
		},
		EntryID:     id,
		CurrentDays: analyticsDays(r),
		Windows:     localizedAnalyticsWindows(r),
	}
	data.EntryTitle = h.entryTitle(r, id)
	data.Title = data.EntryTitle + " | " + tr(r, "analytics.title")
	since := analyticsSince(data.CurrentDays)

	daily, err := h.Analytics.EntryDailyViews(ctx, id, since)
	if err != nil {
		log.Printf("admin.analytics: entry %d daily: %v", id, err)
		http.Error(w, "failed to load analytics", http.StatusInternalServerError)
		return
	}
	data.Daily = daily
	pvName := tr(r, "analytics.top.col.pv")
	days := make([]string, len(daily))
	titles := make([]string, len(daily))
	pv := make([]int64, len(daily))
	for i, d := range daily {
		days[i], pv[i] = d.Day, d.Views
		titles[i] = fmt.Sprintf("%s  %s %d", d.Day, pvName, d.Views)
		data.Views += d.Views
	}
	data.Chart = buildLineChart(tr(r, "analytics.entry.chart"), days, titles, []chartSeries{{Name: pvName, Values: pv}})

	if sources, err := h.Analytics.EntrySourceBreakdown(ctx, id, since); err != nil {
		log.Printf("admin.analytics: entry %d sources: %v", id, err)
	} else {
		data.Sources, data.SourceTotal = sources, sumClassViews(sources)
	}
	if values, err := h.Analytics.EntrySourceValues(ctx, id, since, analyticsTopSources); err != nil {
		log.Printf("admin.analytics: entry %d referrers: %v", id, err)
	} else {
		data.Values = values
		// Compared by day: the retention cutoff is computed a moment after
		// since, so with retention equal to the window it is always later.
		if from := values.Since.Format("2006-01-02"); from != since.Format("2006-01-02") {
			data.ValuesSinceLabel = from
		}
	}
	renderMain(w, r, pageAnalyticsEntry, data)
}

// entryTitle falls back to "entry <id>" for a deleted entry, whose views
// stay in the analytics tables.
func (h *Handler) entryTitle(r *http.Request, id int64) string {
	e, err := h.Store.EntryByID(r.Context(), h.wid(), id)
	if err == nil && e.Title != "" {
		return e.Title
	}
	if err != nil && !errors.Is(err, repo.ErrNotFound) {
		log.Printf("admin.analytics: entry %d: %v", id, err)
	}
	return "entry " + strconv.FormatInt(id, 10)
}
