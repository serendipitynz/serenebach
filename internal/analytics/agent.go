package analytics

import "strings"

// AgentClass is who opened a page, judged from the User-Agent alone. Only
// the class is stored; the raw User-Agent never reaches the database.
type AgentClass string

const (
	AgentHuman  AgentClass = "human"
	AgentSearch AgentClass = "search"
	AgentAI     AgentClass = "ai"
	AgentFeed   AgentClass = "feed"
	AgentBot    AgentClass = "bot"
)

// AgentClasses lists every class in the order the dashboard shows them.
var AgentClasses = []AgentClass{AgentHuman, AgentSearch, AgentAI, AgentFeed, AgentBot}

// AI crawlers are checked before search engines because several of them
// (OAI-SearchBot, Claude-SearchBot) also carry "search" or "bot" tokens, and
// the weblog serves llms.txt, so telling the two apart is the point.
var aiAgentTokens = []string{
	"gptbot", "chatgpt-user", "oai-searchbot",
	"claudebot", "claude-user", "claude-searchbot", "claude-web", "anthropic-ai",
	"perplexitybot", "perplexity-user",
	"ccbot", "bytespider", "amazonbot", "applebot-extended",
	"meta-externalagent", "meta-externalfetcher", "facebookbot",
	"google-cloudvertexbot", "diffbot", "cohere-ai", "cohere-training-data-crawler",
	"youbot", "mistralai-user", "duckassistbot", "ai2bot", "timpibot",
	"imagesiftbot", "omgilibot", "kangaroo bot", "panscient",
}

var searchAgentTokens = []string{
	"googlebot", "google-inspectiontool", "storebot-google", "adsbot-google",
	"mediapartners-google", "googleother",
	"bingbot", "bingpreview", "msnbot", "adidxbot",
	"applebot", "duckduckbot", "yandex", "baiduspider", "slurp",
	"yeti/", "seznambot", "sogou", "petalbot", "qwantbot", "qwantify",
	"mojeekbot", "ichiro",
}

var feedAgentTokens = []string{
	"feedly", "inoreader", "newsblur", "feedbin", "theoldreader",
	"tiny tiny rss", "tt-rss", "miniflux", "netnewswire", "freshrss",
	"feedspot", "feedfetcher", "feedburner", "reeder", "nextcloud-news",
	"liferea", "superfeedr", "blogtrottr", "feed", "rss",
}

// botAgentTokens are the generic markers. A client that hides behind a
// browser-like UA still ends up as human; this only catches the honest
// and the careless.
var botAgentTokens = []string{
	"bot", "crawler", "spider", "scrape", "wget", "curl", "headlesschrome",
	"python-", "go-http-client", "java/", "okhttp", "axios", "node-fetch",
	"libwww", "httpclient", "phantomjs", "facebookexternalhit", "lighthouse",
}

func ClassifyAgent(userAgent string) AgentClass {
	ua := strings.ToLower(strings.TrimSpace(userAgent))
	if ua == "" {
		return AgentBot
	}
	switch {
	case containsAny(ua, aiAgentTokens):
		return AgentAI
	case containsAny(ua, searchAgentTokens):
		return AgentSearch
	case containsAny(ua, feedAgentTokens):
		return AgentFeed
	case containsAny(ua, botAgentTokens):
		return AgentBot
	}
	// Every browser in use still opens its UA with "Mozilla/" (Opera's
	// legacy "Opera/" aside); scripts and fetch libraries do not.
	if !strings.HasPrefix(ua, "mozilla/") && !strings.HasPrefix(ua, "opera/") {
		return AgentBot
	}
	return AgentHuman
}

func containsAny(s string, tokens []string) bool {
	for _, t := range tokens {
		if strings.Contains(s, t) {
			return true
		}
	}
	return false
}
