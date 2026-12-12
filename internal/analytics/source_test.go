package analytics

import (
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestClassifySource(t *testing.T) {
	site := []string{"blog.example.jp"}
	cases := []struct {
		name    string
		target  string
		referer string
		want    Source
	}{
		{"no referrer", "/", "", Source{Class: SourceDirect}},
		{"google keeps host only", "/", "https://www.google.com/search?q=private", Source{Class: SourceSearch, ReferrerHost: "google.com"}},
		{"google country domain", "/", "https://www.google.co.jp/", Source{Class: SourceSearch, ReferrerHost: "google.co.jp"}},
		{"yahoo japan search", "/", "https://search.yahoo.co.jp/search?p=x", Source{Class: SourceSearch, ReferrerHost: "search.yahoo.co.jp"}},
		{"android google app", "/", "android-app://com.google.android.googlequicksearchbox/", Source{Class: SourceSearch, ReferrerHost: "com.google.android.googlequicksearchbox"}},
		{"t.co", "/", "https://t.co/abc", Source{Class: SourceSocial, ReferrerHost: "t.co"}},
		{"facebook subdomain", "/", "https://l.facebook.com/l.php?u=x", Source{Class: SourceSocial, ReferrerHost: "l.facebook.com"}},
		{"hatena bookmark", "/", "https://b.hatena.ne.jp/entry/s/x", Source{Class: SourceSocial, ReferrerHost: "b.hatena.ne.jp"}},
		{"other site", "/", "https://friend.example.net/post/1?ref=x", Source{Class: SourceReferral, ReferrerHost: "friend.example.net"}},
		{"gemini is not google search", "/", "https://gemini.google.com/app", Source{Class: SourceReferral, ReferrerHost: "gemini.google.com"}},
		{"request host is internal", "/", "http://example.com:8080/entry/1/", Source{Class: SourceInternal}},
		{"configured site host is internal", "/", "https://www.blog.example.jp/", Source{Class: SourceInternal}},
		{"utm without referrer", "/?utm_source=Twitter", "", Source{Class: SourceSocial, UTMSource: "twitter"}},
		{"utm newsletter", "/?utm_source=newsletter", "", Source{Class: SourceReferral, UTMSource: "newsletter"}},
		{"utm on internal click", "/?utm_source=google", "http://example.com/", Source{Class: SourceSearch, UTMSource: "google"}},
		{"referrer wins over utm", "/?utm_source=twitter", "https://friend.example.net/", Source{Class: SourceReferral, ReferrerHost: "friend.example.net", UTMSource: "twitter"}},
		{"non-web referrer ignored", "/", "javascript:alert(1)", Source{Class: SourceDirect}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", c.target, nil)
			if c.referer != "" {
				r.Header.Set("Referer", c.referer)
			}
			if got := ClassifySource(r, site); got != c.want {
				t.Errorf("ClassifySource = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestNormaliseUTM(t *testing.T) {
	if got := normaliseUTM("  News Letter "); got != "news letter" {
		t.Errorf("trim/lower = %q", got)
	}
	if got := normaliseUTM("bad\x00value"); got != "" {
		t.Errorf("control character kept: %q", got)
	}
	if got := normaliseUTM(strings.Repeat("あ", 100)); len([]rune(got)) != maxUTMLen {
		t.Errorf("length = %d, want %d", len([]rune(got)), maxUTMLen)
	}
}

func TestSiteHostsFrom(t *testing.T) {
	got := SiteHostsFrom([]string{"https://www.Example.jp/blog/", "http://static.example.jp:8080", "", "::bad"})
	want := []string{"example.jp", "static.example.jp"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SiteHostsFrom = %q, want %q", got, want)
	}
}
