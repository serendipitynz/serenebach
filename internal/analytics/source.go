package analytics

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SourceClass is where a pageview came from.
type SourceClass string

const (
	SourceSearch   SourceClass = "search"
	SourceSocial   SourceClass = "social"
	SourceReferral SourceClass = "referral"
	SourceDirect   SourceClass = "direct"
	SourceInternal SourceClass = "internal"
	// SourceUnknown marks rows recorded before the source was kept.
	SourceUnknown SourceClass = "unknown"
)

// SourceClasses lists every class in the order the dashboard shows them.
var SourceClasses = []SourceClass{SourceSearch, SourceSocial, SourceReferral, SourceDirect, SourceInternal, SourceUnknown}

// Source is what a pageview keeps about its origin: the referring host
// (never its path or query) and the utm_source the link carried.
type Source struct {
	Class        SourceClass
	ReferrerHost string
	UTMSource    string
}

const (
	maxHostLen = 253
	maxUTMLen  = 64
)

// searchHostPrefixes match after a leading "www." is dropped, so every
// country domain (google.co.jp, yandex.ru) is covered by one entry.
var searchHostPrefixes = []string{"google.", "yandex.", "baidu.", "search.yahoo.", "sogou."}

var searchHosts = []string{
	"bing.com", "duckduckgo.com", "ecosia.org", "search.brave.com", "startpage.com",
	"search.naver.com", "qwant.com", "kagi.com", "search.goo.ne.jp", "search.biglobe.ne.jp",
	"search.nifty.com", "so.com",
	// The Google app on Android sends an android-app:// referrer.
	"com.google.android.googlequicksearchbox",
}

var socialHosts = []string{
	"t.co", "x.com", "twitter.com", "facebook.com", "instagram.com", "threads.net",
	"threads.com", "bsky.app", "linkedin.com", "lnkd.in", "reddit.com",
	"news.ycombinator.com", "b.hatena.ne.jp", "pinterest.com", "pinterest.jp",
	"tumblr.com", "youtube.com", "line.me", "mixi.jp", "misskey.io", "tiktok.com",
	"discord.com", "mastodon.social", "mstdn.jp",
}

var searchUTMValues = []string{"google", "bing", "yahoo", "duckduckgo", "yandex", "baidu"}

var socialUTMValues = []string{
	"twitter", "x", "facebook", "fb", "instagram", "threads", "bluesky", "bsky",
	"linkedin", "reddit", "hatena", "hatebu", "line", "mastodon", "misskey",
	"youtube", "tiktok", "discord",
}

// ClassifySource reads the Referer and the utm_source query parameter.
// siteHosts are the weblog's own host names besides r.Host; a referrer on
// one of them is navigation inside the site, not an inflow.
func ClassifySource(r *http.Request, siteHosts []string) Source {
	return classifySource(r.Referer(), r.URL.Query().Get("utm_source"), r.Host, siteHosts)
}

func classifySource(referrer, utmSource, requestHost string, siteHosts []string) Source {
	src := Source{UTMSource: normaliseUTM(utmSource)}
	host := referrerHost(referrer)
	internal := host != "" && isSiteHost(host, requestHost, siteHosts)
	switch {
	case host != "" && !internal:
		src.ReferrerHost = host
		src.Class = classifyHost(host)
	case src.UTMSource != "":
		src.Class = classifyUTM(src.UTMSource)
	case internal:
		src.Class = SourceInternal
	default:
		src.Class = SourceDirect
	}
	return src
}

func referrerHost(ref string) string {
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	switch u.Scheme {
	case "http", "https", "android-app":
	default:
		return ""
	}
	h := normaliseHost(u.Hostname())
	if len(h) > maxHostLen {
		return ""
	}
	return h
}

func normaliseHost(h string) string {
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	return strings.TrimPrefix(h, "www.")
}

func isSiteHost(host, requestHost string, siteHosts []string) bool {
	if rh := hostOnly(requestHost); rh != "" && host == rh {
		return true
	}
	for _, s := range siteHosts {
		if host == s {
			return true
		}
	}
	return false
}

// hostOnly strips the port from a Host header value and normalises it the
// same way referrer hosts are.
func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		hostport = h
	}
	return normaliseHost(strings.Trim(hostport, "[]"))
}

// SiteHostsFrom turns base URLs or origins into the host list
// ClassifySource compares referrers against. Unparseable values are skipped.
func SiteHostsFrom(urls []string) []string {
	var out []string
	for _, raw := range urls {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Hostname() == "" {
			continue
		}
		out = append(out, normaliseHost(u.Hostname()))
	}
	return out
}

func classifyHost(host string) SourceClass {
	for _, p := range searchHostPrefixes {
		if strings.HasPrefix(host, p) {
			return SourceSearch
		}
	}
	if matchesDomain(host, searchHosts) {
		return SourceSearch
	}
	if matchesDomain(host, socialHosts) {
		return SourceSocial
	}
	return SourceReferral
}

// matchesDomain reports whether host is one of domains or a subdomain of
// one (l.facebook.com, old.reddit.com).
func matchesDomain(host string, domains []string) bool {
	for _, d := range domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func classifyUTM(v string) SourceClass {
	for _, s := range searchUTMValues {
		if v == s {
			return SourceSearch
		}
	}
	for _, s := range socialUTMValues {
		if v == s {
			return SourceSocial
		}
	}
	return SourceReferral
}

// normaliseUTM lower-cases and trims the value, and drops it when it holds
// control characters, so a crafted link cannot plant odd strings in the
// dashboard.
func normaliseUTM(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" || !utf8.ValidString(v) {
		return ""
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return ""
		}
	}
	if utf8.RuneCountInString(v) > maxUTMLen {
		v = string([]rune(v)[:maxUTMLen])
	}
	return v
}
